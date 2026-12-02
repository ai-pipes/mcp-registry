//go:build compat

package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testRegistry stands in for AllDeviations: the real registry may be empty (it is while the image
// under test behaves exactly as the reference), and the parsing must still be judged.
var testRegistry = []DeviationInfo{
	{"first-example", "old -> new"},
	{"second-example", "old -> new"},
	{"third-example", "old -> new"},
}

// withRegistry replaces AllDeviations for one test.
func withRegistry(t *testing.T, registry []DeviationInfo) {
	t.Helper()
	saved := AllDeviations
	AllDeviations = registry
	t.Cleanup(func() { AllDeviations = saved })
}

func TestParseFixed(t *testing.T) {
	if got, err := parseFixed("", testRegistry); err != nil || len(got) != 0 {
		t.Fatalf("unset: %v %v", got, err)
	}
	all, err := parseFixed("all", testRegistry)
	if err != nil || len(all) != len(testRegistry) {
		t.Fatalf("all: %v %v", all, err)
	}
	for _, d := range testRegistry {
		if !all[d.ID] {
			t.Errorf("all lacks %s", d.ID)
		}
	}
	got, err := parseFixed(" first-example , third-example ", testRegistry)
	if err != nil || len(got) != 2 || !got["first-example"] || !got["third-example"] || got["second-example"] {
		t.Fatalf("list: %v %v", got, err)
	}
	for _, bad := range []string{"nope", "third-example,nope", "third-example,", "ALL", "all,third-example", "create-user-keeps-role", "reindex-wording"} {
		_, err := parseFixed(bad, testRegistry)
		if err == nil || !strings.Contains(err.Error(), "valid ids") || !strings.Contains(err.Error(), "third-example") || !strings.Contains(err.Error(), FixedEnv) {
			t.Errorf("%q: error %v", bad, err)
		}
	}
	// An empty registry: "" and "all" select nothing, any id is unknown.
	for _, ok := range []string{"", "all", " all "} {
		if got, err := parseFixed(ok, nil); err != nil || len(got) != 0 {
			t.Errorf("empty registry, %q: %v %v", ok, got, err)
		}
	}
	if _, err := parseFixed("create-user-keeps-role", nil); err == nil || !strings.Contains(err.Error(), "valid ids: all") {
		t.Errorf("empty registry, an old id: %v", err)
	}
}

func TestFixedFollowsTheEnvironment(t *testing.T) {
	withRegistry(t, testRegistry)
	t.Setenv(FixedEnv, "second-example")
	f, err := fixedFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	s := &Stack{fixed: f}
	if !s.Fixed("second-example") || s.Fixed("third-example") {
		t.Fatalf("Fixed: %v", f)
	}
	if (&Stack{}).Fixed("second-example") {
		t.Fatal("a stack without COMPAT_FIXED reports a deviation as fixed")
	}
	t.Setenv(FixedEnv, "")
	if f, err := fixedFromEnv(); err != nil || len(f) != 0 {
		t.Fatalf("COMPAT_FIXED set and empty: %v %v, want none (the reference)", f, err)
	}
	_ = os.Unsetenv(FixedEnv) // t.Setenv above restores it after the test
	if f, err := fixedFromEnv(); err != nil || len(f) != len(testRegistry) {
		t.Fatalf("COMPAT_FIXED unset: %v %v, want all (the image built from this tree)", f, err)
	}
	t.Setenv(FixedEnv, "bogus")
	if _, err := fixedFromEnv(); err == nil {
		t.Fatal("an unknown id was accepted")
	}
	if _, err := boot(Options{}, false); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("boot with an unknown id: %v", err)
	}
}

func TestEveryDeviationHasADescriptionAndIsUsedByAScenario(t *testing.T) {
	src, err := os.ReadFile("deviations.go")
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join("..", "*_test.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("scenario files: %v %v", files, err)
	}
	var corpus strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // G304: fixed glob of the suite's own sources
		if err != nil {
			t.Fatal(err)
		}
		corpus.Write(b)
	}
	if problems := deviationProblems(AllDeviations, string(src), corpus.String()); len(problems) != 0 {
		t.Error(strings.Join(problems, "\n"))
	}
}

// The check itself, on a synthetic registry: it must refuse what the real one could get wrong.
func TestDeviationProblemsRefusesAnUnusedOrUndescribedDeviation(t *testing.T) {
	src := "const (\n\tDevFirst Deviation = \"first-example\"\n\tDevSecond Deviation = \"second-example\"\n)\n"
	used := "if s.Fixed(harness.DevFirst) {} else {}\nif !s.Fixed(harness.DevSecond) {}\n"
	ok := []DeviationInfo{{"first-example", "old -> new"}, {"second-example", "old -> new"}}
	if p := deviationProblems(ok, src, used); len(p) != 0 {
		t.Fatalf("a used, described registry was refused: %v", p)
	}
	if p := deviationProblems(nil, "", ""); len(p) != 0 {
		t.Fatalf("an empty registry was refused: %v", p)
	}
	for name, c := range map[string]struct {
		registry []DeviationInfo
		corpus   string
	}{
		// The call is the evidence, not a mention of the constant.
		"only mentioned": {ok, "// DevFirst is mentioned here\nif !s.Fixed(harness.DevSecond) {}\n"},
		"not used":       {ok, "if s.Fixed(harness.DevFirst) {}\n"},
		"no old -> new":  {[]DeviationInfo{{"first-example", "something"}, {"second-example", "old -> new"}}, used},
		"duplicated":     {[]DeviationInfo{{"first-example", "old -> new"}, {"first-example", "old -> new"}}, used},
		"empty id":       {[]DeviationInfo{{"", "old -> new"}}, used},
		"no constant":    {[]DeviationInfo{{"third-example", "old -> new"}}, used},
	} {
		if p := deviationProblems(c.registry, src, c.corpus); len(p) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}

// deviationProblems lists what is wrong with registry: an entry duplicated, empty or without an
// "old -> new" description, without a constant in src (the source of deviations.go), or whose
// constant no scenario calls as Fixed(harness.<constant>) in corpus.
func deviationProblems(registry []DeviationInfo, src, corpus string) []string {
	var problems []string
	seen := map[Deviation]bool{}
	for _, d := range registry {
		if seen[d.ID] || d.ID == "" || !strings.Contains(d.Description, "->") {
			problems = append(problems, "registry entry "+string(d.ID)+" is duplicated, empty or has no old -> new description")
		}
		seen[d.ID] = true
		name := constantNameOf(src, d.ID)
		if name == "" {
			problems = append(problems, "no constant for deviation "+string(d.ID)+" in deviations.go")
			continue
		}
		// The call, not a mention in a comment or a description.
		if !strings.Contains(corpus, "Fixed(harness."+name+")") {
			problems = append(problems, "deviation "+string(d.ID)+" is listed but no compat/*_test.go scenario calls Fixed(harness."+name+")")
		}
	}
	return problems
}

// constantNameOf finds `Name Deviation = "id"` in the source of deviations.go; "" when absent.
func constantNameOf(src string, id Deviation) string {
	for line := range strings.Lines(src) {
		f := strings.Fields(line)
		if len(f) == 4 && f[1] == "Deviation" && f[2] == "=" && f[3] == `"`+string(id)+`"` {
			return f[0]
		}
	}
	return ""
}
