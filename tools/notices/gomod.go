package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const goNotices = "third_party/go/NOTICES"

// goArches are the platforms the image is published for; the module set is their union.
var goArches = []string{"amd64", "arm64"}

type goModule struct {
	Path, Version, Dir string
	// Sub are the directories, relative to Dir, of the linked packages below the module's root.
	Sub []string
}

// coreBinary and eeBinary are the two programs the images ship (as /usr/local/bin/mcp-registry): the
// core's and the enterprise edition's. The notices are generated from the core's; the enterprise
// binary links no module beyond it (TestTheEEBinaryLinksNoModuleBeyondTheCore), so they cover both.
const (
	coreBinary = "./cmd/mcp-registry"
	eeBinary   = "./cmd/mcp-registry-ee"
)

// linkedModules lists the modules (other than this one) whose packages cmd/mcp-registry links when
// it is built as the image builds it: build tag onnx, cgo, linux, each published architecture.
func linkedModules(root string) ([]goModule, error) { return linkedModulesOf(root, coreBinary) }

// linkedModulesOf is linkedModules for the program pkg.
func linkedModulesOf(root, pkg string) ([]goModule, error) {
	seen := map[string]goModule{}
	for _, arch := range goArches {
		cmd := exec.Command("go", "list", "-deps", "-tags", "onnx", //nolint:gosec // G204: pkg is coreBinary or eeBinary, constants of this file
			"-f", "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}\t{{end}}{{end}}"+
				"{{if .Module}}{{if not .Module.Main}}{{.Dir}}{{end}}{{end}}", pkg)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=1", "GOFLAGS=-mod=readonly")
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list (linux/%s): %w", arch, err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if line == "" {
				continue
			}
			f := strings.Split(line, "\t")
			if len(f) != 4 {
				return nil, fmt.Errorf("go list: unexpected line %q", line)
			}
			m, ok := seen[f[0]]
			if !ok {
				m = goModule{Path: f[0], Version: f[1], Dir: f[2]}
			}
			if rel, err := filepath.Rel(f[2], f[3]); err == nil && rel != "." && !slices.Contains(m.Sub, rel) {
				m.Sub = append(m.Sub, rel)
			}
			seen[f[0]] = m
		}
	}
	mods := make([]goModule, 0, len(seen))
	for _, m := range seen {
		slices.Sort(m.Sub)
		mods = append(mods, m)
	}
	slices.SortFunc(mods, func(a, b goModule) int { return strings.Compare(a.Path, b.Path) })
	return mods, nil
}

// modulesBeyond names what mods links beyond base: a module base lacks, another version of one, or a
// package directory of one that base does not link.
func modulesBeyond(mods, base []goModule) []string {
	byPath := map[string]goModule{}
	for _, m := range base {
		byPath[m.Path] = m
	}
	var problems []string
	for _, m := range mods {
		b, ok := byPath[m.Path]
		switch {
		case !ok:
			problems = append(problems, "module "+goHeading(m))
		case b.Version != m.Version:
			problems = append(problems, fmt.Sprintf("module %s at %s, the core at %s", m.Path, m.Version, b.Version))
		default:
			for _, sub := range m.Sub {
				if !slices.Contains(b.Sub, sub) {
					problems = append(problems, fmt.Sprintf("module %s directory %s", goHeading(m), sub))
				}
			}
		}
	}
	return problems
}

func goroot(root string) (string, error) {
	cmd := exec.Command("go", "env", "GOROOT")
	cmd.Dir = root
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// goHeading names a module in the file (followed by " - " and its licence); the tests look for it.
func goHeading(m goModule) string { return m.Path + " " + m.Version }

// goStdHeading names the Go standard library and runtime in the file.
const goStdHeading = "Go standard library and runtime (https://go.dev)"

// renderGo is the content of third_party/go/NOTICES.
func renderGo(root string) ([]byte, error) {
	mods, err := linkedModules(root)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	seen := texts{}
	b.WriteString("Go modules compiled into /usr/local/bin/mcp-registry\n")
	fmt.Fprintf(&b, gen, "go")
	b.WriteString("\nThe modules whose packages the binary links (build tag onnx; linux/amd64 and linux/arm64),\n" +
		"each with the licence files at the root of its module and in the directories of its linked\n" +
		"packages, then the licence of the Go standard library and runtime, which every Go binary\n" +
		"contains. The licence after each name is the SPDX expression identified from those files\n" +
		"(github.com/google/licensecheck; NOASSERTION when not identified), which the tests of\n" +
		"tools/notices judge against the licence policy.\n\n")
	for _, m := range mods {
		files, err := licenceFiles(m.Dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", m.Path, err)
		}
		// A linked package below the root may carry a licence of its own (go-jose's json, a fork
		// of encoding/json): its files are listed by their path in the module.
		for _, sub := range m.Sub {
			more, err := licenceFiles(filepath.Join(m.Dir, sub))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", m.Path, err)
			}
			for _, f := range more {
				files = append(files, filepath.Join(sub, f))
			}
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("%s %s has no licence file at its root: add its licence to THIRD_PARTY_NOTICES by hand and teach the tool", m.Path, m.Version)
		}
		lic, err := classifyFiles(m.Dir, files)
		if err != nil {
			return nil, err
		}
		if err := section(&b, seen, goHeading(m)+" - "+lic, m.Dir, files); err != nil {
			return nil, err
		}
	}
	gr, err := goroot(root)
	if err != nil {
		return nil, err
	}
	std := []string{"LICENSE", "PATENTS"}
	lic, err := classifyFiles(gr, std)
	if err != nil {
		return nil, err
	}
	if err := section(&b, seen, goStdHeading+" - "+lic, gr, std); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func writeGo(root string) error {
	data, err := renderGo(root)
	if err != nil {
		return err
	}
	return writeFile(root, filepath.FromSlash(goNotices), data)
}
