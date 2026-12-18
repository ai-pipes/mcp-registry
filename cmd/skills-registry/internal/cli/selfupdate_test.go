package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeRelease is one entry of the fake release list.
type fakeRelease struct {
	Tag        string
	Draft      bool
	Prerelease bool
	Assets     []string
}

// releaseServer serves a release root as SKILLS_REGISTRY_CLI_BASE_URL expects: releases.json and
// v<version>/<file>. files maps "v3.0.1/<name>" to content; listStatus, when set, answers the list.
type releaseServer struct {
	releases   []fakeRelease
	files      map[string]string
	listStatus int
	requests   []string
}

func (s *releaseServer) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests = append(s.requests, r.URL.Path+" "+r.Header.Get("User-Agent"))
		if r.URL.Path == "/releases.json" {
			if s.listStatus != 0 {
				w.WriteHeader(s.listStatus)
				return
			}
			type asset struct {
				Name string `json:"name"`
			}
			type release struct {
				TagName    string  `json:"tag_name"`
				Draft      bool    `json:"draft"`
				Prerelease bool    `json:"prerelease"`
				Assets     []asset `json:"assets"`
				Body       string  `json:"body"`
			}
			out := []release{}
			for _, r := range s.releases {
				rel := release{TagName: r.Tag, Draft: r.Draft, Prerelease: r.Prerelease, Assets: []asset{}, Body: `"name": "x"`}
				for _, a := range r.Assets {
					rel.Assets = append(rel.Assets, asset{Name: a})
				}
				out = append(out, rel)
			}
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		content, ok := s.files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(content))
	}))
	t.Cleanup(srv.Close)
	return srv
}

const testAsset = "skills-registry-linux-amd64"

func sumLine(content, name string) string {
	h := sha256.Sum256([]byte(content))
	return hex.EncodeToString(h[:]) + "  " + name + "\n"
}

// publish adds release v with a binary (content) for testAsset and its SHA256SUMS.
func (s *releaseServer) publish(v, content string) {
	if s.files == nil {
		s.files = map[string]string{}
	}
	s.files["v"+v+"/"+testAsset] = content
	s.files["v"+v+"/SHA256SUMS"] = sumLine("other", "skills-registry-darwin-arm64") + sumLine(content, testAsset)
}

// selfUpdateEnv is a test env on linux/amd64 at version, whose executable is a file in a fresh
// directory, with the release root of srv.
func selfUpdateEnv(t *testing.T, srv *httptest.Server, version string) (env *Env, exe string, stdout, stderr *strings.Builder) {
	t.Helper()
	e, _, _ := newTestEnv(t, map[string]string{releaseBaseURLEnv: srv.URL + "/"})
	e.GOOS, e.GOARCH, e.Version = "linux", "amd64", version
	e.HTTP = srv.Client()
	exe = filepath.Join(t.TempDir(), "skills-registry")
	if err := os.WriteFile(exe, []byte("old binary"), 0o755); err != nil { //nolint:gosec // G306: an executable
		t.Fatal(err)
	}
	e.Executable = func() (string, error) { return exe, nil }
	stdout, stderr = &strings.Builder{}, &strings.Builder{}
	e.Stdout, e.Stderr = stdout, stderr
	return e, exe, stdout, stderr
}

// The newest release of the binary's own major with the platform's asset; drafts, prereleases,
// other majors, suffixed tags and releases without the asset are passed over.
func newestOfMajorServer() *releaseServer {
	s := &releaseServer{releases: []fakeRelease{
		{Tag: "v4.0.0", Assets: []string{testAsset}},
		{Tag: "v3.9.0", Draft: true, Assets: []string{testAsset}},
		{Tag: "v3.8.0", Prerelease: true, Assets: []string{testAsset}},
		{Tag: "v3.7.0-rc.1", Assets: []string{testAsset}},
		{Tag: "3.6.0", Assets: []string{testAsset}},
		{Tag: "v3.5.0", Assets: []string{"skills-registry-darwin-arm64"}},
		{Tag: "v3.0.10", Assets: []string{testAsset}},
		{Tag: "v3.0.9", Assets: []string{testAsset}},
		{Tag: "v2.6.2", Assets: []string{}},
	}}
	s.publish("3.0.10", "new binary")
	return s
}

func TestSelfUpdateInstallsTheNewestReleaseOfItsMajor(t *testing.T) {
	s := newestOfMajorServer()
	srv := s.start(t)
	env, exe, stdout, _ := selfUpdateEnv(t, srv, "3.0.0")
	if code := Run(context.Background(), []string{"self-update"}, env); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if stdout.String() != "updated 3.0.0 -> 3.0.10\n" {
		t.Fatalf("stdout %q", stdout)
	}
	if readFile(t, exe) != "new binary" {
		t.Fatal("the executable was not replaced")
	}
	if info, err := os.Stat(exe); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o755) {
		t.Fatalf("mode %v, %v", info.Mode(), err)
	}
	entries, _ := os.ReadDir(filepath.Dir(exe))
	if len(entries) != 1 {
		t.Fatalf("left files next to the binary: %v", entries)
	}
	if !strings.HasSuffix(s.requests[0], " skills-registry/3.0.0") {
		t.Fatalf("requests %v", s.requests)
	}
}

func TestSelfUpdateCheckReportsWithoutChanging(t *testing.T) {
	srv := newestOfMajorServer().start(t)
	env, exe, stdout, _ := selfUpdateEnv(t, srv, "3.0.0")
	if code := Run(context.Background(), []string{"self-update", "--check"}, env); code != exitUpdateAvailable {
		t.Fatalf("exit %d", code)
	}
	if stdout.String() != "update available: 3.0.0 -> 3.0.10 (run: skills-registry self-update)\n" || readFile(t, exe) != "old binary" {
		t.Fatalf("stdout %q", stdout)
	}

	env, _, stdout, _ = selfUpdateEnv(t, srv, "3.0.10")
	if code := Run(context.Background(), []string{"self-update", "--check"}, env); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if stdout.String() != "skills-registry 3.0.10 is up to date\n" {
		t.Fatalf("stdout %q", stdout)
	}

	env, _, stdout, _ = selfUpdateEnv(t, srv, "3.0.10")
	if code := Run(context.Background(), []string{"self-update", "--check", "--version", "3.0.9"}, env); code != exitUpdateAvailable {
		t.Fatalf("exit %d", code)
	}
	if stdout.String() != "update available: 3.0.10 -> 3.0.9 (run: skills-registry self-update --version 3.0.9)\n" {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestSelfUpdateUpToDateOrNewerChangesNothing(t *testing.T) {
	srv := newestOfMajorServer().start(t)
	for _, v := range []string{"3.0.10", "3.1.0"} {
		env, exe, stdout, _ := selfUpdateEnv(t, srv, v)
		if code := Run(context.Background(), []string{"self-update"}, env); code != 0 {
			t.Fatalf("%s: exit %d", v, code)
		}
		if stdout.String() != "skills-registry "+v+" is already up to date\n" || readFile(t, exe) != "old binary" {
			t.Fatalf("%s: stdout %q", v, stdout)
		}
	}
}

func TestSelfUpdateVersionInstallsExactlyThatRelease(t *testing.T) {
	s := &releaseServer{listStatus: http.StatusInternalServerError}
	s.publish("4.1.0", "major four")
	srv := s.start(t)
	env, exe, stdout, _ := selfUpdateEnv(t, srv, "3.0.0")
	if code := Run(context.Background(), []string{"self-update", "--version", "v4.1.0"}, env); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if stdout.String() != "updated 3.0.0 -> 4.1.0\n" || readFile(t, exe) != "major four" {
		t.Fatalf("stdout %q", stdout)
	}
	for _, r := range s.requests {
		if strings.HasPrefix(r, "/releases.json") {
			t.Fatal("--version must not read the release list")
		}
	}
}

func TestSelfUpdateRefusesABadDownload(t *testing.T) {
	cases := map[string]struct {
		sums, binary, want string
	}{
		"mismatch":  {sums: sumLine("something else", testAsset), binary: "new binary", want: "checksum mismatch for " + testAsset + " 3.0.10"},
		"no entry":  {sums: sumLine("new binary", "skills-registry-linux-arm64"), binary: "new binary", want: "SHA256SUMS has no entry for " + testAsset},
		"duplicate": {sums: sumLine("new binary", testAsset) + sumLine("new binary", testAsset), binary: "new binary", want: "more than one entry"},
		"missing":   {sums: sumLine("new binary", testAsset), want: "cannot download http://"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := newestOfMajorServer()
			s.files["v3.0.10/SHA256SUMS"] = c.sums
			if c.binary == "" {
				delete(s.files, "v3.0.10/"+testAsset)
			}
			srv := s.start(t)
			env, exe, _, stderr := selfUpdateEnv(t, srv, "3.0.0")
			if code := Run(context.Background(), []string{"self-update"}, env); code != 1 {
				t.Fatalf("exit %d", code)
			}
			if !strings.Contains(stderr.String(), c.want) {
				t.Fatalf("stderr %q, want %q", stderr, c.want)
			}
			if readFile(t, exe) != "old binary" {
				t.Fatal("the executable changed")
			}
			if entries, _ := os.ReadDir(filepath.Dir(exe)); len(entries) != 1 {
				t.Fatalf("left files next to the binary: %v", entries)
			}
		})
	}
}

func TestSelfUpdateListFailuresSuggestVersion(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusBadGateway} {
		srv := (&releaseServer{listStatus: status}).start(t)
		env, _, _, stderr := selfUpdateEnv(t, srv, "3.0.0")
		if code := Run(context.Background(), []string{"self-update"}, env); code != 1 {
			t.Fatalf("%d: exit %d", status, code)
		}
		rateLimit := strings.Contains(stderr.String(), "rate limit")
		if !strings.Contains(stderr.String(), "--version x.y.z") || rateLimit != (status != http.StatusBadGateway) {
			t.Fatalf("%d: stderr %q", status, stderr)
		}
	}
	srv := (&releaseServer{releases: []fakeRelease{{Tag: "v4.0.0", Assets: []string{testAsset}}}}).start(t)
	env, _, _, stderr := selfUpdateEnv(t, srv, "3.0.0")
	if code := Run(context.Background(), []string{"self-update", "--check"}, env); code != 1 ||
		!strings.Contains(stderr.String(), "no 3.x release with "+testAsset+" found") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{")) }))
	t.Cleanup(bad.Close)
	env, _, _, stderr = selfUpdateEnv(t, bad, "3.0.0")
	if code := Run(context.Background(), []string{"self-update"}, env); code != 1 || !strings.Contains(stderr.String(), "cannot read the release list") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestSelfUpdateRefusesADevBuild(t *testing.T) {
	srv := newestOfMajorServer().start(t)
	for _, v := range []string{"dev", "3.0.0-rc.1", "test"} {
		env, exe, _, stderr := selfUpdateEnv(t, srv, v)
		if code := Run(context.Background(), []string{"self-update"}, env); code != 1 {
			t.Fatalf("%s: exit %d", v, code)
		}
		if stderr.String() != "error: self-update needs a release build (this is "+v+"); install a release with the installer\n" || readFile(t, exe) != "old binary" {
			t.Fatalf("%s: stderr %q", v, stderr)
		}
	}
}

func TestSelfUpdateWrongInvocations(t *testing.T) {
	srv := newestOfMajorServer().start(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--nope"}, `unknown option "--nope"`},
		{[]string{"now"}, `unexpected argument "now"`},
		{[]string{"--version", "3.0"}, `--version must look like 3.0.0, got "3.0"`},
		{[]string{"--version", "latest"}, `--version must look like 3.0.0`},
		{[]string{"--version", "2.6.2"}, "the client CLI is released from 3.0.0 on, not 2.6.2"},
	} {
		env, _, _, stderr := selfUpdateEnv(t, srv, "3.0.0")
		if code := Run(context.Background(), append([]string{"self-update"}, c.args...), env); code != 2 {
			t.Fatalf("%v: exit %d", c.args, code)
		}
		if !strings.HasPrefix(stderr.String(), "error: "+c.want) {
			t.Fatalf("%v: stderr %q", c.args, stderr)
		}
	}
}

func TestSelfUpdateRefusesADirectoryItCannotWrite(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not stop root, and Windows ignores the mode")
	}
	srv := newestOfMajorServer().start(t)
	env, exe, _, stderr := selfUpdateEnv(t, srv, "3.0.0")
	dir, err := filepath.EvalSymlinks(filepath.Dir(exe))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil { //nolint:gosec // G302: a directory the test makes read-only
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) }) //nolint:gosec // G302: put back for cleanup
	if code := Run(context.Background(), []string{"self-update"}, env); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(stderr.String(), "cannot write "+dir+": run it with sudo, or reinstall with the installer into a directory you own") {
		t.Fatalf("stderr %q", stderr)
	}
}

func TestSelfUpdateFollowsASymlinkedExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	srv := newestOfMajorServer().start(t)
	env, exe, _, _ := selfUpdateEnv(t, srv, "3.0.0")
	link := filepath.Join(t.TempDir(), "skills-registry")
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	env.Executable = func() (string, error) { return link, nil }
	if code := Run(context.Background(), []string{"self-update"}, env); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if readFile(t, exe) != "new binary" {
		t.Fatal("the link's target was not replaced")
	}
}

// On Windows the running binary moves to .old (removed by the next self-update) before the new one
// takes its name.
func TestSelfUpdateOnWindowsKeepsTheOldBinaryAside(t *testing.T) {
	s := newestOfMajorServer()
	s.releases = append(s.releases, fakeRelease{Tag: "v3.0.11", Assets: []string{"skills-registry-windows-amd64.exe"}})
	s.files["v3.0.11/skills-registry-windows-amd64.exe"] = "windows binary"
	s.files["v3.0.11/SHA256SUMS"] = sumLine("windows binary", "skills-registry-windows-amd64.exe")
	srv := s.start(t)
	env, exe, stdout, _ := selfUpdateEnv(t, srv, "3.0.0")
	env.GOOS = "windows"
	if err := os.WriteFile(exe+".old", []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := Run(context.Background(), []string{"self-update"}, env); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if stdout.String() != "updated 3.0.0 -> 3.0.11\n" || readFile(t, exe) != "windows binary" || readFile(t, exe+".old") != "old binary" {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestSwapIntoPutsTheBinaryBackWhenTheRenameFails(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "skills-registry.exe")
	if err := os.WriteFile(exe, []byte("running"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := swapInto("windows", filepath.Join(dir, "missing"), exe); err == nil {
		t.Fatal("want an error")
	}
	if readFile(t, exe) != "running" {
		t.Fatal("the running binary was not put back")
	}
	if err := swapInto("windows", filepath.Join(dir, "missing"), filepath.Join(dir, "absent.exe")); err == nil {
		t.Fatal("want an error when the binary cannot be moved aside")
	}
	if err := swapInto("linux", filepath.Join(dir, "missing"), exe); err == nil {
		t.Fatal("want an error")
	}
}

func TestFetchLimitsAndSchemes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("x", 100)))
		case "/chunked":
			w.(http.Flusher).Flush() // no Content-Length
			_, _ = w.Write([]byte(strings.Repeat("x", 100)))
		}
	}))
	t.Cleanup(srv.Close)
	env, _, _ := newTestEnv(t, nil)
	env.HTTP = srv.Client()
	open := releaseSource{allowHTTP: true}
	var sb strings.Builder
	for _, path := range []string{"/big", "/chunked"} {
		if err := fetch(context.Background(), env, open, srv.URL+path, 10, listTimeout, &sb); err == nil || !strings.Contains(err.Error(), "larger than 10 bytes") {
			t.Fatalf("%s: err %v", path, err)
		}
	}
	strict := releaseSource{}
	if err := fetch(context.Background(), env, strict, srv.URL+"/big", 1000, listTimeout, &sb); err == nil || !strings.Contains(err.Error(), "only https is allowed") {
		t.Fatalf("plain http without the override: %v", err)
	}
	if err := allowedURL(strict, "http://example.com/x"); err == nil {
		t.Fatal("a redirect to plain http must be refused")
	}
	if err := allowedURL(strict, "https://example.com/x"); err != nil {
		t.Fatal(err)
	}
	if src := newReleaseSource(env); src.list != releasesListURL || src.root != releasesRoot || src.allowHTTP {
		t.Fatalf("default source %+v", src)
	}
}

func TestSemver(t *testing.T) {
	for _, bad := range []string{"", "3", "3.0", "3.0.0.0", "v3.0.0", "3.0.0-rc.1", "03.0.0", "3.0.x", "1234567890.0.0"} {
		if _, ok := parseSemver(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	a, _ := parseSemver("3.0.9")
	b, _ := parseSemver("3.0.10")
	if !a.less(b) || b.less(a) || a.less(a) || b.String() != "3.0.10" {
		t.Fatal("ordering")
	}
}
