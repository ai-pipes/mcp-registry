// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"encoding/json"
	"testing"
	"time"
)

func TestExportRecordShape(t *testing.T) {
	at := mustTime(t, "2026-12-08T10:11:12.345678Z")
	full := Record{
		ID: 42, At: at, ActorID: sp("8a6e0804-2bd0-4672-b79d-d97027f9071a"), Action: "auth.login",
		Target: sp("t<1>&"), MetaText: `{"n": 1.0, "s": "\u00e9", "a": {"b": [1e2]}}`, IP: sp("192.0.2.1"),
		RequestID: sp("req-1"), Via: sp("session"),
	}
	for name, c := range map[string]struct {
		seq  int64
		r    *Record
		hash []byte
		id   int64
		want string
	}{
		"full": {
			7, &full,
			[]byte{0x00, 0xab, 0xFF},
			42,
			`{"v":1,"seq":7,"id":42,"at":"2026-12-08T10:11:12.345678Z","action":"auth.login",` +
				`"actorId":"8a6e0804-2bd0-4672-b79d-d97027f9071a","target":"t<1>&",` +
				`"ip":"192.0.2.1","requestId":"req-1","via":"session",` +
				`"meta":{"n": 1.0, "s": "\u00e9", "a": {"b": [1e2]}},"hash":"00abff"}`,
		},
		"nulls": {
			1, &Record{ID: 3, At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600)), Action: "x"}, nil, 3,
			`{"v":1,"seq":1,"id":3,"at":"2026-01-02T02:04:05.000000Z","action":"x","actorId":null,"target":null,` +
				`"ip":null,"requestId":null,"via":null,"meta":null,"hash":null}`,
		},
		"pruned": {9, nil, []byte{1}, 77, `{"v":1,"seq":9,"id":77,"pruned":true}`},
	} {
		got := string(ExportRecord(c.seq, c.r, c.hash, c.id))
		if got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
		if !json.Valid([]byte(got)) {
			t.Errorf("%s: not JSON", name)
		}
	}
}

func TestBackoff(t *testing.T) {
	for n, want := range map[int]time.Duration{
		-1: 0, 0: 0, 1: 2 * time.Second, 2: 4 * time.Second, 3: 8 * time.Second, 8: 256 * time.Second,
		9: 5 * time.Minute, 10: 5 * time.Minute, 100: 5 * time.Minute, 1 << 30: 5 * time.Minute,
	} {
		if got := Backoff(n); got != want {
			t.Errorf("Backoff(%d) = %s, want %s", n, got, want)
		}
	}
}
