package upstream

import (
	"bytes"
	"encoding/json"
	"math/big"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// paramBinding ties a property, by its path through "properties" keys, to the
// Mcp-Param header its x-mcp-header names.
type paramBinding struct {
	path   []string
	header string
}

// Reason labels of an invalid x-mcp-header.
const (
	reasonEmpty       = "empty"
	reasonNotToken    = "not_token"
	reasonDuplicate   = "duplicate"
	reasonType        = "type"
	reasonUnreachable = "unreachable"
)

// Keywords whose value is a schema or an array of schemas, and keywords whose
// value is an object of schemas: an annotation found through them is unreachable.
var (
	subschemaKeywords = []string{
		"additionalItems", "additionalProperties", "allOf", "anyOf", "contains",
		"contentSchema", "else", "if", "items", "not", "oneOf", "prefixItems",
		"propertyNames", "then", "unevaluatedItems", "unevaluatedProperties",
	}
	subschemaMapKeywords = []string{"$defs", "definitions", "dependencies", "dependentSchemas", "patternProperties"}
)

// paramBindings returns the x-mcp-header bindings of a tool's inputSchema, ordered
// by path, or the reason label of the first invalid annotation (nil bindings). A
// schema without annotations, or one that is no object, has none and is valid.
func paramBindings(inputSchema json.RawMessage) ([]paramBinding, string) {
	var root map[string]any
	if json.Unmarshal(inputSchema, &root) != nil || root == nil {
		return nil, ""
	}
	if misplaced(root, true, true) {
		return nil, reasonUnreachable
	}
	var out []paramBinding
	collect(root, nil, &out)
	seen := map[string]bool{}
	for _, b := range out {
		if b.header == "" {
			return nil, reasonEmpty
		}
		if !isToken(b.header) {
			return nil, reasonNotToken
		}
	}
	// The type rule is judged per property, so walk once more for it.
	if !typesValid(root) {
		return nil, reasonType
	}
	for _, b := range out {
		l := strings.ToLower(b.header)
		if seen[l] {
			return nil, reasonDuplicate
		}
		seen[l] = true
	}
	if len(out) == 0 {
		return nil, ""
	}
	return out, ""
}

// misplaced reports an x-mcp-header on a schema that is not the root's property
// reached through "properties" alone (the root itself is refused too).
func misplaced(schema any, reachable, root bool) bool {
	m, ok := schema.(map[string]any)
	if !ok {
		return false
	}
	if _, has := m["x-mcp-header"]; has && (!reachable || root) {
		return true
	}
	if props, ok := m["properties"].(map[string]any); ok {
		for _, p := range props {
			if misplaced(p, reachable, false) {
				return true
			}
		}
	}
	for _, kw := range subschemaKeywords {
		switch v := m[kw].(type) {
		case map[string]any:
			if misplaced(v, false, false) {
				return true
			}
		case []any:
			for _, s := range v {
				if misplaced(s, false, false) {
					return true
				}
			}
		}
	}
	for _, kw := range subschemaMapKeywords {
		if subs, ok := m[kw].(map[string]any); ok {
			for _, s := range subs {
				if misplaced(s, false, false) {
					return true
				}
			}
		}
	}
	return false
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// collect gathers the annotations under "properties" keys, in key order. A header
// that is not a string is recorded as the empty or an invalid one so that the
// caller judges it.
func collect(schema map[string]any, prefix []string, out *[]paramBinding) {
	props, _ := schema["properties"].(map[string]any)
	for _, name := range sortedKeys(props) {
		p, ok := props[name].(map[string]any)
		if !ok {
			continue
		}
		path := append(slices.Clone(prefix), name)
		if h, has := p["x-mcp-header"]; has {
			s, isString := h.(string)
			if !isString {
				s = "\x00" // not a string: not a token
			}
			*out = append(*out, paramBinding{path: path, header: s})
		}
		collect(p, path, out)
	}
}

// typesValid reports whether every annotated property is a plain string, integer
// or boolean (no `number`, no type list, no object or array, no missing type).
func typesValid(schema map[string]any) bool {
	props, _ := schema["properties"].(map[string]any)
	for _, name := range sortedKeys(props) {
		p, ok := props[name].(map[string]any)
		if !ok {
			continue
		}
		if _, has := p["x-mcp-header"]; has {
			t, _ := p["type"].(string)
			if t != "string" && t != "integer" && t != "boolean" {
				return false
			}
		}
		if !typesValid(p) {
			return false
		}
	}
	return true
}

// isToken reports whether s is an RFC 9110 token (1*tchar).
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// maxSafeInteger is 2^53-1, the bound of integers a JSON number carries faithfully.
const maxSafeInteger = 1<<53 - 1

// paramHeaders builds the Mcp-Param-<header> map for a call: a string as is, an
// integral number as decimal (1e3 -> 1000), a boolean as true/false, each encoded;
// a null, absent, fractional, out-of-range or non-primitive value gives no header.
// The header name is kept as written in the schema.
func paramHeaders(bindings []paramBinding, arguments json.RawMessage) map[string]string {
	out := map[string]string{}
	var args map[string]json.RawMessage
	if len(bindings) == 0 || json.Unmarshal(arguments, &args) != nil {
		return out
	}
	for _, b := range bindings {
		raw, ok := lookup(args, b.path)
		if !ok {
			continue
		}
		if s, ok := primitiveText(raw); ok {
			out["Mcp-Param-"+b.header] = encodeHeaderValue(s)
		}
	}
	return out
}

func lookup(obj map[string]json.RawMessage, path []string) (json.RawMessage, bool) {
	cur, ok := obj[path[0]]
	for _, p := range path[1:] {
		if !ok {
			return nil, false
		}
		var next map[string]json.RawMessage
		if json.Unmarshal(cur, &next) != nil {
			return nil, false
		}
		cur, ok = next[p]
	}
	return cur, ok
}

// maxExponent bounds the exponent of a number literal before it is built: 9e999999 fits in 64
// characters and would make a ~400 KB integer on every call. No integer above 2^53 is sent anyway.
const maxExponent = 400

func hugeExponent(raw []byte) bool {
	i := bytes.IndexAny(raw, "eE")
	if i < 0 {
		return false
	}
	exp, err := strconv.Atoi(string(raw[i+1:]))
	return err != nil || exp > maxExponent || exp < -maxExponent
}

func primitiveText(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", false
	}
	switch raw[0] {
	case '"':
		var s string
		return s, json.Unmarshal(raw, &s) == nil
	case 't', 'f':
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return "", false
		}
		if b {
			return "true", true
		}
		return "false", true
	case 'n', '{', '[':
		return "", false
	}
	if len(raw) > 64 || hugeExponent(raw) {
		return "", false
	}
	r, ok := new(big.Rat).SetString(string(raw))
	if !ok || !r.IsInt() || r.Num().CmpAbs(big.NewInt(maxSafeInteger)) > 0 {
		return "", false
	}
	return r.Num().String(), true
}
