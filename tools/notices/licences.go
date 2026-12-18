package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/google/licensecheck"
)

// Policy is a named set of licences a distribution may contain. A component passes when its licence
// expression is satisfied by the allowed SPDX ids ("A OR B": either part; "A AND B": both), or when
// the policy names that exact component and expression in Exceptions. The core image is judged by
// corePolicy; a stricter edition (the planned ee/ one, which refuses MPL-2.0) gets its own value, so
// the same check applies a different list.
type Policy struct {
	Name       string
	Allowed    []string
	Exceptions []Exception
}

// Exception accepts one component (name and version as the notices write them) under one licence
// expression the policy's list does not allow, with the decision that accepts it. A new version of
// the component is judged again; an exception that matches nothing fails the check (stale).
type Exception struct {
	Component, Licence, Reason string
}

// corePolicy is the licence policy of the MIT core (owner decision: MPL-2.0 is allowed here, not in
// the future ee/ edition).
var corePolicy = Policy{
	Name: "core",
	Allowed: []string{
		"MIT", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "ISC", "Zlib",
		"Unicode-3.0", "Unicode-DFS-2016", "MPL-2.0",
	},
	Exceptions: []Exception{{
		Component: "@fontsource-variable/inter@5.3.0",
		Licence:   "OFL-1.1",
		Reason: "the Inter font files bundled into the web UI; the SIL Open Font License permits bundling " +
			"fonts with any software (it governs the font, not the program); pending the owner's " +
			"confirmation (CONTRIBUTING.md, \"Third-party notices\")",
	}},
}

// component is one third-party item the image redistributes, with its licence expression as
// identified ("NOASSERTION" when nothing could be identified).
type component struct {
	Name, Licence, Source string
}

// unidentified is the SPDX term for a licence that could not be determined.
const unidentified = "NOASSERTION"

// judge returns one problem per component the policy refuses, and one per stale exception.
func (p Policy) judge(comps []component) []string {
	var problems []string
	used := map[int]bool{}
	for _, c := range comps {
		ok, err := p.allows(c.Licence)
		if ok {
			continue
		}
		if i := slices.IndexFunc(p.Exceptions, func(e Exception) bool {
			return e.Component == c.Name && e.Licence == c.Licence
		}); i >= 0 {
			used[i] = true
			continue
		}
		why := "not allowed"
		switch {
		case err != nil:
			why = "unidentifiable licence expression: " + err.Error()
		case c.Licence == unidentified:
			why = "licence could not be identified"
		}
		problems = append(problems, fmt.Sprintf("%s (%s): licence %q is refused by the %s policy (%s)", c.Name, c.Source, c.Licence, p.Name, why))
	}
	for i, e := range p.Exceptions {
		if !used[i] {
			problems = append(problems, fmt.Sprintf("the %s policy's exception for %s under %q matches no component that needs it: remove it", p.Name, e.Component, e.Licence))
		}
	}
	return problems
}

// allows reports whether the expression is satisfied by the allowed ids.
func (p Policy) allows(expr string) (bool, error) {
	n, err := parseLicence(expr)
	if err != nil {
		return false, err
	}
	return n.eval(func(id string) bool { return slices.Contains(p.Allowed, id) }), nil
}

// licenceNode is a parsed SPDX license expression: an id (Op == "") or an OR / AND of parts.
type licenceNode struct {
	Op    string
	ID    string
	Parts []licenceNode
}

func (n licenceNode) eval(allowed func(string) bool) bool {
	switch n.Op {
	case "OR":
		return slices.ContainsFunc(n.Parts, func(c licenceNode) bool { return c.eval(allowed) })
	case "AND":
		for _, c := range n.Parts {
			if !c.eval(allowed) {
				return false
			}
		}
		return true
	}
	return allowed(n.ID)
}

var licenceToken = regexp.MustCompile(`\(|\)|[^\s()]+`)

// parseLicence parses an SPDX license expression: ids, OR, AND (binding tighter than OR),
// parentheses, and the "A/B" spelling of old Cargo manifests (= "A OR B"). "X WITH Y" is one id
// ("X WITH Y"), so an exception clause must be allowed as a whole. Operators are case-insensitive.
func parseLicence(expr string) (licenceNode, error) {
	toks := licenceToken.FindAllString(strings.ReplaceAll(expr, "/", " OR "), -1)
	ps := &licenceParser{toks: toks}
	n, err := ps.or()
	if err != nil {
		return licenceNode{}, err
	}
	if ps.i != len(toks) {
		return licenceNode{}, fmt.Errorf("unexpected %q", toks[ps.i])
	}
	return n, nil
}

type licenceParser struct {
	toks []string
	i    int
}

func (ps *licenceParser) peek() string {
	if ps.i < len(ps.toks) {
		return ps.toks[ps.i]
	}
	return ""
}

func (ps *licenceParser) or() (licenceNode, error) { return ps.list("OR", ps.and) }

func (ps *licenceParser) and() (licenceNode, error) { return ps.list("AND", ps.atom) }

func (ps *licenceParser) list(op string, next func() (licenceNode, error)) (licenceNode, error) {
	first, err := next()
	if err != nil {
		return licenceNode{}, err
	}
	parts := []licenceNode{first}
	for strings.EqualFold(ps.peek(), op) {
		ps.i++
		n, err := next()
		if err != nil {
			return licenceNode{}, err
		}
		parts = append(parts, n)
	}
	if len(parts) == 1 {
		return first, nil
	}
	return licenceNode{Op: op, Parts: parts}, nil
}

func (ps *licenceParser) atom() (licenceNode, error) {
	t := ps.peek()
	switch {
	case t == "":
		return licenceNode{}, fmt.Errorf("empty expression")
	case t == "(":
		ps.i++
		n, err := ps.or()
		if err != nil {
			return licenceNode{}, err
		}
		if ps.peek() != ")" {
			return licenceNode{}, fmt.Errorf("missing )")
		}
		ps.i++
		return n, nil
	case t == ")" || strings.EqualFold(t, "OR") || strings.EqualFold(t, "AND") || strings.EqualFold(t, "WITH"):
		return licenceNode{}, fmt.Errorf("unexpected %q", t)
	}
	ps.i++
	if strings.EqualFold(ps.peek(), "WITH") {
		ps.i++
		exc := ps.peek()
		if exc == "" || exc == "(" || exc == ")" {
			return licenceNode{}, fmt.Errorf("WITH without an exception id")
		}
		ps.i++
		return licenceNode{ID: t + " WITH " + exc}, nil
	}
	return licenceNode{ID: t}, nil
}

// minCoverage is the share of a licence file's text that licensecheck must recognise as licences
// for the file to count as identified; the rest may be a heading, a copyright line or a preamble.
const minCoverage = 75

// notALicence names licence-file names that carry notices or patent grants, not a licence: they
// are shipped but not identified.
var notALicence = regexp.MustCompile(`(?i)^(notice|patents)([._-].*)?$`)

// classifyText identifies the licences in one licence file's text (sorted SPDX ids, empty when the
// text is not recognised well enough).
func classifyText(text string) []string {
	cov := licensecheck.Scan([]byte(text))
	if cov.Percent < minCoverage {
		return nil
	}
	var ids []string
	for _, m := range cov.Match {
		if !m.IsURL && !slices.Contains(ids, m.ID) {
			ids = append(ids, m.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

// classifyFiles is the licence expression of a package from its licence files (names relative to
// dir): every licence found in every file applies (AND); NOTICE and PATENTS files are skipped; a
// licence file that is not recognised makes the whole package NOASSERTION.
func classifyFiles(dir string, files []string) (string, error) {
	var ids []string
	for _, f := range files {
		if notALicence.MatchString(filepath.Base(f)) {
			continue
		}
		text, err := os.ReadFile(filepath.Join(dir, f)) //nolint:gosec // G304: a licence file of a package the tool lists
		if err != nil {
			return "", err
		}
		found := classifyText(string(text))
		if len(found) == 0 {
			return unidentified, nil
		}
		for _, id := range found {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return unidentified, nil
	}
	slices.Sort(ids)
	return strings.Join(ids, " AND "), nil
}

// shippedComponents is every third-party component the image redistributes whose licence the
// policy judges: the Go modules and the standard library (licences identified from their texts at
// generation, recorded in the headings), the Rust crates (the licence their manifests declare), the
// npm packages of the web UI (the licence their package.json declares, as pnpm reports it), and ONNX
// Runtime (identified from its committed LICENSE now).
func shippedComponents(root string) ([]component, error) {
	var comps []component
	for _, f := range []string{goNotices, cliNotices, rustNotices, webNotices} {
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
	p, err := readPins(root)
	if err != nil {
		return nil, err
	}
	lic, err := classifyFiles(filepath.Join(root, filepath.FromSlash(ortDir)), []string{"LICENSE"})
	if err != nil {
		return nil, err
	}
	return append(comps, component{Name: "onnxruntime " + versionIn(p["ORT_NPM_URL"]), Licence: lic, Source: ortDir + "/LICENSE"}), nil
}

// headingRe finds the component headings of a generated notices file: "<name> - <licence>"
// between a rule and the thin rule that section always writes next, so that a licence text with
// banners of its own (aws-lc-sys) adds no components.
var headingRe = regexp.MustCompile(`(?m)^={80}\n(.+)\n-{80}$`)

// noticesComponents reads the components of a generated notices file from its headings. A heading
// without a licence is reported as NOASSERTION.
func noticesComponents(source, text string) []component {
	var out []component
	for _, m := range headingRe.FindAllStringSubmatch(text, -1) {
		name, lic, ok := strings.Cut(m[1], " - ")
		if !ok {
			lic = unidentified
		}
		out = append(out, component{Name: name, Licence: strings.TrimSpace(lic), Source: source})
	}
	return out
}

// codeRunnerPolicy judges the code runner's image (ee/code-runner/third_party): the enterprise
// edition's list, which is the core's without MPL-2.0. Design section 13 accepts colored under
// MPL-2.0 and Monty's own licence (MIT with parts under Python-2.0.1 and Apache-2.0); the
// permissive licences of Monty's other dependencies outside the list are accepted per component,
// pending the owner's confirmation.
var codeRunnerPolicy = Policy{
	Name:    "code-runner",
	Allowed: slices.DeleteFunc(slices.Clone(corePolicy.Allowed), func(id string) bool { return id == "MPL-2.0" }),
	Exceptions: slices.Concat(
		[]Exception{{
			Component: "colored 3.1.1",
			Licence:   "MPL-2.0",
			Reason: "a crate Monty's worker links through its type checker (ty), used unmodified; MPL-2.0 " +
				"is file-level, so naming it and its source (the crate on crates.io) is enough (design " +
				"section 13)",
		}, {
			Component: "monty 1.7.0",
			Licence:   "MIT AND Python-2.0.1",
			Reason:    montyReason,
		}},
		exceptionsFor("MIT AND Python-2.0.1 AND Apache-2.0", montyReason,
			"@pydantic/monty@1.7.0", "@pydantic/monty-linux-arm64-gnu@1.7.0", "@pydantic/monty-linux-x64-gnu@1.7.0"),
		exceptionsFor("(Apache-2.0 WITH LLVM-exception)",
			"Apache-2.0 with the LLVM exception, which only adds permissions (to link and embed without "+
				"the attribution of section 4); dependencies of @pydantic/monty; pending the owner's confirmation",
			"@bytecodealliance/jco-node-fs@0.3.2", "@bytecodealliance/jco-node-fs-linux-arm64-gnu@0.3.2",
			"@bytecodealliance/jco-node-fs-linux-x64-gnu@0.3.2", "@bytecodealliance/preview2-shim@0.31.1"),
		exceptionsFor("BlueOak-1.0.0",
			"the Blue Oak Model License 1.0.0, a permissive licence (use, change and distribute with the "+
				"licence or its link kept); crates of Monty's Node addon (monty-pool); pending the owner's "+
				"confirmation",
			"minicbor 2.3.1", "minicbor-serde 0.7.2"),
	),
}

// montyReason accepts Monty itself: MIT, with selected CPython modules under the Python Software
// Foundation License 2.0.1, which permits use and redistribution in a commercial product.
const montyReason = "Monty, the code runner's engine: MIT with selected CPython modules under Python-2.0.1 " +
	"(permissive) and Apache-2.0 parts (design section 13)"

// exceptionsFor accepts each component under one licence for one reason.
func exceptionsFor(licence, reason string, components ...string) []Exception {
	out := make([]Exception, 0, len(components))
	for _, c := range components {
		out = append(out, Exception{Component: c, Licence: licence, Reason: reason})
	}
	return out
}
