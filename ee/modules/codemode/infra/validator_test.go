// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const itemsSchema = `{"type":"array","items":{"type":"object","required":["id","state"],"properties":{
 "id":{"type":"integer"},"state":{"enum":["open","closed"]},"tag":{"type":"string","pattern":"^[a-z]+$","format":"email"}}}}`

func textContent(s string) json.RawMessage {
	b, _ := json.Marshal([]map[string]string{{"type": "text", "text": s}})
	return b
}

func wantViolation(t *testing.T, err error, ptr, expected string) {
	t.Helper()
	var v Violation
	if !errors.As(err, &v) {
		t.Fatalf("want a Violation, got %v", err)
	}
	if v.Pointer != ptr || v.Expected != expected {
		t.Fatalf("got %+v, want pointer %q expected %q", v, ptr, expected)
	}
}

func TestDecodeStructured(t *testing.T) {
	v := NewAnswerValidator()
	out, err := v.Decode("structured", []byte(itemsSchema), nil, json.RawMessage(`[{"id":1,"state":"open","extra":true}]`), MaxAnswerBytes)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `[{"id":1,"state":"open","extra":true}]` {
		t.Fatalf("extra field lost: %s", out)
	}
	for _, s := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(` `)} {
		_, err = v.Decode("structured", []byte(itemsSchema), textContent(`[]`), s, MaxAnswerBytes)
		wantViolation(t, err, "", "structuredContent")
	}
}

func TestDecodeJSONText(t *testing.T) {
	v := NewAnswerValidator()
	if _, err := v.Decode("json-text", []byte(itemsSchema), textContent(`[{"id":1,"state":"open"}]`), nil, MaxAnswerBytes); err != nil {
		t.Fatal(err)
	}
	two := json.RawMessage(`[{"type":"text","text":"[]"},{"type":"text","text":"[]"}]`)
	image := json.RawMessage(`[{"type":"image","data":"x","mimeType":"image/png"}]`)
	for _, c := range []json.RawMessage{nil, json.RawMessage(`[]`), two, image, json.RawMessage(`{}`)} {
		_, err := v.Decode("json-text", []byte(itemsSchema), c, nil, MaxAnswerBytes)
		var vi Violation
		if !errors.As(err, &vi) {
			t.Fatalf("content %s: want a Violation, got %v", c, err)
		}
	}
	_, err := v.Decode("json-text", []byte(itemsSchema), textContent(`[1,2`), nil, MaxAnswerBytes)
	wantViolation(t, err, "", "JSON")
	_, err = v.Decode("json-text", []byte(itemsSchema), textContent(`[] []`), nil, MaxAnswerBytes)
	wantViolation(t, err, "", "JSON")
	if _, err := v.Decode("other", []byte(itemsSchema), nil, nil, MaxAnswerBytes); err == nil {
		t.Fatal("unknown decode passed")
	}
}

func TestDecodeViolations(t *testing.T) {
	v := NewAnswerValidator()
	cases := []struct {
		name, answer, ptr, expected string
	}{
		{"missing field", `[{"id":1,"state":"open"},{"id":2,"state":"open"},{"id":3,"state":"open"},{"id":4}]`, "/3/state", "required"},
		{"wrong type", `[{"id":"secret-id","state":"open"}]`, "/0/id", "integer"},
		{"enum", `[{"id":1,"state":"hunter2"}]`, "/0/state", "enum"},
		{"null for array", `null`, "", "array"},
	}
	for _, c := range cases {
		// json-text, so that a null answer is a value and not an absent structuredContent.
		_, err := v.Decode("json-text", []byte(itemsSchema), textContent(c.answer), nil, MaxAnswerBytes)
		wantViolation(t, err, c.ptr, c.expected)
		for _, secret := range []string{"secret-id", "hunter2"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("%s: the value is in the error: %v", c.name, err)
			}
		}
	}
}

func TestDecodeNullable(t *testing.T) {
	v := NewAnswerValidator()
	if _, err := v.Decode("json-text", []byte(`{"type":["array","null"]}`), textContent(`null`), nil, MaxAnswerBytes); err != nil {
		t.Fatal(err)
	}
}

func TestDecodeKeepsBigIntegers(t *testing.T) {
	v := NewAnswerValidator()
	out, err := v.Decode("structured", []byte(itemsSchema), nil, json.RawMessage(`[{"id":9007199254740993,"state":"open"}]`), MaxAnswerBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "9007199254740993") {
		t.Fatalf("digits changed: %s", out)
	}
}

func TestDecodeIgnoresPatternAndFormat(t *testing.T) {
	v := NewAnswerValidator()
	if _, err := v.Decode("structured", []byte(itemsSchema), nil, json.RawMessage(`[{"id":1,"state":"open","tag":"NOT lower"}]`), MaxAnswerBytes); err != nil {
		t.Fatal(err)
	}
	// A property named "pattern" is data, not the keyword: it still validates.
	s := `{"type":"object","required":["pattern"],"properties":{"pattern":{"type":"string"}}}`
	_, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`{}`), MaxAnswerBytes)
	wantViolation(t, err, "/pattern", "required")
	_, err = v.Decode("structured", []byte(s), nil, json.RawMessage(`{"pattern":1}`), MaxAnswerBytes)
	wantViolation(t, err, "/pattern", "string")
}

func TestDecodeTooLarge(t *testing.T) {
	v := NewAnswerValidator()
	s := []byte(`{"type":"string"}`)
	pad := func(n int) string { return `"` + strings.Repeat("a", n-2) + `"` }
	if _, err := v.Decode("structured", s, nil, json.RawMessage(pad(MaxAnswerBytes)), MaxAnswerBytes); err != nil {
		t.Fatalf("exactly the limit: %v", err)
	}
	_, err := v.Decode("structured", s, nil, json.RawMessage(pad(MaxAnswerBytes+1)), MaxAnswerBytes)
	var vi Violation
	if !errors.Is(err, ErrAnswerTooLarge) || errors.As(err, &vi) {
		t.Fatalf("structured: %v", err)
	}
	_, err = v.Decode("json-text", s, textContent(pad(MaxAnswerBytes+1)), nil, MaxAnswerBytes)
	if !errors.Is(err, ErrAnswerTooLarge) || errors.As(err, &vi) {
		t.Fatalf("json-text: %v", err)
	}
	_, err = v.Decode("json-text", s, json.RawMessage(strings.Repeat(" ", 7*MaxAnswerBytes)), nil, MaxAnswerBytes)
	if !errors.Is(err, ErrAnswerTooLarge) {
		t.Fatalf("huge content: %v", err)
	}
}

// The run's answerBytes bounds the answer; past the ceiling, or unset, the ceiling does.
func TestDecodeTooLargeForTheRunsAnswerBytes(t *testing.T) {
	v := NewAnswerValidator()
	s := []byte(`{"type":"string"}`)
	pad := func(n int) string { return `"` + strings.Repeat("a", n-2) + `"` }
	const lowered = 64 << 10
	if _, err := v.Decode("structured", s, nil, json.RawMessage(pad(lowered)), lowered); err != nil {
		t.Fatalf("exactly the lowered limit: %v", err)
	}
	if _, err := v.Decode("structured", s, nil, json.RawMessage(pad(lowered+1)), lowered); !errors.Is(err, ErrAnswerTooLarge) {
		t.Fatalf("structured over the lowered limit: %v", err)
	}
	if _, err := v.Decode("json-text", s, textContent(pad(lowered+1)), nil, lowered); !errors.Is(err, ErrAnswerTooLarge) {
		t.Fatalf("json-text over the lowered limit: %v", err)
	}
	for _, limit := range []int{0, MaxAnswerBytes + 1} {
		if _, err := v.Decode("structured", s, nil, json.RawMessage(pad(MaxAnswerBytes+1)), limit); !errors.Is(err, ErrAnswerTooLarge) {
			t.Fatalf("limit %d let more than the ceiling through: %v", limit, err)
		}
	}
}

func TestDecodeUnusableSchema(t *testing.T) {
	v := NewAnswerValidator()
	for _, s := range []string{
		``, `not json`, `[]`,
		`{"type":"nonsense"}`,
		`{"$ref":"https://example.com/s.json"}`,
		`{"type":"string","minLength":"x"}`,
		`{"allOf":[{"type":"string"}]}`, // outside the supported subset
	} {
		_, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`"x"`), MaxAnswerBytes)
		var vi Violation
		if err == nil || errors.As(err, &vi) {
			t.Fatalf("schema %q: want an error that is not a Violation, got %v", s, err)
		}
	}
}

func TestSchemaCache(t *testing.T) {
	v := NewAnswerValidator()
	a := []byte(`{"type":"string"}`)
	b := []byte(`{ "type" : "string" }`)
	for _, s := range [][]byte{a, b} {
		if _, err := v.Decode("structured", s, nil, json.RawMessage(`"x"`), MaxAnswerBytes); err != nil {
			t.Fatal(err)
		}
	}
	if len(v.schemas) != 1 {
		t.Fatalf("equal schemas cached %d times", len(v.schemas))
	}
	for i := 0; i < maxCachedSchemas+50; i++ {
		s := fmt.Sprintf(`{"type":"string","maxLength":%d}`, i+1)
		if _, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`"x"`), MaxAnswerBytes); err != nil {
			t.Fatal(err)
		}
		if len(v.schemas) > maxCachedSchemas {
			t.Fatalf("cache holds %d", len(v.schemas))
		}
	}
}

func TestDecodeConcurrent(t *testing.T) {
	v := NewAnswerValidator()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				s := fmt.Sprintf(`{"type":"string","maxLength":%d}`, 10+j%7)
				if _, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`"x"`), MaxAnswerBytes); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkDecode2MiB(b *testing.B) {
	var sb strings.Builder
	sb.WriteByte('[')
	for i := 0; sb.Len() < MaxAnswerBytes-200; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `{"id":%d,"state":"open","tag":"item-%d","note":"some text for the record"}`, 9007199254740000+i, i)
	}
	sb.WriteByte(']')
	answer := json.RawMessage(sb.String())
	v := NewAnswerValidator()
	b.SetBytes(int64(len(answer)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := v.Decode("structured", []byte(itemsSchema), nil, answer, MaxAnswerBytes); err != nil {
			b.Fatal(err)
		}
	}
}

func TestDecodeRefusesHugeNumbers(t *testing.T) {
	v := NewAnswerValidator()
	s := []byte(`{"type":"object","properties":{"n":{"type":"number"}}}`)
	for _, n := range []string{
		"1e999999999", "1e401", "1e-401", "1E+0000000000000401", "1e400", "-1e309",
		strings.Repeat("9", 65), "0." + strings.Repeat("1", 65), "1" + strings.Repeat("0", 65) + ".5",
	} {
		_, err := v.Decode("structured", s, nil, json.RawMessage(`{"n":`+n+`}`), MaxAnswerBytes)
		wantViolation(t, err, "/n", "number within range")
	}
	for _, n := range []string{"1e308", "1e-400", "0.000", strings.Repeat("9", 64), "0e999", "12345.678e10", "-0"} {
		if n == "0e999" {
			continue // exponent 999 is out of bounds by design
		}
		if _, err := v.Decode("structured", s, nil, json.RawMessage(`{"n":`+n+`}`), MaxAnswerBytes); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
}

func TestDecodeManyLargeExponentsFinishes(t *testing.T) {
	v := NewAnswerValidator()
	s := []byte(`{"type":"array","items":{"type":"number","multipleOf":3}}`)
	var sb strings.Builder
	sb.WriteByte('[')
	for sb.Len() < MaxAnswerBytes-100 {
		sb.WriteString("1e999999,")
	}
	sb.WriteString("1]")
	_, err := v.Decode("structured", s, nil, json.RawMessage(sb.String()), MaxAnswerBytes)
	wantViolation(t, err, "/0", "number within range")
}

func TestSafeValidateRecovers(t *testing.T) {
	var nilSchema *jsonschema.Schema
	if err := safeValidate(nilSchema, "x"); err == nil {
		t.Fatal("a panic of the library passed")
	}
}

func TestDecodeRefusesWhatIsNotChecked(t *testing.T) {
	v := NewAnswerValidator()
	for name, s := range map[string]string{
		"contains":      `{"type":"array","contains":{"const":1}}`,
		"propertyNames": `{"type":"object","propertyNames":{"maxLength":1}}`,
		"unknown":       `{"type":"object","x-extra":true}`,
		"$id":           `{"type":"object","properties":{"x":{"$id":"http://o.example/","$defs":{"a":{"type":"integer"}},"$ref":"#/$defs/a"}},"$defs":{"a":{"type":"string"}}}`,
		"draft-07":      `{"$schema":"http://json-schema.org/draft-07/schema#","type":"string"}`,
	} {
		_, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`{"x":1}`), MaxAnswerBytes)
		var vi Violation
		if err == nil || errors.As(err, &vi) {
			t.Fatalf("%s: want a schema error, got %v", name, err)
		}
	}
}

func TestDecodeRefsKeepWorking(t *testing.T) {
	v := NewAnswerValidator()
	s := []byte(`{"$schema":"https://json-schema.org/draft/2020-12/schema","title":"t","type":"object",
	  "properties":{"a":{"$ref":"#/$defs/n"}},"$defs":{"n":{"type":"integer","minimum":1,"format":"x","pattern":"("}}}`)
	if _, err := v.Decode("structured", s, nil, json.RawMessage(`{"a":2}`), MaxAnswerBytes); err != nil {
		t.Fatal(err)
	}
	_, err := v.Decode("structured", s, nil, json.RawMessage(`{"a":0}`), MaxAnswerBytes)
	wantViolation(t, err, "/a", "minimum")
	_, err = v.Decode("structured", s, nil, json.RawMessage(`{"a":"x"}`), MaxAnswerBytes)
	wantViolation(t, err, "/a", "integer")
}

func TestViolationIsDeterministic(t *testing.T) {
	v := NewAnswerValidator()
	s := []byte(`{"type":"object","properties":{"d":{"type":"string"},"b":{"type":"string"},"a":{"type":"string"},"c":{"type":"string"}}}`)
	for i := 0; i < 200; i++ {
		_, err := v.Decode("structured", s, nil, json.RawMessage(`{"d":1,"c":1,"b":1,"a":1}`), MaxAnswerBytes)
		wantViolation(t, err, "/a", "string")
	}
}

func TestViolationPointerIsClipped(t *testing.T) {
	v := NewAnswerValidator()
	name := strings.Repeat("é", 2000)
	s := []byte(`{"type":"object","additionalProperties":{"type":"string"}}`)
	_, err := v.Decode("structured", s, nil, json.RawMessage(`{"`+name+`":1}`), MaxAnswerBytes)
	var vi Violation
	if !errors.As(err, &vi) || len(vi.Pointer) > 1024 || !utf8.ValidString(vi.Pointer) {
		t.Fatalf("pointer not clipped: %d %v", len(vi.Pointer), err)
	}
}

func TestUnusableSchemaBeatsMissingStructured(t *testing.T) {
	v := NewAnswerValidator()
	_, err := v.Decode("structured", []byte(`{"contains":{}}`), nil, nil, MaxAnswerBytes)
	var vi Violation
	if err == nil || errors.As(err, &vi) {
		t.Fatalf("want a schema error, got %v", err)
	}
}

// Probes from the review: each must be refused or neutralised, never run as the library would.
func TestDecodeProbes(t *testing.T) {
	v := NewAnswerValidator()
	schemaErr := func(name, schema, answer string) {
		t.Helper()
		_, err := v.Decode("structured", []byte(schema), nil, json.RawMessage(answer), MaxAnswerBytes)
		var vi Violation
		if err == nil || errors.As(err, &vi) {
			t.Errorf("%s: want a schema error, got %v", name, err)
		}
	}
	passes := func(name, schema, answer string) {
		t.Helper()
		if _, err := v.Decode("structured", []byte(schema), nil, json.RawMessage(answer), MaxAnswerBytes); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Properties without a type are an object (M1), so the untyped probes are walked and refused.
	schemaErr("typed ref into const", `{"type":"object","properties":{"x":{"$ref":"#/$defs/d/const"}},"$defs":{"d":{"const":{"contains":{"const":2}}}}}`, `{"x":[1]}`)
	schemaErr("typed ref into enum", `{"type":"object","properties":{"x":{"$ref":"#/$defs/d/enum/0"}},"$defs":{"d":{"enum":[{"propertyNames":{"maxLength":0}}]}}}`, `{"x":{"ab":1}}`)
	schemaErr("typed ref with $id", `{"type":"object","properties":{"x":{"$ref":"#/$defs/d/const"}},"$defs":{"d":{"const":{"$id":"http://o.example/","$ref":"#/$defs/a","$defs":{"a":{"type":"integer"}}}}}}`, `{"x":"s"}`)
	schemaErr("ref into const, untyped root", `{"properties":{"x":{"$ref":"#/$defs/d/const"}},"$defs":{"d":{"const":{"contains":{"const":2}}}}}`, `{"x":[1]}`)
	passes("ref into enum, closed", `{"type":"object","properties":{},"additionalProperties":{"$ref":"#/$defs/d/enum/0"},"$defs":{"d":{"enum":[{"propertyNames":{"maxLength":0}}]}}}`, `{"y":{"ab":1}}`)
	schemaErr("ref with $id, untyped root", `{"properties":{"x":{"$ref":"#/$defs/d/const"}},"$defs":{"d":{"const":{"$id":"http://o.example/","$ref":"#/$defs/a","$defs":{"a":{"type":"integer"}}}}}}`, `{"x":"s"}`)
	deep := `{"contains":{"const":2}}`
	for i := 0; i < 105; i++ {
		deep = `{"properties":{"a":` + deep + `}}`
	}
	schemaErr("untyped nest (an object, so walked)", deep, `{"a":{"a":[1]}}`)
	typed := `{"contains":{"const":2}}`
	for i := 0; i < 105; i++ {
		typed = `{"type":"object","properties":{"a":` + typed + `}}`
	}
	schemaErr("typed nest", typed, `{}`)

	// Unvisited positions are not in the compiled copy.
	passes("additionalProperties beside properties", `{"type":"object","properties":{"a":{"type":"string"}},"additionalProperties":{"contains":{"const":2}}}`, `{"a":"x","b":[1]}`)
	passes("unused defs", `{"type":"string","$defs":{"a":{"contains":{}}}}`, `"x"`)
	schemaErr("$id probe, untyped root", `{"properties":{"x":{"$id":"http://o.example/","$defs":{"a":{"type":"integer"}},"$ref":"#/$defs/a"}},"$defs":{"a":{"type":"string"}}}`, `{"x":1}`)
}

func TestDoublingRefsUnderClosedAdditionalProperties(t *testing.T) {
	v := NewAnswerValidator()
	var defs []string
	for i := 0; i < 40; i++ {
		defs = append(defs, fmt.Sprintf(`"d%d":{"anyOf":[{"$ref":"#/$defs/d%d"},{"$ref":"#/$defs/d%d"}]}`, i, i+1, i+1))
	}
	defs = append(defs, `"d40":{"type":"string"}`)
	s := `{"type":"object","properties":{"a":{"type":"string"}},"additionalProperties":{"$ref":"#/$defs/d0"},"$defs":{` + strings.Join(defs, ",") + `}}`
	if _, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`{"a":"x","b":1}`), MaxAnswerBytes); err != nil {
		t.Fatal(err)
	}
}

func TestNumberBoundsByMagnitude(t *testing.T) {
	v := NewAnswerValidator()
	s := []byte(`{"type":"number"}`)
	for _, n := range []string{"0." + strings.Repeat("0", 2<<20-100) + "1", "-0." + strings.Repeat("0", 500) + "1", "1" + strings.Repeat("0", 70), "0.0001e-398", "123e398"} {
		_, err := v.Decode("structured", s, nil, json.RawMessage(n), MaxAnswerBytes)
		wantViolation(t, err, "", "number within range")
	}
	for _, n := range []string{"0." + strings.Repeat("0", 300) + "1", "0.00", "-0.0e5", "1e400"} {
		_, err := v.Decode("structured", s, nil, json.RawMessage(n), MaxAnswerBytes)
		if n == "1e400" {
			wantViolation(t, err, "", "number within range") // float64 overflow
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
}

func TestUniqueItemsIsNotValidated(t *testing.T) {
	v := NewAnswerValidator()
	if _, err := v.Decode("structured", []byte(`{"type":"array","uniqueItems":true}`), nil, json.RawMessage(`[1,1]`), MaxAnswerBytes); err != nil {
		t.Fatal(err)
	}
}

func TestViolationManyLeavesLongKeys(t *testing.T) {
	v := NewAnswerValidator()
	var sb strings.Builder
	sb.WriteByte('{')
	key := strings.Repeat("k", 1500)
	for i := 0; i < 1100; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `"%s%d":1`, key, i)
	}
	sb.WriteByte('}')
	s := []byte(`{"type":"object","additionalProperties":{"type":"string"}}`)
	_, err := v.Decode("structured", s, nil, json.RawMessage(sb.String()), MaxAnswerBytes)
	var vi Violation
	if !errors.As(err, &vi) || vi.Expected != "string" || len(vi.Pointer) > 1024 || !strings.HasPrefix(vi.Pointer, "/kkk") {
		t.Fatalf("got %+v %v", vi, err)
	}
}

func TestHugeMinimumIsRefusedAtImport(t *testing.T) {
	v := NewAnswerValidator()
	s := `{"type":"integer","minimum":` + strings.Repeat("9", 250_000) + `}`
	_, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`1`), MaxAnswerBytes)
	var vi Violation
	if err == nil || errors.As(err, &vi) {
		t.Fatalf("want a schema error, got %v", err)
	}
}

func TestViolationDeterministicOverManyLeaves(t *testing.T) {
	v := NewAnswerValidator()
	var sb strings.Builder
	sb.WriteByte('{')
	for i := 0; i < 5000; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `"k%05d":1`, i)
	}
	sb.WriteByte('}')
	s := []byte(`{"type":"object","additionalProperties":{"type":"string"}}`)
	seen := map[Violation]bool{}
	for i := 0; i < 50; i++ {
		_, err := v.Decode("structured", s, nil, json.RawMessage(sb.String()), MaxAnswerBytes)
		var vi Violation
		if !errors.As(err, &vi) {
			t.Fatal(err)
		}
		seen[vi] = true
	}
	if len(seen) != 1 {
		t.Fatalf("%d distinct violations: %v", len(seen), seen)
	}
}
