// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func args(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func strs(m map[string]json.RawMessage) map[string]string {
	if m == nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range m {
		out[k] = string(v)
	}
	return out
}

var (
	pagePaging   = Paging{Kind: "page", PageParam: "page", SizeParam: "per_page", MaxSize: 50, Items: "/items"}
	offsetPaging = Paging{Kind: "offset", OffsetParam: "skip", SizeParam: "top", MaxSize: 100, Items: "/items", HasMore: "/hasMore", NextOffset: "/next"}
)

func TestFirstArgs(t *testing.T) {
	in := args(t, `{"q":"x","per_page":3}`)
	got := strs(pagePaging.FirstArgs(in))
	if want := map[string]string{"q": `"x"`, "per_page": "50", "page": "1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if string(in["per_page"]) != "3" || in["page"] != nil {
		t.Fatal("the input map was changed")
	}
	got = strs(offsetPaging.FirstArgs(args(t, `{}`)))
	if want := map[string]string{"top": "100", "skip": "0"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
}

func TestReadPageKind(t *testing.T) {
	cur := pagePaging.FirstArgs(args(t, `{"q":"x"}`))
	p, err := pagePaging.Read(cur, json.RawMessage(`{"items":[1,{"a":2}]}`))
	if err != nil || len(p.Items) != 2 || string(p.Items[1]) != `{"a":2}` {
		t.Fatalf("%+v %v", p, err)
	}
	if want := map[string]string{"q": `"x"`, "per_page": "50", "page": "2"}; !reflect.DeepEqual(strs(p.Next), want) {
		t.Fatalf("next %v", strs(p.Next))
	}
	for _, empty := range []string{`{"items":[]}`, `{"items":null}`, `{}`} {
		p, err = pagePaging.Read(cur, json.RawMessage(empty))
		if err != nil || len(p.Items) != 0 || p.Next != nil {
			t.Fatalf("%s: %+v %v", empty, p, err)
		}
	}
	whole := Paging{Kind: "page", PageParam: "p", SizeParam: "s", MaxSize: 5}
	p, err = whole.Read(whole.FirstArgs(nil), json.RawMessage(`[1,2]`))
	if err != nil || len(p.Items) != 2 || string(p.Next["p"]) != "2" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestReadOffsetKind(t *testing.T) {
	cur := offsetPaging.FirstArgs(nil)
	p, err := offsetPaging.Read(cur, json.RawMessage(`{"items":[1],"hasMore":true,"next":1}`))
	if err != nil || len(p.Items) != 1 || string(p.Next["skip"]) != "1" || string(p.Next["top"]) != "100" {
		t.Fatalf("%+v %v", p, err)
	}
	for _, end := range []string{`{"items":[1],"hasMore":false,"next":1}`, `{"items":[1],"hasMore":null}`, `{"items":[1]}`} {
		p, err = offsetPaging.Read(cur, json.RawMessage(end))
		if err != nil || len(p.Items) != 1 || p.Next != nil {
			t.Fatalf("%s: %+v %v", end, p, err)
		}
	}
	for _, broken := range []string{`{"items":[1],"hasMore":true,"next":null}`, `{"items":[1],"hasMore":true}`} {
		if _, err = offsetPaging.Read(cur, json.RawMessage(broken)); !errors.Is(err, ErrPagingBroken) {
			t.Fatalf("%s: %v", broken, err)
		}
	}
}

func TestReadRefusesWrongShapes(t *testing.T) {
	cur := offsetPaging.FirstArgs(nil)
	for _, bad := range []string{`[1]`, `{"items":{}}`, `{"items":[],"hasMore":"yes"}`, `{"items":[],"hasMore":true,"next":"a"}`, `{"items":[],"hasMore":true,"next":1.5}`, `nope`} {
		if _, err := offsetPaging.Read(cur, json.RawMessage(bad)); err == nil || errors.Is(err, ErrPagingBroken) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	nested := Paging{Kind: "page", PageParam: "p", SizeParam: "s", MaxSize: 5, Items: "/a/b~1c"}
	if p, err := nested.Read(nested.FirstArgs(nil), json.RawMessage(`{"a":{"b/c":[1]}}`)); err != nil || len(p.Items) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := nested.Read(nested.FirstArgs(nil), json.RawMessage(`{"a":5}`)); err == nil {
		t.Fatal("a non-object on the path")
	}
	if _, err := pagePaging.Read(args(t, `{"page":"x"}`), json.RawMessage(`{"items":[1]}`)); err == nil {
		t.Fatal("a non-numeric page")
	}
}

func TestParsePaging(t *testing.T) {
	out := record(req("items", list(record(field("id", tInteger)))), req("hasMore", tBoolean), field("next", tInteger))
	p, issues := ParsePaging([]byte(`{"kind":"offset","offsetParam":"skip","sizeParam":"top","maxSize":100,"items":"/items","hasMore":"/hasMore","nextOffset":"/next"}`), out)
	if len(issues) > 0 || p == nil || *p != offsetPaging {
		t.Fatalf("%+v %v", p, issues)
	}
	for _, none := range []string{`"none"`} {
		if p, issues := ParsePaging([]byte(none), out); p != nil || len(issues) > 0 {
			t.Fatalf("%s: %+v %v", none, p, issues)
		}
	}
	bad := map[string]string{
		`null`:    `the paging must be an object or "none"`,
		`"other"`: `the paging must be an object or "none"`,
		`{"kind":"page","pageParam":"p","sizeParam":"s","maxSize":5,"items":"/nope"}`:        "items points to no field of the output",
		`{"kind":"page","pageParam":"p","sizeParam":"s","maxSize":0,"items":"/items"}`:       "maxSize must be at least 1",
		`{"kind":"page","pageParam":"p","sizeParam":"s","maxSize":5,"items":"/items","x":1}`: "unknown field",
		`{"kind":"page","pageParam":"a\u0000","sizeParam":"s","maxSize":5,"items":"/items"}`: UnstorableText,
		`not json`: "the paging is not valid JSON",
	}
	for raw, reason := range bad {
		p, issues := ParsePaging([]byte(raw), out)
		found := false
		for _, is := range issues {
			found = found || is.Reason == reason
		}
		if p != nil || !found {
			t.Errorf("%s: %+v %v", raw, p, issues)
		}
	}
	if p, issues := ParsePaging([]byte(`{"kind":"page","pageParam":"p","sizeParam":"s","maxSize":5,"items":"/whatever"}`), nil); p == nil || len(issues) > 0 {
		t.Fatalf("without an output type the pointers are not checked: %v", issues)
	}
}
