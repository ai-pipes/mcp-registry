// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// MaxAnswerBytes is the size limit of one tool answer (design section 9).
const MaxAnswerBytes = 2 << 20

// maxCachedSchemas bounds the compiled schemas an AnswerValidator keeps.
const maxCachedSchemas = 2000

// maxEscapedFactor bounds how much longer a JSON string literal can be than the text it holds
// (\u0000 is six bytes for one), so an oversize answer is refused before it is parsed.
const maxEscapedFactor = 6

// ErrAnswerTooLarge is returned for an answer over MaxAnswerBytes. It is a limit, not a Violation.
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
// is the result's content array and structured its structuredContent.
func (v *AnswerValidator) Decode(decode string, outputSchema []byte, content, structured json.RawMessage) (json.RawMessage, error) {
	var raw []byte
	switch decode {
	case "structured":
		if len(structured) > MaxAnswerBytes {
			return nil, ErrAnswerTooLarge
		}
		if len(bytes.TrimSpace(structured)) == 0 || string(bytes.TrimSpace(structured)) == "null" {
			return nil, Violation{Pointer: "", Expected: "structuredContent"}
		}
		raw = structured
	case "json-text":
		text, err := singleText(content)
		if err != nil {
			return nil, err
		}
		raw = []byte(text)
		if len(raw) > MaxAnswerBytes {
			return nil, ErrAnswerTooLarge
		}
	default:
		return nil, fmt.Errorf("codemode: unknown decode %q", decode)
	}
	schema, err := v.compiled(outputSchema)
	if err != nil {
		return nil, err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, Violation{Pointer: "", Expected: "JSON"}
	}
	if err := schema.Validate(inst); err != nil {
		var ve *jsonschema.ValidationError
		if errors.As(err, &ve) {
			return nil, violationOf(ve)
		}
		return nil, fmt.Errorf("codemode: validating the answer: %w", err)
	}
	return json.RawMessage(bytes.TrimSpace(raw)), nil
}

// singleText returns the text of a content array that holds exactly one text block.
func singleText(content json.RawMessage) (string, error) {
	if len(content) > maxEscapedFactor*MaxAnswerBytes+1024 {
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
	if _, issues := domain.ParseSchema(raw, domain.ModeOutput); len(issues) > 0 {
		return nil, fmt.Errorf("codemode: the output schema is not usable: %s: %s", issues[0].Pointer, issues[0].Reason)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("codemode: the output schema is not usable: %w", err)
	}
	// pattern is not validated (design 6.2): a regular expression is neither compiled nor run.
	doc = stripPattern(doc)
	c := jsonschema.NewCompiler()
	c.UseLoader(noLoader{})
	if err := c.AddResource("output.schema.json", doc); err != nil {
		return nil, fmt.Errorf("codemode: the output schema is not usable: %w", err)
	}
	s, err := c.Compile("output.schema.json")
	if err != nil {
		return nil, fmt.Errorf("codemode: the output schema is not usable: %w", err)
	}
	return s, nil
}

// Keywords whose value is a schema, a list of schemas, or a map of name to schema.
var (
	schemaKeywords    = []string{"items", "additionalProperties", "not", "if", "then", "else", "contains", "propertyNames", "unevaluatedItems", "unevaluatedProperties"}
	schemaListKeyword = []string{"allOf", "anyOf", "oneOf", "prefixItems", "items"}
	schemaMapKeywords = []string{"properties", "$defs", "definitions", "dependentSchemas"}
)

// stripPattern returns the schema without its pattern keywords. A property that is named
// "pattern", an enum or a const is data, not a keyword, and stays.
func stripPattern(v any) any {
	s, ok := v.(map[string]any)
	if !ok {
		return v
	}
	delete(s, "pattern")
	for _, k := range schemaKeywords {
		if sub, ok := s[k]; ok {
			s[k] = stripPattern(sub)
		}
	}
	for _, k := range schemaListKeyword {
		if list, ok := s[k].([]any); ok {
			for i := range list {
				list[i] = stripPattern(list[i])
			}
		}
	}
	for _, k := range schemaMapKeywords {
		if m, ok := s[k].(map[string]any); ok {
			for name := range m {
				m[name] = stripPattern(m[name])
			}
		}
	}
	return s
}

// violationOf reports the first leaf of the error tree, which is deterministic.
func violationOf(ve *jsonschema.ValidationError) Violation {
	for len(ve.Causes) > 0 {
		ve = ve.Causes[0]
	}
	ptr := pointerOf(ve.InstanceLocation)
	switch k := ve.ErrorKind.(type) {
	case *kind.Type:
		return Violation{Pointer: ptr, Expected: strings.Join(k.Want, "|")}
	case *kind.Required:
		name := ""
		if len(k.Missing) > 0 {
			name = k.Missing[0]
		}
		return Violation{Pointer: ptr + "/" + escapePointer(name), Expected: "required"}
	default:
		return Violation{Pointer: ptr, Expected: strings.Join(ve.ErrorKind.KeywordPath(), "/")}
	}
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
