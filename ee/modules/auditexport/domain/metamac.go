// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"bytes"
	"strconv"
	"time"
)

// The tags that open the v1 encodings of the chain's own metadata, so none reads as another.
const (
	rowTag     = "audit.chainrow.v1"
	segmentTag = "audit.segment.v1"
	anchorTag  = "audit.anchor.v1"
	headTag    = "audit.head.v1"
)

// The v1 encodings below are stable surface, as Canonical: each field an 8-byte big-endian length
// and the bytes (a null field the length 0xFFFFFFFFFFFFFFFF), numbers in decimal, times as
// Canonical writes them, hashes as their raw bytes.

// CanonicalRow is a chain row's metadata (row_mac covers it): the tag, seq, audit_id, at, action,
// hash. It keeps the row's copies of at and action, which judge a record once it is gone.
func CanonicalRow(seq, auditID int64, at time.Time, action string, hash []byte) []byte {
	return encode(rowTag, num(seq), num(auditID), str(at.UTC().Format(atLayout)), str(action), raw(hash))
}

// CanonicalSegment is a segment's row (seg_mac covers it): the tag, id, from_seq, fingerprint.
func CanonicalSegment(id, fromSeq int64, fingerprint *string) []byte {
	return encode(segmentTag, num(id), num(fromSeq), fingerprint)
}

// CanonicalAnchor is the anchor (its MAC covers it): the tag, seq, hash.
func CanonicalAnchor(seq int64, hash []byte) []byte {
	return encode(anchorTag, num(seq), raw(hash))
}

// CanonicalHead is the chain's head as the state row holds it (head_mac covers it): the tag,
// last_seq, last_hash.
func CanonicalHead(seq int64, hash []byte) []byte {
	return encode(headTag, num(seq), raw(hash))
}

// KeyedMAC is the MAC of data with no predecessor; nil without a key.
func KeyedMAC(m MAC, data []byte) []byte {
	if m == nil {
		return nil
	}
	return m.Sum(nil, data)
}

// MACMatches says whether mac is data's MAC under m.
func MACMatches(m MAC, data, mac []byte) bool {
	return mac != nil && bytes.Equal(KeyedMAC(m, data), mac)
}

func encode(tag string, fields ...*string) []byte {
	b := appendField(nil, &tag)
	for _, f := range fields {
		b = appendField(b, f)
	}
	return b
}

func num(n int64) *string { s := strconv.FormatInt(n, 10); return &s }

func str(s string) *string { return &s }

func raw(b []byte) *string {
	if b == nil {
		return nil
	}
	s := string(b)
	return &s
}
