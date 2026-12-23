// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// MaxAnswerBytes is the most one tool answer may be (design section 9): domain.AnswerBytesCeiling,
// the one source of truth. A run's answerBytes may only be lower.
const MaxAnswerBytes = domain.AnswerBytesCeiling

// maxCachedSchemas bounds the compiled schemas an AnswerValidator keeps.
const maxCachedSchemas = 2000

// maxEscapedFactor bounds how much longer a JSON string literal can be than the text it holds
// (\u0000 is six bytes for one), so an oversize answer is refused before it is parsed.
const maxEscapedFactor = 6

// ErrAnswerTooLarge is returned for an answer over the run's answerBytes. It is a limit, not a Violation.
var ErrAnswerTooLarge = errors.New("codemode: the answer is too large")

// Violation says where an answer breaks the output schema and what was expected there. It never
// holds the value: answers can hold personal data.
type Violation struct {
	// Pointer is the JSON Pointer to the offending value ("" for the root).
	Pointer string
	// Expected is the expected type (for example "array") or the name of the failed keyword.
	Expected string
}

func (v Violation) Error() string {
	at := v.Pointer
	if at == "" {
		at = "(root)"
	}
	return "codemode: the answer does not match the output schema at " + at + ": expected " + v.Expected
}

// AnswerValidator decodes a tool answer by the contract's decode and validates it against the
// output schema. It is strict and fails closed: a schema it cannot use is an error, never a pass.
// It is safe for concurrent use.
type AnswerValidator struct {
	mu      sync.Mutex
	schemas map[string]*jsonschema.Schema
}

// NewAnswerValidator returns an empty validator.
func NewAnswerValidator() *AnswerValidator {
	return &AnswerValidator{schemas: map[string]*jsonschema.Schema{}}
}

type noLoader struct{}

func (noLoader) Load(url string) (any, error) {
	return nil, errors.New("no schema is loaded from " + url)
}

// Decode takes the value out of a CallToolResult by decode ("structured" or "json-text"), checks it
// against outputSchema and returns it as it came, with exact digits and any extra fields. content
// is the result's content array and structured its structuredContent. An answer over maxBytes (the
// run's answerBytes; outside 1 to MaxAnswerBytes it is MaxAnswerBytes) is ErrAnswerTooLarge.
func (v *AnswerValidator) Decode(decode string, outputSchema []byte, content, structured json.RawMessage, maxBytes int) (json.RawMessage, error) {
	if decode != domain.DecodeStructured && decode != domain.DecodeJSONText {
		return nil, fmt.Errorf("codemode: unknown decode %q", decode)
	}
	if maxBytes <= 0 || maxBytes > MaxAnswerBytes {
		maxBytes = MaxAnswerBytes
	}
	// The schema first: an unusable one is a schema error, whatever the answer is.
	schema, err := v.compiled(outputSchema)
	if err != nil {
		return nil, err
	}
	var raw []byte
	if decode == domain.DecodeStructured {
		if len(structured) > maxBytes {
			return nil, ErrAnswerTooLarge
		}
		if t := bytes.TrimSpace(structured); len(t) == 0 || string(t) == "null" {
			return nil, Violation{Pointer: "", Expected: "structuredContent"}
		}
		raw = structured
	} else {
		text, err := singleText(content, maxBytes)
		if err != nil {
			return nil, err
		}
		if len(text) > maxBytes {
			return nil, ErrAnswerTooLarge
		}
		raw = []byte(text)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, Violation{Pointer: "", Expected: "JSON"}
	}
	if loc, bad := findBadNumber(inst, nil); bad {
		return nil, Violation{Pointer: clipPointer(pointerOf(loc)), Expected: "number within range"}
	}
	// The library's parse keeps one of two duplicate keys and accepts invalid UTF-8 and lone
	// surrogates, so the value it validated could differ from what a reader of the returned bytes
	// sees: such an answer is refused.
	if _, err := domain.Canonical(raw); err != nil {
		return nil, Violation{Pointer: "", Expected: "JSON"}
	}
	if err := safeValidate(schema, inst); err != nil {
		var ve *jsonschema.ValidationError
		if errors.As(err, &ve) {
			return nil, violationOf(ve)
		}
		return nil, fmt.Errorf("codemode: validating the answer: %w", err)
	}
	return json.RawMessage(bytes.TrimSpace(raw)), nil
}

// safeValidate turns a panic of the library into an error: the answer never passes by accident.
func safeValidate(s *jsonschema.Schema, inst any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("codemode: the validator failed: %v", r)
		}
	}()
	return s.Validate(inst)
}

// findBadNumber returns the location of the first number the library could not handle in bounded
// time: more than 64 significant digits, an exponent outside +-400 or a value outside float64.
func findBadNumber(v any, loc []string) ([]string, bool) {
	switch x := v.(type) {
	case json.Number:
		if !domain.NumberInBounds(string(x)) {
			return loc, true
		}
	case []any:
		for i, e := range x {
			if l, bad := findBadNumber(e, append(loc, strconv.Itoa(i))); bad {
				return l, true
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if l, bad := findBadNumber(x[k], append(loc, k)); bad {
				return l, true
			}
		}
	}
	return nil, false
}

// singleText returns the text of a content array that holds exactly one text block.
func singleText(content json.RawMessage, maxBytes int) (string, error) {
	if len(content) > maxEscapedFactor*maxBytes+1024 {
		return "", ErrAnswerTooLarge
	}
	var blocks []struct {
		Type string  `json:"type"`
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(content, &blocks); err != nil {
		return "", Violation{Pointer: "", Expected: "content array"}
	}
	if len(blocks) != 1 || blocks[0].Type != "text" || blocks[0].Text == nil {
		return "", Violation{Pointer: "", Expected: "one text block"}
	}
	return *blocks[0].Text, nil
}

// compiled returns the compiled schema, from the cache when it is there.
func (v *AnswerValidator) compiled(outputSchema []byte) (*jsonschema.Schema, error) {
	key, err := DigestJSON(outputSchema)
	if err != nil {
		return nil, fmt.Errorf("codemode: the output schema is not usable: %w", err)
	}
	v.mu.Lock()
	s, ok := v.schemas[key]
	v.mu.Unlock()
	if ok {
		return s, nil
	}
	s, err = compileOutputSchema(outputSchema)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.schemas) >= maxCachedSchemas {
		clear(v.schemas)
	}
	v.schemas[key] = s
	return s, nil
}

func compileOutputSchema(raw []byte) (*jsonschema.Schema, error) {
	// What runs is a copy rebuilt from the allowlisted keywords (no pattern, no format), so it is
	// exactly what domain.ParseSchema checked.
	doc, issues := domain.OutputSchemaDocument(raw)
	if len(issues) > 0 {
		return nil, fmt.Errorf("codemode: the output schema is not usable: %s: %s", issues[0].Pointer, issues[0].Reason)
	}
	return compileDocument(doc)
}

// outputSchemaID names the compiled schema. It is absolute, so the library never resolves it
// against the working directory, which an error would then show.
const outputSchemaID = "urn:codemode:output"

func compileDocument(doc any) (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(noLoader{})
	if err := c.AddResource(outputSchemaID, doc); err != nil {
		return nil, fmt.Errorf("codemode: the output schema is not usable: %w", err)
	}
	s, err := c.Compile(outputSchemaID)
	if err != nil {
		return nil, fmt.Errorf("codemode: the output schema is not usable: %w", err)
	}
	return s, nil
}

// leaf is one failure: where (a location, and a missing property below it) and what was expected.
type leaf struct {
	loc      []string
	missing  *string
	expected string
}

func (l leaf) segment(i int) string {
	if i < len(l.loc) {
		return l.loc[i]
	}
	return *l.missing
}

func (l leaf) len() int {
	if l.missing != nil {
		return len(l.loc) + 1
	}
	return len(l.loc)
}

// less orders leaves by their location segment by segment, then by what was expected.
func (l leaf) less(o leaf) bool {
	for i := 0; i < l.len() && i < o.len(); i++ {
		if c := strings.Compare(l.segment(i), o.segment(i)); c != 0 {
			return c < 0
		}
	}
	if l.len() != o.len() {
		return l.len() < o.len()
	}
	return l.expected < o.expected
}

// violationOf reports the smallest leaf of the error tree, so the same answer gives the same
// Violation whatever order the library walked the members in. Comparing leaves allocates nothing;
// the pointer is built, and clipped, for the winner only.
func violationOf(ve *jsonschema.ValidationError) Violation {
	var best leaf
	found := false
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) > 0 {
			for _, c := range e.Causes {
				walk(c)
			}
			return
		}
		l := leafOf(e)
		if !found || l.less(best) {
			best, found = l, true
		}
	}
	walk(ve)
	var b strings.Builder
	for i := 0; i < best.len() && b.Len() < maxPointerBytes; i++ {
		b.WriteByte('/')
		b.WriteString(escapePointer(best.segment(i)))
	}
	return Violation{Pointer: clipPointer(b.String()), Expected: best.expected}
}

func leafOf(ve *jsonschema.ValidationError) leaf {
	switch k := ve.ErrorKind.(type) {
	case *kind.Type:
		return leaf{loc: ve.InstanceLocation, expected: strings.Join(k.Want, "|")}
	case *kind.Required:
		name := ""
		if len(k.Missing) > 0 {
			name = k.Missing[0]
		}
		return leaf{loc: ve.InstanceLocation, missing: &name, expected: "required"}
	default:
		return leaf{loc: ve.InstanceLocation, expected: strings.Join(ve.ErrorKind.KeywordPath(), "/")}
	}
}

// maxPointerBytes bounds a pointer in a Violation (an answer can nest long names).
const maxPointerBytes = 1024

func clipPointer(s string) string {
	if len(s) <= maxPointerBytes {
		return s
	}
	n := maxPointerBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func pointerOf(loc []string) string {
	var b strings.Builder
	for _, p := range loc {
		b.WriteByte('/')
		b.WriteString(escapePointer(p))
	}
	return b.String()
}

func escapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}
