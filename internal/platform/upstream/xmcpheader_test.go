package upstream

import (
	"encoding/json"
	"reflect"
	"runtime"
	"testing"
)

func TestParamBindingsReasons(t *testing.T) {
	rows := []struct{ name, schema, reason string }{
		{"empty", `{"properties":{"a":{"type":"string","x-mcp-header":""}}}`, "empty"},
		{"not a string value", `{"properties":{"a":{"type":"string","x-mcp-header":5}}}`, "not_token"},
		{"space", `{"properties":{"a":{"type":"string","x-mcp-header":"A B"}}}`, "not_token"},
		{"colon", `{"properties":{"a":{"type":"string","x-mcp-header":"A:B"}}}`, "not_token"},
		{"control", `{"properties":{"a":{"type":"string","x-mcp-header":"A\u0001"}}}`, "not_token"},
		{"non ascii", `{"properties":{"a":{"type":"string","x-mcp-header":"Ä"}}}`, "not_token"},
		{"duplicate", `{"properties":{"a":{"type":"string","x-mcp-header":"Region"},"b":{"type":"integer","x-mcp-header":"region"}}}`, "duplicate"},
		{"duplicate nested", `{"properties":{"a":{"type":"string","x-mcp-header":"R"},"b":{"properties":{"c":{"type":"string","x-mcp-header":"r"}}}}}`, "duplicate"},
		{"object", `{"properties":{"a":{"type":"object","x-mcp-header":"A"}}}`, "type"},
		{"array", `{"properties":{"a":{"type":"array","x-mcp-header":"A"}}}`, "type"},
		{"number", `{"properties":{"a":{"type":"number","x-mcp-header":"A"}}}`, "type"},
		{"type list", `{"properties":{"a":{"type":["string","null"],"x-mcp-header":"A"}}}`, "type"},
		{"no type", `{"properties":{"a":{"x-mcp-header":"A"}}}`, "type"},
		{"items", `{"properties":{"a":{"type":"array","items":{"type":"string","x-mcp-header":"A"}}}}`, "unreachable"},
		{"anyOf", `{"properties":{"a":{"anyOf":[{"type":"string","x-mcp-header":"A"}]}}}`, "unreachable"},
		{"additionalProperties", `{"additionalProperties":{"type":"string","x-mcp-header":"A"}}`, "unreachable"},
		{"defs", `{"$defs":{"x":{"type":"string","x-mcp-header":"A"}},"properties":{}}`, "unreachable"},
		{"under unreachable properties", `{"properties":{"a":{"items":{"properties":{"b":{"type":"string","x-mcp-header":"A"}}}}}}`, "unreachable"},
		{"root", `{"type":"string","x-mcp-header":"A"}`, "unreachable"},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			b, reason := paramBindings(json.RawMessage(r.schema))
			if reason != r.reason || b != nil {
				t.Fatalf("got %v %q, want %q", b, reason, r.reason)
			}
		})
	}
}

func TestParamBindingsValid(t *testing.T) {
	schema := `{"type":"object","properties":{
		"z":{"type":"boolean","x-mcp-header":"Zed"},
		"a":{"type":"object","properties":{"b":{"type":"string","x-mcp-header":"Deep-Name"}}},
		"flag":true,
		"plain":{"type":"string"},
		"n":{"type":"integer","x-mcp-header":"N_1"}}}`
	b, reason := paramBindings(json.RawMessage(schema))
	want := []paramBinding{
		{path: []string{"a", "b"}, header: "Deep-Name"},
		{path: []string{"n"}, header: "N_1"},
		{path: []string{"z"}, header: "Zed"},
	}
	if reason != "" || !reflect.DeepEqual(b, want) {
		t.Fatalf("got %v %q", b, reason)
	}
	for _, s := range []string{``, `null`, `5`, `{}`, `{"properties":5}`, `{"properties":{"a":{"type":"string"}}}`} {
		if b, reason := paramBindings(json.RawMessage(s)); b != nil || reason != "" {
			t.Errorf("%q: %v %q", s, b, reason)
		}
	}
}

func TestParamHeaders(t *testing.T) {
	bs := []paramBinding{
		{path: []string{"s"}, header: "S-Name"},
		{path: []string{"i"}, header: "Int"},
		{path: []string{"b"}, header: "Flag"},
		{path: []string{"n"}, header: "Nul"},
		{path: []string{"missing"}, header: "Gone"},
		{path: []string{"o", "deep"}, header: "Deep"},
		{path: []string{"s", "x"}, header: "UnderString"},
		{path: []string{"f"}, header: "Frac"},
		{path: []string{"big"}, header: "Big"},
		{path: []string{"obj"}, header: "Obj"},
		{path: []string{"u"}, header: "Uni"},
	}
	args := `{"s":"hello","i":1e3,"b":false,"n":null,"o":{"deep":10.0},"f":1.5,"big":9007199254740993,"obj":{"a":1},"u":"é"}`
	got := paramHeaders(bs, json.RawMessage(args))
	want := map[string]string{
		"Mcp-Param-S-Name": "hello",
		"Mcp-Param-Int":    "1000",
		"Mcp-Param-Flag":   "false",
		"Mcp-Param-Deep":   "10",
		"Mcp-Param-Uni":    "=?base64?w6k=?=",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	if got := paramHeaders(bs, json.RawMessage(`[1]`)); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	if got := paramHeaders(nil, json.RawMessage(args)); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	if got := paramHeaders(bs, nil); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	if got := paramHeaders(bs, json.RawMessage(`{"s":true,"b":"true","i":"x"}`)); !reflect.DeepEqual(got, map[string]string{"Mcp-Param-S-Name": "true", "Mcp-Param-Flag": "true", "Mcp-Param-Int": "x"}) {
		t.Fatalf("%v", got)
	}
}

func TestParamHeadersHugeExponentIsCheap(t *testing.T) {
	bs := []paramBinding{{path: []string{"a"}, header: "A"}}
	for _, v := range []string{"1e999999", "1e-999999", "-1e9999999999999999999999", "0.000e5", "-0", "-5"} {
		got := paramHeaders(bs, json.RawMessage(`{"a":`+v+`}`))
		want := map[string]string{}
		switch v {
		case "0.000e5", "-0":
			want["Mcp-Param-A"] = "0"
		case "-5":
			want["Mcp-Param-A"] = "-5"
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v", v, got)
		}
	}
}

// A huge exponent is refused before any big number is built: a 64-character literal such as
// 9e999999 would otherwise cost a ~400 KB integer on every call.
func TestPrimitiveTextBoundsTheExponent(t *testing.T) {
	for _, lit := range []string{"9e999999", "1E+401", "1e-401", "-5e999999"} {
		if s, ok := primitiveText(json.RawMessage(lit)); ok {
			t.Errorf("%s gave a header %q", lit, s)
		}
	}
	for lit, want := range map[string]string{"1e3": "1000", "12E+2": "1200", "1500e-1": "150", "-2e0": "-2"} {
		if s, ok := primitiveText(json.RawMessage(lit)); !ok || s != want {
			t.Errorf("%s = %q %v, want %q", lit, s, ok, want)
		}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 10 {
		primitiveText(json.RawMessage("9e999999"))
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Fatalf("10 huge exponents allocated %d bytes", n)
	}
}
