// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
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
	out, err := v.Decode("structured", []byte(itemsSchema), nil, json.RawMessage(`[{"id":1,"state":"open","extra":true}]`))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `[{"id":1,"state":"open","extra":true}]` {
		t.Fatalf("extra field lost: %s", out)
	}
	for _, s := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(` `)} {
		_, err = v.Decode("structured", []byte(itemsSchema), textContent(`[]`), s)
		wantViolation(t, err, "", "structuredContent")
	}
}

func TestDecodeJSONText(t *testing.T) {
	v := NewAnswerValidator()
	if _, err := v.Decode("json-text", []byte(itemsSchema), textContent(`[{"id":1,"state":"open"}]`), nil); err != nil {
		t.Fatal(err)
	}
	two := json.RawMessage(`[{"type":"text","text":"[]"},{"type":"text","text":"[]"}]`)
	image := json.RawMessage(`[{"type":"image","data":"x","mimeType":"image/png"}]`)
	for _, c := range []json.RawMessage{nil, json.RawMessage(`[]`), two, image, json.RawMessage(`{}`)} {
		_, err := v.Decode("json-text", []byte(itemsSchema), c, nil)
		var vi Violation
		if !errors.As(err, &vi) {
			t.Fatalf("content %s: want a Violation, got %v", c, err)
		}
	}
	_, err := v.Decode("json-text", []byte(itemsSchema), textContent(`[1,2`), nil)
	wantViolation(t, err, "", "JSON")
	_, err = v.Decode("json-text", []byte(itemsSchema), textContent(`[] []`), nil)
	wantViolation(t, err, "", "JSON")
	if _, err := v.Decode("other", []byte(itemsSchema), nil, nil); err == nil {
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
		_, err := v.Decode("json-text", []byte(itemsSchema), textContent(c.answer), nil)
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
	if _, err := v.Decode("json-text", []byte(`{"type":["array","null"]}`), textContent(`null`), nil); err != nil {
		t.Fatal(err)
	}
}

func TestDecodeKeepsBigIntegers(t *testing.T) {
	v := NewAnswerValidator()
	out, err := v.Decode("structured", []byte(itemsSchema), nil, json.RawMessage(`[{"id":9007199254740993,"state":"open"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "9007199254740993") {
		t.Fatalf("digits changed: %s", out)
	}
}

func TestDecodeIgnoresPatternAndFormat(t *testing.T) {
	v := NewAnswerValidator()
	if _, err := v.Decode("structured", []byte(itemsSchema), nil, json.RawMessage(`[{"id":1,"state":"open","tag":"NOT lower"}]`)); err != nil {
		t.Fatal(err)
	}
	// A property named "pattern" is data, not the keyword: it still validates.
	s := `{"type":"object","required":["pattern"],"properties":{"pattern":{"type":"string"}}}`
	_, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`{}`))
	wantViolation(t, err, "/pattern", "required")
	_, err = v.Decode("structured", []byte(s), nil, json.RawMessage(`{"pattern":1}`))
	wantViolation(t, err, "/pattern", "string")
}

func TestDecodeTooLarge(t *testing.T) {
	v := NewAnswerValidator()
	s := []byte(`{"type":"string"}`)
	pad := func(n int) string { return `"` + strings.Repeat("a", n-2) + `"` }
	if _, err := v.Decode("structured", s, nil, json.RawMessage(pad(MaxAnswerBytes))); err != nil {
		t.Fatalf("exactly the limit: %v", err)
	}
	_, err := v.Decode("structured", s, nil, json.RawMessage(pad(MaxAnswerBytes+1)))
	var vi Violation
	if !errors.Is(err, ErrAnswerTooLarge) || errors.As(err, &vi) {
		t.Fatalf("structured: %v", err)
	}
	_, err = v.Decode("json-text", s, textContent(pad(MaxAnswerBytes+1)), nil)
	if !errors.Is(err, ErrAnswerTooLarge) || errors.As(err, &vi) {
		t.Fatalf("json-text: %v", err)
	}
	_, err = v.Decode("json-text", s, json.RawMessage(strings.Repeat(" ", 7*MaxAnswerBytes)), nil)
	if !errors.Is(err, ErrAnswerTooLarge) {
		t.Fatalf("huge content: %v", err)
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
		_, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`"x"`))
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
		if _, err := v.Decode("structured", s, nil, json.RawMessage(`"x"`)); err != nil {
			t.Fatal(err)
		}
	}
	if len(v.schemas) != 1 {
		t.Fatalf("equal schemas cached %d times", len(v.schemas))
	}
	for i := 0; i < maxCachedSchemas+50; i++ {
		s := fmt.Sprintf(`{"type":"string","maxLength":%d}`, i+1)
		if _, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`"x"`)); err != nil {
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
				if _, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`"x"`)); err != nil {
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
		if _, err := v.Decode("structured", []byte(itemsSchema), nil, answer); err != nil {
			b.Fatal(err)
		}
	}
}
