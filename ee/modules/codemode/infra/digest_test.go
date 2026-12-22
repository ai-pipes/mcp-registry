// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"errors"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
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

func TestDigestsImplementTheDigester(t *testing.T) {
	var d app.Digester = Digests{}
	if got := d.DigestBytes(nil); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("empty: %s", got)
	}
	if got := d.DigestBytes([]byte("")); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("empty: %s", got)
	}
	a, err := d.DigestJSON([]byte(`{"b":1,"a":2}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := DigestJSON([]byte(`{ "a": 2, "b": 1 }`))
	if a != b {
		t.Errorf("%s != %s", a, b)
	}
	if _, err := d.DigestJSON([]byte("{")); err == nil {
		t.Error("accepted invalid JSON")
	}
}
