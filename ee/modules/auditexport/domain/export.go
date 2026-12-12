// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"
)

// ExportRecord is the v1 export of the chain row seq sealing the record auditID (stable surface):
// one JSON object with the keys v, seq, id, at, action, actorId, target, ip, requestId, via, meta
// and hash, in that order. at is the canonical timestamp (UTC, microseconds), meta the stored
// jsonb's text as printed (null when the column is null), hash lower-case hex (null in an unkeyed
// segment). A record that is gone (r nil: a sink that starts behind retention) is
// {"v":1,"seq":<seq>,"id":<id>,"pruned":true}.
func ExportRecord(seq int64, r *Record, hash []byte, auditID int64) []byte {
	b := []byte(`{"v":1,"seq":`)
	b = strconv.AppendInt(b, seq, 10)
	b = append(b, `,"id":`...)
	b = strconv.AppendInt(b, auditID, 10)
	if r == nil {
		return append(b, `,"pruned":true}`...)
	}
	at := r.At.UTC().Format(atLayout)
	b = appendString(append(b, `,"at":`...), &at)
	b = appendString(append(b, `,"action":`...), &r.Action)
	b = appendString(append(b, `,"actorId":`...), r.ActorID)
	b = appendString(append(b, `,"target":`...), r.Target)
	b = appendString(append(b, `,"ip":`...), r.IP)
	b = appendString(append(b, `,"requestId":`...), r.RequestID)
	b = appendString(append(b, `,"via":`...), r.Via)
	b = append(b, `,"meta":`...)
	if r.MetaText == "" {
		b = append(b, "null"...)
	} else {
		b = append(b, r.MetaText...)
	}
	b = append(b, `,"hash":`...)
	if hash == nil {
		b = append(b, "null"...)
	} else {
		b = append(append(append(b, '"'), hex.EncodeToString(hash)...), '"')
	}
	return append(b, '}')
}

// appendString appends s as a JSON string (without HTML escaping), null for nil.
func appendString(b []byte, s *string) []byte {
	if s == nil {
		return append(b, "null"...)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(*s) // a string always encodes
	return append(b, bytes.TrimSuffix(buf.Bytes(), []byte("\n"))...)
}

// Back-off of a failing sink: BackoffBase after the first failure, doubling, at most BackoffMax.
// The cap bounds how long a sink stays quiet after its receiver is back: with 5 minutes a webhook
// down for 10 minutes delivered again only 218 s after it came back (load test of 2026-12-12).
const (
	BackoffBase = 2 * time.Second
	BackoffMax  = time.Minute
)

// Backoff is how long a sink waits after its failures-th failure in a row (0 for none).
func Backoff(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	d := BackoffBase
	for i := 1; i < failures; i++ {
		d *= 2
		if d >= BackoffMax {
			return BackoffMax
		}
	}
	return d
}
