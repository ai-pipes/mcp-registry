// Package schematest checks JSON documents against the REST contracts in compat/schemas (JSON
// Schema draft 2020-12, generated from packages/contracts by make compat-schemas). It is test
// support for the modules' http tests, never linked into a binary (internal/archtest
// TestNoBinaryLinksTestSupport).
//
// It implements exactly the keywords the exported schemas use: type, properties, required,
// additionalProperties (false or a schema), propertyNames, enum, const, items, minItems,
// maxItems, anyOf, oneOf, minimum, maximum, minLength, maxLength (in code points),
// pattern, format (uuid, date-time, uri as an absolute http(s) URL: every "uri" comes from the contracts' HttpUrl) and
// the annotations $schema and default. Any other keyword is an error, never skipped, so a contract
// that starts emitting one fails until it is implemented here (the compat harness uses a full
// validator library, which the modules' layers may not import). zod refinements are lost in the
// conversion and are not checked.
package schematest

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Dir is the directory of the exported schemas (compat/schemas).
func Dir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "compat", "schemas")
}

// Valid fails the test unless doc satisfies compat/schemas/<name>.json.
func Valid(t testing.TB, name, doc string) {
	t.Helper()
	if err := Check(name, doc); err != nil {
		t.Errorf("%v\n%s", err, doc)
	}
}

// ValidList fails the test unless doc is a JSON array whose every item satisfies the schema.
func ValidList(t testing.TB, name, doc string) {
	t.Helper()
	if err := CheckList(name, doc); err != nil {
		t.Errorf("%v\n%s", err, doc)
	}
}

// Check reports the first way doc does not satisfy compat/schemas/<name>.json.
func Check(name, doc string) error { return CheckIn(Dir(), name, doc) }

// CheckList is Check for a JSON array of documents of the schema.
func CheckList(name, doc string) error {
	schema, err := load(Dir(), name)
	if err != nil {
		return err
	}
	var items []any
	if err := json.Unmarshal([]byte(doc), &items); err != nil || items == nil {
		return fmt.Errorf("%s: not a JSON array", name)
	}
	for i, item := range items {
		if p := check(schema, item, "$["+strconv.Itoa(i)+"]"); p != "" {
			return fmt.Errorf("%s: %s", name, p)
		}
	}
	return nil
}

// CheckIn is Check against the schemas of dir.
func CheckIn(dir, name, doc string) error {
	schema, err := load(dir, name)
	if err != nil {
		return err
	}
	var value any
	if err := json.Unmarshal([]byte(doc), &value); err != nil {
		return fmt.Errorf("%s: not JSON: %w", name, err)
	}
	if p := check(schema, value, "$"); p != "" {
		return fmt.Errorf("%s: %s", name, p)
	}
	return nil
}

// Supported reports a keyword of the schema that Check does not implement, or a pattern that does
// not compile.
func Supported(name string) error {
	_, err := load(Dir(), name)
	return err
}

func load(dir, name string) (map[string]any, error) {
	if name == "" || strings.ContainsAny(name, `/\.`) {
		return nil, fmt.Errorf("invalid schema name %q", name)
	}
	raw, err := os.ReadFile(filepath.Join(dir, name+".json")) //nolint:gosec // G304: the name is checked above and the directory is fixed
	if err != nil {
		return nil, fmt.Errorf("schema %s: %w (run make compat-schemas)", name, err)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, fmt.Errorf("schema %s: %w", name, err)
	}
	if err := supported(schema, "$"); err != nil {
		return nil, fmt.Errorf("schema %s: %w", name, err)
	}
	return schema, nil
}

var (
	annotations = []string{"$schema", "default"}
	implemented = []string{
		"type", "properties", "required", "additionalProperties", "propertyNames", "enum", "const",
		"items", "minItems", "maxItems", "anyOf", "oneOf", "minimum", "maximum", "minLength",
		"maxLength", "pattern", "format",
	}
	formats = []string{"uuid", "date-time", "uri"}
)

// supported walks the whole schema once, so an unimplemented keyword fails even on a branch the
// document does not reach.
func supported(schema map[string]any, at string) error {
	for k, v := range schema {
		if !slices.Contains(implemented, k) && !slices.Contains(annotations, k) {
			return fmt.Errorf("%s: unimplemented keyword %s", at, k)
		}
		var subs []any
		switch k {
		case "properties":
			for _, sub := range v.(map[string]any) {
				subs = append(subs, sub)
			}
		case "items", "propertyNames":
			subs = append(subs, v)
		case "additionalProperties":
			if _, isBool := v.(bool); !isBool {
				subs = append(subs, v)
			}
		case "anyOf", "oneOf":
			subs = v.([]any)
		case "pattern":
			if _, err := regexp.Compile(v.(string)); err != nil {
				return fmt.Errorf("%s: pattern does not compile: %w", at, err)
			}
		case "format":
			if !slices.Contains(formats, v.(string)) {
				return fmt.Errorf("%s: unimplemented format %s", at, v)
			}
		}
		for _, sub := range subs {
			m, ok := sub.(map[string]any)
			if !ok {
				return fmt.Errorf("%s.%s: not a schema object", at, k)
			}
			if err := supported(m, at+"."+k); err != nil {
				return err
			}
		}
	}
	return nil
}

func jsonType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	}
	return "object"
}

func typeMatches(want string, v any) bool {
	if want == "integer" {
		f, ok := v.(float64)
		return ok && f == float64(int64(f))
	}
	return want == jsonType(v)
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func formatProblem(format, s string) string {
	switch format {
	case "uuid":
		if !uuidPattern.MatchString(s) {
			return "not a uuid"
		}
	case "date-time":
		if _, err := time.Parse(time.RFC3339Nano, s); err != nil {
			return "not a date-time"
		}
	case "uri":
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "not an http(s) URL"
		}
	}
	return ""
}

// check returns the first problem of v against schema, located by the JSON path at.
func check(schema map[string]any, v any, at string) string {
	if p := checkType(schema, v, at); p != "" {
		return p
	}
	if enum, ok := schema["enum"].([]any); ok && !slices.ContainsFunc(enum, func(e any) bool { return reflect.DeepEqual(e, v) }) {
		return at + ": not in the enum"
	}
	if c, ok := schema["const"]; ok && !reflect.DeepEqual(c, v) {
		return at + ": not the constant"
	}
	if p := checkAlternatives(schema, v, at); p != "" {
		return p
	}
	switch x := v.(type) {
	case float64:
		return checkNumber(schema, x, at)
	case string:
		return checkString(schema, x, at)
	case []any:
		return checkArray(schema, x, at)
	case map[string]any:
		return checkObject(schema, x, at)
	}
	return ""
}

func checkType(schema map[string]any, v any, at string) string {
	ty, ok := schema["type"]
	if !ok {
		return ""
	}
	var types []string
	switch x := ty.(type) {
	case string:
		types = []string{x}
	case []any:
		for _, e := range x {
			types = append(types, e.(string))
		}
	}
	if !slices.ContainsFunc(types, func(want string) bool { return typeMatches(want, v) }) {
		return at + ": type " + jsonType(v) + ", want " + strings.Join(types, "|")
	}
	return ""
}

func checkAlternatives(schema map[string]any, v any, at string) string {
	for _, key := range []string{"anyOf", "oneOf"} {
		alts, ok := schema[key].([]any)
		if !ok {
			continue
		}
		matched := 0
		for _, alt := range alts {
			if check(alt.(map[string]any), v, at) == "" {
				matched++
			}
		}
		switch {
		case matched == 0:
			return at + ": matches none of " + key
		case key == "oneOf" && matched > 1:
			return at + ": matches more than one of oneOf"
		}
	}
	return ""
}

func checkNumber(schema map[string]any, x float64, at string) string {
	if m, ok := schema["minimum"].(float64); ok && x < m {
		return fmt.Sprintf("%s: below the minimum %v", at, m)
	}
	if m, ok := schema["maximum"].(float64); ok && x > m {
		return fmt.Sprintf("%s: above the maximum %v", at, m)
	}
	return ""
}

func checkString(schema map[string]any, x, at string) string {
	n := float64(utf8.RuneCountInString(x))
	if m, ok := schema["minLength"].(float64); ok && n < m {
		return fmt.Sprintf("%s: shorter than %v", at, m)
	}
	if m, ok := schema["maxLength"].(float64); ok && n > m {
		return fmt.Sprintf("%s: longer than %v", at, m)
	}
	if f, ok := schema["format"].(string); ok {
		if p := formatProblem(f, x); p != "" {
			return at + ": " + p
		}
	}
	if p, ok := schema["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(x) {
		return at + ": does not match " + p
	}
	return ""
}

func checkArray(schema map[string]any, x []any, at string) string {
	n := float64(len(x))
	if m, ok := schema["minItems"].(float64); ok && n < m {
		return fmt.Sprintf("%s: fewer than %v items", at, m)
	}
	if m, ok := schema["maxItems"].(float64); ok && n > m {
		return fmt.Sprintf("%s: more than %v items", at, m)
	}
	if items, ok := schema["items"].(map[string]any); ok {
		for i, e := range x {
			if p := check(items, e, at+"["+strconv.Itoa(i)+"]"); p != "" {
				return p
			}
		}
	}
	return ""
}

func checkObject(schema map[string]any, obj map[string]any, at string) string {
	if req, ok := schema["required"].([]any); ok {
		for _, k := range req {
			if _, present := obj[k.(string)]; !present {
				return at + ": missing " + k.(string)
			}
		}
	}
	props, _ := schema["properties"].(map[string]any)
	names, _ := schema["propertyNames"].(map[string]any)
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	slices.Sort(keys) // the first problem is the same on every run
	for _, k := range keys {
		if names != nil {
			if p := check(names, k, ""); p != "" {
				return at + ": property name" + p
			}
		}
		sub, known := props[k].(map[string]any)
		if !known {
			switch extra := schema["additionalProperties"].(type) {
			case bool:
				if !extra {
					return at + ": extra field " + k
				}
				continue
			case map[string]any:
				sub = extra
			default:
				continue
			}
		}
		if p := check(sub, obj[k], at+"."+k); p != "" {
			return p
		}
	}
	return ""
}
