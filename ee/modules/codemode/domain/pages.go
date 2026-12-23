// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrPagingBroken ends the run with kind contract: the tool says there is more and not where.
var ErrPagingBroken = errors.New("codemode: hasMore is true and nextOffset is null")

// Page is one page of a list. Next holds the arguments of the next call; nil means the list ended.
type Page struct {
	Items []json.RawMessage
	Next  map[string]json.RawMessage
}

// ParsePaging reads the paging of a variant given as JSON: the paging object, or the string "none"
// for a tool that does not page, which gives nil. null is an issue: whoever enables a tool states
// its paging. The pointers are checked against output when it
// is not nil. The issues' pointers are relative to the paging object.
func ParsePaging(raw []byte, output *Type) (*Paging, []Issue) {
	if len(raw) > maxPackBytes {
		return nil, []Issue{{"", "the paging is larger than 1 MiB"}}
	}
	doc, err := decodeJSON(raw)
	if err != nil {
		return nil, []Issue{{"", "the paging is not valid JSON"}}
	}
	switch v := doc.(type) {
	case string:
		if v == "none" {
			return nil, nil
		}
	case map[string]any:
		r := &packReader{}
		r.nul(doc, "")
		p := r.paging(v, "", output)
		if len(r.issues) > 0 {
			return nil, storable(r.issues)
		}
		return p, nil
	}
	return nil, []Issue{{"", `the paging must be an object or "none"`}}
}

// FirstArgs is args with the size set to MaxSize and the first page (1) or offset (0) selected.
// It does not change args.
func (p Paging) FirstArgs(args map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(args)+2)
	for k, v := range args {
		out[k] = v
	}
	out[p.SizeParam] = json.RawMessage(strconv.Itoa(p.MaxSize))
	if p.Kind == pagingPage {
		out[p.PageParam] = json.RawMessage("1")
	} else {
		out[p.OffsetParam] = json.RawMessage("0")
	}
	return out
}

// Read splits the value a call with args returned into its items and the arguments of the next
// call. A list that is null or missing is an empty page. For page paging the list ends at the first
// empty page; for offset paging when hasMore is false or null.
func (p Paging) Read(args map[string]json.RawMessage, value json.RawMessage) (Page, error) {
	items, err := p.items(value)
	if err != nil {
		return Page{}, err
	}
	page := Page{Items: items}
	if p.Kind == pagingPage {
		if len(items) == 0 {
			return page, nil
		}
		n := 1
		if raw, ok := args[p.PageParam]; ok {
			if n, err = wholeNumber(raw); err != nil {
				return Page{}, fmt.Errorf("the page argument %q: %w", p.PageParam, err)
			}
		}
		page.Next = p.next(args, p.PageParam, strconv.Itoa(n+1))
		return page, nil
	}
	more, err := at(value, p.HasMore)
	if err != nil {
		return Page{}, fmt.Errorf("hasMore: %w", err)
	}
	if isNull(more) {
		return page, nil
	}
	var hasMore bool
	if err := json.Unmarshal(more, &hasMore); err != nil {
		return Page{}, errors.New("hasMore is not a boolean")
	}
	if !hasMore {
		return page, nil
	}
	next, err := at(value, p.NextOffset)
	if err != nil {
		return Page{}, fmt.Errorf("nextOffset: %w", err)
	}
	if isNull(next) {
		return Page{}, ErrPagingBroken
	}
	n, err := wholeNumber(next)
	if err != nil {
		return Page{}, fmt.Errorf("nextOffset: %w", err)
	}
	page.Next = p.next(args, p.OffsetParam, strconv.Itoa(n))
	return page, nil
}

func (p Paging) next(args map[string]json.RawMessage, param, value string) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(args)+1)
	for k, v := range args {
		out[k] = v
	}
	out[param] = json.RawMessage(value)
	return out
}

func (p Paging) items(value json.RawMessage) ([]json.RawMessage, error) {
	raw, err := at(value, p.Items)
	if err != nil {
		return nil, fmt.Errorf("items: %w", err)
	}
	if isNull(raw) {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, errors.New("items is not a list")
	}
	return items, nil
}

// isNull is true for JSON null and for a value that is missing.
func isNull(raw json.RawMessage) bool { return raw == nil || string(bytes.TrimSpace(raw)) == "null" }

// at follows a JSON Pointer through objects. A member that is missing gives nil (read as null).
func at(value json.RawMessage, ptr string) (json.RawMessage, error) {
	if ptr == "" {
		if !json.Valid(value) {
			return nil, errors.New("the value is not JSON")
		}
		return value, nil
	}
	cur := value
	for _, tok := range strings.Split(ptr[1:], "/") {
		var m map[string]json.RawMessage
		if isNull(cur) {
			return nil, nil
		}
		if err := json.Unmarshal(cur, &m); err != nil {
			return nil, errors.New("the value is not as the paging expects")
		}
		cur = m[unescapeToken(tok)]
	}
	return cur, nil
}

// wholeNumber reads a JSON number that is an integer (1 and 1.0 are the same).
func wholeNumber(raw json.RawMessage) (int, error) {
	f, err := strconv.ParseFloat(string(bytes.TrimSpace(raw)), 64)
	if err != nil || f != float64(int64(f)) || f < 0 || f > 1<<53 {
		return 0, errors.New("not a whole number")
	}
	return int(f), nil
}
