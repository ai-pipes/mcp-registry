// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package typegen

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// typeSpace names and writes out the types of one tool (design 6.1, 6.2). A record becomes a
// TypedDict in the functional form (its keys stay the upstream field names, whatever they are);
// a list, map, union or literal used at two places of a schema (a $ref to one $defs entry) becomes
// a type alias, so a schema's text is written once however often it is referred to. Every other
// type is written in place.
//
// A type is named by the function's PascalCase prefix plus its path: the argument or "Result",
// then a field's name in PascalCase, "Item" for a list's element, "Value" for a map's and
// "Option<n>" for a union's option when two or more options need a name. Two types of the same
// tool that get the same name are told apart by a number ("Name2", "Name3"): the numbering depends
// on this tool's contract alone. Names shared with another tool are a Collision (generate.go).
type typeSpace struct {
	prefix string
	uses   map[*domain.Type]int    // how often each type is referred to, from count
	names  map[*domain.Type]string // the named types
	taken  map[string]bool
	next   map[string]int // per plain name, the number to try first when it is taken again
	order  []string       // the names in the order they were given
	defs   []string       // definition lines, a type after the types it refers to
	size   int            // the bytes of defs
}

func newTypeSpace(prefix string) *typeSpace {
	return &typeSpace{
		prefix: prefix,
		uses:   map[*domain.Type]int{},
		names:  map[*domain.Type]string{},
		taken:  map[string]bool{},
		next:   map[string]int{},
	}
}

// count records the references of t and, at its first, of its parts. A type reached twice is a
// shared one: count does not walk it again, so the work is linear in the schema.
func (s *typeSpace) count(t *domain.Type) {
	if s.uses[t]++; s.uses[t] > 1 {
		return
	}
	if t.Elem != nil {
		s.count(t.Elem)
	}
	for _, f := range t.Fields {
		s.count(f.Type)
	}
	for _, o := range t.Options {
		s.count(o)
	}
}

// expr is the Python type expression of t found at path, defining the named types it needs. The
// schema t belongs to must have been counted.
func (s *typeSpace) expr(t *domain.Type, path []string) string {
	if name, ok := s.names[t]; ok {
		return name
	}
	if !s.needsName(t) {
		return s.inline(t, path)
	}
	name := s.give(path)
	s.names[t] = name
	var line string
	if t.Kind == domain.KindRecord {
		line = name + " = TypedDict(" + pyString(name) + ", {" + s.fields(t, path) + "})"
	} else {
		line = name + " = " + s.inline(t, path)
	}
	s.defs = append(s.defs, line)
	s.size += len(line) + 1
	return name
}

// needsName is true for a record, and for a composite type referred to more than once.
func (s *typeSpace) needsName(t *domain.Type) bool {
	switch t.Kind {
	case domain.KindRecord:
		return true
	case domain.KindLiteral, domain.KindList, domain.KindMap, domain.KindUnion:
		return s.uses[t] > 1
	}
	return false
}

// give is a fresh name for path, numbered when the plain one is taken. The numbers tried for a
// plain name are remembered, so many types meeting at one name cost linear time.
func (s *typeSpace) give(path []string) string {
	base := typeName(s.prefix, path)
	name := base
	if s.taken[name] {
		n := max(s.next[base], 2)
		for name = base + strconv.Itoa(n); s.taken[name]; name = base + strconv.Itoa(n) {
			n++
		}
		s.next[base] = n + 1
	}
	s.taken[name] = true
	s.order = append(s.order, name)
	return name
}

// inline is t written in place: its parts by expr.
func (s *typeSpace) inline(t *domain.Type, path []string) string {
	switch t.Kind {
	case domain.KindString:
		return "str"
	case domain.KindInteger:
		return "int"
	case domain.KindNumber:
		return "float"
	case domain.KindBoolean:
		return "bool"
	case domain.KindNull:
		return "None"
	case domain.KindLiteral:
		lits := make([]string, len(t.Literals))
		for i, l := range t.Literals {
			lits[i] = literal(l)
		}
		return "Literal[" + strings.Join(lits, ", ") + "]"
	case domain.KindList:
		return "list[" + s.expr(t.Elem, with(path, "Item")) + "]"
	case domain.KindMap:
		return "dict[str, " + s.expr(t.Elem, with(path, "Value")) + "]"
	case domain.KindUnion:
		return s.union(t, path)
	}
	return "object" // KindObject; a record always has a name (expr)
}

// union writes the options of t joined by "|". Options that are written in place need no path of
// their own; when only one option needs one it takes the union's path, so a nullable record is
// named as if it were not nullable.
func (s *typeSpace) union(t *domain.Type, path []string) string {
	composite := 0
	for _, o := range t.Options {
		if isComposite(o) {
			composite++
		}
	}
	parts := make([]string, len(t.Options))
	for i, o := range t.Options {
		p := path
		if composite > 1 && isComposite(o) {
			p = with(path, "Option"+strconv.Itoa(i+1))
		}
		parts[i] = s.expr(o, p)
	}
	return strings.Join(parts, " | ")
}

// isComposite is true for a type with parts that may need names of their own.
func isComposite(t *domain.Type) bool {
	switch t.Kind {
	case domain.KindRecord, domain.KindList, domain.KindMap:
		return true
	}
	return false
}

// fields is the body of a record's TypedDict: each upstream field name as a string key, a field
// not in required as NotRequired.
func (s *typeSpace) fields(t *domain.Type, path []string) string {
	parts := make([]string, len(t.Fields))
	for i, f := range t.Fields {
		e := s.expr(f.Type, with(path, pascal(f.Name)))
		if !f.Required {
			e = "NotRequired[" + e + "]"
		}
		parts[i] = pyString(f.Name) + ": " + e
	}
	return strings.Join(parts, ", ")
}

// literal is a Literals entry as Python: a string literal, an integer, True, False or None.
func literal(v any) string {
	switch x := v.(type) {
	case string:
		return pyString(x)
	case bool:
		if x {
			return "True"
		}
		return "False"
	case json.Number:
		if n, ok := wholeNumber(x); ok {
			return n
		}
	}
	return "None"
}

// argumentType is the type of a variant's selecting argument: Literal of its value. A number that
// is not whole cannot be a Literal (Python has no float literals), so it is typed float, and the
// gateway still compares the value.
func argumentType(v any) string {
	if n, ok := v.(json.Number); ok {
		if _, whole := wholeNumber(n); !whole {
			return "float"
		}
	}
	return "Literal[" + literal(v) + "]"
}

// wholeNumber is n as a Python integer when it is a whole number within int64 (2.0 and 2e0 are 2).
func wholeNumber(n json.Number) (string, bool) {
	if i, err := strconv.ParseInt(string(n), 10, 64); err == nil {
		return strconv.FormatInt(i, 10), true
	}
	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil || f != math.Trunc(f) || math.Abs(f) >= 1<<63 {
		return "", false
	}
	return strconv.FormatInt(int64(f), 10), true
}

// with is path plus one more segment, never sharing path's backing array.
func with(path []string, seg string) []string {
	p := make([]string, len(path), len(path)+1)
	copy(p, path)
	return append(p, seg)
}
