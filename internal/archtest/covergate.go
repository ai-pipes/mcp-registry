package archtest

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// CoverageThreshold is the floor, in percent of statements, for every gated package. It mirrors
// the TypeScript gate (`pnpm test`: 90 for domain and application) and is never lowered.
const CoverageThreshold = 90.0

// GatedModules are the modules whose domain and app packages the gate covers. The list is
// explicit so that a module that loses a layer, or is renamed, fails the gate instead of dropping out.
var GatedModules = []string{"identity", "catalog", "connections", "search", "gateway", "artifacts"}

// GatedEEModules are the enterprise edition's modules (ee/modules/<m>) whose domain and app the
// gate covers, keyed "ee/<m>/<layer>". A directory under ee/modules that is not listed fails the
// gate.
var GatedEEModules = []string{"scim", "auditexport", "codemode"}

// GateExemptions are "<module>/<layer>" packages (an enterprise module's "ee/<m>/<layer>") that are
// deliberately not gated, each with the reason. An entry needs a non-empty reason.
var GateExemptions = map[string]string{
	"ee/codemode/app": "no app layer until part 3 (execution)",
}

// CLICoverageThreshold is the floor, in percent of statements, for every package of the client CLI
// (cmd/skills-registry/internal/<pkg>, keyed "cli/<pkg>"): lower than the modules' because its OS
// error branches are not reachable without fault injection. Never lowered either.
const CLICoverageThreshold = 85.0

// GatedCLIPackages are the packages under cmd/skills-registry/internal that the gate covers, keyed
// "cli/<pkg>". A directory there that is neither listed nor in CLIGateExemptions fails the gate.
var GatedCLIPackages = []string{"cli", "usage", "registry", "github", "install", "subagent", "kit"}

// CLIGateExemptions are the client CLI's packages deliberately not gated, each with the reason.
var CLIGateExemptions = map[string]string{
	"clitest": "test support (the fake registry and its fixtures, the fake GitHub and its tarballs), used only by the CLI's tests and never linked into the binary (TestNoBinaryLinksTestSupport)",
}

// cliDir is where the client CLI's packages live, relative to the repository root.
var cliDir = filepath.Join("cmd", "skills-registry", "internal")

// ThresholdFor is the floor of one package key: CLICoverageThreshold for the client CLI ("cli/..."),
// CoverageThreshold for everything else.
func ThresholdFor(key string) float64 {
	if strings.HasPrefix(key, "cli/") {
		return CLICoverageThreshold
	}
	return CoverageThreshold
}

// GatedLayers are the packages of a module under the gate.
var GatedLayers = []string{"domain", "app"}

// PackageCoverage counts the statements of one package.
type PackageCoverage struct {
	Statements int
	Covered    int
}

// Percent is the covered share of the statements; a package without statements has none.
func (c PackageCoverage) Percent() float64 {
	if c.Statements == 0 {
		return 0
	}
	return 100 * float64(c.Covered) / float64(c.Statements)
}

// ModuleGateProblems compares the directories under modulesDir with the gated list: a directory
// that is not in gated is a module the gate would silently skip, and a gated module without a
// domain or app directory is a layer that dropped out, unless exempt names "<module>/<layer>"
// with a reason. One line per problem, sorted.
func ModuleGateProblems(modulesDir string, gated []string, exempt map[string]string) []string {
	return moduleGateProblems(modulesDir, "GatedModules", gated, exempt)
}

// EEModuleGateProblems is ModuleGateProblems for the enterprise edition's modules (ee/modules,
// listed in GatedEEModules). A directory that does not exist holds no module, which is a problem
// only when gated names some.
func EEModuleGateProblems(modulesDir string, gated []string, exempt map[string]string) []string {
	if _, err := os.Stat(modulesDir); errors.Is(err, fs.ErrNotExist) && len(gated) == 0 {
		return nil
	}
	return moduleGateProblems(modulesDir, "GatedEEModules", gated, exempt)
}

func moduleGateProblems(modulesDir, listName string, gated []string, exempt map[string]string) []string {
	var out []string
	entries, err := os.ReadDir(modulesDir)
	if err != nil {
		return []string{fmt.Sprintf("cannot read the modules directory %s: %v", modulesDir, err)}
	}
	listed := map[string]bool{}
	for _, m := range gated {
		listed[m] = true
	}
	for _, e := range entries {
		if e.IsDir() && !listed[e.Name()] {
			out = append(out, fmt.Sprintf("module %s is not in %s: its domain and app would not be covered", e.Name(), listName))
		}
	}
	for _, m := range gated {
		for _, l := range GatedLayers {
			key := m + "/" + l
			if why, ok := exempt[key]; ok {
				if strings.TrimSpace(why) == "" {
					out = append(out, fmt.Sprintf("exemption of %s has no reason", key))
				}
				continue
			}
			if st, err := os.Stat(filepath.Join(modulesDir, m, l)); err != nil || !st.IsDir() {
				out = append(out, fmt.Sprintf("gated package directory %s is missing (add it, or exempt %s with a reason)", filepath.Join(modulesDir, m, l), key))
			}
		}
	}
	sort.Strings(out)
	return out
}

// CLIGateProblems compares the directories under dir (cmd/skills-registry/internal) with the
// gated list: a directory neither in gated nor in exempt (with a reason) is a package the gate
// would silently skip, and a gated package without a directory dropped out. A gated package must
// be flat: a package nested in it (a subdirectory with Go files, testdata aside) would be summed
// into its parent's key cli/<pkg> by packageKey and never judged on its own, so it is a problem
// too (move it up to cmd/skills-registry/internal/<name>). One line per problem, sorted.
func CLIGateProblems(dir string, gated []string, exempt map[string]string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{fmt.Sprintf("cannot read the client CLI's packages %s: %v", dir, err)}
	}
	var out []string
	listed := map[string]bool{}
	for _, p := range gated {
		listed[p] = true
	}
	for k, why := range exempt {
		if strings.TrimSpace(why) == "" {
			out = append(out, fmt.Sprintf("exemption of cli/%s has no reason", k))
		}
	}
	for _, e := range entries {
		if _, ok := exempt[e.Name()]; e.IsDir() && !listed[e.Name()] && !ok {
			out = append(out, fmt.Sprintf("package %s of the client CLI is not in GatedCLIPackages: it would not be covered (list it, or exempt it in CLIGateExemptions with a reason)", e.Name()))
		}
	}
	for _, p := range gated {
		if st, err := os.Stat(filepath.Join(dir, p)); err != nil || !st.IsDir() {
			out = append(out, fmt.Sprintf("gated package directory %s is missing", filepath.Join(dir, p)))
			continue
		}
		out = append(out, nestedPackages(dir, p)...)
	}
	sort.Strings(out)
	return out
}

// nestedPackages names every directory below dir/pkg (testdata trees aside) that holds Go files.
func nestedPackages(dir, pkg string) []string {
	var out []string
	root := filepath.Join(dir, pkg)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if d.IsDir() || filepath.Dir(path) == root || !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, _ := filepath.Rel(dir, filepath.Dir(path))
		out = append(out, fmt.Sprintf("package cli/%s is nested in a gated package of the client CLI: its coverage would count as cli/%s's (move it up to %s)", filepath.ToSlash(rel), pkg, filepath.Join(dir, filepath.Base(rel))))
		return filepath.SkipDir
	})
	if err != nil {
		out = append(out, fmt.Sprintf("cannot read %s: %v", root, err))
	}
	return out
}

// cliKeyCollisions refuses a server module named cli: its keys cli/<layer> would be the client
// CLI's cli/<pkg>.
func cliKeyCollisions(gatedModules []string) []string {
	if slices.Contains(gatedModules, "cli") {
		return []string{`module "cli" in GatedModules collides with the client CLI's coverage keys cli/<pkg>: rename the module`}
	}
	return nil
}

// ExpectedPackages lists "<module>/<layer>" for every gated package of the core and
// "ee/<module>/<layer>" for every gated package of the enterprise edition (minus the exempted
// ones), and fails when root/internal/modules or root/ee/modules holds a module that is not gated
// or lacks a gated directory; and "cli/<pkg>" for every gated package of the client CLI, failing
// when root/cmd/skills-registry/internal holds a package that is neither gated nor exempt.
func ExpectedPackages(root string) ([]string, error) {
	p := ModuleGateProblems(filepath.Join(root, "internal", "modules"), GatedModules, GateExemptions)
	p = append(p, EEModuleGateProblems(filepath.Join(root, "ee", "modules"), GatedEEModules, eeExemptions())...)
	p = append(p, CLIGateProblems(filepath.Join(root, cliDir), GatedCLIPackages, CLIGateExemptions)...)
	p = append(p, cliKeyCollisions(GatedModules)...)
	if len(p) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(p, "; "))
	}
	var out []string
	for _, m := range GatedModules {
		for _, l := range GatedLayers {
			if _, ok := GateExemptions[m+"/"+l]; !ok {
				out = append(out, m+"/"+l)
			}
		}
	}
	for _, m := range GatedEEModules {
		for _, l := range GatedLayers {
			if _, ok := GateExemptions["ee/"+m+"/"+l]; !ok {
				out = append(out, "ee/"+m+"/"+l)
			}
		}
	}
	for _, p := range GatedCLIPackages {
		out = append(out, "cli/"+p)
	}
	return out, nil
}

// eeExemptions are the GateExemptions of the enterprise modules ("ee/<m>/<layer>"), keyed as
// moduleGateProblems reads them ("<m>/<layer>").
func eeExemptions() map[string]string {
	out := map[string]string{}
	for k, why := range GateExemptions {
		if rest, ok := strings.CutPrefix(k, "ee/"); ok {
			out[rest] = why
		}
	}
	return out
}

// ParseCoverProfile reads a `go test -coverprofile` file (mode set, count or atomic) and sums the
// statements per package, keyed "<module>/<layer>" for files under internal/modules (see
// packageKey for ee/modules and the client CLI). A block that
// appears more than once (a merged profile) counts once and is covered if any copy ran.
func ParseCoverProfile(r io.Reader) (map[string]PackageCoverage, error) {
	type block struct {
		stmts   int
		covered bool
	}
	blocks := map[string]*block{} // "file:span" -> block
	pkgOf := map[string]string{}
	sc := bufio.NewScanner(r)
	first := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if first {
			first = false
			if !strings.HasPrefix(line, "mode:") {
				return nil, fmt.Errorf("not a coverage profile: first line %q", line)
			}
			continue
		}
		if line == "" {
			continue
		}
		sp := strings.LastIndexByte(line, ' ')
		if sp < 0 {
			return nil, fmt.Errorf("bad profile line %q", line)
		}
		count, err := strconv.Atoi(line[sp+1:])
		if err != nil {
			return nil, fmt.Errorf("bad count in %q", line)
		}
		rest := line[:sp]
		sp = strings.LastIndexByte(rest, ' ')
		if sp < 0 {
			return nil, fmt.Errorf("bad profile line %q", line)
		}
		stmts, err := strconv.Atoi(rest[sp+1:])
		if err != nil {
			return nil, fmt.Errorf("bad statement count in %q", line)
		}
		key := rest[:sp]
		file := key[:strings.LastIndexByte(key, ':')]
		b := blocks[key]
		if b == nil {
			b = &block{stmts: stmts}
			blocks[key] = b
			pkgOf[key] = packageKey(file)
		}
		if count > 0 {
			b.covered = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	out := map[string]PackageCoverage{}
	for key, b := range blocks {
		p := pkgOf[key]
		if p == "" {
			continue
		}
		c := out[p]
		c.Statements += b.stmts
		if b.covered {
			c.Covered += b.stmts
		}
		out[p] = c
	}
	return out, nil
}

// packageKey maps a profile file path to "<module>/<layer>" (internal/modules),
// "ee/<module>/<layer>" (ee/modules) or "cli/<pkg>" (cmd/skills-registry/internal/<pkg>), or ""
// for any other file.
func packageKey(file string) string {
	if i := strings.Index("/"+file, "/cmd/skills-registry/internal/"); i >= 0 {
		parts := strings.Split(file[i+len("/cmd/skills-registry/internal/")-1:], "/")
		if len(parts) < 2 { // pkg/file.go
			return ""
		}
		return "cli/" + parts[0]
	}
	for _, m := range []struct{ marker, prefix string }{{"/internal/modules/", ""}, {"/ee/modules/", "ee/"}} {
		i := strings.Index("/"+file, m.marker)
		if i < 0 {
			continue
		}
		parts := strings.Split(file[i+len(m.marker)-1:], "/")
		if len(parts) < 3 { // module/layer/file.go
			return ""
		}
		return m.prefix + parts[0] + "/" + parts[1]
	}
	return ""
}

// CheckCoverage judges every expected package against its threshold (ThresholdFor). It returns
// one report line per package and one failure per package that is missing from the profile, has no
// statements, or is under its threshold; the failure names the package and its number.
func CheckCoverage(cov map[string]PackageCoverage, expected []string) (report, failures []string) {
	exp := append([]string(nil), expected...)
	sort.Strings(exp)
	for _, p := range exp {
		threshold := ThresholdFor(p)
		c, ok := cov[p]
		switch {
		case !ok || c.Statements == 0:
			report = append(report, fmt.Sprintf("%-22s no statements in the profile", p))
			failures = append(failures, fmt.Sprintf("%s: no statements measured (package missing, empty or not tested)", p))
		case c.Percent() < threshold:
			report = append(report, fmt.Sprintf("%-22s %5.1f%% (%d/%d) FAIL", p, c.Percent(), c.Covered, c.Statements))
			failures = append(failures, fmt.Sprintf("%s: %.1f%% is under %.0f%% (%d of %d statements)", p, c.Percent(), threshold, c.Covered, c.Statements))
		default:
			report = append(report, fmt.Sprintf("%-22s %5.1f%% (%d/%d)", p, c.Percent(), c.Covered, c.Statements))
		}
	}
	return report, failures
}
