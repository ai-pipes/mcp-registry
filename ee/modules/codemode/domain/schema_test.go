// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

var (
	tObject  = &Type{Kind: KindObject}
	tString  = &Type{Kind: KindString}
	tInteger = &Type{Kind: KindInteger}
	tNumber  = &Type{Kind: KindNumber}
	tBoolean = &Type{Kind: KindBoolean}
	tNull    = &Type{Kind: KindNull}
)

func list(t *Type) *Type            { return &Type{Kind: KindList, Elem: t} }
func mapOf(t *Type) *Type           { return &Type{Kind: KindMap, Elem: t} }
func union(ts ...*Type) *Type       { return &Type{Kind: KindUnion, Options: ts} }
func record(fs ...Field) *Type      { return &Type{Kind: KindRecord, Fields: fs} }
func literal(vs ...any) *Type       { return &Type{Kind: KindLiteral, Literals: vs} }
func req(n string, t *Type) Field   { return Field{Name: n, Type: t, Required: true} }
func field(n string, t *Type) Field { return Field{Name: n, Type: t} }

func mustParse(t *testing.T, schema string, m Mode) *Type {
	t.Helper()
	got, issues := ParseSchema([]byte(schema), m)
	if len(issues) > 0 {
		t.Fatalf("ParseSchema(%s): %v", schema, issues)
	}
	return got
}

func checkTypes(t *testing.T, cases []struct {
	schema string
	want   *Type
},
) {
	t.Helper()
	for _, c := range cases {
		for _, m := range []Mode{ModeOutput, ModeInput} {
			if got := mustParse(t, c.schema, m); !reflect.DeepEqual(got, c.want) {
				t.Errorf("ParseSchema(%s, %d) = %s, want %s", c.schema, m, dump(got), dump(c.want))
			}
		}
	}
}

func dump(t *Type) string {
	b, _ := json.Marshal(t)
	return string(b)
}

// One test per row of the type mapping table (design 6.2).

func TestSchemaPrimitives(t *testing.T) {
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{`{"type":"string"}`, tString},
		{`{"type":"integer"}`, tInteger},
		{`{"type":"number"}`, tNumber},
		{`{"type":"boolean"}`, tBoolean},
		{`{"type":"null"}`, tNull},
	})
}

func TestSchemaLiterals(t *testing.T) {
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{`{"const":"open"}`, literal("open")},
		{`{"enum":["open","closed","all","open"]}`, literal("open", "closed", "all")},
		{`{"enum":[3,1,true,null,"x"]}`, literal(json.Number("3"), json.Number("1"), true, nil, "x")},
		{`{"type":"string","enum":["b","a"]}`, literal("b", "a")},
		{`{"const":false}`, literal(false)},
	})
}

func TestSchemaArray(t *testing.T) {
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{`{"type":"array","items":{"type":"string"}}`, list(tString)},
		{`{"type":"array"}`, list(tObject)},
		{`{"type":"array","items":{"type":"array","items":{"type":"integer"}}}`, list(list(tInteger))},
	})
}

func TestSchemaObjectWithProperties(t *testing.T) {
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{
			`{"type":"object","required":["login"],"properties":{"login":{"type":"string"},"age":{"type":"integer"},"bio":{}}}`,
			record(field("age", tInteger), field("bio", tObject), req("login", tString)),
		},
		{
			`{"type":"object","properties":{"a":{"type":"string"}},"additionalProperties":{"type":"integer"}}`,
			record(field("a", tString)),
		},
		{`{"type":"object","properties":{}}`, record()},
	})
}

func TestSchemaObjectWithAdditionalPropertiesOnly(t *testing.T) {
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{`{"type":"object","additionalProperties":{"type":"integer"}}`, mapOf(tInteger)},
		{`{"type":"object","additionalProperties":true}`, mapOf(tObject)},
		{`{"type":"object","additionalProperties":false}`, mapOf(tObject)},
	})
}

func TestSchemaObjectWithNeither(t *testing.T) {
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{`{"type":"object"}`, mapOf(tObject)},
		{`{"type":"object","required":["a"],"minProperties":1}`, mapOf(tObject)},
	})
}

func TestSchemaUnions(t *testing.T) {
	user := record(req("id", tInteger))
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{`{"type":["string","null"]}`, union(tString, tNull)},
		{`{"anyOf":[{"type":"integer"},{"type":"string"},{"type":"integer"}]}`, union(tInteger, tString)},
		{`{"oneOf":[{"type":"boolean"},{"anyOf":[{"type":"null"},{"type":"boolean"}]}]}`, union(tBoolean, tNull)},
		{
			`{"type":["object","null"],"required":["id"],"properties":{"id":{"type":"integer"}}}`,
			union(user, tNull),
		},
		{`{"type":["array","null"],"items":{"type":"string"}}`, union(list(tString), tNull)},
	})
}

func TestSchemaLocalRef(t *testing.T) {
	user := record(req("login", tString))
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{
			`{"type":"object","properties":{"author":{"$ref":"#/$defs/User"},"reviewers":{"type":"array","items":{"$ref":"#/$defs/User"}}},` +
				`"$defs":{"User":{"type":"object","required":["login"],"properties":{"login":{"type":"string"}}}}}`,
			record(field("author", user), field("reviewers", list(user))),
		},
		{
			`{"$ref":"#/definitions/a~1b~0c","definitions":{"a/b~c":{"type":"string","description":"old drafts"}}}`,
			tString,
		},
		{`{"$ref":"#/$defs/A","$defs":{"A":{"$ref":"#/$defs/B"},"B":{"type":"null"}}}`, tNull},
	})
}

func TestSchemaValidationKeywordsDoNotChangeTheType(t *testing.T) {
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{`{"type":"integer","minimum":1,"maximum":5,"multipleOf":1}`, tInteger},
		{`{"type":"string","minLength":1,"maxLength":5}`, tString},
		{`{"type":"array","items":{"type":"string"},"minItems":1,"uniqueItems":true}`, list(tString)},
	})
}

func TestSchemaFormatAndPatternDoNotChangeTheType(t *testing.T) {
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{`{"type":"string","format":"date-time"}`, tString},
		{`{"type":"string","pattern":"^[a-z]+$","title":"t","description":"d","default":"x","examples":["y"]}`, tString},
	})
}

func TestSchemaTrueAndEmpty(t *testing.T) {
	checkTypes(t, []struct {
		schema string
		want   *Type
	}{
		{`true`, tObject},
		{`{}`, tObject},
		{`{"description":"anything"}`, tObject},
		{`{"type":"object","properties":{"x":true}}`, record(field("x", tObject))},
	})
}

func TestSchemaUnsupportedInOutput(t *testing.T) {
	cases := []struct{ schema, pointer string }{
		{`{"allOf":[{"type":"string"}]}`, "/allOf"},
		{`{"type":"object","properties":{"a":{"not":{"type":"string"}}}}`, "/properties/a/not"},
		{`{"if":{"type":"string"},"then":{"minLength":1}}`, "/if"},
		{`{"type":"array","prefixItems":[{"type":"string"}]}`, "/prefixItems"},
		{`{"type":"object","patternProperties":{"^x":{"type":"string"}}}`, "/patternProperties"},
		{`{"type":"object","properties":{"a":{"type":"string"}},"unevaluatedProperties":false}`, "/unevaluatedProperties"},
		{`{"type":"array","unevaluatedItems":false}`, "/unevaluatedItems"},
		{`{"type":"object","dependentSchemas":{"a":{"required":["b"]}}}`, "/dependentSchemas"},
		{`{"type":"array","items":{"$ref":"https://example.com/user.json"}}`, "/items/$ref"},
		{`{"$ref":"#/$defs/Node","$defs":{"Node":{"type":"object","properties":{"next":{"$ref":"#/$defs/Node"}}}}}`, "/$defs/Node/properties/next/$ref"},
		{`{"$ref":"#/$defs/Missing"}`, "/$ref"},
		{`{"$ref":"#/properties/a","properties":{"a":{}}}`, "/$ref"},
		{`{"$dynamicRef":"#node"}`, "/$dynamicRef"},
		{`{"$ref":7}`, "/$ref"},
		{`{"$ref":"#/$defs/a/b","$defs":{"a":{"b":{}}}}`, "/$ref"},
		{`{"type":["string",1]}`, "/type"},
		{`{"$ref":"#/$defs/A","type":"string","$defs":{"A":{}}}`, "/$ref"},
		{`false`, ""},
		{`[]`, ""},
		{`{"type":"date"}`, "/type"},
		{`{"type":[]}`, "/type"},
		{`{"type":7}`, "/type"},
		{`{"type":"array","items":[{"type":"string"}]}`, "/items"},
		{`{"type":"object","properties":[]}`, "/properties"},
		{`{"type":"object","required":"a","properties":{}}`, "/required"},
		{`{"type":"object","required":[1],"properties":{}}`, "/required"},
		{`{"enum":[1.5]}`, "/enum"},
		{`{"enum":[{"a":1}]}`, "/enum"},
		{`{"enum":[]}`, "/enum"},
		{`{"enum":"a"}`, "/enum"},
		{`{"const":[1]}`, "/const"},
		{`{"anyOf":[]}`, "/anyOf"},
		{`{"anyOf":{}}`, "/anyOf"},
		{`{"anyOf":[{}],"oneOf":[{}]}`, "/oneOf"},
		{`{"type":"string","anyOf":[{"minLength":1}]}`, "/anyOf"},
		{`{"type":"object","additionalProperties":7}`, "/additionalProperties"},
	}
	for _, c := range cases {
		got, issues := ParseSchema([]byte(c.schema), ModeOutput)
		if got != nil || len(issues) != 1 || issues[0].Pointer != c.pointer || issues[0].Reason == "" {
			t.Errorf("ParseSchema(%s, ModeOutput) = %s, %v; want one issue at %q", c.schema, dump(got), issues, c.pointer)
		}
		in, issues := ParseSchema([]byte(c.schema), ModeInput)
		if len(issues) > 0 || in == nil {
			t.Errorf("ParseSchema(%s, ModeInput) issues = %v, want none", c.schema, issues)
		}
	}
}

func TestSchemaUnsupportedInInputBecomesObject(t *testing.T) {
	got := mustParse(t, `{"type":"object","properties":{"q":{"allOf":[{"type":"string"}]},"n":{"type":"integer"},`+
		`"next":{"$ref":"#/$defs/N"},"far":{"$ref":"https://example.com/x.json"}},`+
		`"$defs":{"N":{"type":"object","properties":{"next":{"$ref":"#/$defs/N"}}}}}`, ModeInput)
	n := record(field("next", tObject))
	want := record(field("far", tObject), field("n", tInteger), field("next", n), field("q", tObject))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %s, want %s", dump(got), dump(want))
	}
}

func TestSchemaReportsEveryIssue(t *testing.T) {
	_, issues := ParseSchema([]byte(`{"type":"object","properties":{"a":{"allOf":[]},"b":{"not":{}},"c":{"type":"string"}}}`), ModeOutput)
	want := []Issue{
		{"/properties/a/allOf", `unsupported keyword "allOf"`},
		{"/properties/b/not", `unsupported keyword "not"`},
	}
	if !reflect.DeepEqual(issues, want) {
		t.Fatalf("issues = %v, want %v", issues, want)
	}
}

func TestSchemaLimits(t *testing.T) {
	deep := strings.Repeat(`{"type":"array","items":`, 101) + "{}" + strings.Repeat("}", 101)
	big := `{"description":"` + strings.Repeat("x", 256*1024) + `"}`
	// Each level refers to the next twice: 2^30 nodes once expanded.
	var defs []string
	for i := range 30 {
		defs = append(defs, `"d`+itoa(i)+`":{"type":"object","properties":{"a":{"$ref":"#/$defs/d`+itoa(i+1)+`"},"b":{"$ref":"#/$defs/d`+itoa(i+1)+`"}}}`)
	}
	defs = append(defs, `"d30":{"type":"string"}`)
	wide := `{"$ref":"#/$defs/d00","$defs":{` + strings.Join(defs, ",") + `}}`
	for name, schema := range map[string]string{"deep": deep, "big": big, "not JSON": `{"a":1,"a":2}`, "wide": wide} {
		for _, m := range []Mode{ModeOutput, ModeInput} {
			got, issues := ParseSchema([]byte(schema), m)
			if got != nil || len(issues) != 1 || issues[0].Pointer != "" {
				t.Errorf("%s (mode %d): got %s, %v; want one issue at the root", name, m, dump(got), issues)
			}
		}
	}
	at := strings.Repeat(`{"type":"array","items":`, 99) + "{}" + strings.Repeat("}", 99)
	mustParse(t, at, ModeOutput)
}

func TestSchemaExpansionBudget(t *testing.T) {
	consts := func(n int, distinct bool) string {
		parts := make([]string, n)
		for i := range parts {
			v := 7
			if distinct {
				v = i
			}
			parts[i] = fmt.Sprintf(`{"const":%d}`, v)
		}
		return `{"anyOf":[` + strings.Join(parts, ",") + `]}`
	}
	// Under the budget: duplicates are removed by identity, distinct options all kept.
	if got := mustParse(t, consts(9000, false), ModeOutput); !reflect.DeepEqual(got, literal(json.Number("7"))) {
		t.Fatalf("9000 equal options = %s", dump(got))
	}
	if got := mustParse(t, consts(9000, true), ModeOutput); got.Kind != KindUnion || len(got.Options) != 9000 {
		t.Fatalf("9000 distinct options: kind %d, %d options", got.Kind, len(got.Options))
	}
	// A memoised definition counts at its expanded size at every use.
	refs := make([]string, 200)
	for i := range refs {
		refs[i] = `{"$ref":"#/$defs/U"}`
	}
	memo := `{"anyOf":[` + strings.Join(refs, ",") + `],"$defs":{"U":` + consts(60, true) + `}}`
	tooLarge := []Issue{{"", "the schema is too large once its references are expanded"}}
	for name, schema := range map[string]string{"12000 options": consts(12000, true), "a definition used 200 times": memo} {
		if len(schema) > maxSchemaBytes {
			t.Fatalf("%s: %d bytes, over the size limit", name, len(schema))
		}
		got, issues := ParseSchema([]byte(schema), ModeOutput)
		if got != nil || !reflect.DeepEqual(issues, tooLarge) {
			t.Errorf("%s: got %s, %v; want %v", name, dump(got), issues, tooLarge)
		}
	}
}

func TestSchemaIssueLimits(t *testing.T) {
	props := []string{`"` + strings.Repeat("p", 2000) + `":{"not":{}}`}
	for i := range 150 {
		props = append(props, `"q`+itoa(i)+`":{"not":{}}`)
	}
	_, issues := ParseSchema([]byte(`{"type":"object","properties":{`+strings.Join(props, ",")+`}}`), ModeOutput)
	if len(issues) != maxIssues+1 || issues[maxIssues] != (Issue{"", "too many issues"}) {
		t.Fatalf("%d issues; want %d, the last saying there are more", len(issues), maxIssues+1)
	}
	if n := len(issues[0].Pointer); n != maxPointerBytes {
		t.Fatalf("first pointer has %d bytes, want it cut to %d", n, maxPointerBytes)
	}
}

func itoa(i int) string { return fmt.Sprintf("%02d", i) }

func TestSchemaOutputAllowlist(t *testing.T) {
	refused := map[string]string{
		"contains":      `{"type":"array","contains":{"const":1}}`,
		"propertyNames": `{"type":"object","propertyNames":{"maxLength":3}}`,
		"unknown":       `{"type":"string","x-vendor":1}`,
		"dependencies":  `{"type":"object","dependencies":{"a":["b"]}}`,
		"$id":           `{"type":"string","$id":"http://o.example/"}`,
		"$anchor":       `{"type":"string","$anchor":"a"}`,
		"draft-07":      `{"$schema":"http://json-schema.org/draft-07/schema#","type":"string"}`,
	}
	for name, raw := range refused {
		if _, issues := ParseSchema([]byte(raw), ModeOutput); len(issues) == 0 {
			t.Errorf("%s: accepted in ModeOutput", name)
		}
		if name != "draft-07" {
			if _, issues := ParseSchema([]byte(raw), ModeInput); len(issues) != 0 {
				t.Errorf("%s: ModeInput gave issues %v", name, issues)
			}
		}
	}
}

func TestOutputSchemaDocument(t *testing.T) {
	raw := `{"$schema":"https://json-schema.org/draft/2020-12/schema","title":"t","type":"object",
	 "properties":{"pattern":{"type":"string","pattern":"^a","format":"email","description":"d"},"r":{"$ref":"#/$defs/a"}},
	 "$defs":{"a":{"type":"integer","minimum":1}}}`
	doc, issues := OutputSchemaDocument([]byte(raw))
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	got, _ := json.Marshal(doc)
	want := `{"$defs":{"d0":{"minimum":1,"type":"integer"}},"properties":{"pattern":{"type":"string"},"r":{"$ref":"#/$defs/d0"}},"type":"object"}`
	if string(got) != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	if _, issues := OutputSchemaDocument([]byte(`{"contains":{}}`)); len(issues) == 0 {
		t.Fatal("contains accepted")
	}
}

// Positions the type walk does not visit are not in the document a validator compiles.
func TestOutputSchemaDocumentOnlyVisited(t *testing.T) {
	cases := map[string]string{
		`{"type":"string","$defs":{"a":{"contains":{}}}}`:                                                   `{"type":"string"}`,
		`{"type":"object","properties":{},"additionalProperties":{"contains":{}}}`:                          `{"properties":{},"type":"object"}`,
		`{"items":{"contains":{}},"required":["a"],"properties":{"a":{"type":"string"}}}`:                   `{"properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
		`{"type":"string","uniqueItems":true,"items":{"x":1}}`:                                              `{"type":"string"}`,
		`{"type":"array","items":{"$ref":"#/definitions/a"},"definitions":{"a":{"type":"integer"},"b":{}}}`: `{"$defs":{"d0":{"type":"integer"}},"items":{"$ref":"#/$defs/d0"},"type":"array"}`,
	}
	for raw, want := range cases {
		doc, issues := OutputSchemaDocument([]byte(raw))
		if len(issues) != 0 {
			t.Errorf("%s: %v", raw, issues)
			continue
		}
		got, _ := json.Marshal(doc)
		if string(got) != want {
			t.Errorf("%s\n got %s\nwant %s", raw, got, want)
		}
	}
	// A $ref must be exactly #/$defs/<name> or #/definitions/<name>.
	for _, ref := range []string{"#/$defs/d/const", "#/$defs/d/enum/0", "#", "#/properties/x", "https://x/y", "#/$defs"} {
		raw := `{"properties":{"x":{"$ref":"` + ref + `"}},"type":"object","$defs":{"d":{"const":{}}}}`
		if _, issues := OutputSchemaDocument([]byte(raw)); len(issues) == 0 {
			t.Errorf("$ref %q accepted", ref)
		}
	}
	// 105 levels of properties without a type are not walked; with a type they are too deep.
	deep := `{"contains":{"const":2}}`
	for i := 0; i < 105; i++ {
		deep = `{"type":"object","properties":{"a":` + deep + `}}`
	}
	if _, issues := OutputSchemaDocument([]byte(deep)); len(issues) == 0 {
		t.Error("a schema nested past the limit accepted")
	}
	// properties without a type are an object (see TestSchemaUntypedObjectInOutput): walked too.
	untyped := `{"type":"string"}`
	for i := 0; i < 105; i++ {
		untyped = `{"properties":{"a":` + untyped + `}}`
	}
	if _, issues := OutputSchemaDocument([]byte(untyped)); len(issues) == 0 {
		t.Error("an untyped schema nested past the limit accepted")
	}
	if _, issues := OutputSchemaDocument([]byte(`{"properties":{"x":{"$id":"http://o/","$ref":"#/$defs/a"}},"$defs":{"a":{"type":"string"}}}`)); len(issues) == 0 {
		t.Error("$id below untyped properties accepted")
	}
}

// M1: properties, required or additionalProperties without a type mean an object in an output
// schema: typed as a record (or a map) and validated as an object, required included.
func TestSchemaUntypedObjectInOutput(t *testing.T) {
	cases := []struct{ raw, doc string }{
		{`{"properties":{"a":{"type":"string"}},"required":["a"]}`, `{"properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`},
		{`{"required":["a"]}`, `{"required":["a"],"type":"object"}`},
		{`{"additionalProperties":{"type":"integer"}}`, `{"additionalProperties":{"type":"integer"},"type":"object"}`},
		{`{"type":"object","required":["a"]}`, `{"required":["a"],"type":"object"}`},
	}
	wantTypes := []*Type{
		record(req("a", tString)),
		mapOf(tObject),
		mapOf(tInteger),
		mapOf(tObject),
	}
	for i, c := range cases {
		if got := mustParse(t, c.raw, ModeOutput); !reflect.DeepEqual(got, wantTypes[i]) {
			t.Errorf("ParseSchema(%s) = %s, want %s", c.raw, dump(got), dump(wantTypes[i]))
		}
		doc, issues := OutputSchemaDocument([]byte(c.raw))
		if got, _ := json.Marshal(doc); len(issues) != 0 || string(got) != c.doc {
			t.Errorf("%s\n got %s %v\nwant %s", c.raw, got, issues, c.doc)
		}
	}
	// ModeInput keeps an untyped node unknown: CallTool validates the arguments.
	if got := mustParse(t, `{"properties":{"a":{"type":"string"}}}`, ModeInput); got.Kind != KindObject {
		t.Errorf("ModeInput: %s", dump(got))
	}
	for _, raw := range []string{`{"required":"a"}`, `{"required":["a","a"]}`, `{"type":"object","required":["a","a"]}`, `{"properties":[]}`} {
		if _, issues := ParseSchema([]byte(raw), ModeOutput); len(issues) == 0 {
			t.Errorf("accepted: %s", raw)
		}
	}
}

// I1: an integer literal or a constraint past 2^53 is not exact in a float64, so the stubs and the
// validator would disagree on it: refused in an output schema, unknown in an input schema.
func TestSchemaRefusesNumbersPastSafeIntegers(t *testing.T) {
	for _, raw := range []string{
		`{"const":9007199254740993}`,
		`{"const":-9007199254740993}`,
		`{"enum":[1,9007199254740993]}`,
		`{"type":"integer","minimum":9007199254740993}`,
		`{"type":"number","maximum":-9007199254740992.5}`,
		`{"type":"number","exclusiveMinimum":1e300}`,
		`{"type":"string","maxLength":9007199254740993}`,
	} {
		if _, issues := ParseSchema([]byte(raw), ModeOutput); len(issues) == 0 {
			t.Errorf("accepted: %s", raw)
		}
		if got := mustParse(t, raw, ModeInput); got.Kind == KindLiteral {
			t.Errorf("ModeInput %s: %s", raw, dump(got))
		}
	}
	for raw, want := range map[string]*Type{
		`{"const":9007199254740992}`:                    literal(json.Number("9007199254740992")),
		`{"enum":[-9007199254740992]}`:                  literal(json.Number("-9007199254740992")),
		`{"type":"integer","maximum":9007199254740992}`: tInteger,
		`{"type":"number","minimum":-1.5e15}`:           tNumber,
	} {
		if got := mustParse(t, raw, ModeOutput); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %s", raw, dump(got))
		}
	}
}

// I2: the counting keywords take non-negative integers only, as the 2020-12 metaschema says.
func TestSchemaCountsAreNonNegativeIntegers(t *testing.T) {
	for _, kw := range []string{"minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties"} {
		for _, v := range []string{"-1", "1.5", "1.0", "1e2", `"1"`} {
			raw := `{"type":"string","` + kw + `":` + v + `}`
			if _, issues := ParseSchema([]byte(raw), ModeOutput); len(issues) == 0 {
				t.Errorf("accepted: %s", raw)
			}
		}
		mustParse(t, `{"type":"string","`+kw+`":0}`, ModeOutput)
		mustParse(t, `{"type":"string","`+kw+`":3}`, ModeOutput)
	}
}

func TestSchemaDuplicateTypeNamesAndNesting(t *testing.T) {
	for _, names := range []string{`["array","array"]`, `["object","object"]`} {
		leaf := `{"type":"string"}`
		for i := 0; i < 60; i++ {
			if strings.Contains(names, "array") {
				leaf = `{"type":` + names + `,"items":` + leaf + `}`
			} else {
				leaf = `{"type":` + names + `,"properties":{"a":` + leaf + `}}`
			}
		}
		if _, issues := OutputSchemaDocument([]byte(leaf)); len(issues) == 0 {
			t.Errorf("%s: nested duplicate type names accepted", names)
		}
		// The input side degrades as before and stays fast.
		if _, issues := ParseSchema([]byte(leaf), ModeInput); len(issues) != 0 {
			t.Errorf("%s: ModeInput gave %v", names, issues)
		}
	}
}

func TestSchemaConstraintBounds(t *testing.T) {
	for _, raw := range []string{
		`{"type":"integer","minimum":` + strings.Repeat("9", 100) + `}`,
		`{"type":"number","maximum":1e399}`,
		`{"type":"number","exclusiveMinimum":"1"}`,
		`{"type":"string","maxLength":"3"}`,
		`{"type":"array","minItems":[]}`,
		`{"type":"object","minProperties":null}`,
	} {
		if _, issues := ParseSchema([]byte(raw), ModeOutput); len(issues) == 0 {
			t.Errorf("accepted: %.80s", raw)
		}
	}
	doc, issues := OutputSchemaDocument([]byte(`{"type":"integer","minimum":1,"multipleOf":"x"}`))
	if got, _ := json.Marshal(doc); len(issues) != 0 || string(got) != `{"minimum":1,"type":"integer"}` {
		t.Errorf("multipleOf must be dropped: %s %v", got, issues)
	}
}

func TestSchemaDuplicateTypeNameInInputDegrades(t *testing.T) {
	typ, issues := ParseSchema([]byte(`{"type":["string","string"]}`), ModeInput)
	if len(issues) != 0 || typ.Kind != KindString {
		t.Fatalf("%v %v", typ, issues)
	}
	if _, issues := ParseSchema([]byte(`{"type":["string","string"]}`), ModeOutput); len(issues) == 0 {
		t.Fatal("duplicate type names accepted in ModeOutput")
	}
}
