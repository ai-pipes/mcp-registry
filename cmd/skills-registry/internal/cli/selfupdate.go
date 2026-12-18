package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

// Where releases come from: the GitHub API's release list (unauthenticated) and the Release
// download URLs, <root>/v<version>/<asset>. SKILLS_REGISTRY_CLI_BASE_URL replaces both for tests (the
// installers read the same variable): the root, with the list at <root>/releases.json; only then
// may a URL be plain http.
const (
	releasesListURL   = "https://api.github.com/repos/ai-pipes/mcp-registry/releases?per_page=100"
	releasesRoot      = "https://github.com/ai-pipes/mcp-registry/releases/download"
	releaseBaseURLEnv = "SKILLS_REGISTRY_CLI_BASE_URL"

	// exitUpdateAvailable is `self-update --check`'s answer when a newer release exists.
	exitUpdateAvailable = 3

	listLimit    = 8 << 20
	sumsLimit    = 64 << 10
	binaryLimit  = 200 << 20
	listTimeout  = 30 * time.Second
	assetTimeout = 5 * time.Minute
)

// semver is a release version MAJOR.MINOR.PATCH (no suffix).
type semver [3]int

var semverPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

// parseSemver reads exactly MAJOR.MINOR.PATCH.
func parseSemver(s string) (semver, bool) {
	m := semverPattern.FindStringSubmatch(s)
	if m == nil {
		return semver{}, false
	}
	var v semver
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1]) // the pattern allows at most 9 digits
	}
	return v, true
}

func (v semver) String() string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

// less orders versions numerically.
func (v semver) less(w semver) bool {
	for i := range v {
		if v[i] != w[i] {
			return v[i] < w[i]
		}
	}
	return false
}

// releaseSource is where self-update looks: the list, the download root and whether plain http
// is allowed (only with the test override).
type releaseSource struct {
	list, root string
	allowHTTP  bool
}

func newReleaseSource(env *Env) releaseSource {
	if root := strings.TrimRight(env.Getenv(releaseBaseURLEnv), "/"); root != "" {
		return releaseSource{list: root + "/releases.json", root: root, allowHTTP: true}
	}
	return releaseSource{list: releasesListURL, root: releasesRoot}
}

// selfUpdateCmd is `self-update [--check] [--version x.y.z]`: replaces the running binary with the
// newest release of its own major (never another major), or with exactly --version. --check only
// reports: exit 0 when up to date, exitUpdateAvailable when a newer release exists. Nothing here
// ever runs on its own: only this command looks for releases.
func selfUpdateCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, []opt{{name: "check", kind: boolOpt}, {name: "version", kind: stringOpt}}, 0, 0)
	if err != nil {
		return 0, err
	}
	var wanted *semver
	if raw, ok := p.strings["version"]; ok {
		v, ok := parseSemver(strings.TrimPrefix(raw, "v"))
		if !ok {
			return 0, usage.Errorf("--version must look like 3.0.0, got %q", raw)
		}
		if v[0] < 3 {
			return 0, usage.Errorf("the client CLI is released from 3.0.0 on, not %s", v)
		}
		wanted = &v
	}
	current, ok := parseSemver(env.Version)
	if !ok {
		return 0, fmt.Errorf("self-update needs a release build (this is %s); install a release with the installer", env.Version)
	}
	asset := "skills-registry-" + env.GOOS + "-" + env.GOARCH
	if env.GOOS == "windows" {
		asset += ".exe"
	}
	src := newReleaseSource(env)

	var target semver
	if wanted != nil {
		target = *wanted
	} else {
		latest, err := newestRelease(ctx, env, src, current[0], asset)
		if err != nil {
			return 0, err
		}
		target = latest
	}
	update := target != current && (wanted != nil || current.less(target))

	if p.bools["check"] {
		if !update {
			_, _ = fmt.Fprintf(env.Stdout, "skills-registry %s is up to date\n", current)
			return 0, nil
		}
		run := "skills-registry self-update"
		if wanted != nil {
			run += " --version " + target.String()
		}
		_, _ = fmt.Fprintf(env.Stdout, "update available: %s -> %s (run: %s)\n", current, target, run)
		return exitUpdateAvailable, nil
	}
	if !update {
		_, _ = fmt.Fprintf(env.Stdout, "skills-registry %s is already up to date\n", current)
		return 0, nil
	}
	if err := replaceExecutable(ctx, env, src, target, asset); err != nil {
		return 0, err
	}
	_, _ = fmt.Fprintf(env.Stdout, "updated %s -> %s\n", current, target)
	return 0, nil
}

// newestRelease is the highest published release vMAJOR.x.y (not a draft, not a prerelease, an
// exact version tag) that carries asset.
func newestRelease(ctx context.Context, env *Env, src releaseSource, major int, asset string) (semver, error) {
	var buf bytes.Buffer
	if err := fetch(ctx, env, src, src.list, listLimit, listTimeout, &buf); err != nil {
		var s *statusError
		if errors.As(err, &s) {
			hint := ""
			if s.code == http.StatusForbidden || s.code == http.StatusTooManyRequests {
				hint = " (possibly GitHub's API rate limit for unauthenticated requests; try again later)"
			}
			return semver{}, fmt.Errorf("cannot list the releases: %s answered %d%s; or pick a release with --version x.y.z", s.url, s.code, hint)
		}
		return semver{}, fmt.Errorf("cannot list the releases (%w); or pick a release with --version x.y.z", err)
	}
	var releases []struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(buf.Bytes(), &releases); err != nil {
		return semver{}, fmt.Errorf("cannot read the release list from %s: %w", src.list, err)
	}
	var best semver
	found := false
	for _, r := range releases {
		v, ok := parseSemver(strings.TrimPrefix(r.TagName, "v"))
		if !ok || !strings.HasPrefix(r.TagName, "v") || r.Draft || r.Prerelease || v[0] != major {
			continue
		}
		has := false
		for _, a := range r.Assets {
			has = has || a.Name == asset
		}
		if has && (!found || best.less(v)) {
			best, found = v, true
		}
	}
	if !found {
		return semver{}, fmt.Errorf("no %d.x release with %s found; pick one with --version x.y.z", major, asset)
	}
	return best, nil
}

// replaceExecutable downloads asset of release v next to the running binary, checks it against the
// release's SHA256SUMS and puts it in the binary's place in one rename.
func replaceExecutable(ctx context.Context, env *Env, src releaseSource, v semver, asset string) error {
	exe, err := env.Executable()
	if err != nil {
		return fmt.Errorf("cannot find the running binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	_ = os.Remove(exe + ".old") // left by an earlier update on Windows; best effort

	base := src.root + "/v" + v.String() + "/"
	var sums bytes.Buffer
	if err := fetch(ctx, env, src, base+"SHA256SUMS", sumsLimit, assetTimeout, &sums); err != nil {
		return err
	}
	want, err := checksumOf(sums.String(), asset)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".skills-registry-update-*")
	if err != nil {
		return fmt.Errorf("cannot write %s: run it with sudo, or reinstall with the installer into a directory you own", dir)
	}
	keep := false
	defer func() {
		_ = tmp.Close()
		if !keep {
			_ = os.Remove(tmp.Name())
		}
	}()
	h := sha256.New()
	if err := fetch(ctx, env, src, base+asset, binaryLimit, assetTimeout, io.MultiWriter(tmp, h)); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch for %s %s: SHA256SUMS says %s, the download is %s; nothing was changed", asset, v, want, got)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("cannot write %s: %w", tmp.Name(), err)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil { //nolint:gosec // G302: an executable for everyone, as the installer leaves it
		return fmt.Errorf("cannot write %s: %w", tmp.Name(), err)
	}
	if err := swapInto(env.GOOS, tmp.Name(), exe); err != nil {
		return err
	}
	keep = true
	return nil
}

// swapInto renames file over exe. Windows cannot replace a running executable but can rename it:
// exe goes to exe.old first (removed by the next self-update) and comes back if the rename fails.
func swapInto(goos, file, exe string) error {
	if goos != "windows" {
		if err := os.Rename(file, exe); err != nil {
			return fmt.Errorf("cannot replace %s: %w", exe, err)
		}
		return nil
	}
	old := exe + ".old"
	if err := os.Rename(exe, old); err != nil {
		return fmt.Errorf("cannot replace %s: %w", exe, err)
	}
	if err := os.Rename(file, exe); err != nil {
		_ = os.Rename(old, exe)
		return fmt.Errorf("cannot replace %s: %w", exe, err)
	}
	return nil
}

// checksumOf finds asset's SHA-256 in a sha256sum file ("<hex>  <name>" or "<hex> *<name>"):
// exactly one entry.
func checksumOf(sums, asset string) (string, error) {
	var found []string
	for line := range strings.Lines(sums) {
		line = strings.TrimRight(line, "\r\n")
		if len(line) < 66 || (line[64:66] != "  " && line[64:66] != " *") || line[66:] != asset {
			continue
		}
		if _, err := hex.DecodeString(line[:64]); err != nil {
			continue
		}
		found = append(found, strings.ToLower(line[:64]))
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("SHA256SUMS has no entry for %s", asset)
	case 1:
		return found[0], nil
	default:
		return "", fmt.Errorf("SHA256SUMS has more than one entry for %s", asset)
	}
}

// statusError is an answer other than 200.
type statusError struct {
	url  string
	code int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("cannot download %s: HTTP %d", e.url, e.code)
}

// fetch GETs url into w: https only (plain http only from the test override, redirects included),
// within timeout, at most limit bytes.
func fetch(ctx context.Context, env *Env, src releaseSource, url string, limit int64, timeout time.Duration, w io.Writer) error {
	if err := allowedURL(src, url); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("cannot download %s: %w", url, err)
	}
	req.Header.Set("User-Agent", "skills-registry/"+env.Version)
	if strings.HasSuffix(url, "/releases.json") || url == releasesListURL {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	client := *env.HTTP
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return allowedURL(src, r.URL.String())
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("cannot download %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return &statusError{url: url, code: resp.StatusCode}
	}
	if resp.ContentLength > limit {
		return fmt.Errorf("cannot download %s: larger than %d bytes", url, limit)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fmt.Errorf("cannot download %s: %w", url, err)
	}
	if n > limit {
		return fmt.Errorf("cannot download %s: larger than %d bytes", url, limit)
	}
	return nil
}

// allowedURL refuses anything but https, and plain http unless the test override is set.
func allowedURL(src releaseSource, url string) error {
	if strings.HasPrefix(url, "https://") || (src.allowHTTP && strings.HasPrefix(url, "http://")) {
		return nil
	}
	return fmt.Errorf("refusing to download %s: only https is allowed", url)
}
