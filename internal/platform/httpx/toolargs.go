package httpx

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The input checks of MCP tools, with the wording of the reference's validation (zod 4 behind the
// TypeScript SDK): each problem is "<dotted path>: <message>", several are joined with ", " in the
// order the tool checks its keys, unknown keys are ignored. The answer to a refused input is an
// isError result (Failure) of Text.

// ToolArgs collects the problems of one tool input.
type ToolArgs []string

func (a *ToolArgs) add(path, msg string) { *a = append(*a, path+": "+msg) }

// JSONKind is the type zod names for a JSON value ("undefined" for an absent one).
func JSONKind(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "undefined"
	}
	switch raw[0] {
	case '"':
		return "string"
	case '{':
		return "object"
	case '[':
		return "array"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}

// InvalidType is zod's message for a value of the wrong type.
func InvalidType(expected, received string) string {
	return "Invalid input: expected " + expected + ", received " + received
}

// Str is z.string().min(lo).max(hi); ok is false when the value is not a string. Lengths are code
// points, as zod 4.6.7 measures them ($ZodCheckMaxLength: util.codePointLength, not String.length):
// an astral character is one. A lone surrogate escape is decoded as U+FFFD, one code point, as
// the lone surrogate JSON.parse keeps is one for zod.
func (a *ToolArgs) Str(path string, raw json.RawMessage, lo, hi int) (string, bool) {
	if k := JSONKind(raw); k != "string" {
		a.add(path, InvalidType("string", k))
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		a.add(path, InvalidType("string", "string"))
		return "", false
	}
	n := utf8.RuneCountInString(s)
	if n < lo {
		a.add(path, "Too small: expected string to have >="+strconv.Itoa(lo)+" characters")
	}
	if n > hi {
		a.add(path, "Too big: expected string to have <="+strconv.Itoa(hi)+" characters")
	}
	return s, true
}

// Integer is z.number().int().min(lo).max(hi).
func (a *ToolArgs) Integer(path string, raw json.RawMessage, lo, hi int) int {
	if k := JSONKind(raw); k != "number" {
		a.add(path, InvalidType("number", k))
		return 0
	}
	f, err := strconv.ParseFloat(string(bytes.TrimSpace(raw)), 64)
	if err != nil || f != math.Trunc(f) || math.IsInf(f, 0) {
		a.add(path, InvalidType("int", "number"))
	}
	if f < float64(lo) {
		a.add(path, "Too small: expected number to be >="+strconv.Itoa(lo))
	}
	if f > float64(hi) {
		a.add(path, "Too big: expected number to be <="+strconv.Itoa(hi))
	}
	return int(f)
}

// StringList is z.array(z.string().min(itemLo).max(itemHi)).min(lo).max(hi).
func (a *ToolArgs) StringList(path string, raw json.RawMessage, lo, hi, itemLo, itemHi int) []string {
	if k := JSONKind(raw); k != "array" {
		a.add(path, InvalidType("array", k))
		return nil
	}
	var items []json.RawMessage
	_ = json.Unmarshal(raw, &items) // valid JSON array
	out := make([]string, 0, len(items))
	for i, it := range items {
		if s, ok := a.Str(path+"."+strconv.Itoa(i), it, itemLo, itemHi); ok {
			out = append(out, s)
		}
	}
	if len(items) < lo {
		a.add(path, "Too small: expected array to have >="+strconv.Itoa(lo)+" items")
	}
	if len(items) > hi {
		a.add(path, "Too big: expected array to have <="+strconv.Itoa(hi)+" items")
	}
	return out
}

// Record is z.record(z.string(), z.unknown()): the raw object as given.
func (a *ToolArgs) Record(path string, raw json.RawMessage) json.RawMessage {
	if k := JSONKind(raw); k != "object" {
		a.add(path, InvalidType("record", k))
		return nil
	}
	return bytes.TrimSpace(raw)
}

// Text is the refusal of the input of tool: "Input validation error: Invalid arguments for tool
// <tool>: <problems>".
func (a ToolArgs) Text(tool string) string {
	return "Input validation error: Invalid arguments for tool " + tool + ": " + strings.Join(a, ", ")
}
