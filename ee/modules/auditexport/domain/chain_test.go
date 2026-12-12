// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"bytes"
	"testing"
	"time"
)

func TestNextHashChains(t *testing.T) {
	r1 := Record{ID: 1, At: time.Unix(1, 0), Action: "a"}
	r2 := Record{ID: 2, At: time.Unix(2, 0), Action: "b"}
	h1 := NextHash(fakeMAC{}, ZeroHash, r1)
	h2 := NextHash(fakeMAC{}, h1, r2)
	h2other := NextHash(fakeMAC{}, ZeroHash, r2)
	if bytes.Equal(h2, h2other) {
		t.Fatal("a hash must depend on its predecessor")
	}
	if !bytes.Equal(h1, NextHash(fakeMAC{}, ZeroHash, r1)) {
		t.Fatal("hash must be deterministic")
	}
	if len(ZeroHash) != 32 {
		t.Fatalf("ZeroHash is %d bytes", len(ZeroHash))
	}
}
