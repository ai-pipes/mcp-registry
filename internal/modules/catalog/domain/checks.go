package domain

import (
	"encoding/json"
	"slices"
	"strings"
)

// ToolText is one part of a tool an agent reads: Field is the contract's name of it.
type ToolText struct{ Field, Text string }

// ToolFinding is one thing the content checks found in a tool. Description is safe to show: it
// names code points and token kinds, never the text.
type ToolFinding struct{ Rule, Severity, Field, Description string }

// ToolChecks is the outcome of the content checks of one tool. High and Warnings count every
// finding; Findings may hold fewer.
type ToolChecks struct {
	Findings       []ToolFinding
	High, Warnings int
}

// Found reports whether the checks found anything.
func (c ToolChecks) Found() bool { return c.High+c.Warnings > 0 }

// Texts is what an agent reads of the tool. A schema gives its keys and strings, decoded (an
// escape like \u202E would hide from the checks in the raw JSON), one per line, in a fixed order.
func (s ToolSnapshot) Texts() []ToolText {
	out := []ToolText{{"name", s.Name}}
	if s.Title != nil {
		out = append(out, ToolText{"title", *s.Title})
	}
	out = append(out, ToolText{"description", s.Description})
	for _, schema := range []struct {
		field string
		raw   json.RawMessage
	}{{"inputSchema", s.InputSchema}, {"outputSchema", s.OutputSchema}} {
		if v, ok := jsonValue(schema.raw); ok && v != nil {
			out = append(out, ToolText{schema.field, strings.Join(jsonStrings(v, nil), "\n")})
		}
	}
	return out
}

// jsonStrings appends every string of v to out, object keys included, keys in order.
func jsonStrings(v any, out []string) []string {
	switch x := v.(type) {
	case string:
		out = append(out, x)
	case []any:
		for _, item := range x {
			out = jsonStrings(item, out)
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			out = jsonStrings(x[k], append(out, k))
		}
	}
	return out
}
