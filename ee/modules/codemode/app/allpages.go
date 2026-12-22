// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// readAll answers a call of a <function>_all (design 6.3): every page of variant v, from the first
// to the end, as one list. Every page is a call and is decoded and checked; a page that fails
// fails the whole list, and a limit ends the run. A partial list is never returned.
func (x *execution) readAll(ctx context.Context, e entry, v domain.Variant, args map[string]json.RawMessage) (Reply, *runEnd) {
	pg := *v.Paging
	var items []json.RawMessage
	size := len("[]")
	for next := pg.FirstArgs(args); next != nil; {
		value, reply, stop := x.callOnce(ctx, e, v, next)
		if stop != nil || reply != nil {
			return deref(reply), stop
		}
		page, err := pg.Read(next, value)
		switch {
		case errors.Is(err, domain.ErrPagingBroken):
			return Reply{}, x.violation(e, fmt.Sprintf(msgPagingBroken, e.ref))
		case err != nil:
			// The value matched the contract and the paging was checked against it, so this is the
			// gateway's own fault: fail closed.
			x.d.Logger.Error("codemode: page not read", "run", x.runID, "tool", e.ref, "err", err.Error())
			return Reply{}, ending(domain.ErrUnavailable, msgInternal)
		}
		for _, it := range page.Items {
			size += len(it) + len(",")
		}
		if size > domain.MaxAnswerBytes {
			return Reply{}, limitEnding(domain.LimitAnswerSize, fmt.Sprintf(msgAnswerSize, e.ref))
		}
		items = append(items, page.Items...)
		next = page.Next
	}
	var b bytes.Buffer
	b.WriteByte('[')
	for i, it := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(it)
	}
	b.WriteByte(']')
	return Reply{OK: true, Value: b.Bytes()}, nil
}
