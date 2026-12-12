// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package domain holds the audit export module's rules: the canonical encoding of an audit record,
// the hash chain over it, the retention rules per action prefix and the verdict on a record that
// is gone. Plain Go: the keyed hash is an interface the infra implements.
package domain

import (
	"encoding/binary"
	"strconv"
	"time"
)

// Record is one row of platform.audit_log as the chain sees it. MetaText is meta::text as Postgres
// prints it, "" when the column is null.
type Record struct {
	ID        int64
	At        time.Time
	ActorID   *string
	Action    string
	Target    *string
	MetaText  string
	IP        *string
	RequestID *string
	Via       *string
}

// atLayout is the canonical timestamp: UTC, microseconds (Postgres' precision).
const atLayout = "2006-01-02T15:04:05.000000Z"

// nullLength marks a null field in the canonical encoding.
const nullLength = ^uint64(0)

// Canonical is the v1 encoding that the chain hashes and that exports carry; it is stable
// surface. Each field in the order id, at, actor_id, action, target, meta, ip, request_id, via is
// an 8-byte big-endian length and the UTF-8 bytes; a null field is the length 0xFFFFFFFFFFFFFFFF
// and no bytes. The meta field is the stored jsonb's text, used as printed, never re-encoded.
func Canonical(r Record) []byte {
	var meta *string
	if r.MetaText != "" {
		meta = &r.MetaText
	}
	at := r.At.UTC().Format(atLayout)
	id := strconv.FormatInt(r.ID, 10)
	var b []byte
	for _, f := range []*string{&id, &at, r.ActorID, &r.Action, r.Target, meta, r.IP, r.RequestID, r.Via} {
		b = appendField(b, f)
	}
	return b
}

func appendField(b []byte, f *string) []byte {
	if f == nil {
		return binary.BigEndian.AppendUint64(b, nullLength)
	}
	b = binary.BigEndian.AppendUint64(b, uint64(len(*f)))
	return append(b, *f...)
}
