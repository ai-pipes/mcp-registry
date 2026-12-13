package httpx_test

import (
	"encoding/json"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

func TestMarshalJSIsJavaScriptsJSONStringify(t *testing.T) {
	got, err := httpx.MarshalJS(map[string]any{"a": "<b> & \u2028\u2029", "r": json.RawMessage(` { "x" : 1 } `)})
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\"a\":\"<b> & \u2028\u2029\",\"r\":{\"x\":1}}"; string(got) != want {
		t.Fatalf("MarshalJS = %s, want %s", got, want)
	}
	if _, err := httpx.MarshalJS(func() {}); err == nil {
		t.Fatal("a function encodes")
	}
}

func TestRawLineSeparators(t *testing.T) {
	for in, want := range map[string]string{
		`"plain"`:            `"plain"`,
		`"a\u2028b\u2029c"`:  "\"a\u2028b\u2029c\"",
		`"back\\u2028slash"`: `"back\\u2028slash"`,
		`"\u2027 \u202"`:     `"\u2027 \u202"`,
		`"end\`:              `"end\`,
	} {
		if got := string(httpx.RawLineSeparators([]byte(in))); got != want {
			t.Errorf("RawLineSeparators(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestStructuredIsOneTextBlockAndTheSameStructuredContent(t *testing.T) {
	got, err := httpx.Structured(struct {
		Name string `json:"name"`
	}{"<\u2028>"})
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"content\":[{\"type\":\"text\",\"text\":\"{\\\"name\\\":\\\"<\u2028>\\\"}\"}],\"structuredContent\":{\"name\":\"<\u2028>\"}}"
	if string(got) != want {
		t.Fatalf("Structured = %s\nwant %s", got, want)
	}
	if _, err := httpx.Structured(func() {}); err == nil {
		t.Fatal("a function encodes")
	}
}

func TestFailureIsAnIsErrorResultWithOneTextBlock(t *testing.T) {
	got := string(httpx.Failure("Bad <input> & \u2028 \"q\""))
	want := "{\"content\":[{\"type\":\"text\",\"text\":\"Bad <input> & \u2028 \\\"q\\\"\"}],\"isError\":true}"
	if got != want {
		t.Fatalf("Failure = %s\nwant %s", got, want)
	}
}
