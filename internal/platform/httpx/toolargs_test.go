package httpx_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

func TestJSONKind(t *testing.T) {
	for raw, want := range map[string]string{
		"": "undefined", "  ": "undefined", `"x"`: "string", ` {}`: "object", `[1]`: "array",
		`true`: "boolean", `false`: "boolean", `null`: "null", `1.5`: "number", `-2`: "number",
	} {
		if got := httpx.JSONKind(json.RawMessage(raw)); got != want {
			t.Errorf("JSONKind(%q) = %q, want %q", raw, got, want)
		}
	}
}

// TestToolArgs holds the wording of the meta-tools' input checks (zod 4 behind the reference's
// TypeScript SDK), the cases the gateway's reference differential covers, one by one.
func TestToolArgs(t *testing.T) {
	t.Run("Str", func(t *testing.T) {
		for _, c := range []struct {
			raw    string
			want   string
			ok     bool
			issues []string
		}{
			{`"abc"`, "abc", true, nil},
			{``, "", false, []string{"q: Invalid input: expected string, received undefined"}},
			{`5`, "", false, []string{"q: Invalid input: expected string, received number"}},
			{`null`, "", false, []string{"q: Invalid input: expected string, received null"}},
			{`""`, "", true, []string{"q: Too small: expected string to have >=1 characters"}},
			{`"abcd"`, "abcd", true, []string{"q: Too big: expected string to have <=3 characters"}},
			// Code points, not UTF-16 units: an astral character is one.
			{`"😀😀😀"`, "😀😀😀", true, nil},
			// A lone surrogate escape is one code point (U+FFFD).
			{`"\ud800ab"`, "\uFFFDab", true, nil},
		} {
			var is httpx.ToolArgs
			got, ok := is.Str("q", json.RawMessage(c.raw), 1, 3)
			if got != c.want || ok != c.ok || !slices.Equal([]string(is), c.issues) {
				t.Errorf("Str(%s) = %q %v %q, want %q %v %q", c.raw, got, ok, is, c.want, c.ok, c.issues)
			}
		}
	})
	t.Run("Integer", func(t *testing.T) {
		for _, c := range []struct {
			raw    string
			want   int
			issues []string
		}{
			{`10`, 10, nil},
			{`"10"`, 0, []string{"limit: Invalid input: expected number, received string"}},
			{`2.5`, 2, []string{"limit: Invalid input: expected int, received number"}},
			{`0`, 0, []string{"limit: Too small: expected number to be >=1"}},
			{`26`, 26, []string{"limit: Too big: expected number to be <=25"}},
			{`1e400`, 0, []string{"limit: Invalid input: expected int, received number", "limit: Too big: expected number to be <=25"}},
		} {
			var is httpx.ToolArgs
			got := is.Integer("limit", json.RawMessage(c.raw), 1, 25)
			if (c.raw != `1e400` && got != c.want) || !slices.Equal([]string(is), c.issues) {
				t.Errorf("Integer(%s) = %d %q, want %d %q", c.raw, got, is, c.want, c.issues)
			}
		}
	})
	t.Run("StringList", func(t *testing.T) {
		for _, c := range []struct {
			raw    string
			want   []string
			issues []string
		}{
			{`["a","bb"]`, []string{"a", "bb"}, nil},
			{`"a"`, nil, []string{"servers: Invalid input: expected array, received string"}},
			{`[]`, []string{}, []string{"servers: Too small: expected array to have >=1 items"}},
			{`["a","b","c"]`, []string{"a", "b", "c"}, []string{"servers: Too big: expected array to have <=2 items"}},
			{`[1,"abc"]`, []string{"abc"}, []string{"servers.0: Invalid input: expected string, received number", "servers.1: Too big: expected string to have <=2 characters"}},
		} {
			var is httpx.ToolArgs
			got := is.StringList("servers", json.RawMessage(c.raw), 1, 2, 1, 2)
			if !slices.Equal(got, c.want) || (got == nil) != (c.want == nil) || !slices.Equal([]string(is), c.issues) {
				t.Errorf("StringList(%s) = %q %q, want %q %q", c.raw, got, is, c.want, c.issues)
			}
		}
	})
	t.Run("Record", func(t *testing.T) {
		var is httpx.ToolArgs
		if got := is.Record("arguments", json.RawMessage(` {"a":1} `)); string(got) != `{"a":1}` || len(is) != 0 {
			t.Errorf("Record(object) = %s %q", got, is)
		}
		if got := is.Record("arguments", json.RawMessage(`[1]`)); got != nil || !slices.Equal([]string(is), []string{"arguments: Invalid input: expected record, received array"}) {
			t.Errorf("Record(array) = %s %q", got, is)
		}
	})
	t.Run("Text", func(t *testing.T) {
		is := httpx.ToolArgs{"query: a", "limit: b"}
		if got, want := is.Text("search_tools"), "Input validation error: Invalid arguments for tool search_tools: query: a, limit: b"; got != want {
			t.Errorf("Text = %q, want %q", got, want)
		}
	})
}
