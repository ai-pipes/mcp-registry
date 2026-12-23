// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// UnstorableText is the reason given for a string holding a NUL, which the database cannot store.
// It is the core's answer to the same refusal (internal/platform/httpx.UnstorableText), which the
// domain does not import.
const UnstorableText = "the text contains a character that cannot be stored (NUL)"

// Where a tool's value is found in its result (design 7.2).
const (
	DecodeStructured = "structured"
	DecodeJSONText   = "json-text"
)

// Argument is the argument constant that selects a variant: the tool returns that variant's output
// when it is called with Name set to Value (a string, a json.Number or a bool).
type Argument struct {
	Name  string
	Value any
}

// Variant is one shape of a tool's result. When is nil for the variant that is always returned.
// Output is the canonical JSON of its output schema, OutputType that schema as a Type.
type Variant struct {
	When       *Argument
	Output     json.RawMessage
	OutputType *Type
	Paging     *Paging
}

// Contract describes one tool completely (design 5.1).
type Contract struct {
	Tool, InputSchemaSHA256, Decode string
	Variants                        []Variant
}

// Pack is a contract file: the contracts of one server's tools, sorted by tool.
type Pack struct {
	Name, Version string
	Tools         []Contract
}

const (
	// maxPackBytes bounds the size of a contract file.
	maxPackBytes = 1 << 20
	// maxVariants bounds the variants of one tool: each is a def of the generated stubs that repeats
	// the tool's arguments, so the stubs grow with variants times arguments.
	maxVariants = 32
)

// ParsePack reads a contract file on its own: everything that can be checked without the
// installed tools. It returns the pack, or every issue of the file (JSON Pointers into it; at most
// maxIssues, then one that says there are more) and a zero Pack.
func ParsePack(raw []byte) (Pack, []Issue) {
	if len(raw) > maxPackBytes {
		return Pack{}, []Issue{{"", "the file is larger than 1 MiB"}}
	}
	doc, err := decodeJSON(raw)
	if err != nil {
		return Pack{}, []Issue{{"", "the file is not valid JSON"}}
	}
	r := &packReader{}
	r.nul(doc, "")
	pack := r.pack(doc)
	if len(r.issues) > 0 {
		return Pack{}, storable(r.issues)
	}
	return pack, nil
}

// maxContractBytes bounds one stored contract.
const maxContractBytes = maxPackBytes

// ParseContract reads one tool's contract as it is stored in ee_codemode.contracts: the members of
// an entry of a contract file's tools. It returns the contract, or every issue (JSON Pointers into
// it) and a zero Contract.
func ParseContract(raw []byte) (Contract, []Issue) {
	if len(raw) > maxContractBytes {
		return Contract{}, []Issue{{"", "the contract is larger than 1 MiB"}}
	}
	doc, err := decodeJSON(raw)
	if err != nil {
		return Contract{}, []Issue{{"", "the contract is not valid JSON"}}
	}
	r := &packReader{}
	r.nul(doc, "")
	var c Contract
	if m, ok := r.object(doc, "", []string{"tool", "inputSchemaSha256", "decode", "variants"}, nil); ok {
		c = r.tool(m, "", &toolOrder{seen: map[string]bool{}})
	}
	if len(r.issues) > 0 {
		return Contract{}, storable(r.issues)
	}
	return c, nil
}

// VariantFor is the variant a call with args gets: the one whose when argument has the value the
// call passes (1 and 1.0 are the same value), or the one without a when. False when none matches.
func (c Contract) VariantFor(args map[string]json.RawMessage) (Variant, bool) {
	for _, v := range c.Variants {
		if v.When == nil {
			return v, true
		}
		if key, ok := argumentKey(args[v.When.Name]); ok && key == valueKey(v.When.Value) {
			return v, true
		}
	}
	return Variant{}, false
}

// argumentKey is valueKey of a call argument; false for a missing, null, array or object one.
func argumentKey(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return "", false
	}
	switch v.(type) {
	case string, bool, json.Number:
		return valueKey(v), true
	}
	return "", false
}

// CheckInput checks the contract against the input schema of the installed tool: every when names
// an argument and its value is one the argument takes, and every paging parameter is a numeric
// argument. What the input schema leaves unknown (an argument or the whole input typed as
// KindObject, see ModeInput) cannot be checked and is accepted: CallTool still validates the call.
// The issues' pointers are relative to the contract.
func (c Contract) CheckInput(inputSchema []byte) []Issue {
	in, schemaIssues := ParseSchema(inputSchema, ModeInput)
	r := &packReader{}
	for _, is := range schemaIssues {
		r.add(is.Pointer, "the tool's input schema: "+is.Reason)
	}
	if len(schemaIssues) > 0 || in.Kind == KindObject {
		return storable(r.issues)
	}
	for j, v := range c.Variants {
		at := "/variants/" + strconv.Itoa(j)
		if w := v.When; w != nil {
			ptr := at + "/when/" + escapeToken(w.Name)
			switch t := fieldType(in, w.Name); {
			case t == nil:
				r.add(ptr, fmt.Sprintf("the input schema has no argument %q", w.Name))
			case !accepts(t, w.Value):
				r.add(ptr, "the value is not allowed by the input schema")
			}
		}
		if v.Paging != nil {
			for _, is := range v.Paging.checkParams(in) {
				r.add(at+"/paging"+is.Pointer, is.Reason)
			}
		}
	}
	return storable(r.issues)
}

// UpstreamContract is the contract of a tool that declares its own output schema: one variant,
// always returned, decoded from the structured content. MCP cannot declare paging, so whoever
// enables the tool states it (nil for none). A NUL in the schema or in the paging is refused as in
// ParsePack: the contract is stored.
func UpstreamContract(tool string, inputSHA256 string, outputSchema []byte, paging *Paging) (Contract, []Issue) {
	const at = "/variants/0"
	if len(outputSchema) > maxSchemaBytes {
		return Contract{}, []Issue{{at + "/output", "the schema is larger than 256 KiB"}}
	}
	r := &packReader{}
	if doc, err := decodeJSON(outputSchema); err == nil {
		r.nul(doc, at+"/output")
	}
	t, schemaIssues := ParseSchema(outputSchema, ModeOutput)
	for _, is := range schemaIssues {
		r.add(at+"/output"+is.Pointer, is.Reason)
	}
	if t != nil && !isObjectType(t) {
		r.add(at+"/output", "structured content must be an object")
	}
	var pg *Paging
	if paging != nil {
		p := *paging
		for _, f := range p.strings() {
			if strings.ContainsRune(f.value, 0) {
				r.add(at+"/paging/"+f.name, UnstorableText)
			}
		}
		for _, is := range p.Check(nil, t) {
			r.add(at+"/paging"+is.Pointer, is.Reason)
		}
		pg = &p
	}
	if len(r.issues) > 0 {
		return Contract{}, storable(r.issues)
	}
	output, err := Canonical(outputSchema)
	if err != nil { // ParseSchema has accepted it, so this cannot happen
		return Contract{}, []Issue{{at + "/output", "the schema is not valid JSON"}}
	}
	return Contract{
		Tool: tool, InputSchemaSHA256: inputSHA256, Decode: DecodeStructured,
		Variants: []Variant{{Output: output, OutputType: t, Paging: pg}},
	}, nil
}

func isObjectType(t *Type) bool { return t.Kind == KindRecord || t.Kind == KindMap }

// accepts is true when v (a string, a json.Number or a bool) is a value of t.
func accepts(t *Type, v any) bool {
	switch t.Kind {
	case KindObject:
		return true
	case KindString:
		_, ok := v.(string)
		return ok
	case KindBoolean:
		_, ok := v.(bool)
		return ok
	case KindNumber:
		_, ok := v.(json.Number)
		return ok
	case KindInteger:
		_, ok := integral(v)
		return ok
	case KindLiteral:
		if n, ok := integral(v); ok {
			v = n
		}
		return containsLiteral(t.Literals, v)
	case KindUnion:
		for _, o := range t.Options {
			if accepts(o, v) {
				return true
			}
		}
	}
	return false
}

// integral is v as a Literals integer when it is a json.Number without a fraction.
func integral(v any) (json.Number, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return "", false
	}
	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return "", false
	}
	return json.Number(strconv.FormatInt(int64(f), 10)), true
}

// valueKey identifies a when value by type and value: 1 and 1.0 are the same value.
func valueKey(v any) string {
	switch x := v.(type) {
	case json.Number:
		f, _ := strconv.ParseFloat(string(x), 64) // decodeJSON accepted it as a float64
		return "n" + formatNumber(f)
	case bool:
		return "b" + strconv.FormatBool(x)
	}
	return "s" + fmt.Sprint(v)
}

// packReader collects the issues of a contract (at most maxIssues, see issueList).
type packReader struct{ issueList }

// nul reports, under the pointer prefix, every string and member name in v that holds a NUL.
// It keeps the path as a stack of tokens and spells a pointer only for a hit, and it stops once
// the issue list is full, so its cost is linear in the document.
func (r *packReader) nul(v any, prefix string) {
	var path []any // string member names and int indexes
	var walk func(v any)
	pointer := func() string {
		var b strings.Builder
		b.WriteString(prefix)
		for _, tok := range path {
			b.WriteByte('/')
			if i, ok := tok.(int); ok {
				b.WriteString(strconv.Itoa(i))
			} else {
				b.WriteString(escapeToken(tok.(string)))
			}
		}
		return b.String()
	}
	walk = func(v any) {
		if r.full {
			return
		}
		switch x := v.(type) {
		case string:
			if strings.ContainsRune(x, 0) {
				r.add(pointer(), UnstorableText)
			}
		case []any:
			for i, e := range x {
				path = append(path, i)
				walk(e)
				path = path[:len(path)-1]
			}
		case map[string]any:
			for _, k := range sortedKeys(x) {
				if strings.ContainsRune(k, 0) {
					r.add(pointer(), UnstorableText) // the parent: the name itself cannot be shown
					continue
				}
				path = append(path, k)
				walk(x[k])
				path = path[:len(path)-1]
			}
		}
	}
	walk(v)
}

// storable cuts every pointer before its first reference token that holds a NUL (the pointer is
// stored and shown too) and drops the duplicates that makes.
func storable(issues []Issue) []Issue {
	var out []Issue
	seen := map[Issue]bool{}
	for _, is := range issues {
		if i := strings.IndexByte(is.Pointer, 0); i >= 0 {
			is.Pointer = is.Pointer[:strings.LastIndexByte(is.Pointer[:i], '/')]
		}
		if !seen[is] {
			seen[is] = true
			out = append(out, is)
		}
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// fields reports the members of m that are not known, then the required ones that are missing.
// It returns false when one is missing.
func (r *packReader) fields(m map[string]any, ptr string, required, optional []string) bool {
	for _, k := range sortedKeys(m) {
		if !containsString(required, k) && !containsString(optional, k) {
			r.add(ptr+"/"+escapeToken(k), "unknown field")
		}
	}
	complete := true
	for _, k := range required {
		if _, ok := m[k]; !ok {
			r.add(ptr, fmt.Sprintf("missing field %q", k))
			complete = false
		}
	}
	return complete
}

func (r *packReader) object(v any, ptr string, required, optional []string) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		r.add(ptr, "must be an object")
		return nil, false
	}
	r.fields(m, ptr, required, optional)
	return m, true
}

// text is the non-empty string member key of m; false when it is missing or reported.
func (r *packReader) text(m map[string]any, key, ptr string) (string, bool) {
	v, ok := m[key]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	switch {
	case !ok:
		r.add(ptr, "must be a string")
	case s == "":
		r.add(ptr, "must not be empty")
	default:
		return s, true
	}
	return "", false
}

func (r *packReader) pack(doc any) Pack {
	m, ok := doc.(map[string]any)
	if !ok {
		r.add("", "the file must be a JSON object")
		return Pack{}
	}
	r.fields(m, "", []string{"contractVersion", "name", "version", "tools"}, nil)
	if v, ok := m["contractVersion"]; ok && v != json.Number("1") {
		r.add("/contractVersion", "contractVersion must be 1")
	}
	name, _ := r.text(m, "name", "/name")
	version, _ := r.text(m, "version", "/version")
	return Pack{Name: name, Version: version, Tools: r.tools(m)}
}

func (r *packReader) tools(m map[string]any) []Contract {
	v, ok := m["tools"]
	if !ok {
		return nil
	}
	list, ok := v.([]any)
	switch {
	case !ok:
		r.add("/tools", "must be a list")
		return nil
	case len(list) == 0:
		r.add("/tools", "at least one tool is required")
		return nil
	}
	order := &toolOrder{seen: map[string]bool{}}
	out := make([]Contract, 0, len(list))
	for i, tv := range list {
		ptr := "/tools/" + strconv.Itoa(i)
		if tm, ok := r.object(tv, ptr, []string{"tool", "inputSchemaSha256", "decode", "variants"}, nil); ok {
			out = append(out, r.tool(tm, ptr, order))
		}
	}
	return out
}

// toolOrder holds the tool names read so far, to refuse a repeated or an out-of-order one.
type toolOrder struct {
	seen map[string]bool
	prev string
}

func (r *packReader) tool(m map[string]any, ptr string, order *toolOrder) Contract {
	var c Contract
	if name, ok := r.text(m, "tool", ptr+"/tool"); ok {
		switch {
		case order.seen[name]:
			r.add(ptr+"/tool", fmt.Sprintf("duplicate tool %q", name))
		case name < order.prev:
			r.add(ptr+"/tool", "tools must be sorted by name")
			order.prev = name
		default:
			order.prev = name
		}
		order.seen[name] = true
		c.Tool = name
	}
	if sha, ok := r.text(m, "inputSchemaSha256", ptr+"/inputSchemaSha256"); ok {
		if !isLowerHex64(sha) {
			r.add(ptr+"/inputSchemaSha256", "must be 64 lower-case hexadecimal characters")
		}
		c.InputSchemaSHA256 = sha
	}
	if decode, ok := r.text(m, "decode", ptr+"/decode"); ok {
		if decode != DecodeStructured && decode != DecodeJSONText {
			r.add(ptr+"/decode", `decode must be "structured" or "json-text"`)
		}
		c.Decode = decode
	}
	if v, ok := m["variants"]; ok {
		c.Variants = r.variants(v, ptr+"/variants", c.Decode)
	}
	return c
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !strings.ContainsRune(hexDigits, rune(s[i])) {
			return false
		}
	}
	return true
}

func (r *packReader) variants(v any, ptr, decode string) []Variant {
	list, ok := v.([]any)
	switch {
	case !ok:
		r.add(ptr, "must be a list")
		return nil
	case len(list) == 0:
		r.add(ptr, "at least one variant is required")
		return nil
	case len(list) > maxVariants:
		r.add(ptr, fmt.Sprintf("at most %d variants are allowed", maxVariants))
		return nil
	}
	out := make([]Variant, len(list))
	whenRead := make([]bool, len(list))
	for j, vv := range list {
		out[j], whenRead[j] = r.variant(vv, ptr+"/"+strconv.Itoa(j), decode)
	}
	if len(list) < 2 {
		return out
	}
	// Two or more variants: all select on the same one argument, each with its own value.
	var name *string
	values := map[string]bool{}
	for j, v := range out {
		at := ptr + "/" + strconv.Itoa(j) + "/when"
		switch {
		case !whenRead[j]:
			continue
		case v.When == nil:
			r.add(at, "with two or more variants every when names one argument")
			continue
		case name == nil:
			name = &v.When.Name
		case *name != v.When.Name:
			r.add(at, "every when must name the same argument")
			continue
		}
		key := valueKey(v.When.Value)
		if values[key] {
			r.add(at+"/"+escapeToken(v.When.Name), "two variants have the same when value")
		}
		values[key] = true
	}
	return out
}

// variant reads one variant; the bool says whether its when was read.
func (r *packReader) variant(v any, ptr, decode string) (Variant, bool) {
	m, ok := r.object(v, ptr, []string{"when", "output"}, []string{"paging"})
	if !ok {
		return Variant{}, false
	}
	var out Variant
	whenRead := false
	if w, ok := m["when"]; ok {
		out.When, whenRead = r.when(w, ptr+"/when")
	}
	if o, ok := m["output"]; ok {
		out.Output, out.OutputType = r.output(o, ptr+"/output", decode)
	}
	if p, ok := m["paging"]; ok {
		out.Paging = r.paging(p, ptr+"/paging", out.OutputType)
	}
	return out, whenRead
}

func (r *packReader) when(w any, ptr string) (*Argument, bool) {
	m, ok := w.(map[string]any)
	switch {
	case !ok:
		r.add(ptr, "must be an object")
		return nil, false
	case len(m) > 1:
		r.add(ptr, "when names at most one argument")
		return nil, false
	}
	for k, v := range m {
		switch v.(type) {
		case string, bool, json.Number:
			return &Argument{Name: k, Value: v}, true
		}
		r.add(ptr+"/"+escapeToken(k), "must be a string, a number or a boolean")
		return nil, false
	}
	return nil, true
}

// output reads a variant's output schema: its canonical JSON and its type (nil when refused).
func (r *packReader) output(o any, ptr, decode string) (json.RawMessage, *Type) {
	raw, err := encodeJSON(o)
	if err != nil { // a decoded JSON value always encodes
		r.add(ptr, "the schema is not valid JSON")
		return nil, nil
	}
	t, issues := ParseSchema(raw, ModeOutput)
	for _, is := range issues {
		r.add(ptr+is.Pointer, is.Reason)
	}
	if t == nil {
		return nil, nil
	}
	if decode == DecodeStructured && !isObjectType(t) {
		r.add(ptr, "structured content must be an object")
	}
	canonical, err := Canonical(raw)
	if err != nil { // ParseSchema has accepted it
		r.add(ptr, "the schema is not valid JSON")
	}
	return canonical, t
}

// encodeJSON encodes a decoded JSON value without the HTML escaping of json.Marshal, which writes
// <, > and & as six bytes each and so could push a schema that fits over maxSchemaBytes.
func encodeJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// pagingFields are the members of each kind of paging after kind, in the order they are checked.
var pagingFields = map[string][]string{
	pagingPage:   {"pageParam", "sizeParam", "maxSize", "items"},
	pagingOffset: {"offsetParam", "sizeParam", "maxSize", "items", "hasMore", "nextOffset"},
}

// paging reads a variant's paging and checks it against the variant's output type (when there is
// one). An unknown member is reported and does not stop the checks; a missing or mistyped one does.
func (r *packReader) paging(v any, ptr string, output *Type) *Paging {
	m, ok := v.(map[string]any)
	if !ok {
		r.add(ptr, "must be an object")
		return nil
	}
	kv, ok := m["kind"]
	if !ok {
		r.add(ptr, `missing field "kind"`)
		return nil
	}
	kind, _ := kv.(string)
	names, ok := pagingFields[kind]
	if !ok {
		r.add(ptr+"/kind", `kind must be "page" or "offset"`)
		return nil
	}
	complete := r.fields(m, ptr, append([]string{"kind"}, names...), nil)
	p := Paging{Kind: kind}
	targets := map[string]*string{
		"pageParam": &p.PageParam, "offsetParam": &p.OffsetParam, "sizeParam": &p.SizeParam,
		"items": &p.Items, "hasMore": &p.HasMore, "nextOffset": &p.NextOffset,
	}
	for _, n := range names {
		v, ok := m[n]
		if !ok {
			continue
		}
		if n == "maxSize" {
			num, _ := v.(json.Number)
			size, err := strconv.Atoi(string(num))
			if err != nil {
				r.add(ptr+"/maxSize", "must be an integer")
				complete = false
			}
			p.MaxSize = size
			continue
		}
		s, ok := v.(string)
		if !ok {
			r.add(ptr+"/"+n, "must be a string")
			complete = false
		}
		*targets[n] = s
	}
	if !complete {
		return nil
	}
	for _, is := range p.Check(nil, output) {
		r.add(ptr+is.Pointer, is.Reason)
	}
	return &p
}
