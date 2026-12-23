// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"embed"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The fixtures are shared with infra's TestContractSchemaAgrees, which runs them through
// contract.schema.json.
//
//go:embed testdata/contracts/*.json
var contractFixtures embed.FS

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := contractFixtures.ReadFile("testdata/contracts/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

const (
	t0  = "/tools/0"
	v00 = "/tools/0/variants/0"
)

// invalidContracts lists every invalid fixture with all of its issues, in the order ParsePack
// reports them.
var invalidContracts = map[string][]Issue{
	"invalid-contract-version":   {{"/contractVersion", "contractVersion must be 1"}},
	"invalid-unknown-field":      {{"/owner", "unknown field"}},
	"invalid-duplicate-tool":     {{"/tools/1/tool", `duplicate tool "a"`}},
	"invalid-unsorted-tools":     {{"/tools/1/tool", "tools must be sorted by name"}},
	"invalid-empty-variants":     {{t0 + "/variants", "at least one variant is required"}},
	"invalid-too-many-variants":  {{t0 + "/variants", "at most 32 variants are allowed"}},
	"invalid-when-keys":          {{"/tools/0/variants/1/when", "every when must name the same argument"}},
	"invalid-when-values":        {{"/tools/0/variants/1/when/n", "two variants have the same when value"}},
	"invalid-when-empty":         {{v00 + "/when", "with two or more variants every when names one argument"}},
	"invalid-when-two-arguments": {{v00 + "/when", "when names at most one argument"}},
	"invalid-when-value-type":    {{v00 + "/when/a", "must be a string, a number or a boolean"}},
	"invalid-structured-root":    {{v00 + "/output", "structured content must be an object"}},
	"invalid-sha":                {{t0 + "/inputSchemaSha256", "must be 64 lower-case hexadecimal characters"}},
	"invalid-decode":             {{t0 + "/decode", `decode must be "structured" or "json-text"`}},
	"invalid-output-keyword":     {{v00 + "/output/allOf", `unsupported keyword "allOf"`}},
	"invalid-paging": {
		{v00 + "/paging/hasMore", "unknown field"},
		{v00 + "/paging/maxSize", "maxSize must be at least 1"},
		{v00 + "/paging/items", "items must point to a list"},
	},
	"invalid-paging-kind": {{v00 + "/paging/kind", `kind must be "page" or "offset"`}},
	"invalid-paging-fields": {
		{v00 + "/paging", `missing field "hasMore"`},
		{v00 + "/paging", `missing field "nextOffset"`},
		{v00 + "/paging/offsetParam", "must be a string"},
		{v00 + "/paging/maxSize", "must be an integer"},
	},
	"invalid-missing-fields": {
		{"", `missing field "contractVersion"`},
		{"", `missing field "name"`},
		{"", `missing field "version"`},
		{t0, `missing field "tool"`},
		{t0, `missing field "inputSchemaSha256"`},
		{t0, `missing field "decode"`},
		{v00, `missing field "when"`},
		{v00, `missing field "output"`},
	},
	"invalid-types": {
		{"/contractVersion", "contractVersion must be 1"},
		{"/name", "must be a string"},
		{"/version", "must not be empty"},
		{"/tools", "must be a list"},
	},
	"invalid-shapes": {
		{"/tools/0", "must be an object"},
		{"/tools/1/variants/0", "must be an object"},
		{"/tools/2/variants", "must be a list"},
		{"/tools/3/variants/0/when", "must be an object"},
		{"/tools/3/variants/0/paging", "must be an object"},
	},
	"invalid-no-tools": {{"/tools", "at least one tool is required"}},
	"invalid-root":     {{"", "the file must be a JSON object"}},
	"invalid-not-json": {{"", "the file is not valid JSON"}},
	"invalid-many": {
		{"/extra", "unknown field"},
		{"/contractVersion", "contractVersion must be 1"},
		{v00 + "/output/not", `unsupported keyword "not"`},
		{"/tools/1/tool", "tools must be sorted by name"},
		{"/tools/1/inputSchemaSha256", "must be 64 lower-case hexadecimal characters"},
		{"/tools/2/tool", `duplicate tool "b"`},
	},
	"invalid-nul": {
		{"/name", UnstorableText},
		{v00 + "/output/properties/d/description", UnstorableText},
		{v00 + "/output/properties", UnstorableText},
	},
}

func TestParsePackRefusesWithEveryIssue(t *testing.T) {
	entries, err := contractFixtures.ReadDir("testdata/contracts")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".json")
		if !strings.HasPrefix(name, "invalid-") {
			continue
		}
		seen++
		want, ok := invalidContracts[name]
		if !ok {
			t.Errorf("%s: no expected issues listed", name)
			continue
		}
		pack, issues := ParsePack(fixture(t, name))
		if !reflect.DeepEqual(issues, want) {
			t.Errorf("%s: issues\n got  %q\n want %q", name, issues, want)
		}
		if !reflect.DeepEqual(pack, Pack{}) {
			t.Errorf("%s: a refused file gave a pack %+v", name, pack)
		}
		for _, is := range issues {
			if strings.ContainsRune(is.Pointer+is.Reason, 0) {
				t.Errorf("%s: issue %q holds a NUL", name, is)
			}
		}
	}
	if seen != len(invalidContracts) {
		t.Errorf("%d invalid fixtures, %d listed", seen, len(invalidContracts))
	}
}

func TestParsePackMoreRefusals(t *testing.T) {
	tool := func(sha, variants string) string {
		return `{"contractVersion":1,"name":"s","version":"1","tools":[{"tool":"a","inputSchemaSha256":"` + sha +
			`","decode":"json-text","variants":` + variants + `}]}`
	}
	sha := strings.Repeat("a", 64)
	cases := []struct {
		file string
		want []Issue
	}{
		{tool(strings.Repeat("A", 64), `[{"when":{},"output":true}]`), []Issue{{t0 + "/inputSchemaSha256", "must be 64 lower-case hexadecimal characters"}}},
		{tool(sha, `[{"when":{},"output":true,"paging":{"pageParam":"p"}}]`), []Issue{{v00 + "/paging", `missing field "kind"`}}},
		{
			tool(sha, `[{"when":{"x":true},"output":true},{"when":{"x":false},"output":true},{"when":{"x":true},"output":true}]`),
			[]Issue{{"/tools/0/variants/2/when/x", "two variants have the same when value"}},
		},
		{
			tool(sha, `[{"when":{"x":"1"},"output":true},{"when":{"x":1},"output":true}]`),
			nil,
		},
		// A name with a NUL is cut from the pointer, which is stored too.
		{`{"x\u0000":1}`, []Issue{
			{"", UnstorableText},
			{"", "unknown field"},
			{"", `missing field "contractVersion"`},
			{"", `missing field "name"`},
			{"", `missing field "version"`},
			{"", `missing field "tools"`},
		}},
	}
	for _, c := range cases {
		if _, issues := ParsePack([]byte(c.file)); !reflect.DeepEqual(issues, c.want) {
			t.Errorf("ParsePack(%s) = %v, want %v", c.file, issues, c.want)
		}
	}
}

func TestParsePackSizeLimit(t *testing.T) {
	raw := fixture(t, "valid-design-example")
	big := append([]byte(nil), raw[:len(raw)-2]...) // without the closing "}\n"
	big = append(big, []byte(`,"pad":"`+strings.Repeat("x", 1<<20)+`"}`)...)
	if _, issues := ParsePack(big); !reflect.DeepEqual(issues, []Issue{{"", "the file is larger than 1 MiB"}}) {
		t.Fatalf("issues = %v", issues)
	}
}

func TestParsePackIssueLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"contractVersion":1,"name":"s","version":"1","tools":[{"tool":"a","inputSchemaSha256":"` + strings.Repeat("a", 64) + `","decode":"json-text","variants":[{"when":{},"output":true}]}]`)
	long := strings.Repeat("y", 2000)
	b.WriteString(`,"` + long + `":1`)
	for i := range 150 {
		b.WriteString(`,"x` + itoa(i) + `":1`)
	}
	b.WriteString("}")
	_, issues := ParsePack([]byte(b.String()))
	if len(issues) != maxIssues+1 || issues[maxIssues] != (Issue{"", "too many issues"}) {
		t.Fatalf("%d issues, last %v; want %d and a last one saying there are more", len(issues), issues[len(issues)-1], maxIssues+1)
	}
	for _, is := range issues {
		if len(is.Pointer) > maxPointerBytes {
			t.Fatalf("pointer of %d bytes", len(is.Pointer))
		}
	}
}

func TestUpstreamContractRefusesNUL(t *testing.T) {
	paging := &Paging{Kind: "page", PageParam: "p\x00", SizeParam: "s", MaxSize: 1, Items: "/items"}
	c, issues := UpstreamContract("t", strings.Repeat("a", 64),
		[]byte(`{"type":"object","description":"x\u0000","properties":{"items":{"type":"array"}}}`), paging)
	want := []Issue{{"/variants/0/output/description", UnstorableText}, {"/variants/0/paging/pageParam", UnstorableText}}
	if !reflect.DeepEqual(issues, want) || !reflect.DeepEqual(c, Contract{}) {
		t.Fatalf("got %+v, %v; want %v", c, issues, want)
	}
}

func TestUpstreamContractSizeLimit(t *testing.T) {
	big := []byte(`{"type":"object","description":"` + strings.Repeat("\\u0000", 50_000) + `"}`)
	c, issues := UpstreamContract("t", strings.Repeat("a", 64), big, nil)
	if want := []Issue{{"/variants/0/output", "the schema is larger than 256 KiB"}}; !reflect.DeepEqual(issues, want) || !reflect.DeepEqual(c, Contract{}) {
		t.Fatalf("got %+v, %v; want %v", c, issues, want)
	}
}

func TestNULScan(t *testing.T) {
	// A NUL at the bottom of a deep document gets its full pointer.
	deep := strings.Repeat(`[1,`, 300) + `{"a/b":"\u0000"}` + strings.Repeat("]", 300)
	r := &packReader{}
	doc, err := decodeJSON([]byte(deep))
	if err != nil {
		t.Fatal(err)
	}
	r.nul(doc, "/p")
	want := "/p" + strings.Repeat("/1", 300) + "/a~1b"
	if len(r.issues) != 1 || r.issues[0] != (Issue{clip(want, maxPointerBytes), UnstorableText}) {
		t.Fatalf("issues = %v", r.issues)
	}
	// It stops once the list is full.
	many := make([]string, 300)
	for i := range many {
		many[i] = `"\u0000"`
	}
	doc, err = decodeJSON([]byte("[" + strings.Join(many, ",") + "]"))
	if err != nil {
		t.Fatal(err)
	}
	r = &packReader{}
	r.nul(doc, "")
	if len(r.issues) != maxIssues+1 || !r.full || r.issues[maxIssues] != (Issue{"", "too many issues"}) {
		t.Fatalf("%d issues, full %v", len(r.issues), r.full)
	}
	if r.issues[99].Pointer != "/99" {
		t.Fatalf("100th issue at %q", r.issues[99].Pointer)
	}
}

func TestUnstorableTextMatchesTheCore(t *testing.T) {
	// internal/platform/httpx.UnstorableText, which domain must not import.
	if UnstorableText != "the text contains a character that cannot be stored (NUL)" {
		t.Fatal(UnstorableText)
	}
}

func TestParsePackDesignExample(t *testing.T) {
	pack, issues := ParsePack(fixture(t, "valid-design-example"))
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	want := Pack{Name: "gitea-mcp", Version: "1.13.0", Tools: []Contract{{
		Tool:              "pull_request_read",
		InputSchemaSHA256: strings.Repeat("a", 64),
		Decode:            "json-text",
		Variants: []Variant{{
			When:       &Argument{Name: "method", Value: "get_files"},
			Output:     json.RawMessage(`{"items":{"properties":{"filename":{"type":"string"}},"required":["filename"],"type":"object"},"type":"array"}`),
			OutputType: list(record(req("filename", tString))),
			Paging:     &Paging{Kind: "page", PageParam: "page", SizeParam: "per_page", MaxSize: 50, Items: ""},
		}},
	}}}
	if !reflect.DeepEqual(pack, want) {
		t.Fatalf("got  %+v\nwant %+v", pack, want)
	}
}

func TestParsePackVariants(t *testing.T) {
	pack, issues := ParsePack(fixture(t, "valid-variants"))
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	if len(pack.Tools) != 2 || pack.Tools[0].Tool != "get_issue" || pack.Tools[0].Decode != "structured" {
		t.Fatalf("tools = %+v", pack.Tools)
	}
	if v := pack.Tools[0].Variants; len(v) != 1 || v[0].When != nil || v[0].Paging != nil {
		t.Fatalf("get_issue variants = %+v", v)
	}
	search := pack.Tools[1].Variants
	if len(search) != 2 || *search[0].When != (Argument{"kind", "issues"}) || *search[1].When != (Argument{"kind", "users"}) {
		t.Fatalf("search variants = %+v", search)
	}
	wantPaging := Paging{
		Kind: "offset", OffsetParam: "skip", SizeParam: "top", MaxSize: 100,
		Items: "/items", HasMore: "/hasMore", NextOffset: "/next",
	}
	if *search[0].Paging != wantPaging {
		t.Fatalf("paging = %+v", search[0].Paging)
	}
	issue := record(field("id", tInteger))
	if got := search[0].OutputType.Fields[1]; !reflect.DeepEqual(got, req("items", list(issue))) {
		t.Fatalf("items field = %+v", got)
	}
	if !reflect.DeepEqual(search[1].OutputType, mapOf(tString)) {
		t.Fatalf("users output = %s", dump(search[1].OutputType))
	}
}

func searchContract(t *testing.T) Contract {
	t.Helper()
	pack, issues := ParsePack(fixture(t, "valid-variants"))
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	return pack.Tools[1]
}

func TestCheckInput(t *testing.T) {
	c := searchContract(t)
	cases := []struct {
		name, input string
		want        []Issue
	}{
		{
			"matches",
			`{"type":"object","properties":{"kind":{"enum":["issues","users","repos"]},"skip":{"type":"integer"},"top":{"type":["integer","null"]}}}`,
			nil,
		},
		{
			"an argument the scripts cannot narrow",
			`{"type":"object","properties":{"kind":{"allOf":[]},"skip":{"type":"integer"},"top":{"type":"number"}}}`,
			nil,
		},
		{
			"when argument missing",
			`{"type":"object","properties":{"skip":{"type":"integer"},"top":{"type":"integer"}}}`,
			[]Issue{
				{"/variants/0/when/kind", `the input schema has no argument "kind"`},
				{"/variants/1/when/kind", `the input schema has no argument "kind"`},
			},
		},
		{
			"value outside the enum",
			`{"type":"object","properties":{"kind":{"enum":["issues"]},"skip":{"type":"integer"},"top":{"type":"integer"}}}`,
			[]Issue{{"/variants/1/when/kind", "the value is not allowed by the input schema"}},
		},
		{
			"value of another type",
			`{"type":"object","properties":{"kind":{"type":"integer"},"skip":{"type":"integer"},"top":{"type":"integer"}}}`,
			[]Issue{
				{"/variants/0/when/kind", "the value is not allowed by the input schema"},
				{"/variants/1/when/kind", "the value is not allowed by the input schema"},
			},
		},
		{
			"paging argument missing",
			`{"type":"object","properties":{"kind":{"type":"string"},"top":{"type":"integer"}}}`,
			[]Issue{{"/variants/0/paging/offsetParam", `the input schema has no argument "skip"`}},
		},
		{"not JSON", `{`, []Issue{{"", "the tool's input schema: the schema is not valid JSON"}}},
		{"an input of unknown shape", `{"description":"anything"}`, nil},
		{"an input that degrades to unknown", `{"allOf":[{"type":"object"}]}`, nil},
		{
			"paging arguments of unknown type",
			`{"type":"object","properties":{"kind":{"type":"string"},"skip":{"not":{}},"top":{"$ref":"https://example.com/n"}}}`,
			nil,
		},
	}
	for _, tc := range cases {
		if got := c.CheckInput([]byte(tc.input)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAccepts(t *testing.T) {
	cases := []struct {
		t    *Type
		v    any
		want bool
	}{
		{tObject, "x", true},
		{tString, "x", true},
		{tString, true, false},
		{tInteger, json.Number("3"), true},
		{tInteger, json.Number("3.0"), true},
		{tInteger, json.Number("3.5"), false},
		{tInteger, "3", false},
		{tNumber, json.Number("3.5"), true},
		{tNumber, false, false},
		{tBoolean, true, true},
		{tBoolean, "true", false},
		{tNull, "x", false},
		{literal(json.Number("2"), "a"), json.Number("2.0"), true},
		{literal(json.Number("2"), "a"), json.Number("2.5"), false},
		{literal(json.Number("2"), "a"), "a", true},
		{literal(true), false, false},
		{union(tNull, tBoolean), true, true},
		{union(tNull, tString), true, false},
		{list(tString), "x", false},
	}
	for _, c := range cases {
		if got := accepts(c.t, c.v); got != c.want {
			t.Errorf("accepts(%s, %#v) = %v, want %v", dump(c.t), c.v, got, c.want)
		}
	}
}

func TestUpstreamContract(t *testing.T) {
	sha := strings.Repeat("b", 64)
	paging := &Paging{Kind: "page", PageParam: "page", SizeParam: "limit", MaxSize: 20, Items: "/items"}
	c, issues := UpstreamContract("list", sha, []byte(`{"type":"object","properties":{"items":{"type":"array"}}}`), paging)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	want := Contract{Tool: "list", InputSchemaSHA256: sha, Decode: "structured", Variants: []Variant{{
		Output:     json.RawMessage(`{"properties":{"items":{"type":"array"}},"type":"object"}`),
		OutputType: record(field("items", list(tObject))),
		Paging:     paging,
	}}}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got %+v, want %+v", c, want)
	}

	refused := []struct {
		output string
		paging *Paging
		want   []Issue
	}{
		{`{"type":"array","items":{"type":"string"}}`, nil, []Issue{{"/variants/0/output", "structured content must be an object"}}},
		{`{"type":"object","allOf":[]}`, nil, []Issue{{"/variants/0/output/allOf", `unsupported keyword "allOf"`}}},
		{`{"type":"object"}`, paging, []Issue{{"/variants/0/paging/items", "items points to no field of the output"}}},
	}
	for _, r := range refused {
		c, issues := UpstreamContract("list", sha, []byte(r.output), r.paging)
		if !reflect.DeepEqual(issues, r.want) || !reflect.DeepEqual(c, Contract{}) {
			t.Errorf("UpstreamContract(%s) = %+v, %v; want %v", r.output, c, issues, r.want)
		}
	}
}

// M2: an output schema is re-encoded without HTML escaping: 100 000 '<' stay 100 000 bytes instead
// of 600 000, under the 256 KiB schema limit, and the stored schema keeps them as they are.
func TestParsePackOutputNotHTMLEscaped(t *testing.T) {
	desc := strings.Repeat("<&>", 33_000)
	raw := `{"contractVersion":1,"name":"s","version":"1","tools":[{"tool":"a","inputSchemaSha256":"` + strings.Repeat("a", 64) +
		`","decode":"json-text","variants":[{"when":{},"output":{"type":"string","description":"` + desc + `"}}]}]}`
	pack, issues := ParsePack([]byte(raw))
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	if out := string(pack.Tools[0].Variants[0].Output); !strings.Contains(out, desc) || strings.Contains(out, "\\u00") {
		t.Fatalf("output of %d bytes is escaped: %.60s", len(out), out)
	}
}

// I1 through ParsePack: the stored schema and the stubs' literal would differ past 2^53.
func TestParsePackRefusesUnsafeIntegerConst(t *testing.T) {
	raw := `{"contractVersion":1,"name":"s","version":"1","tools":[{"tool":"a","inputSchemaSha256":"` + strings.Repeat("a", 64) +
		`","decode":"json-text","variants":[{"when":{},"output":{"const":9007199254740993}}]}]}`
	_, issues := ParsePack([]byte(raw))
	if len(issues) != 1 || issues[0].Pointer != "/tools/0/variants/0/output/const" {
		t.Fatalf("issues = %v", issues)
	}
}

// toolJSON is the first tool of a pack as the single contract stored in ee_codemode.contracts.
func toolJSON(t *testing.T, name string) []byte {
	t.Helper()
	var doc struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(fixture(t, name), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Tools[0]
}

func TestParseContract(t *testing.T) {
	c, issues := ParseContract(toolJSON(t, "valid-design-example"))
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	pack, _ := ParsePack(fixture(t, "valid-design-example"))
	if !reflect.DeepEqual(c, pack.Tools[0]) {
		t.Fatalf("got %+v", c)
	}
}

func TestParseContractRefusals(t *testing.T) {
	good := string(toolJSON(t, "valid-design-example"))
	cases := map[string]struct {
		raw    string
		issues []Issue
	}{
		"unknown field": {strings.Replace(good, `"tool":`, `"owner":1,"tool":`, 1), []Issue{{"/owner", "unknown field"}}},
		"missing field": {`{"tool":"a"}`, nil},
		"not an object": {`[]`, []Issue{{"", "must be an object"}}},
		"not json":      {`{`, []Issue{{"", "the contract is not valid JSON"}}},
		"nul":           {`{"tool":"a\u0000"}`, nil},
		"too large":     {`"` + strings.Repeat("a", maxPackBytes) + `"`, []Issue{{"", "the contract is larger than 1 MiB"}}},
	}
	for name, c := range cases {
		got, issues := ParseContract([]byte(c.raw))
		if len(issues) == 0 || !reflect.DeepEqual(got, Contract{}) {
			t.Errorf("%s: %+v %v", name, got, issues)
		}
		if c.issues != nil && !reflect.DeepEqual(issues, c.issues) {
			t.Errorf("%s: issues %v, want %v", name, issues, c.issues)
		}
	}
}

func TestVariantFor(t *testing.T) {
	c := searchContract(t) // when kind: "issues" | "users"
	pick := func(c Contract, s string) (Variant, bool) { return c.VariantFor(args(t, s)) }
	if v, ok := pick(c, `{"kind":"users"}`); !ok || v.When.Value != "users" {
		t.Fatalf("%+v %v", v, ok)
	}
	for _, s := range []string{`{"kind":"nope"}`, `{}`, `{"kind":1}`, `{"kind":null}`, `{"kind":["issues"]}`} {
		if _, ok := pick(c, s); ok {
			t.Errorf("%s matched", s)
		}
	}
	num := Contract{Variants: []Variant{
		{When: &Argument{"n", json.Number("1")}, Output: json.RawMessage(`1`)},
		{When: &Argument{"n", json.Number("2")}},
		{When: &Argument{"flag", true}},
	}}
	for _, s := range []string{`{"n":1}`, `{"n":1.0}`, `{"n":1e0}`} {
		if v, ok := pick(num, s); !ok || string(v.Output) != "1" {
			t.Errorf("%s: %+v %v", s, v, ok)
		}
	}
	if _, ok := pick(num, `{"n":"1"}`); ok {
		t.Error("a string is not a number")
	}
	if _, ok := pick(num, `{"flag":true}`); !ok {
		t.Error("bool")
	}
	if _, ok := pick(num, `{"flag":"true"}`); ok {
		t.Error("a string is not a bool")
	}
	always := Contract{Variants: []Variant{{Output: json.RawMessage(`{}`)}}}
	if _, ok := pick(always, `{"x":1}`); !ok {
		t.Error("a variant without when is always returned")
	}
	if _, ok := (Contract{}).VariantFor(nil); ok {
		t.Error("no variants")
	}
}
