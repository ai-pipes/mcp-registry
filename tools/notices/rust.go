package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const rustNotices = "third_party/tokenizers/NOTICES"

// rustTargets are the Rust targets of the published libtokenizers.a assets the image links.
var rustTargets = []string{"x86_64-unknown-linux-gnu", "aarch64-unknown-linux-gnu"}

// rustExtra names licence files below a crate's root that the crate redistributes: onig_sys
// compiles the bundled Oniguruma C library into the archive; Monty embeds selected CPython modules
// (the PSF licence and Monty's notice of its changes) and monty-typeshed the typeshed stubs
// (Apache-2.0).
var rustExtra = map[string][]string{
	"onig_sys":       {"oniguruma/COPYING"},
	"monty":          {"stdlib/LICENSE", "stdlib/NOTICE"},
	"monty-typeshed": {"vendor/typeshed/LICENSE"},
}

type crate struct {
	Name, Version, License, Dir string
	// Authors and Repository are the manifest's, written for a crate that ships no licence file.
	Authors    []string
	Repository string
}

func run(dir string, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...) //nolint:gosec // G204: the callers name git, cargo or pnpm with fixed arguments
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out, nil
}

// linkedCrates lists the crates compiled into the given packages of a cargo workspace for the
// image's targets: normal dependencies only, without proc macros and their own dependencies (build
// scripts and macros run at compile time and are not linked), the packages named in skip excluded.
func linkedCrates(checkout string, packages []string, skip ...string) ([]crate, error) {
	ids := map[string]bool{}
	for _, target := range rustTargets {
		for _, pkg := range packages {
			if err := treeCrates(checkout, pkg, target, skip, ids); err != nil {
				return nil, err
			}
		}
	}
	return crateDirs(checkout, ids)
}

// treeCrates adds the crates one package links for one target to ids ("name version").
func treeCrates(checkout, pkg, target string, skip []string, ids map[string]bool) error {
	// Without dedupe and with depths, so that everything below a proc macro (its own
	// dependencies, used only by the compiler) is left out, wherever else it appears.
	out, err := run(checkout, "cargo", "tree", "--locked", "-p", pkg, "-e", "normal",
		"--target", target, "--no-dedupe", "--prefix", "depth", "--format", "{p}")
	if err != nil {
		return err
	}
	macroDepth := -1 // depth of the proc macro whose subtree is being skipped
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		i := strings.IndexFunc(line, func(r rune) bool { return r < '0' || r > '9' })
		if line == "" || i <= 0 {
			continue
		}
		depth, err := strconv.Atoi(line[:i])
		if err != nil {
			return err
		}
		if macroDepth >= 0 && depth > macroDepth {
			continue
		}
		macroDepth = -1
		entry := line[i:]
		if strings.Contains(entry, "(proc-macro)") {
			macroDepth = depth
			continue
		}
		f := strings.Fields(entry) // name vX.Y.Z [(source)]
		if slices.Contains(skip, f[0]) {
			continue
		}
		ids[f[0]+" "+strings.TrimPrefix(f[1], "v")] = true
	}
	return nil
}

// crateDirs looks the crates up in cargo metadata: their declared licence and source directory.
func crateDirs(checkout string, ids map[string]bool) ([]crate, error) {
	out, err := run(checkout, "cargo", "metadata", "--locked", "--format-version", "1")
	if err != nil {
		return nil, err
	}
	var meta struct {
		Packages []struct {
			Name         string   `json:"name"`
			Version      string   `json:"version"`
			ManifestPath string   `json:"manifest_path"`
			License      *string  `json:"license"`
			Authors      []string `json:"authors"`
			Repository   *string  `json:"repository"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(out, &meta); err != nil {
		return nil, err
	}
	var crates []crate
	for _, p := range meta.Packages {
		if !ids[p.Name+" "+p.Version] {
			continue
		}
		delete(ids, p.Name+" "+p.Version)
		if !filepath.IsAbs(p.ManifestPath) {
			return nil, fmt.Errorf("cargo metadata: %s %s has no manifest path", p.Name, p.Version)
		}
		lic := "(not declared)"
		if p.License != nil {
			lic = *p.License
		}
		c := crate{Name: p.Name, Version: p.Version, License: lic, Dir: filepath.Dir(p.ManifestPath), Authors: p.Authors}
		if p.Repository != nil {
			c.Repository = *p.Repository
		}
		crates = append(crates, c)
	}
	if len(ids) > 0 {
		return nil, fmt.Errorf("cargo metadata does not know %v", ids)
	}
	slices.SortFunc(crates, func(a, b crate) int { return strings.Compare(a.Name+" "+a.Version, b.Name+" "+b.Version) })
	return crates, nil
}

func renderRust(root, checkout string) ([]byte, error) {
	p, err := readPins(root)
	if err != nil {
		return nil, err
	}
	tag := "v" + versionIn(p["TOK_BASE_URL"])
	commit, err := checkoutAt(checkout, tag, "pins.env TOK_BASE_URL")
	if err != nil {
		return nil, err
	}
	// The FFI crate itself is the Go module github.com/daulet/tokenizers.
	crates, err := linkedCrates(checkout, []string{"tokenizers-ffi"}, "tokenizers-ffi")
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("Rust crates compiled into libtokenizers.a (statically linked into /usr/local/bin/mcp-registry)\n")
	fmt.Fprintf(&b, gen, "rust <checkout>")
	fmt.Fprintf(&b, "\nSource: github.com/daulet/tokenizers %s (commit %s), crate tokenizers-ffi, normal\n"+
		"dependencies for %s, from its Cargo.lock. Each crate is listed with the licence its manifest\n"+
		"declares and the licence files it ships (for a choice such as \"MIT OR Apache-2.0\" the\n"+
		"recipient may use either). The FFI crate itself is the Go module github.com/daulet/tokenizers\n"+
		"(third_party/go/NOTICES).\n\n", tag, commit, strings.Join(rustTargets, " and "))
	if err := crateSections(&b, crates, checkout); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// checkoutAt returns the commit of a git checkout that is exactly at tag (pinned by what).
func checkoutAt(checkout, tag, what string) (string, error) {
	got, err := run(checkout, "git", "describe", "--tags", "--exact-match")
	if err != nil || strings.TrimSpace(string(got)) != tag {
		return "", fmt.Errorf("%s is not a checkout of the pinned tag %s (%s)", checkout, tag, what)
	}
	commit, err := run(checkout, "git", "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(commit)), nil
}

// crateSections writes one section per crate with the licence files it ships.
func crateSections(b *bytes.Buffer, crates []crate, checkout string) error {
	seen := texts{}
	for _, c := range crates {
		dir, files, err := crateLicenceFiles(c, checkout)
		if err != nil {
			return err
		}
		// The extra files lie below the crate's own root, wherever its licence was found.
		for _, extra := range rustExtra[c.Name] {
			rel, err := filepath.Rel(dir, filepath.Join(c.Dir, filepath.FromSlash(extra)))
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
		}
		if err := section(b, seen, c.Name+" "+c.Version+" - "+c.License, dir, files); err != nil {
			return err
		}
		if len(files) == 0 {
			if len(c.Authors) > 0 {
				b.WriteString("Authors (its manifest): " + strings.Join(c.Authors, ", ") + "\n")
			}
			if c.Repository != "" {
				b.WriteString("Repository (its manifest): " + c.Repository + "\n")
			}
		}
	}
	return nil
}

// crateLicenceFiles finds a crate's licence files: in its own directory; else at the root of the
// git workspace it comes from (tiktoken-rs keeps its licence one level up); else, for a member of
// the checkout's own workspace, in the nearest directory up to the checkout's root; else, for a
// crate of a git dependency (Monty's, in the code runner), in the nearest directory up to the root
// of cargo's checkout of that repository.
func crateLicenceFiles(c crate, checkout string) (string, []string, error) {
	files, err := licenceFiles(c.Dir)
	if err != nil || len(files) > 0 {
		return c.Dir, files, err
	}
	if up, err := licenceFiles(filepath.Dir(c.Dir)); err == nil && len(up) > 0 {
		return filepath.Dir(c.Dir), up, nil
	}
	root, err := filepath.EvalSymlinks(checkout) // cargo reports resolved paths
	if err != nil {
		return "", nil, err
	}
	if root, err = filepath.Abs(root); err != nil {
		return "", nil, err
	}
	for dir := c.Dir; strings.HasPrefix(dir, root+string(filepath.Separator)); {
		dir = filepath.Dir(dir)
		if up, err := licenceFiles(dir); err == nil && len(up) > 0 {
			return dir, up, nil
		}
	}
	if top := cargoCheckoutRoot(c.Dir); top != "" {
		for dir := c.Dir; dir != top; {
			dir = filepath.Dir(dir)
			if up, err := licenceFiles(dir); err == nil && len(up) > 0 {
				return dir, up, nil
			}
		}
	}
	return c.Dir, nil, nil
}

// cargoCheckoutRoot is the directory, dir or above it, where cargo unpacked a source: it holds
// .cargo-ok (a crate of a registry has its own; a git dependency's checkout has one at the
// repository's root). Empty when there is none.
func cargoCheckoutRoot(dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".cargo-ok")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

func writeRust(root, checkout string) error {
	data, err := renderRust(root, checkout)
	if err != nil {
		return err
	}
	return writeFile(root, filepath.FromSlash(rustNotices), data)
}
