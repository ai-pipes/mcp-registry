// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"fmt"
	"strings"
)

// Paging says how a variant's list is read past its first page (design 5.1). Items, HasMore and
// NextOffset are JSON Pointers into the output; "" is the whole value. Items points to a list or a
// nullable list (null is an empty page), HasMore to a (nullable) boolean, NextOffset to a
// (nullable) integer.
type Paging struct {
	Kind                              string // "page" | "offset"
	PageParam, OffsetParam, SizeParam string
	MaxSize                           int
	Items, HasMore, NextOffset        string
}

const (
	pagingPage   = "page"
	pagingOffset = "offset"
)

// Check reports what is wrong with p: its own fields, its parameters against the tool's input type
// (skipped when input is nil) and its pointers against the variant's output type (skipped when
// output is nil). The issues' pointers are relative to the paging object.
func (p Paging) Check(input, output *Type) []Issue {
	issues := p.checkFields()
	if p.Kind != pagingPage && p.Kind != pagingOffset {
		return issues
	}
	if input != nil {
		issues = append(issues, p.checkParams(input)...)
	}
	if output != nil {
		issues = append(issues, p.checkShape(output)...)
	}
	return issues
}

type namedString struct{ name, value string }

// strings are the string fields of p by their member names.
func (p Paging) strings() []namedString {
	return []namedString{
		{"kind", p.Kind},
		{"pageParam", p.PageParam},
		{"offsetParam", p.OffsetParam},
		{"sizeParam", p.SizeParam},
		{"items", p.Items},
		{"hasMore", p.HasMore},
		{"nextOffset", p.NextOffset},
	}
}

func (p Paging) checkFields() []Issue {
	var issues []Issue
	named := func(field, value string) {
		if value == "" {
			issues = append(issues, Issue{"/" + field, field + " must name an argument"})
		}
	}
	only := func(field, value, kind string) {
		if value != "" {
			issues = append(issues, Issue{"/" + field, field + " is only for " + kind + " paging"})
		}
	}
	switch p.Kind {
	case pagingPage:
		named("pageParam", p.PageParam)
		named("sizeParam", p.SizeParam)
		only("offsetParam", p.OffsetParam, pagingOffset)
		only("hasMore", p.HasMore, pagingOffset)
		only("nextOffset", p.NextOffset, pagingOffset)
	case pagingOffset:
		named("offsetParam", p.OffsetParam)
		named("sizeParam", p.SizeParam)
		only("pageParam", p.PageParam, pagingPage)
	default:
		return []Issue{{"/kind", `kind must be "page" or "offset"`}}
	}
	if p.MaxSize < 1 {
		issues = append(issues, Issue{"/maxSize", "maxSize must be at least 1"})
	}
	return issues
}

// checkParams checks that the page (or offset) and size parameters are numeric arguments. An input
// of unknown shape (KindObject) cannot be checked and is accepted.
func (p Paging) checkParams(input *Type) []Issue {
	if input.Kind == KindObject {
		return nil
	}
	var issues []Issue
	check := func(field, name string) {
		if name == "" {
			return
		}
		t := fieldType(input, name)
		switch {
		case t == nil:
			issues = append(issues, Issue{"/" + field, fmt.Sprintf("the input schema has no argument %q", name)})
		case !isNumeric(t):
			issues = append(issues, Issue{"/" + field, fmt.Sprintf("argument %q is not a number", name)})
		}
	}
	if p.Kind == pagingPage {
		check("pageParam", p.PageParam)
	} else {
		check("offsetParam", p.OffsetParam)
	}
	check("sizeParam", p.SizeParam)
	return issues
}

// checkShape checks that items points to a list and, for offset paging, hasMore to a boolean and
// nextOffset to an integer.
func (p Paging) checkShape(output *Type) []Issue {
	var issues []Issue
	check := func(field, ptr string, want Kind, what string) {
		t, err := resolvePointer(output, ptr)
		switch {
		case err != "":
			issues = append(issues, Issue{"/" + field, field + " " + err})
		case !isNullable(t, want):
			issues = append(issues, Issue{"/" + field, field + " must point to " + what})
		}
	}
	check("items", p.Items, KindList, "a list")
	if p.Kind == pagingOffset {
		check("hasMore", p.HasMore, KindBoolean, "a boolean")
		check("nextOffset", p.NextOffset, KindInteger, "an integer")
	}
	return issues
}

// fieldType is the type of the named field of a record, or nil.
func fieldType(t *Type, name string) *Type {
	if t.Kind != KindRecord {
		return nil
	}
	for _, f := range t.Fields {
		if f.Name == name {
			return f.Type
		}
	}
	return nil
}

// isNullable is true for a type of kind k or a union of one such type and null.
func isNullable(t *Type, k Kind) bool {
	if t.Kind == k {
		return true
	}
	if t.Kind != KindUnion || len(t.Options) != 2 {
		return false
	}
	a, b := t.Options[0].Kind, t.Options[1].Kind
	return (a == k && b == KindNull) || (a == KindNull && b == k)
}

// isNumeric is true for an integer or a number, possibly nullable, and for an argument of unknown
// type (KindObject, which cannot be checked).
func isNumeric(t *Type) bool {
	switch t.Kind {
	case KindInteger, KindNumber, KindObject:
		return true
	case KindUnion:
		numeric := false
		for _, o := range t.Options {
			switch o.Kind {
			case KindInteger, KindNumber, KindObject:
				numeric = true
			case KindNull:
			default:
				return false
			}
		}
		return numeric
	}
	return false
}

// resolvePointer follows a JSON Pointer through the fields of records, or says why it cannot.
func resolvePointer(t *Type, ptr string) (*Type, string) {
	if ptr == "" {
		return t, ""
	}
	if !validPointer(ptr) {
		return nil, "must be a JSON Pointer"
	}
	for _, tok := range strings.Split(ptr[1:], "/") {
		if t = fieldType(t, unescapeToken(tok)); t == nil {
			return nil, "points to no field of the output"
		}
	}
	return t, ""
}

// validPointer is true for a JSON Pointer (RFC 6901) other than "": a "/" first and every "~"
// escaping 0 or 1.
func validPointer(ptr string) bool {
	if !strings.HasPrefix(ptr, "/") {
		return false
	}
	for i := 0; i < len(ptr); i++ {
		if ptr[i] == '~' && (i+1 == len(ptr) || (ptr[i+1] != '0' && ptr[i+1] != '1')) {
			return false
		}
	}
	return true
}
