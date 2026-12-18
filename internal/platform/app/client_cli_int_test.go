//go:build integration

package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// cliRepoTarball is a gzip tarball shaped like GitHub's: the root directory, then each file
// (sorted by path) under root + "/".
func cliRepoTarball(t *testing.T, root string, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	write := func(h *tar.Header, data string) {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	write(&tar.Header{Typeflag: tar.TypeDir, Name: root + "/", Mode: 0o755}, "")
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		write(&tar.Header{Typeflag: tar.TypeReg, Name: root + "/" + p, Mode: 0o644, Size: int64(len(files[p]))}, files[p])
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeGitHub serves one repository, o/r, whose default branch main points at the last commit
// pushed: GET /repos/o/r, /repos/o/r/commits/{ref} (the SHA as text) and /repos/o/r/tarball/{sha}
// (the tarball itself; GitHub redirects to codeload, which the CLI's unit tests cover). It records
// the Authorization headers of every request.
type fakeGitHub struct {
	*httptest.Server
	mu       sync.Mutex
	main     string
	tarballs map[string][]byte
	auths    [][]string
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{tarballs: map[string][]byte{}}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	return g
}

// push makes sha, with these files, the head of main.
func (g *fakeGitHub) push(t *testing.T, sha string, files map[string]string) {
	t.Helper()
	tarball := cliRepoTarball(t, "o-r-"+sha[:7], files)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.main, g.tarballs[sha] = sha, tarball
}

// authorizations are the Authorization headers of every request so far, one slice per request.
func (g *fakeGitHub) authorizations() [][]string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.auths)
}

func (g *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.auths = append(g.auths, r.Header.Values("Authorization"))
	switch rest := r.URL.Path; {
	case rest == "/repos/o/r":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"default_branch":"main"}`))
	case rest == "/repos/o/r/commits/main" && g.main != "":
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(g.main)) //nolint:gosec // G705: a commit SHA sent as text/plain by a test fake, never HTML
	case strings.HasPrefix(rest, "/repos/o/r/commits/") && g.tarballs[strings.TrimPrefix(rest, "/repos/o/r/commits/")] != nil:
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(strings.TrimPrefix(rest, "/repos/o/r/commits/"))) //nolint:gosec // G705: as above
	case strings.HasPrefix(rest, "/repos/o/r/tarball/") && g.tarballs[strings.TrimPrefix(rest, "/repos/o/r/tarball/")] != nil:
		w.Header().Set("Content-Type", "application/x-gzip")
		_, _ = w.Write(g.tarballs[strings.TrimPrefix(rest, "/repos/o/r/tarball/")])
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Not Found"}`))
	}
}

// wireRecord is what one CLI request to the registry carried.
type wireRecord struct {
	method, path         string
	auth, cookie, origin []string
	accept, userAgent    string
}

// wireTap is a reverse proxy in front of the server that records every request the CLI sends.
type wireTap struct {
	*httptest.Server
	mu   sync.Mutex
	seen []wireRecord
}

func newWireTap(t *testing.T, target string) *wireTap {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	w := &wireTap{}
	w.Server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rec := wireRecord{
			method: r.Method, path: r.URL.Path,
			auth: r.Header.Values("Authorization"), cookie: r.Header.Values("Cookie"), origin: r.Header.Values("Origin"),
			accept: r.Header.Get("Accept"), userAgent: r.Header.Get("User-Agent"),
		}
		w.mu.Lock()
		w.seen = append(w.seen, rec)
		w.mu.Unlock()
		proxy.ServeHTTP(rw, r)
	}))
	t.Cleanup(w.Close)
	return w
}

func (w *wireTap) records() []wireRecord {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.seen)
}

// count is the number of requests so far with this method whose path has the prefix.
func (w *wireTap) count(method, prefix string) int {
	n := 0
	for _, r := range w.records() {
		if r.method == method && strings.HasPrefix(r.path, prefix) {
			n++
		}
	}
	return n
}

// clientRun is one run of the built binary.
type clientRun struct {
	code           int
	stdout, stderr string
}

// cliProject is a user of the binary: a home, a config directory and a project directory, all
// temporary, and the environment the binary sees (nothing of the test process's own).
type cliProject struct {
	t                   *testing.T
	bin, home, cfg, dir string
	vars                map[string]string
}

// realDir is a fresh temporary directory with its symlinks resolved (macOS's /var is
// /private/var), so that the paths the binary prints compare equal.
func realDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func newCLIProject(t *testing.T, bin string, vars map[string]string) *cliProject {
	t.Helper()
	return &cliProject{t: t, bin: bin, home: realDir(t), cfg: realDir(t), dir: realDir(t), vars: vars}
}

// cliRunTimeout bounds one run of the binary, so a hung command fails the test instead of the
// whole package's timeout.
const cliRunTimeout = 60 * time.Second

func (p *cliProject) runIn(stdin string, args ...string) clientRun {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), cliRunTimeout)
	defer cancel()
	cmd := osexec.CommandContext(ctx, p.bin, args...) //nolint:gosec // G204: the binary this test built, with the test's arguments
	cmd.Dir = p.dir
	cmd.Env = []string{"HOME=" + p.home, "XDG_CONFIG_HOME=" + p.cfg, "TMPDIR=" + p.home, "PWD=" + p.dir}
	for k, v := range p.vars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		p.t.Fatalf("run %v: no exit within %s (stdout %q, stderr %q)", args, cliRunTimeout, stdout.String(), stderr.String())
	}
	var exitErr *osexec.ExitError
	code := 0
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	default:
		p.t.Fatalf("run %v: %v", args, err)
	}
	return clientRun{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func (p *cliProject) run(args ...string) clientRun {
	p.t.Helper()
	return p.runIn("", args...)
}

// want fails unless the run exited with code and stdout and stderr are exactly as given.
func (r clientRun) want(t *testing.T, what string, code int, stdout, stderr string) {
	t.Helper()
	if r.code != code || r.stdout != stdout || r.stderr != stderr {
		t.Fatalf("%s: exit %d\nstdout %q\nstderr %q\nwant exit %d\nstdout %q\nstderr %q", what, r.code, r.stdout, r.stderr, code, stdout, stderr)
	}
}

// snapshot maps every file and symlink under root to its content or link target.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			out[rel] = "-> " + target
			return err
		case d.Type().IsRegular():
			b, err := os.ReadFile(path) //nolint:gosec // G304: a file under the test's own temporary directory
			out[rel] = string(b)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// buildClientCLI builds the client CLI as make go-build-cli does, stamped with the repository's
// VERSION, and returns the binary and that version.
func buildClientCLI(t *testing.T) (bin, version string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	version = strings.TrimSpace(string(raw))
	if version == "" {
		t.Fatal("VERSION is empty")
	}
	bin = filepath.Join(t.TempDir(), "skills-registry")
	cmd := osexec.Command("go", "build", "-trimpath", "-ldflags", "-X main.version="+version, "-o", bin, "github.com/ai-pipes/mcp-registry/cmd/skills-registry") //nolint:gosec // G204: the output path is the test's own temporary directory, the version the repository's VERSION
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin, version
}

// wantWire fails unless every request the tap recorded from index from on carried exactly one
// Bearer with token, the CLI's Accept and User-Agent (skills-registry/<version>), and no cookie or
// Origin; it returns the number of records, the start of the next phase.
func wantWire(t *testing.T, tap *wireTap, from int, token, version string) int {
	t.Helper()
	records := tap.records()
	if len(records) <= from {
		t.Fatalf("the CLI sent nothing through the proxy since request %d", from)
	}
	for _, rec := range records[from:] {
		if !slices.Equal(rec.auth, []string{"Bearer " + token}) || len(rec.cookie) != 0 || len(rec.origin) != 0 ||
			rec.accept != "application/json" || rec.userAgent != "skills-registry/"+version {
			t.Fatalf("%s %s carried %+v", rec.method, rec.path, rec)
		}
	}
	return len(records)
}

const (
	cliSHA1 = "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cliSHA2 = "2222222bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	cliSHA3 = "3333333ccccccccccccccccccccccccccccccccc"
	cliSHA4 = "4444444ddddddddddddddddddddddddddddddddd"

	// ghAccess is the GITHUB_TOKEN value of the first project; the fake GitHub must see it and never
	// a registry token.
	ghAccess = "gh-access-of-the-integration-test"

	pdfMD   = "---\nname: pdf\ndescription: Read and fill PDF forms\n---\n# PDF\n\nUse ref/forms.md.\n"
	pdfMD2  = "---\nname: pdf\ndescription: Read and fill PDF forms\n---\n# PDF\n\nUse ref/forms.md, then check the result.\n"
	pdfRef  = "# Forms\n"
	pdf2MD  = "---\nname: pdf2\ndescription: PDF, reviewed\n---\n# PDF 2\n"
	pdf2MD2 = "---\nname: pdf2\ndescription: PDF, reviewed\n---\n# PDF 2, revised\n"
)

// Plan 05 end to end: the built client CLI against the composed server (real Postgres, the fake
// embedding server) behind a recording proxy, and a fake GitHub. Every registry request carries
// exactly one Bearer sk_ token and neither a cookie nor an Origin: the token's CSRF exemption is
// what lets the uploads through.
func TestClientCLIAgainstTheServer(t *testing.T) {
	ctx := context.Background()
	bin, version := buildClientCLI(t)
	f := newFakeEmbeddingServer(t)
	dbURL := pgtest.StartURL(t)
	rs := startRealWith(t, dbURL, newKey(t), remoteEmbedder(f), func(rt Runtime) []Module { return modules(rt) })
	e := &deliveryEnv{t: t, rs: rs, url: dbURL, base: rs.base}
	tap := newWireTap(t, rs.base)
	gh := newFakeGitHub(t)

	adm := rs.person("adm", idapp.RoleAdmin)
	rs.person("ann", idapp.RoleMember)
	annID := adminID(t, rs, "ann")
	annPrincipal := domain.Principal{UserID: annID, Role: domain.RoleMember, Groups: []string{}, Via: domain.ViaSession}
	newToken := func() idapp.CreatedToken {
		created, err := idapp.CreateToken(ctx, rs.deps, annPrincipal, idapp.CreateTokenInput{Name: "cli"})
		if err != nil {
			t.Fatal(err)
		}
		return created
	}
	ann := newToken().Token.Reveal()

	p := newCLIProject(t, bin, map[string]string{"SKILLS_REGISTRY_URL": tap.URL, "SKILLS_REGISTRY_TOKEN": ann, "GITHUB_API_URL": gh.URL, "GITHUB_TOKEN": ghAccess})
	p.run("--version").want(t, "--version", 0, "skills-registry "+version+"\n", "")
	gh.push(t, cliSHA1, map[string]string{"skills/pdf/SKILL.md": pdfMD, "skills/pdf/ref/forms.md": pdfRef})

	// 1–2. Import into general (no review), then list.
	p.run("import", "o/r", "--skill", "pdf").want(t, "import pdf", 0, "created pdf v1 in folder general from o/r/skills/pdf@1111111 (2 files)\n", "")
	p.run("list").want(t, "list", 0, "pdf\tv1\tgeneral\tRead and fill PDF forms\n", "")

	// 3. Install for Claude Code: the canonical copy holds the upstream bytes, the agent's
	// directory links to it; a second run changes nothing.
	canonical := filepath.Join(p.dir, ".agents", "skills", "pdf")
	r := p.run("install", "pdf", "-a", "claude-code")
	if r.code != 0 || !strings.HasPrefix(r.stdout, "installed pdf v1 → "+canonical+"\n") || r.stderr != "" {
		t.Fatalf("install pdf: %+v", r)
	}
	if b, err := os.ReadFile(filepath.Join(canonical, "SKILL.md")); err != nil || string(b) != pdfMD { //nolint:gosec // G304: under the test's temporary directory
		t.Fatalf("installed SKILL.md: %q %v", b, err)
	}
	link := filepath.Join(p.dir, ".claude", "skills", "pdf")
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf(".claude/skills/pdf is not a symlink: %v %v", fi, err)
	}
	if target, err := filepath.EvalSymlinks(link); err != nil || target != canonical {
		t.Fatalf(".claude/skills/pdf → %q %v", target, err)
	}
	p.run("install", "pdf", "-a", "claude-code").want(t, "install pdf again", 0, "pdf v1 is already installed\n", "")

	// 4. A new upstream commit: update makes v2, install takes it.
	gh.push(t, cliSHA2, map[string]string{"skills/pdf/SKILL.md": pdfMD2, "skills/pdf/ref/forms.md": pdfRef})
	r = p.run("update", "pdf")
	if r.code != 0 || !strings.HasPrefix(r.stdout, "updated pdf v1 → v2 from o/r/skills/pdf@2222222\n") || r.stderr != "" {
		t.Fatalf("update pdf: %+v", r)
	}
	r = p.run("install", "pdf", "-a", "claude-code")
	if r.code != 0 || !strings.HasPrefix(r.stdout, "installed pdf v2 → "+canonical+"\n") {
		t.Fatalf("install pdf v2: %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(canonical, "SKILL.md")); string(b) != pdfMD2 { //nolint:gosec // G304: as above
		t.Fatalf("SKILL.md after the update: %q", b)
	}
	p.run("update", "pdf").want(t, "update pdf again", 0, "pdf is up to date (o/r/skills/pdf@2222222)\n", "")

	// 5. A subagent created over REST with the token; ghost is no skill anyone sees.
	devops := "---\nname: devops\ndescription: Runs the deploys\ntools: [Read]\nskills: [pdf, ghost]\n---\nYou deploy.\n"
	if status, _, raw := e.tokenUpload("POST", "/api/artifacts/subagent", ann, map[string]string{"slug": "devops"}, [2]string{"SUBAGENT.md", devops}); status != http.StatusCreated {
		t.Fatalf("create devops: %d %s", status, raw)
	}
	agentFile := filepath.Join(p.dir, ".claude", "agents", "devops.md")
	p.run("subagent", "install", "devops", "-a", "claude-code").want(t, "subagent install devops", 0,
		"installed devops v1 (model inherit; tools Read; skills pdf, ghost) → "+agentFile+"\n",
		"warning: devops: skill ghost is not visible to you or does not exist\n")
	if _, err := os.Stat(agentFile); err != nil {
		t.Fatal(err)
	}

	// 6. Review Focus 3: a folder that requires review (set up by an admin's session; a token may
	// not). Import and update there leave a pending version and exit 0; an update from the commit
	// already pending sends nothing; a never-published skill does not install.
	if status, _, raw := e.session(adm, "POST", "/api/folders", map[string]any{"slug": "docs", "name": "docs", "description": "d"}); status != http.StatusCreated {
		t.Fatalf("create docs: %d %s", status, raw)
	}
	policy := map[string]any{
		"visibility": map[string]any{"kind": "all"}, "publishers": map[string]any{"kind": "all"}, "review": "required",
		"reviewers": map[string]any{"kind": "groups", "groups": []string{"leads"}},
	}
	if status, _, raw := e.session(adm, "PUT", "/api/folders/docs/policy", policy); status != http.StatusOK {
		t.Fatalf("policy of docs: %d %s", status, raw)
	}
	gh.push(t, cliSHA4, map[string]string{"skills/pdf/SKILL.md": pdfMD2, "skills/pdf/ref/forms.md": pdfRef, "skills/pdf2/SKILL.md": pdf2MD})
	p.run("import", "o/r", "--skill", "pdf2", "--folder", "docs").want(t, "import pdf2", 0, "submitted pdf2 for review in folder docs from o/r/skills/pdf2@4444444 (1 files)\n", "")
	p.run("install", "pdf2", "-a", "claude-code").want(t, "install pdf2", 1, "", "error: skill pdf2 has no published version\n")
	if _, err := os.Lstat(filepath.Join(p.dir, ".agents", "skills", "pdf2")); !os.IsNotExist(err) {
		t.Fatalf("pdf2 was written: %v", err)
	}
	puts := tap.count("PUT", "/api/artifacts/skill/pdf2")
	p.run("update", "pdf2").want(t, "update pdf2, same commit", 0, "pdf2: update from o/r/skills/pdf2@4444444 is waiting for review\n", "")
	gh.push(t, cliSHA3, map[string]string{"skills/pdf/SKILL.md": pdfMD2, "skills/pdf/ref/forms.md": pdfRef, "skills/pdf2/SKILL.md": pdf2MD2})
	p.run("update", "pdf2").want(t, "update pdf2, new commit", 0, "submitted pdf2 v0 → pending review from o/r/skills/pdf2@3333333\n  + SKILL.md\n", "")
	p.run("update", "pdf2").want(t, "update pdf2 again", 0, "pdf2: update from o/r/skills/pdf2@3333333 is waiting for review\n", "")
	if got := tap.count("PUT", "/api/artifacts/skill/pdf2"); got != puts+1 {
		t.Fatalf("PUTs of pdf2: %d, want %d (only the new commit is submitted)", got, puts+1)
	}
	// Approved by the admin's session, the version installs and the next update has nothing to do.
	status, reviews, raw := e.session(adm, "GET", "/api/reviews", nil)
	if status != http.StatusOK {
		t.Fatalf("reviews: %d %s", status, raw)
	}
	items, ok := reviews.([]any)
	if !ok {
		t.Fatalf("reviews is not a list: %s", raw)
	}
	var versionID string
	for _, item := range items {
		m, _ := item.(map[string]any)
		artifact, _ := m["artifact"].(map[string]any)
		pending, _ := m["pending"].(map[string]any)
		if artifact["slug"] == "pdf2" {
			versionID, _ = pending["id"].(string)
		}
	}
	if versionID == "" {
		t.Fatalf("no pending version of pdf2 in the reviews: %s", raw)
	}
	if status, _, raw := e.session(adm, "POST", "/api/artifacts/skill/pdf2/approve", map[string]any{"versionId": versionID}); status != http.StatusOK {
		t.Fatalf("approve pdf2: %d %s", status, raw)
	}
	r = p.run("install", "pdf2", "-a", "claude-code")
	if r.code != 0 || !strings.HasPrefix(r.stdout, "installed pdf2 v1 → "+filepath.Join(p.dir, ".agents", "skills", "pdf2")+"\n") {
		t.Fatalf("install pdf2 after approval: %+v", r)
	}
	p.run("update", "pdf2").want(t, "update pdf2 after approval", 0, "pdf2 is up to date (o/r/skills/pdf2@3333333)\n", "")

	// The wire: every registry request carried exactly one Bearer with Ann's token, the CLI's
	// Accept and User-Agent, and no cookie or Origin.
	next := wantWire(t, tap, 0, ann, version)
	if tap.count("POST", "/api/artifacts/skill") != 2 {
		t.Fatalf("uploads: %d", tap.count("POST", "/api/artifacts/skill"))
	}

	// 7. A revoked token, saved by login: the server's text and the hint, exit 1, and neither the
	// config nor the project changes.
	revocable := newToken()
	q := newCLIProject(t, bin, map[string]string{"GITHUB_API_URL": gh.URL})
	q.runIn(revocable.Token.Reveal()+"\n", "login", tap.URL).want(t, "login", 0, "logged in to "+tap.URL+"\n", "")
	next = wantWire(t, tap, next, revocable.Token.Reveal(), version)
	if r := q.run("install", "pdf", "-a", "claude-code"); r.code != 0 {
		t.Fatalf("install pdf with the saved login: %+v", r)
	}
	if err := idapp.RevokeToken(ctx, rs.deps, annPrincipal, revocable.ID); err != nil {
		t.Fatal(err)
	}
	beforeCfg, beforeDir := snapshot(t, q.cfg), snapshot(t, q.dir)
	hint := "hint: run skills-registry login " + tap.URL + " again with a token from this server\n"
	for _, c := range []struct {
		args   []string
		prefix string
	}{{[]string{"list"}, ""}, {[]string{"install", "pdf", "-a", "claude-code", "--force"}, "pdf: "}, {[]string{"subagent", "install", "devops", "-a", "claude-code"}, "devops: "}} {
		q.run(c.args...).want(t, strings.Join(c.args, " ")+" with a revoked token", 1, "", "error: "+c.prefix+"invalid token\n"+hint)
	}
	if afterCfg, afterDir := snapshot(t, q.cfg), snapshot(t, q.dir); !maps.Equal(beforeCfg, afterCfg) || !maps.Equal(beforeDir, afterDir) {
		t.Fatalf("a refused command changed local state:\nconfig %v → %v\nproject %v → %v", beforeCfg, afterCfg, beforeDir, afterDir)
	}
	next = wantWire(t, tap, next, revocable.Token.Reveal(), version)
	// An unknown token in the environment gets the same answer.
	unknown := "sk_" + strings.Repeat("0", 43)
	u := newCLIProject(t, bin, map[string]string{"SKILLS_REGISTRY_URL": tap.URL, "SKILLS_REGISTRY_TOKEN": unknown})
	u.run("list").want(t, "list with an unknown token", 1, "", "error: invalid token\n"+hint)
	if left := snapshot(t, u.cfg); len(left) != 0 {
		t.Fatalf("config written: %v", left)
	}
	wantWire(t, tap, next, unknown, version)

	// GitHub saw the first project's GitHub token on every request and never a registry token.
	auths := gh.authorizations()
	if len(auths) == 0 {
		t.Fatal("the CLI sent nothing to the fake GitHub")
	}
	for i, a := range auths {
		if !slices.Equal(a, []string{"Bearer " + ghAccess}) {
			t.Fatalf("GitHub request %d carried Authorization %q, want only the GitHub token", i, a)
		}
		for _, registryToken := range []string{ann, revocable.Token.Reveal(), unknown} {
			if strings.Contains(strings.Join(a, " "), registryToken) {
				t.Fatalf("GitHub request %d carried a registry token", i)
			}
		}
	}
}
