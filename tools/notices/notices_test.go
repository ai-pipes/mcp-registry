package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const repo = "../.."

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Every Go module the image's binary links is named, at its exact version, in the notices the image
// ships. A dependency update fails here until `go run ./tools/notices go` is run.
func TestEveryLinkedGoModuleIsInTheNotices(t *testing.T) {
	mods, err := linkedModules(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(mods) == 0 {
		t.Fatal("go list found no linked module")
	}
	text := read(t, goNotices)
	for _, m := range mods {
		if !strings.Contains(text, rule+goHeading(m)+" - ") {
			t.Errorf("%s does not name %s: run `go run ./tools/notices go`", goNotices, goHeading(m))
		}
	}
}

// The enterprise image ships the core's third_party/go/NOTICES: its binary must link no module the
// core's does not, at no other version, and no package directory of a module (whose licence files
// the notices carry) the core's does not link. A failure needs its own notices file for the
// enterprise image: the owner's decision, not a regeneration.
func TestTheEEBinaryLinksNoModuleBeyondTheCore(t *testing.T) {
	core, err := linkedModulesOf(repo, coreBinary)
	if err != nil {
		t.Fatal(err)
	}
	ee, err := linkedModulesOf(repo, eeBinary)
	if err != nil {
		t.Fatal(err)
	}
	if len(ee) == 0 {
		t.Fatal("go list found no module the enterprise binary links")
	}
	if problems := modulesBeyond(ee, core); len(problems) > 0 {
		t.Errorf("%s links beyond %s:\n  %s", eeBinary, coreBinary, strings.Join(problems, "\n  "))
	}
}

func TestModulesBeyondSeesAModuleAVersionAndADirectory(t *testing.T) {
	core := []goModule{{Path: "a", Version: "v1", Sub: []string{"x"}}}
	for name, c := range map[string]struct {
		mods []goModule
		want int
	}{
		"same":            {[]goModule{{Path: "a", Version: "v1", Sub: []string{"x"}}}, 0},
		"fewer":           {nil, 0},
		"another module":  {[]goModule{{Path: "b", Version: "v1"}}, 1},
		"another version": {[]goModule{{Path: "a", Version: "v2", Sub: []string{"x"}}}, 1},
		"another dir":     {[]goModule{{Path: "a", Version: "v1", Sub: []string{"x", "y"}}}, 1},
	} {
		if got := modulesBeyond(c.mods, core); len(got) != c.want {
			t.Errorf("%s: %d problems %q, want %d", name, len(got), got, c.want)
		}
	}
}

// The committed file is exactly what the tool writes: no module too many, no licence text edited.
func TestGoNoticesAreCurrent(t *testing.T) {
	want, err := renderGo(repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, goNotices); got != string(want) {
		t.Errorf("%s is stale or edited by hand: run `go run ./tools/notices go`", goNotices)
	}
}

// The client CLI's release assets carry third_party/cli/NOTICES (make cli-dist copies it into
// dist/cli): it names every module cmd/skills-registry links on any of the six release platforms, at
// its exact version. A dependency update fails here until `go run ./tools/notices cli` is run.
func TestEveryCLIModuleIsInTheNotices(t *testing.T) {
	mods, err := cliModules(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(mods, func(m goModule) bool { return m.Path == "golang.org/x/term" }) {
		t.Fatalf("go list does not see golang.org/x/term linked into %s: %v", cliBinary, mods)
	}
	text := read(t, cliNotices)
	for _, m := range mods {
		if !strings.Contains(text, rule+goHeading(m)+" - ") {
			t.Errorf("%s does not name %s: run `go run ./tools/notices cli`", cliNotices, goHeading(m))
		}
	}
}

// The committed file is exactly what the tool writes, like the image's.
func TestCLINoticesAreCurrent(t *testing.T) {
	want, err := renderCLI(repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, cliNotices); got != string(want) {
		t.Errorf("%s is stale or edited by hand: run `go run ./tools/notices cli`", cliNotices)
	}
}

// ONNX Runtime's files are the pinned release's and unchanged since the tool wrote them. What it
// detects: an edit of a file by hand or a partial regeneration (each file against the SHA-256 recorded
// in SOURCE), and a pin of another ONNX Runtime version than the one the image loads (the wheel URL
// against ORT_NPM_URL). What it cannot detect: that the files really came from that wheel; the
// provenance is checked once, at regeneration, where the tool verifies the wheel's SHA-256
// (ORT_NOTICES_WHEEL_SHA256) before it extracts anything. This test needs no network.
func TestONNXRuntimeNoticesMatchThePinsAndTheirHashes(t *testing.T) {
	p, err := readPins(repo)
	if err != nil {
		t.Fatal(err)
	}
	version := versionIn(p["ORT_NPM_URL"])
	if version == "" || !strings.Contains(p["ORT_NOTICES_WHEEL_URL"], "onnxruntime-"+version+"-") {
		t.Fatalf("pins.env: the notices wheel %q is not ONNX Runtime %q", p["ORT_NOTICES_WHEEL_URL"], version)
	}
	sums := map[string]string{}
	for _, m := range ortMembers {
		s := sha256.Sum256([]byte(read(t, ortDir+"/"+m[1])))
		sums[m[1]] = hex.EncodeToString(s[:])
	}
	if got, want := read(t, ortDir+"/SOURCE"), ortSource(version, sums); got != want {
		t.Errorf("%s/SOURCE does not match the pins or the files: run `go run ./tools/notices onnxruntime`\ngot:\n%s\nwant:\n%s", ortDir, got, want)
	}
}

// The Rust notices were made from the pinned tokenizers release.
func TestTokenizersNoticesMatchThePin(t *testing.T) {
	p, err := readPins(repo)
	if err != nil {
		t.Fatal(err)
	}
	tag := "v" + versionIn(p["TOK_BASE_URL"])
	if !strings.Contains(read(t, rustNotices), "\nSource: github.com/daulet/tokenizers "+tag+" (commit ") {
		t.Errorf("%s was not made from %s: run `go run ./tools/notices rust <checkout of %s>`", rustNotices, tag, tag)
	}
	for _, must := range []string{rule + "tokenizers ", rule + "onig_sys ", "oniguruma/COPYING:\n"} {
		if !strings.Contains(read(t, rustNotices), must) {
			t.Errorf("%s lacks %q", rustNotices, must)
		}
	}
}

// Every production dependency apps/web declares is in the web notices at the version it pins (the
// transitive ones change with them and are regenerated together).
func TestWebNoticesNameEveryDirectDependency(t *testing.T) {
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal([]byte(read(t, "apps/web/package.json")), &pkg); err != nil {
		t.Fatal(err)
	}
	text := read(t, webNotices)
	for name, version := range pkg.Dependencies {
		if strings.HasPrefix(version, "workspace:") {
			continue
		}
		if !strings.Contains(text, rule+name+"@"+version+" - ") {
			t.Errorf("%s does not name %s@%s: run `go run ./tools/notices web`", webNotices, name, version)
		}
	}
}

// The overview the image ships points at every generated file.
func TestTheOverviewNamesEveryNoticesFile(t *testing.T) {
	overview := read(t, "THIRD_PARTY_NOTICES")
	for _, f := range []string{goNotices, cliNotices, rustNotices, webNotices, ortDir + "/LICENSE", ortDir + "/ThirdPartyNotices.txt"} {
		if !strings.Contains(overview, f) {
			t.Errorf("THIRD_PARTY_NOTICES does not name %s", f)
		}
	}
}

func TestNormaliseIsStable(t *testing.T) {
	if got := normalise("a  \r\nb\t\n\n\n"); got != "a\nb\n" {
		t.Errorf("%q", got)
	}
}

func TestLicenceFileNames(t *testing.T) {
	for name, want := range map[string]bool{
		"LICENSE": true, "LICENSE-MIT": true, "LICENSE.txt": true, "license.md": true, "COPYING": true,
		"NOTICE": true, "PATENTS": true, "UNLICENSE": true, "LICENCE": true,
		"README.md": false, "licenses.go": false, "go.mod": false,
	} {
		if licenceFile.MatchString(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}

// The web notices record a hash of the lockfile entries they were made from (the web client's and
// the contracts' importers, and the package and snapshot entries of every package listed): a
// transitive dependency that moves changes a listed package's snapshot, so the hash changes.
func TestWebNoticesFollowTheLockfile(t *testing.T) {
	text := read(t, webNotices)
	recorded := lockInputsRe.FindStringSubmatch(text)
	if recorded == nil {
		t.Fatalf("%s records no lockfile hash: run `go run ./tools/notices web`", webNotices)
	}
	got, err := webLockHash([]byte(read(t, "pnpm-lock.yaml")), npmListed(text))
	if err != nil {
		t.Fatalf("%v: run `go run ./tools/notices web`", err)
	}
	if got != recorded[1] {
		t.Errorf("%s was made from another pnpm-lock.yaml (its bundled packages changed): run `pnpm install`, then `go run ./tools/notices web`", webNotices)
	}
}

func TestLockHashSeesATransitiveChange(t *testing.T) {
	lock := "lockfileVersion: '9.0'\n\nimporters:\n\n  apps/web:\n    dependencies:\n      a:\n        version: 1.0.0\n\n  packages/contracts: {}\n\n" +
		"packages:\n\n  a@1.0.0:\n    resolution: {integrity: x}\n\n  b@2.0.0:\n    resolution: {integrity: y}\n\n" +
		"snapshots:\n\n  a@1.0.0:\n    dependencies:\n      b: 2.0.0\n\n  b@2.0.0: {}\n"
	h1, err := webLockHash([]byte(lock), []string{"a@1.0.0", "b@2.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	moved := strings.ReplaceAll(lock, "b: 2.0.0", "b: 2.0.1")
	if h2, _ := webLockHash([]byte(moved), []string{"a@1.0.0", "b@2.0.0"}); h2 == h1 {
		t.Error("a moved transitive dependency does not change the hash")
	}
	if _, err := webLockHash([]byte(lock), []string{"c@3.0.0"}); err == nil {
		t.Error("a listed package missing from the lockfile is not an error")
	}
}

// The code runner's notices were made from its Cargo.lock as committed (a changed lockfile fails
// here until `make code-runner-notices`), and every crate they list is one of its packages from
// crates.io or Monty's git repository, at that version: Monty's own crates among them, never the
// workspace's. No network: the lockfile is read as text. It cannot see a crate left out of the
// file; the recorded hash makes every change of Cargo.lock regenerate it.
func TestCodeRunnerNoticesMatchTheCargoLock(t *testing.T) {
	text := read(t, codeRunnerCargo)
	recorded := cargoInputsRe.FindStringSubmatch(text)
	if recorded == nil {
		t.Fatalf("%s records no Cargo.lock hash", codeRunnerCargo)
	}
	got, err := cargoLockHash(repo)
	if err != nil {
		t.Fatal(err)
	}
	if got != recorded[1] {
		t.Errorf("%s was made from another Cargo.lock: run `make code-runner-notices`", codeRunnerCargo)
	}
	sources := cargoLockSources(t, read(t, codeRunnerLock))
	listed := noticesComponents(codeRunnerCargo, text)
	for _, c := range listed {
		source, ok := sources[c.Name]
		switch {
		case !ok:
			t.Errorf("%s lists %s, which %s does not hold", codeRunnerCargo, c.Name, codeRunnerLock)
		case source == "":
			t.Errorf("%s lists %s, a crate of the workspace", codeRunnerCargo, c.Name)
		case !strings.HasPrefix(source, "registry+https://github.com/rust-lang/crates.io-index") &&
			!strings.HasPrefix(source, "git+https://github.com/pydantic/monty"):
			t.Errorf("%s lists %s from %s", codeRunnerCargo, c.Name, source)
		}
	}
	monty := ""
	for nameVersion, source := range sources {
		if strings.HasPrefix(nameVersion, "monty ") && strings.HasPrefix(source, "git+") {
			monty = nameVersion
		}
	}
	for _, must := range []string{monty, "colored 3.1.1"} {
		if !slices.ContainsFunc(listed, func(c component) bool { return c.Name == must }) {
			t.Errorf("%s does not list %q", codeRunnerCargo, must)
		}
	}
}

// The code Monty compiles in from other projects ships with their licences: the CPython modules it
// embeds (the PSF licence and Monty's notice of its changes, in the monty section) and the typeshed
// stubs of monty-typeshed (Apache-2.0).
func TestCodeRunnerNoticesCarryMontysEmbeddedLicences(t *testing.T) {
	text := read(t, codeRunnerCargo)
	for _, c := range []struct{ crate, file, must string }{
		{"monty ", "stdlib/LICENSE", "PYTHON SOFTWARE FOUNDATION LICENSE VERSION 2"},
		{"monty ", "stdlib/NOTICE", "selected modules from CPython"},
		{"monty-typeshed ", "vendor/typeshed/LICENSE", `The "typeshed" project is licensed under the terms of the Apache license`},
	} {
		start := strings.Index(text, rule+c.crate)
		if start < 0 {
			t.Fatalf("%s has no section %q", codeRunnerCargo, c.crate)
		}
		end := strings.Index(text[start+len(rule):], rule)
		sec := text[start:]
		if end >= 0 {
			sec = text[start : start+len(rule)+end]
		}
		at := strings.Index(sec, thin+c.file+":\n")
		if at < 0 || !strings.Contains(sec[at:], c.must) {
			t.Errorf("the %ssection of %s lacks %s with %q", c.crate, codeRunnerCargo, c.file, c.must)
		}
	}
}

// cargoLockSources reads a Cargo.lock's packages: "name version" to its source, empty for a
// member of the workspace.
func cargoLockSources(t *testing.T, lock string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, block := range strings.Split(lock, "[[package]]\n")[1:] {
		fields := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			if k, v, ok := strings.Cut(line, " = "); ok && !strings.HasPrefix(v, "[") {
				fields[k] = strings.Trim(v, `"`)
			}
		}
		if fields["name"] == "" || fields["version"] == "" {
			t.Fatalf("a package of Cargo.lock without a name or version: %q", block)
		}
		out[fields["name"]+" "+fields["version"]] = fields["source"]
	}
	if len(out) == 0 {
		t.Fatal("Cargo.lock holds no package")
	}
	return out
}
