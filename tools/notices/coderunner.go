package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The code runner's image (ee/code-runner/Dockerfile) ships these in
// /usr/share/licenses/mcp-registry-code-runner/, next to ee/LICENSE.
const (
	codeRunnerPackage = "ee/code-runner/package.json"
	codeRunnerNPM     = "ee/code-runner/third_party/npm/NOTICES"
	codeRunnerMonty   = "ee/code-runner/third_party/monty/NOTICES"
	codeRunnerJco     = "ee/code-runner/third_party/jco-node-fs/NOTICES"
)

// jcoNodeFs is the npm package of the native addon whose Rust crates codeRunnerJco lists; its
// sources are the jco repository's crate of the same name, tagged jco-node-fs-v<version>.
const jcoNodeFs = "@bytecodealliance/jco-node-fs"

// montyCrates are the packages of Monty's cargo workspace whose builds the npm platform packages
// carry: the worker binary `monty` (monty-runtime) and the Node addon (monty-js).
var montyCrates = []string{"monty-runtime", "monty-js"}

// codeRunnerPlatforms are the platforms of the image (node:22-slim: glibc, amd64 and arm64), as
// pnpm's supportedArchitectures names them.
const codeRunnerPlatforms = "\nsupportedArchitectures:\n  os: [linux]\n  cpu: [x64, arm64]\n  libc: [glibc]\n"

// montyVersion is the version of @pydantic/monty the code runner depends on.
func montyVersion(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(codeRunnerPackage))) //nolint:gosec // G304: a fixed path in the repository
	if err != nil {
		return "", err
	}
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return "", err
	}
	v := pkg.Dependencies["@pydantic/monty"]
	if versionIn(v) != v || v == "" {
		return "", fmt.Errorf("%s pins @pydantic/monty as %q, not as an exact version", codeRunnerPackage, v)
	}
	return v, nil
}

// codeRunnerPackages lists the production npm packages of the code runner as the image installs
// them, for both of its platforms: the workspace's package manifests and lockfile are copied to a
// temporary directory and installed there (pnpm fetches what its store lacks) for linux x64 and
// arm64 with glibc, so the listing does not depend on the machine it runs on. pnpm also installs
// the musl variants, which the image does not hold; they are left out. remove deletes the
// directory the packages' paths point into.
func codeRunnerPackages(root string) (pkgs []npmPackage, remove func(), err error) {
	tmp, err := os.MkdirTemp("", "notices-code-runner-")
	if err != nil {
		return nil, nil, err
	}
	remove = func() { _ = os.RemoveAll(tmp) }
	defer func() {
		if err != nil {
			remove()
		}
	}()
	lock, err := os.ReadFile(filepath.Join(root, "pnpm-lock.yaml")) //nolint:gosec // G304: a fixed path in the repository
	if err != nil {
		return nil, nil, err
	}
	files := []string{"package.json", "pnpm-lock.yaml", "pnpm-workspace.yaml"}
	for imp := range lockEntries(lock)["importers"] {
		if imp != "." {
			files = append(files, imp+"/package.json")
		}
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f))) //nolint:gosec // G304: a manifest of the workspace
		if err != nil {
			return nil, nil, err
		}
		if f == "pnpm-workspace.yaml" {
			data = append(data, codeRunnerPlatforms...)
		}
		dst := filepath.Join(tmp, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(dst, data, 0o600); err != nil { //nolint:gosec // G703: a workspace manifest's path below the temporary directory
			return nil, nil, err
		}
	}
	if _, err := run(tmp, "pnpm", "install", "--frozen-lockfile", "--prod", "--ignore-scripts", "--filter", "@mcp/code-runner"); err != nil {
		return nil, nil, err
	}
	all, err := npmPackages(tmp, "@mcp/code-runner")
	if err != nil {
		return nil, nil, err
	}
	for _, p := range all {
		if !strings.HasSuffix(p.Name, "-musl") {
			pkgs = append(pkgs, p)
		}
	}
	return pkgs, remove, nil
}

func renderCodeRunnerNPM(root string) ([]byte, error) {
	pkgs, remove, err := codeRunnerPackages(root)
	if err != nil {
		return nil, err
	}
	defer remove()
	listed := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		listed = append(listed, p.Name+"@"+p.Version)
	}
	lock, err := os.ReadFile(filepath.Join(root, "pnpm-lock.yaml")) //nolint:gosec // G304: a fixed path in the repository
	if err != nil {
		return nil, err
	}
	inputs, err := lockHash(lock, []string{"ee/code-runner"}, listed)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	seen := texts{}
	b.WriteString("npm packages installed into the code runner's image (/app/node_modules)\n")
	fmt.Fprintf(&b, gen, "code-runner <monty checkout> <jco checkout>")
	b.WriteString("Inputs: pnpm-lock.yaml entries sha256:" + inputs + "\n")
	b.WriteString("\nThe production dependencies of ee/code-runner (pnpm licenses list --prod --filter\n" +
		"@mcp/code-runner) for linux x64 and arm64 with glibc, each with the licence its package.json\n" +
		"declares and the licence files it ships; an image holds the platform packages of its own\n" +
		"architecture only. The Rust crates compiled into Monty's platform packages are listed in\n" +
		"monty/NOTICES, those of the jco-node-fs addon in jco-node-fs/NOTICES. The Inputs line is a\n" +
		"hash of the lockfile entries of ee/code-runner and the packages listed; a test fails when the\n" +
		"lockfile no longer gives it.\n\n")
	for _, p := range pkgs {
		files, err := licenceFiles(p.Dir)
		if err != nil {
			return nil, err
		}
		if err := section(&b, seen, p.Name+"@"+p.Version+" - "+p.License, p.Dir, files); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

func renderCodeRunnerMonty(root, checkout string) ([]byte, error) {
	version, err := montyVersion(root)
	if err != nil {
		return nil, err
	}
	tag := "v" + version
	commit, err := checkoutAt(checkout, tag, codeRunnerPackage+" @pydantic/monty")
	if err != nil {
		return nil, err
	}
	crates, err := linkedCrates(checkout, montyCrates)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("Rust crates compiled into Monty's worker binary and Node addon (the code runner's\n" +
		"@pydantic/monty-linux-*-gnu package in /app/node_modules)\n")
	fmt.Fprintf(&b, gen, "code-runner <monty checkout> <jco checkout>")
	fmt.Fprintf(&b, "\nSource: github.com/pydantic/monty %s (commit %s),\n"+
		"crates %s with their normal dependencies for\n%s, from its Cargo.lock.\n"+
		"Each crate is listed with the licence its manifest declares and the licence files it ships (for\n"+
		"a choice such as \"MIT OR Apache-2.0\" the recipient may use either); a crate that ships none\n"+
		"is listed with the authors and repository its manifest names. Monty's own crates are listed\n"+
		"too. colored (MPL-2.0) is used unmodified; its source is that version of the crate on\n"+
		"crates.io.\n\n",
		tag, commit, strings.Join(montyCrates, " and "), strings.Join(rustTargets, " and "))
	if err := crateSections(&b, crates, checkout); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// jcoNodeFsVersion is the version of @bytecodealliance/jco-node-fs that the npm notices name.
func jcoNodeFsVersion(npm string) (string, error) {
	for _, p := range npmListed(npm) {
		if v, ok := strings.CutPrefix(p, jcoNodeFs+"@"); ok {
			return v, nil
		}
	}
	return "", fmt.Errorf("%s names no %s", codeRunnerNPM, jcoNodeFs)
}

// renderCodeRunnerJco lists the Rust crates compiled into the jco-node-fs addon the npm notices
// name, from a checkout of github.com/bytecodealliance/jco at that version's tag. The addon's own
// crate is left out: it is the npm package, listed with its licence in npm/NOTICES.
func renderCodeRunnerJco(npm []byte, checkout string) ([]byte, error) {
	version, err := jcoNodeFsVersion(string(npm))
	if err != nil {
		return nil, err
	}
	tag := "jco-node-fs-v" + version
	commit, err := checkoutAt(checkout, tag, codeRunnerNPM+" "+jcoNodeFs)
	if err != nil {
		return nil, err
	}
	crates, err := linkedCrates(checkout, []string{"jco-node-fs"}, "jco-node-fs")
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("Rust crates compiled into the jco-node-fs Node addon (the code runner's\n" +
		"@bytecodealliance/jco-node-fs-linux-*-gnu package in /app/node_modules)\n")
	fmt.Fprintf(&b, gen, "code-runner <monty checkout> <jco checkout>")
	fmt.Fprintf(&b, "\nSource: github.com/bytecodealliance/jco %s (commit %s),\n"+
		"crate jco-node-fs with its normal dependencies for\n%s, from its Cargo.lock.\n"+
		"Each crate is listed with the licence its manifest declares and the licence files it ships (for\n"+
		"a choice such as \"MIT OR Apache-2.0\" the recipient may use either); a crate that ships none\n"+
		"is listed with the authors and repository its manifest names. The addon's own crate is the npm\n"+
		"package %s@%s (npm/NOTICES).\n\n",
		tag, commit, strings.Join(rustTargets, " and "), jcoNodeFs, version)
	if err := crateSections(&b, crates, checkout); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// writeCodeRunner writes the notices of the code runner's image, after judging them with
// codeRunnerPolicy: nothing is written when a component is refused.
func writeCodeRunner(root, montyCheckout, jcoCheckout string) error {
	npm, err := renderCodeRunnerNPM(root)
	if err != nil {
		return err
	}
	monty, err := renderCodeRunnerMonty(root, montyCheckout)
	if err != nil {
		return err
	}
	jco, err := renderCodeRunnerJco(npm, jcoCheckout)
	if err != nil {
		return err
	}
	files := []struct {
		rel  string
		data []byte
	}{{codeRunnerNPM, npm}, {codeRunnerMonty, monty}, {codeRunnerJco, jco}}
	var comps []component
	for _, f := range files {
		comps = append(comps, noticesComponents(f.rel, string(f.data))...)
	}
	if problems := codeRunnerPolicy.judge(comps); len(problems) > 0 {
		return fmt.Errorf("the code runner's notices are not written:\n  %s", strings.Join(problems, "\n  "))
	}
	for _, f := range files {
		if err := writeFile(root, filepath.FromSlash(f.rel), f.data); err != nil {
			return err
		}
	}
	return nil
}

// codeRunnerComponents is every third-party component the code runner's image redistributes, read
// from its committed notices.
func codeRunnerComponents(root string) ([]component, error) {
	var comps []component
	for _, f := range []string{codeRunnerNPM, codeRunnerMonty, codeRunnerJco} {
		text, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f))) //nolint:gosec // G304: a fixed path in the repository
		if err != nil {
			return nil, err
		}
		found := noticesComponents(f, string(text))
		if len(found) == 0 {
			return nil, fmt.Errorf("%s names no component", f)
		}
		comps = append(comps, found...)
	}
	return comps, nil
}
