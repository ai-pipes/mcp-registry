package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Every third-party component the image or the client CLI's release binaries redistribute has a licence the core policy allows. A
// failure names the component and its version: do not add its licence to corePolicy to get green
// (CONTRIBUTING.md, "Third-party notices", says what to do).
func TestEveryShippedComponentHasAnAllowedLicence(t *testing.T) {
	comps, err := shippedComponents(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{goNotices, cliNotices, rustNotices, webNotices, ortDir + "/LICENSE"} {
		if !slices.ContainsFunc(comps, func(c component) bool { return c.Source == src }) {
			t.Errorf("no component read from %s", src)
		}
	}
	for _, p := range corePolicy.judge(comps) {
		t.Error(p)
	}
}

// The failing fixture: a synthetic GPL-3.0 component (its licence identified from a licence file,
// as a Go module's is) and one whose licence text is not recognised are both reported, each by name
// and version, and so are the other copyleft families.
func TestThePolicyRefusesCopyleftAndUnknownLicences(t *testing.T) {
	dir := t.TempDir()
	gpl := "This program is free software: you can redistribute it and/or modify it under the terms of\n" +
		"the GNU General Public License as published by the Free Software Foundation, either version 3\n" +
		"of the License, or (at your option) any later version.\n\n" +
		"This program is distributed in the hope that it will be useful, but WITHOUT ANY WARRANTY;\n" +
		"without even the implied warranty of MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See\n" +
		"the GNU General Public License for more details.\n\n" +
		"You should have received a copy of the GNU General Public License along with this program. If\n" +
		"not, see <https://www.gnu.org/licenses/>.\n"
	if err := os.MkdirAll(filepath.Join(dir, "gpl"), 0o755); err != nil { //nolint:gosec // G301: a test's temporary directory
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "odd"), 0o755); err != nil { //nolint:gosec // G301: a test's temporary directory
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gpl", "COPYING"), []byte(gpl), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "odd", "LICENSE"), []byte("You may use this if you buy the author a coffee.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gplLic, err := classifyFiles(filepath.Join(dir, "gpl"), []string{"COPYING"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gplLic, "GPL-3.0") {
		t.Fatalf("the GPL-3.0 notice is identified as %q", gplLic)
	}
	oddLic, err := classifyFiles(filepath.Join(dir, "odd"), []string{"LICENSE"})
	if err != nil {
		t.Fatal(err)
	}
	if oddLic != unidentified {
		t.Fatalf("an unknown text is identified as %q", oddLic)
	}
	comps := []component{
		{Name: "example.com/gpl v1.2.3", Licence: gplLic, Source: "fixture"},
		{Name: "example.com/odd v0.1.0", Licence: oddLic, Source: "fixture"},
		{Name: "lgpl@2.0.0", Licence: "LGPL-2.1-only", Source: "fixture"},
		{Name: "agpl 3.0.0", Licence: "AGPL-3.0-or-later", Source: "fixture"},
		{Name: "sspl@1.0.0", Licence: "SSPL-1.0", Source: "fixture"},
		{Name: "both 1.0.0", Licence: "MIT AND GPL-2.0-only", Source: "fixture"},
		{Name: "blank@1.0.0", Licence: "", Source: "fixture"},
		{Name: "either 1.0.0", Licence: "GPL-3.0-only OR MIT", Source: "fixture"},
		{Name: "plain 1.0.0", Licence: "MIT", Source: "fixture"},
	}
	problems := corePolicy.judge(comps)
	for _, want := range []string{"example.com/gpl v1.2.3", "example.com/odd v0.1.0", "lgpl@2.0.0", "agpl 3.0.0", "sspl@1.0.0", "both 1.0.0", "blank@1.0.0"} {
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.HasPrefix(p, want+" (fixture): ") }) {
			t.Errorf("%s is not reported: %q", want, problems)
		}
	}
	if !slices.ContainsFunc(problems, func(p string) bool {
		return strings.HasPrefix(p, "example.com/odd v0.1.0") && strings.Contains(p, "could not be identified")
	}) {
		t.Errorf("the unknown text is not reported as unidentified: %q", problems)
	}
	for _, p := range problems {
		if strings.HasPrefix(p, "either ") || strings.HasPrefix(p, "plain ") {
			t.Errorf("an allowed component is reported: %s", p)
		}
	}
	// Two components pass, an exception for the font is not used here: 7 refusals plus 1 stale exception.
	if len(problems) != 8 {
		t.Errorf("%d problems, want 8: %q", len(problems), problems)
	}
}

// A second, stricter policy (the planned ee/ edition, which refuses MPL-2.0) is the same check with
// another value; an exception is per policy and a stale one is reported.
func TestAStricterPolicyAppliesTheSameCheck(t *testing.T) {
	strict := Policy{Name: "strict", Allowed: slices.DeleteFunc(slices.Clone(corePolicy.Allowed), func(id string) bool { return id == "MPL-2.0" })}
	mpl := []component{{Name: "mpl 2.0.0", Licence: "MPL-2.0", Source: "fixture"}}
	if p := corePolicy.judge(append(mpl, component{Name: "@fontsource-variable/inter@5.3.0", Licence: "OFL-1.1", Source: "fixture"})); len(p) != 0 {
		t.Errorf("the core policy refuses MPL-2.0 or its own exception: %q", p)
	}
	if p := strict.judge(mpl); len(p) != 1 || !strings.Contains(p[0], "mpl 2.0.0") || !strings.Contains(p[0], "strict policy") {
		t.Errorf("the strict policy does not refuse MPL-2.0: %q", p)
	}
	if p := strict.judge([]component{{Name: "@fontsource-variable/inter@5.3.0", Licence: "OFL-1.1", Source: "fixture"}}); len(p) != 1 {
		t.Errorf("the core policy's exception leaks into another policy: %q", p)
	}
	stale := Policy{Name: "stale", Allowed: []string{"MIT"}, Exceptions: []Exception{{Component: "gone 1.0.0", Licence: "OFL-1.1", Reason: "test"}}}
	if p := stale.judge(nil); len(p) != 1 || !strings.Contains(p[0], "gone 1.0.0") {
		t.Errorf("a stale exception is not reported: %q", p)
	}
}

func TestLicenceExpressions(t *testing.T) {
	for expr, want := range map[string]bool{
		"MIT":                                              true,
		"Apache-2.0 OR MIT":                                true,
		"MIT/Apache-2.0":                                   true,
		"Unlicense OR MIT":                                 true,
		"Apache-2.0 OR BSL-1.0":                            true,
		"(MIT OR CC0-1.0) AND BSD-3-Clause":                true,
		"MIT AND (GPL-3.0-only OR Apache-2.0)":             true,
		"mit or apache-2.0":                                false, // ids are case-sensitive here: a misspelt id is not guessed
		"MIT and Apache-2.0":                               true,
		"MIT AND GPL-3.0-only":                             false,
		"Apache-2.0 WITH LLVM-exception":                   false,
		"GPL-2.0-only WITH Classpath-exception-2.0 OR MIT": true,
		"OFL-1.1":                                          false,
		"NOASSERTION":                                      false,
		"UNLICENSED":                                       false,
		"SEE LICENSE IN LICENSE.md":                        false,
	} {
		got, err := corePolicy.allows(expr)
		if err != nil && want {
			t.Errorf("%q: %v", expr, err)
		}
		if got != want {
			t.Errorf("%q: allowed %v, want %v", expr, got, want)
		}
	}
	for _, bad := range []string{"", "MIT OR", "(MIT", "MIT)", "AND MIT", "MIT WITH", "MIT OR OR Apache-2.0"} {
		if _, err := parseLicence(bad); err == nil {
			t.Errorf("%q parses", bad)
		}
	}
}

func TestNoticesHeadingsCarryTheLicence(t *testing.T) {
	banner := rule + "BoringSSL\n" + rule + "\nBoringSSL is a fork of OpenSSL.\n"
	text := rule + "a v1 - MIT\n" + thin + "LICENSE:\n\n" + banner + rule + "b@2 - (MIT OR Apache-2.0)\n" + thin + noLic + rule + "c 3\n" + thin + noLic
	got := noticesComponents("f", text)
	want := []component{{"a v1", "MIT", "f"}, {"b@2", "(MIT OR Apache-2.0)", "f"}, {"c 3", unidentified, "f"}}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

// The overview records the model's origin, licence basis, revision and every pinned file with its
// SHA-256, equal to pins.env (the source; a model update fails here until the overview follows).
func TestTheOverviewRecordsTheModelPins(t *testing.T) {
	p, err := readPins(repo)
	if err != nil {
		t.Fatal(err)
	}
	overview := read(t, "THIRD_PARTY_NOTICES")
	for _, must := range []string{
		"Model " + p["MODEL_NAME"], "revision " + p["MODEL_REVISION"],
		"https://huggingface.co/intfloat/multilingual-e5-small", "license: mit",
	} {
		if !strings.Contains(overview, must) {
			t.Errorf("THIRD_PARTY_NOTICES lacks %q", must)
		}
	}
	pinned := map[string]bool{}
	for n := 1; p["MODEL_FILE_"+strconv.Itoa(n)] != ""; n++ {
		file, sum := p["MODEL_FILE_"+strconv.Itoa(n)], p["MODEL_SHA256_"+strconv.Itoa(n)]
		pinned[sum] = true
		if !regexp.MustCompile(`(?m)^\s+` + regexp.QuoteMeta(file) + `\s+` + sum + `$`).MatchString(overview) {
			t.Errorf("THIRD_PARTY_NOTICES does not list %s with its pinned SHA-256", file)
		}
	}
	if len(pinned) == 0 {
		t.Fatal("pins.env lists no model file")
	}
	for _, sum := range regexp.MustCompile(`\b[0-9a-f]{64}\b`).FindAllString(overview, -1) {
		if !pinned[sum] {
			t.Errorf("THIRD_PARTY_NOTICES names %s, which is not a model pin of pins.env", sum)
		}
	}
}

// The code runner's policy is the enterprise one (no MPL-2.0) with one exception by name and version
// (design section 13): the crate colored under MPL-2.0, which Monty's worker links unmodified. Any
// other MPL-2.0 component, or another version of colored, is refused; the exception is stale when
// colored is gone.
func TestTheCodeRunnerPolicyAllowsMPLOnlyForColored(t *testing.T) {
	colored := component{Name: "colored 3.1.1", Licence: "MPL-2.0", Source: "fixture"}
	if slices.Contains(codeRunnerPolicy.Allowed, "MPL-2.0") {
		t.Fatal("the code runner's policy allows MPL-2.0 for every component")
	}
	var others []component
	for _, e := range codeRunnerPolicy.Exceptions {
		if e.Component != colored.Name {
			others = append(others, component{Name: e.Component, Licence: e.Licence, Source: "fixture"})
		}
	}
	if p := codeRunnerPolicy.judge(append(others, colored)); len(p) != 0 {
		t.Errorf("colored under MPL-2.0 is refused: %q", p)
	}
	for _, c := range []component{
		{Name: "other 1.0.0", Licence: "MPL-2.0", Source: "fixture"},
		{Name: "colored 3.2.0", Licence: "MPL-2.0", Source: "fixture"},
		{Name: "@scope/colored@3.1.1", Licence: "MPL-2.0", Source: "fixture"},
		{Name: "both 1.0.0", Licence: "MIT AND MPL-2.0", Source: "fixture"},
	} {
		p := codeRunnerPolicy.judge(append(others, colored, c))
		if len(p) != 1 || !strings.HasPrefix(p[0], c.Name+" (fixture): ") || !strings.Contains(p[0], "code-runner policy") {
			t.Errorf("%s under %s is not refused alone: %q", c.Name, c.Licence, p)
		}
	}
	if p := codeRunnerPolicy.judge(others); len(p) != 1 || !strings.Contains(p[0], "colored 3.1.1") || !strings.Contains(p[0], "remove it") {
		t.Errorf("the exception for colored is not reported as stale without it: %q", p)
	}
}

// Every component the code runner's image redistributes passes the code runner's policy, and
// every one of its exceptions is used (a stale one fails). A failure names the component: do not
// widen codeRunnerPolicy to get green (CONTRIBUTING.md, "Third-party notices").
func TestEveryCodeRunnerComponentHasAnAllowedLicence(t *testing.T) {
	comps, err := codeRunnerComponents(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{codeRunnerNPM, codeRunnerMonty, codeRunnerJco} {
		if !slices.ContainsFunc(comps, func(c component) bool { return c.Source == src }) {
			t.Errorf("no component read from %s", src)
		}
	}
	for _, p := range codeRunnerPolicy.judge(comps) {
		t.Error(p)
	}
}
