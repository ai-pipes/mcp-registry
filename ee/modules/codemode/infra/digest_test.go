// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"errors"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

func TestDigestJSON(t *testing.T) {
	got, err := DigestJSON([]byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a"; got != want {
		t.Fatalf("digest of {} = %s, want %s", got, want)
	}
	a, err := DigestJSON([]byte(`{"b": 1.0, "a": [1, 2]}`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := DigestJSON([]byte("{\"a\":[1,2],\n\"b\":1}"))
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("equal documents differ: %s vs %s", a, b)
	}
}

func TestDigestJSONRefuses(t *testing.T) {
	if _, err := DigestJSON([]byte("{")); !errors.Is(err, domain.ErrNotJSON) {
		t.Fatalf("error = %v, want ErrNotJSON", err)
	}
}
