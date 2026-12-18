// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

// Kind is the shape of a Type, one per row of the type mapping (design 6.2).
type Kind int

const (
	// KindObject is a value of unknown shape (Python object): a script narrows it before use.
	KindObject Kind = iota
	// KindString is str.
	KindString
	// KindInteger is int.
	KindInteger
	// KindNumber is float.
	KindNumber
	// KindBoolean is bool.
	KindBoolean
	// KindNull is None.
	KindNull
	// KindLiteral is one of Type.Literals.
	KindLiteral
	// KindList is a list of Type.Elem.
	KindList
	// KindRecord is an object with the named Type.Fields (a TypedDict).
	KindRecord
	// KindMap is an object whose every member is a Type.Elem (dict[str, T]).
	KindMap
	// KindUnion is any of Type.Options.
	KindUnion
)

// Type is the static type of a JSON value as a JSON Schema of the supported subset describes it.
// A Type is never changed once ParseSchema returns it; parts of it may be shared (a $ref used twice
// gives the same *Type twice).
type Type struct {
	Kind     Kind
	Literals []any   // KindLiteral: string, json.Number (integers), bool, nil; schema order
	Elem     *Type   // KindList, KindMap
	Fields   []Field // KindRecord, sorted by Name
	Options  []*Type // KindUnion, schema order, duplicates removed
}

// Field is one named member of a KindRecord.
type Field struct {
	Name     string
	Type     *Type
	Required bool
}

// Issue is one reason a document is refused: where (a JSON Pointer into the document) and why.
type Issue struct{ Pointer, Reason string }

// Mode says what ParseSchema does with a keyword outside the supported subset.
type Mode int

const (
	// ModeOutput refuses it: the node's keyword is an Issue (an output schema must type fully).
	ModeOutput Mode = iota
	// ModeInput types that node as KindObject: CallTool still validates the argument.
	ModeInput
)

const (
	// maxSchemaBytes bounds the size of a schema ParseSchema reads.
	maxSchemaBytes = 256 << 10
	// maxSchemaDepth bounds the nesting of schemas, counting the steps through a $ref.
	maxSchemaDepth = 100
	// maxExpandedTypes bounds the nodes of a type once every $ref is expanded in place: a few
	// bytes of schema that refer to a definition twice per level would otherwise give 2^levels
	// nodes to whoever walks the type (the stub generator, the validator).
	maxExpandedTypes = 10_000
	// maxIssues bounds the issues of one document; past it one last issue says so and reading stops.
	maxIssues = 100
	// maxPointerBytes bounds a pointer in an issue (a hostile document can nest long names).
	maxPointerBytes = 1024
)

// issueList collects issues up to maxIssues, with pointers cut to maxPointerBytes.
type issueList struct {
	issues []Issue
	full   bool
}

func (l *issueList) add(ptr, reason string) {
	switch {
	case l.full:
		return
	case len(l.issues) == maxIssues:
		l.issues = append(l.issues, Issue{"", "too many issues"})
		l.full = true
		return
	}
	l.issues = append(l.issues, Issue{clip(ptr, maxPointerBytes), reason})
}

// unsupportedKeywords shape a value in ways the type subset cannot express (design 6.2):
// conditions, intersections, tuples, keys by pattern and dynamic references.
var unsupportedKeywords = []string{
	"allOf", "not", "if", "prefixItems", "patternProperties", "unevaluatedProperties",
	"unevaluatedItems", "dependentSchemas", "$dynamicRef", "$recursiveRef",
}

// shapingKeywords decide a node's type; a $ref beside any of them would make two types to merge.
var shapingKeywords = []string{
	"type", "const", "enum", "anyOf", "oneOf", "properties", "additionalProperties", "items", "required",
}

// ParseSchema reads a JSON Schema (2020-12, the subset of design 6.2) as a Type. An unsupported
// keyword, a remote or recursive $ref or a malformed keyword is an Issue in ModeOutput (with a nil
// Type) and makes its node KindObject in ModeInput. A schema over 256 KiB, nested deeper than 100
// levels, too large once its references are expanded or not JSON gives one Issue in either mode.
func ParseSchema(raw []byte, m Mode) (*Type, []Issue) {
	if len(raw) > maxSchemaBytes {
		return nil, []Issue{{"", "the schema is larger than 256 KiB"}}
	}
	doc, err := decodeJSON(raw)
	if err != nil {
		return nil, []Issue{{"", "the schema is not valid JSON"}}
	}
	p := &schemaParser{
		root: doc, mode: m, memo: map[string]*Type{}, onPath: map[string]bool{},
		sizes: map[*Type]int{}, ids: map[*Type]int{}, interned: map[string]int{},
	}
	t := p.node(doc, "", 1)
	switch {
	case p.tooDeep:
		return nil, []Issue{{"", fmt.Sprintf("the schema nests deeper than %d levels", maxSchemaDepth)}}
	case p.tooLarge:
		return nil, []Issue{{"", "the schema is too large once its references are expanded"}}
	}
	if len(p.issues.issues) > 0 {
		return nil, p.issues.issues
	}
	return t, nil
}

// OutputSchemaDocument returns an output schema as a decoded JSON document (numbers as
// json.Number) for a validator. It is built from the type walk: a node only for a position
// ParseSchema visited and counted, and a definition only when a visited $ref resolved it, so what
// runs is exactly what was checked. Not validated, as in design 6.2: pattern, format and
// uniqueItems (hash collisions make its cost unbounded) and multipleOf (exact rational arithmetic); the annotations and $schema are dropped.
// The issues are those of ParseSchema(raw, ModeOutput).
func OutputSchemaDocument(raw []byte) (any, []Issue) {
	if _, issues := ParseSchema(raw, ModeOutput); len(issues) > 0 {
		return nil, issues
	}
	doc, err := decodeJSON(raw)
	if err != nil { // ParseSchema has accepted it
		return nil, []Issue{{"", "the schema is not valid JSON"}}
	}
	e := &emitter{root: doc, defs: map[string]any{}, keys: map[string]string{}}
	out := e.node(doc)
	if e.nodes > maxExpandedTypes {
		return nil, []Issue{{"", "the schema is too large once its references are expanded"}}
	}
	if m, ok := out.(map[string]any); ok && len(e.defs) > 0 {
		m["$defs"] = e.defs
	}
	return out, nil
}

const (
	// maxNumberDigits bounds the digits of a number, from the first non-zero one.
	maxNumberDigits = 64
	// maxNumberExponent bounds the decimal exponent of a number's leading digit.
	maxNumberExponent = 400
)

// NumberInBounds checks a JSON number literal (an answer's number or a schema constraint) by its effective magnitude: at most 64 digits from
// the first non-zero one (integer and fraction together) and a decimal exponent of the leading
// digit within +-400, so neither a long exponent nor a long run of zeros reaches the library.
func NumberInBounds(lit string) bool {
	mant, exp, hasExp := strings.Cut(strings.ToLower(lit), "e")
	e10 := 0
	if hasExp {
		neg := strings.HasPrefix(exp, "-")
		e := strings.TrimLeft(strings.TrimLeft(exp, "+-"), "0")
		if len(e) > 3 {
			return false
		}
		if e != "" {
			n, err := strconv.Atoi(e)
			if err != nil {
				return false
			}
			e10 = n
			if neg {
				e10 = -n
			}
		}
	}
	intPart, frac, _ := strings.Cut(strings.TrimPrefix(mant, "-"), ".")
	if sig := strings.TrimLeft(intPart, "0"); sig != "" {
		if len(sig)+len(frac) > maxNumberDigits {
			return false
		}
		e10 += len(sig) - 1
	} else if sig := strings.TrimLeft(frac, "0"); sig != "" {
		if len(sig) > maxNumberDigits {
			return false
		}
		e10 -= len(frac) - len(sig) + 1
	} else {
		return true // zero
	}
	if e10 > maxNumberExponent || e10 < -maxNumberExponent {
		return false
	}
	f, err := strconv.ParseFloat(lit, 64)
	return err == nil && !math.IsInf(f, 0)
}

// draft2020 is the only $schema an output schema may name.
const draft2020 = "https://json-schema.org/draft/2020-12/schema"

// Keywords an output schema may use. Anywhere else a keyword is an Issue.
var (
	// constraintKeywords are checked at run time and keep their (scalar) value.
	constraintKeywords = []string{
		"minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum",
		"minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties",
	}
	structuralKeywords = []string{
		"type", "const", "enum", "required", "$ref", "anyOf", "oneOf", "properties",
		"additionalProperties", "items", "$defs", "definitions", "$schema",
	}
	// countKeywords are the constraintKeywords whose value is a count: a non-negative integer.
	countKeywords = []string{"minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties"}
	// objectKeywords apply to objects only; in an output schema they make a node without a type
	// an object.
	objectKeywords = []string{"properties", "required", "additionalProperties"}
	// notValidatedKeywords have no effect on a value (design 6.2) or are too costly to check.
	notValidatedKeywords = []string{
		"pattern", "format", "uniqueItems", "multipleOf", "title", "description", "examples", "default",
		"deprecated", "readOnly", "writeOnly", "$comment",
	}
)

// maxSafeInteger is 2^53: every integer up to it in magnitude is exact in a float64, which is how
// the stubs' readers and the validator's library may hold a number.
const maxSafeInteger = 1 << 53

// withinSafeIntegers is true when the number n (already NumberInBounds) is at most 2^53 in
// magnitude, compared exactly.
func withinSafeIntegers(n json.Number) bool {
	r, ok := new(big.Rat).SetString(string(n))
	return ok && r.Abs(r).Cmp(big.NewRat(maxSafeInteger, 1)) <= 0
}

// isCount is true when n is spelled as a non-negative integer of at most 2^53.
func isCount(n json.Number) bool {
	v, err := strconv.ParseInt(string(n), 10, 64)
	return err == nil && v >= 0 && v <= maxSafeInteger
}

// impliesObject is true when s has a keyword that applies to objects only.
func impliesObject(s map[string]any) bool {
	for _, k := range objectKeywords {
		if hasKey(s, k) {
			return true
		}
	}
	return false
}

func allowedKeyword(k string) bool {
	return containsString(constraintKeywords, k) || containsString(structuralKeywords, k) ||
		containsString(notValidatedKeywords, k)
}

// emitter builds the validator's document from a schema ParseSchema accepted; its branches mirror
// schemaParser's.
type emitter struct {
	root  any
	nodes int
	defs  map[string]any    // the emitted definitions by their new name
	keys  map[string]string // a definition's pointer in the document -> its new name
}

func (e *emitter) node(v any) any {
	if e.nodes++; e.nodes > maxExpandedTypes {
		return nil // OutputSchemaDocument checks the count and refuses
	}
	s, ok := v.(map[string]any)
	if !ok {
		return v // true
	}
	out := map[string]any{}
	for _, k := range constraintKeywords {
		if val, ok := s[k]; ok {
			out[k] = val
		}
	}
	switch {
	case hasKey(s, "$ref"):
		out["$ref"] = e.ref(s["$ref"].(string))
	case hasKey(s, "const"):
		out["const"] = s["const"]
	case hasKey(s, "enum"):
		out["enum"] = s["enum"]
	case hasKey(s, "anyOf"):
		out["anyOf"] = e.list(s["anyOf"])
	case hasKey(s, "oneOf"):
		out["oneOf"] = e.list(s["oneOf"])
	case hasKey(s, "type"):
		out["type"] = s["type"]
		for _, name := range typeNames(s["type"]) {
			switch name {
			case "array":
				if items, ok := s["items"]; ok {
					out["items"] = e.node(items)
				}
			case "object":
				e.object(s, out)
			}
		}
	case impliesObject(s): // as schemaParser.object: an object
		out["type"] = "object"
		e.object(s, out)
	}
	return out
}

func hasKey(s map[string]any, k string) bool {
	_, ok := s[k]
	return ok
}

func (e *emitter) list(v any) []any {
	vs, _ := v.([]any)
	out := make([]any, len(vs))
	for i, o := range vs {
		out[i] = e.node(o)
	}
	return out
}

func (e *emitter) object(s, out map[string]any) {
	if r, ok := s["required"]; ok {
		out["required"] = r
	}
	props, ok := s["properties"].(map[string]any)
	if !ok {
		if ap, ok := s["additionalProperties"].(map[string]any); ok {
			out["additionalProperties"] = e.node(ap)
		}
		return
	}
	names := make([]string, 0, len(props))
	for n := range props {
		names = append(names, n)
	}
	sort.Strings(names)
	cp := make(map[string]any, len(props))
	for _, n := range names {
		cp[n] = e.node(props[n])
	}
	out["properties"] = cp
}

// ref resolves a reference ParseSchema accepted (#/$defs/<name> or #/definitions/<name>) and
// returns the reference to the emitted definition, which has a name of its own.
func (e *emitter) ref(ref string) string {
	segs := strings.Split(strings.TrimPrefix(ref, "#"), "/")
	name := unescapeToken(segs[2])
	key := segs[1] + "/" + name
	if n, ok := e.keys[key]; ok {
		return "#/$defs/" + n
	}
	n := "d" + strconv.Itoa(len(e.keys))
	e.keys[key] = n
	root, _ := e.root.(map[string]any)
	defs, _ := root[segs[1]].(map[string]any)
	e.defs[n] = nil // the definition is not recursive; this only reserves the name
	e.defs[n] = e.node(defs[name])
	return "#/$defs/" + n
}

// typeNames is the names in a type keyword ParseSchema accepted.
func typeNames(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case []any:
		var names []string
		for _, n := range t {
			if name, ok := n.(string); ok && !containsString(names, name) {
				names = append(names, name)
			}
		}
		return names
	}
	return nil
}

// decodeJSON decodes raw after Canonical has accepted it (so a duplicate key, a lone surrogate or
// a number outside float64 is refused), with numbers as json.Number.
func decodeJSON(raw []byte) (any, error) {
	if _, err := Canonical(raw); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotJSON, err)
	}
	return v, nil
}

type schemaParser struct {
	root    any
	mode    Mode
	issues  issueList
	memo    map[string]*Type // a $defs entry's type by its pointer
	onPath  map[string]bool  // the $defs entries being expanded
	tooDeep bool

	// nodes counts the types made so far, a memoised $defs entry at its expanded size at each use;
	// past maxExpandedTypes reading stops (tooLarge), so no work grows faster than the budget.
	nodes    int
	tooLarge bool
	sizes    map[*Type]int  // expandedSize's memo
	ids      map[*Type]int  // a structural identity of each type, for removing duplicate options
	interned map[string]int // the identities by their structural key
}

// grow counts n more nodes against the budget.
func (p *schemaParser) grow(n int) {
	if p.nodes += n; p.nodes > maxExpandedTypes {
		p.tooLarge = true
	}
}

// stopped is true once reading cannot give a type: too deep, too large or too many issues.
func (p *schemaParser) stopped() bool { return p.tooDeep || p.tooLarge || p.issues.full }

// unsupported records the issue in ModeOutput and types the node as unknown.
func (p *schemaParser) unsupported(ptr, reason string) *Type {
	if p.mode == ModeOutput {
		p.issues.add(ptr, reason)
	}
	return &Type{Kind: KindObject}
}

func (p *schemaParser) node(v any, ptr string, depth int) *Type {
	if depth > maxSchemaDepth {
		p.tooDeep = true
	}
	if p.stopped() {
		return &Type{Kind: KindObject}
	}
	p.grow(1)
	switch s := v.(type) {
	case bool:
		if s {
			return &Type{Kind: KindObject}
		}
		return p.unsupported(ptr, "the schema false accepts no value")
	case map[string]any:
		return p.object(s, ptr, depth)
	}
	return p.unsupported(ptr, "a schema must be an object or a boolean")
}

func (p *schemaParser) object(s map[string]any, ptr string, depth int) *Type {
	var bad *Type
	for _, kw := range unsupportedKeywords {
		if _, ok := s[kw]; ok {
			bad = p.unsupported(ptr+"/"+kw, fmt.Sprintf("unsupported keyword %q", kw))
		}
	}
	if bad != nil {
		return bad
	}
	if p.mode == ModeOutput {
		keys := make([]string, 0, len(s))
		for k := range s {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			switch {
			case k == "$schema":
				if str, _ := s[k].(string); str != draft2020 {
					return p.unsupported(ptr+"/$schema", "only the 2020-12 $schema is supported")
				}
			case !allowedKeyword(k):
				return p.unsupported(ptr+"/"+k, fmt.Sprintf("unsupported keyword %q", k))
			case containsString(countKeywords, k):
				if n, ok := s[k].(json.Number); !ok || !isCount(n) {
					return p.unsupported(ptr+"/"+k, fmt.Sprintf("%s must be a non-negative integer of at most 2^53", k))
				}
			case containsString(constraintKeywords, k):
				if n, ok := s[k].(json.Number); !ok || !NumberInBounds(string(n)) || !withinSafeIntegers(n) {
					return p.unsupported(ptr+"/"+k, fmt.Sprintf("%s must be a number of at most 2^53 in magnitude and of at most %d digits", k, maxNumberDigits))
				}
			}
		}
		if !hasKey(s, "type") && !hasKey(s, "$ref") && !hasKey(s, "const") && !hasKey(s, "enum") &&
			!hasKey(s, "anyOf") && !hasKey(s, "oneOf") && impliesObject(s) {
			// Validators apply properties, required and additionalProperties to objects only, but
			// the upstream schema means an object: typed and validated as one.
			return p.objectType(s, ptr, depth)
		}
	}
	if _, ok := s["$ref"]; ok {
		return p.ref(s, ptr, depth)
	}
	_, hasType := s["type"]
	_, hasConst := s["const"]
	_, hasEnum := s["enum"]
	anyOf, hasAnyOf := s["anyOf"]
	oneOf, hasOneOf := s["oneOf"]
	switch {
	case hasAnyOf && hasOneOf:
		return p.unsupported(ptr+"/oneOf", "anyOf and oneOf together are not supported")
	case (hasAnyOf || hasOneOf) && (hasType || hasConst || hasEnum):
		kw := "oneOf"
		if hasAnyOf {
			kw = "anyOf"
		}
		return p.unsupported(ptr+"/"+kw, kw+" beside type, const or enum is not supported")
	case hasConst:
		return p.constant(s["const"], ptr+"/const")
	case hasEnum:
		return p.enum(s["enum"], ptr+"/enum")
	case hasAnyOf:
		return p.union(anyOf, ptr+"/anyOf", depth)
	case hasOneOf:
		return p.union(oneOf, ptr+"/oneOf", depth)
	case hasType:
		return p.typed(s, ptr, depth)
	}
	return &Type{Kind: KindObject}
}

// ref expands a local reference into $defs (or the older definitions).
func (p *schemaParser) ref(s map[string]any, ptr string, depth int) *Type {
	at := ptr + "/$ref"
	for _, kw := range shapingKeywords {
		if _, ok := s[kw]; ok {
			return p.unsupported(at, fmt.Sprintf("a $ref beside %q is not supported", kw))
		}
	}
	ref, ok := s["$ref"].(string)
	switch {
	case !ok:
		return p.unsupported(at, "$ref must be a string")
	case !strings.HasPrefix(ref, "#"):
		return p.unsupported(at, "remote references are not supported")
	}
	segs := strings.Split(strings.TrimPrefix(ref, "#"), "/")
	if len(segs) != 3 || segs[0] != "" || (segs[1] != "$defs" && segs[1] != "definitions") {
		return p.unsupported(at, "only references into $defs are supported")
	}
	name := unescapeToken(segs[2])
	root, _ := p.root.(map[string]any) // a $ref is reached only below an object root
	defs, _ := root[segs[1]].(map[string]any)
	target, ok := defs[name]
	if !ok {
		return p.unsupported(at, "the $ref target does not exist")
	}
	key := "/" + segs[1] + "/" + escapeToken(name)
	if p.onPath[key] {
		return p.unsupported(at, "recursive references are not supported")
	}
	if t, ok := p.memo[key]; ok {
		p.grow(expandedSize(t, p.sizes))
		return t
	}
	p.onPath[key] = true
	t := p.node(target, key, depth+1)
	delete(p.onPath, key)
	p.memo[key] = t
	return t
}

func (p *schemaParser) constant(v any, ptr string) *Type {
	lit, ok := literalValue(v)
	if !ok {
		return p.unsupported(ptr, "const must be a string, an integer of at most 2^53 in magnitude, a boolean or null")
	}
	return &Type{Kind: KindLiteral, Literals: []any{lit}}
}

func (p *schemaParser) enum(v any, ptr string) *Type {
	vs, ok := v.([]any)
	if !ok || len(vs) == 0 {
		return p.unsupported(ptr, "enum must be a non-empty list")
	}
	var lits []any
	seen := map[any]bool{}
	for _, e := range vs {
		lit, ok := literalValue(e)
		if !ok {
			return p.unsupported(ptr, "enum values must be strings, integers of at most 2^53 in magnitude, booleans or null")
		}
		if !seen[lit] {
			seen[lit] = true
			lits = append(lits, lit)
		}
	}
	return &Type{Kind: KindLiteral, Literals: lits}
}

// literalValue is v as a Literals entry: a string, a bool, nil or an integer json.Number of at most
// 2^53 in magnitude (a larger one is not exact once a reader holds it as a float64) in its shortest
// spelling.
func literalValue(v any) (any, bool) {
	switch x := v.(type) {
	case string, bool, nil:
		return x, true
	case json.Number:
		n, err := strconv.ParseInt(string(x), 10, 64)
		if err != nil || n > maxSafeInteger || n < -maxSafeInteger {
			return nil, false
		}
		return json.Number(strconv.FormatInt(n, 10)), true
	}
	return nil, false
}

func containsLiteral(lits []any, v any) bool {
	for _, l := range lits {
		if l == v {
			return true
		}
	}
	return false
}

func (p *schemaParser) union(v any, ptr string, depth int) *Type {
	vs, ok := v.([]any)
	if !ok || len(vs) == 0 {
		return p.unsupported(ptr, "must be a non-empty list of schemas")
	}
	opts := make([]*Type, 0, len(vs))
	for i, o := range vs {
		if p.stopped() {
			break
		}
		opts = append(opts, p.node(o, ptr+"/"+strconv.Itoa(i), depth+1))
	}
	return p.makeUnion(opts)
}

// makeUnion flattens nested unions and removes duplicates (by structural identity, so the cost is
// linear in the options); a single option is that option.
func (p *schemaParser) makeUnion(opts []*Type) *Type {
	var flat []*Type
	seen := map[int]bool{}
	add := func(t *Type) {
		if id := p.id(t); !seen[id] {
			seen[id] = true
			flat = append(flat, t)
		}
	}
	for _, o := range opts {
		if o.Kind == KindUnion {
			for _, n := range o.Options {
				add(n)
			}
			continue
		}
		add(o)
	}
	if len(flat) == 1 {
		return flat[0]
	}
	p.grow(1)
	return &Type{Kind: KindUnion, Options: flat}
}

// id is the structural identity of t: two types with the same id are equal. Each type's key names
// its children by their ids, so a key is as long as the type's own parts.
func (p *schemaParser) id(t *Type) int {
	if id, ok := p.ids[t]; ok {
		return id
	}
	var b strings.Builder
	b.WriteString(strconv.Itoa(int(t.Kind)))
	for _, l := range t.Literals {
		fmt.Fprintf(&b, "|%T:%q", l, fmt.Sprint(l))
	}
	if t.Elem != nil {
		b.WriteString("|e" + strconv.Itoa(p.id(t.Elem)))
	}
	for _, f := range t.Fields {
		fmt.Fprintf(&b, "|f%q:%t:%d", f.Name, f.Required, p.id(f.Type))
	}
	for _, o := range t.Options {
		b.WriteString("|o" + strconv.Itoa(p.id(o)))
	}
	key := b.String()
	id, ok := p.interned[key]
	if !ok {
		id = len(p.interned)
		p.interned[key] = id
	}
	p.ids[t] = id
	return id
}

func (p *schemaParser) typed(s map[string]any, ptr string, depth int) *Type {
	var names []string
	switch t := s["type"].(type) {
	case string:
		names = []string{t}
	case []any:
		for _, n := range t {
			name, ok := n.(string)
			if !ok {
				return p.unsupported(ptr+"/type", "type must be a type name or a list of them")
			}
			if containsString(names, name) && p.mode == ModeOutput {
				return p.unsupported(ptr+"/type", fmt.Sprintf("type names must be distinct (%q twice)", name))
			}
			if !containsString(names, name) {
				names = append(names, name)
			}
		}
	}
	if len(names) == 0 {
		return p.unsupported(ptr+"/type", "type must be a type name or a list of them")
	}
	opts := make([]*Type, 0, len(names))
	for _, n := range names {
		opts = append(opts, p.single(s, n, ptr, depth))
	}
	return p.makeUnion(opts)
}

func containsString(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func (p *schemaParser) single(s map[string]any, name, ptr string, depth int) *Type {
	switch name {
	case "string":
		return &Type{Kind: KindString}
	case "integer":
		return &Type{Kind: KindInteger}
	case "number":
		return &Type{Kind: KindNumber}
	case "boolean":
		return &Type{Kind: KindBoolean}
	case "null":
		return &Type{Kind: KindNull}
	case "array":
		return p.array(s, ptr, depth)
	case "object":
		return p.objectType(s, ptr, depth)
	}
	return p.unsupported(ptr+"/type", fmt.Sprintf("unknown type %q", name))
}

func (p *schemaParser) array(s map[string]any, ptr string, depth int) *Type {
	items, ok := s["items"]
	if !ok {
		return &Type{Kind: KindList, Elem: &Type{Kind: KindObject}}
	}
	if _, tuple := items.([]any); tuple {
		return p.unsupported(ptr+"/items", "items as a list (a tuple) is not supported")
	}
	return &Type{Kind: KindList, Elem: p.node(items, ptr+"/items", depth+1)}
}

func (p *schemaParser) objectType(s map[string]any, ptr string, depth int) *Type {
	var elem *Type
	switch ap := s["additionalProperties"].(type) {
	case nil, bool:
		elem = &Type{Kind: KindObject}
	case map[string]any:
		if _, closed := s["properties"]; !closed {
			elem = p.node(ap, ptr+"/additionalProperties", depth+1)
		}
	default:
		return p.unsupported(ptr+"/additionalProperties", "additionalProperties must be a schema")
	}
	required := map[string]bool{}
	if r, ok := s["required"]; ok {
		rs, ok := r.([]any)
		if !ok {
			return p.unsupported(ptr+"/required", "required must be a list of names")
		}
		for _, n := range rs {
			name, ok := n.(string)
			if !ok {
				return p.unsupported(ptr+"/required", "required must be a list of names")
			}
			if required[name] && p.mode == ModeOutput {
				return p.unsupported(ptr+"/required", fmt.Sprintf("required names must be distinct (%q twice)", name))
			}
			required[name] = true
		}
	}
	props, ok := s["properties"]
	if !ok {
		return &Type{Kind: KindMap, Elem: elem}
	}
	pm, ok := props.(map[string]any)
	if !ok {
		return p.unsupported(ptr+"/properties", "properties must be an object")
	}
	names := make([]string, 0, len(pm))
	for n := range pm {
		names = append(names, n)
	}
	sort.Strings(names)
	var fields []Field
	for _, n := range names {
		if p.stopped() {
			break
		}
		t := p.node(pm[n], ptr+"/properties/"+escapeToken(n), depth+1)
		fields = append(fields, Field{Name: n, Type: t, Required: required[n]})
	}
	return &Type{Kind: KindRecord, Fields: fields}
}

// expandedSize is the node count of t with every shared part counted at each use, saturated just
// over maxExpandedTypes.
func expandedSize(t *Type, memo map[*Type]int) int {
	if n, ok := memo[t]; ok {
		return n
	}
	n := 1
	add := func(c *Type) { n = min(n+expandedSize(c, memo), maxExpandedTypes+1) }
	if t.Elem != nil {
		add(t.Elem)
	}
	for _, f := range t.Fields {
		add(f.Type)
	}
	for _, o := range t.Options {
		add(o)
	}
	memo[t] = n
	return n
}

// escapeToken is a JSON Pointer reference token (RFC 6901): ~ as ~0, / as ~1.
func escapeToken(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func unescapeToken(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
}
