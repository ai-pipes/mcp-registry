// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"reflect"
	"testing"
)

func pageInput() *Type {
	return record(field("page", tInteger), field("per_page", union(tNumber, tNull)), field("q", tString))
}

func offsetOutput() *Type {
	return record(
		req("data", record(req("items", list(tString)))),
		req("more", tBoolean), field("next", tInteger), field("name", tString),
	)
}

func TestPagingCheckAccepts(t *testing.T) {
	page := Paging{Kind: "page", PageParam: "page", SizeParam: "per_page", MaxSize: 50, Items: ""}
	if issues := page.Check(pageInput(), list(tObject)); len(issues) > 0 {
		t.Fatalf("page: %v", issues)
	}
	offset := Paging{
		Kind: "offset", OffsetParam: "page", SizeParam: "per_page", MaxSize: 1,
		Items: "/data/items", HasMore: "/more", NextOffset: "/next",
	}
	if issues := offset.Check(pageInput(), offsetOutput()); len(issues) > 0 {
		t.Fatalf("offset: %v", issues)
	}
	if issues := offset.Check(nil, nil); len(issues) > 0 {
		t.Fatalf("without types: %v", issues)
	}
}

func TestPagingCheckAcceptsNullableAndUnknown(t *testing.T) {
	// null items is an empty page; a null hasMore or nextOffset is read as the end.
	output := record(
		req("items", union(tNull, list(tString))), req("more", union(tBoolean, tNull)), field("next", union(tInteger, tNull)),
	)
	p := Paging{Kind: "offset", OffsetParam: "o", SizeParam: "s", MaxSize: 5, Items: "/items", HasMore: "/more", NextOffset: "/next"}
	// An input of unknown shape, and arguments of unknown type, cannot be checked: accepted.
	for _, input := range []*Type{tObject, record(field("o", tObject), field("s", union(tObject, tNull)))} {
		if issues := p.Check(input, output); len(issues) > 0 {
			t.Errorf("Check(%s) = %v, want none", dump(input), issues)
		}
	}
}

func TestPagingCheckRefuses(t *testing.T) {
	cases := []struct {
		name   string
		p      Paging
		input  *Type
		output *Type
		want   []Issue
	}{
		{
			"pageParam is not an argument",
			Paging{Kind: "page", PageParam: "p", SizeParam: "per_page", MaxSize: 5},
			pageInput(), list(tString),
			[]Issue{{"/pageParam", `the input schema has no argument "p"`}},
		},
		{
			"params are not numbers",
			Paging{Kind: "page", PageParam: "q", SizeParam: "per_page", MaxSize: 5},
			record(field("q", tString), field("per_page", union(tString, tInteger))), list(tString),
			[]Issue{{"/pageParam", `argument "q" is not a number`}, {"/sizeParam", `argument "per_page" is not a number`}},
		},
		{
			"input is not an object",
			Paging{Kind: "offset", OffsetParam: "o", SizeParam: "s", MaxSize: 5, Items: "/data/items", HasMore: "/more", NextOffset: "/next"},
			tString, offsetOutput(),
			[]Issue{{"/offsetParam", `the input schema has no argument "o"`}, {"/sizeParam", `the input schema has no argument "s"`}},
		},
		{
			"items is not a list",
			Paging{Kind: "page", PageParam: "page", SizeParam: "per_page", MaxSize: 5, Items: "/data"},
			pageInput(), offsetOutput(),
			[]Issue{{"/items", "items must point to a list"}},
		},
		{
			"nullable, but not only with null",
			Paging{Kind: "offset", OffsetParam: "page", SizeParam: "per_page", MaxSize: 5, Items: "/items", HasMore: "/more", NextOffset: "/next"},
			pageInput(), record(
				req("items", union(list(tString), tString)), req("more", union(tBoolean, tNull, tString)),
				req("next", union(tNumber, tNull)),
			),
			[]Issue{
				{"/items", "items must point to a list"},
				{"/hasMore", "hasMore must point to a boolean"},
				{"/nextOffset", "nextOffset must point to an integer"},
			},
		},
		{
			"hasMore is not a boolean, nextOffset is not an integer",
			Paging{Kind: "offset", OffsetParam: "page", SizeParam: "per_page", MaxSize: 5, Items: "/data/items", HasMore: "/name", NextOffset: "/more"},
			pageInput(), offsetOutput(),
			[]Issue{{"/hasMore", "hasMore must point to a boolean"}, {"/nextOffset", "nextOffset must point to an integer"}},
		},
		{
			"pointers that point nowhere",
			Paging{Kind: "offset", OffsetParam: "page", SizeParam: "per_page", MaxSize: 5, Items: "/data/missing", HasMore: "more", NextOffset: "/next/x~2"},
			pageInput(), offsetOutput(),
			[]Issue{
				{"/items", "items points to no field of the output"},
				{"/hasMore", "hasMore must be a JSON Pointer"},
				{"/nextOffset", "nextOffset must be a JSON Pointer"},
			},
		},
		{
			"maxSize below 1",
			Paging{Kind: "page", PageParam: "page", SizeParam: "per_page", MaxSize: 0},
			nil, nil,
			[]Issue{{"/maxSize", "maxSize must be at least 1"}},
		},
		{
			"unknown kind",
			Paging{Kind: "cursor"},
			pageInput(), list(tString),
			[]Issue{{"/kind", `kind must be "page" or "offset"`}},
		},
		{
			"fields of the other kind, names missing",
			Paging{Kind: "page", OffsetParam: "o", HasMore: "/a", NextOffset: "/b", MaxSize: 1},
			nil, nil,
			[]Issue{
				{"/pageParam", "pageParam must name an argument"},
				{"/sizeParam", "sizeParam must name an argument"},
				{"/offsetParam", "offsetParam is only for offset paging"},
				{"/hasMore", "hasMore is only for offset paging"},
				{"/nextOffset", "nextOffset is only for offset paging"},
			},
		},
		{
			"offset with a page parameter",
			Paging{Kind: "offset", PageParam: "page", OffsetParam: "", SizeParam: "s", MaxSize: 1},
			nil, nil,
			[]Issue{{"/offsetParam", "offsetParam must name an argument"}, {"/pageParam", "pageParam is only for page paging"}},
		},
	}
	for _, c := range cases {
		if got := c.p.Check(c.input, c.output); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
