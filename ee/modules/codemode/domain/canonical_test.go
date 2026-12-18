// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestCanonical(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"b":1,"a":[true,null]}`, `{"a":[true,null],"b":1}`},
		{`{"n":1.0,"e":1e21,"s":0.000001,"t":1e-7,"z":-0}`, `{"e":1e+21,"n":1,"s":0.000001,"t":1e-7,"z":0}`},
		{`"€\u000f\n<&>"`, "\"€\\u000f\\n<&>\""},
		// U+FB33 (BMP, UTF-8 EF AC B3) sorts after U+1F600 (surrogates D83D DE00) in UTF-16 order, before it in UTF-8 order.
		{`{"\uFB33":1,"😀":2}`, "{\"😀\":2,\"דּ\":1}"},
		{" \t\n[ ]\r", `[]`},
		{`{ }`, `{}`},
		{`"\"\\\/\b\f\r\t\u001fé😀"`, "\"\\\"\\\\/\\b\\f\\r\\t\\u001fé\U0001F600\""},
		{
			`[0,-1,123456789012345678901,1e20,1.5e300,5e-324,1E2,0.1,100,1.25e-7,123e-20]`,
			`[0,-1,123456789012345680000,100000000000000000000,1.5e+300,5e-324,100,0.1,100,1.25e-7,1.23e-18]`,
		},
		{`{"a":{"y":[{"b":2,"a":1}],"x":"~"}}`, "{\"a\":{\"x\":\"~\",\"y\":[{\"a\":1,\"b\":2}]}}"},
	}
	for _, c := range cases {
		got, err := Canonical([]byte(c.in))
		if err != nil {
			t.Errorf("Canonical(%q): %v", c.in, err)
			continue
		}
		if string(got) != c.want {
			t.Errorf("Canonical(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCanonicalRefuses(t *testing.T) {
	for _, in := range []string{
		`{"a":1,"a":2}`, `{`, `"\ud800"`, `1e400`,
		`"\udc00"`, `"\ud800A"`, `"\ud800\u0041"`, `"\ud800x"`, "", "  ", `[1,]`, `{"a":1,}`, `{a:1}`, `01`, `+1`, `1.`, `.5`, `-`, `1e`,
		`tru`, `nul`, `falsey`, `[1 2]`, `{"a" 1}`, `{"a":1 "b":2}`, `{1:2}`, `"abc`, `"a\qb"`, `"\u12"`, `"\u12zz"`, `"\u+0ab"`, `"\u-0ab"`, `"\u_0ab"`, `"\u0x0a"`,
		"\"a\nb\"", "\"\xff\"", `1 2`, `[`, `[1`, `{"a"`, `{"a":`, `{"a":1`, `"\`, `@`,
	} {
		if _, err := Canonical([]byte(in)); !errors.Is(err, ErrNotJSON) {
			t.Errorf("Canonical(%q) error = %v, want ErrNotJSON", in, err)
		}
	}
}

func TestCanonicalDepthLimit(t *testing.T) {
	deep := make([]byte, 0, 2*(maxDepth+2))
	for range maxDepth + 1 {
		deep = append(deep, '[')
	}
	for range maxDepth + 1 {
		deep = append(deep, ']')
	}
	if _, err := Canonical(deep); !errors.Is(err, ErrNotJSON) {
		t.Fatalf("error = %v, want ErrNotJSON", err)
	}
	if _, err := Canonical(deep[1 : len(deep)-1]); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
}

func TestCanonicalEscapedSurrogatePair(t *testing.T) {
	got, err := Canonical([]byte(`"\ud83d\ude00"`))
	if err != nil {
		t.Fatal(err)
	}
	if want := "\"\U0001F600\""; string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCanonicalDuplicateKey(t *testing.T) {
	_, err := Canonical([]byte(`{"a":1,"a":2}`))
	if !errors.Is(err, ErrNotJSON) || !strings.Contains(err.Error(), `duplicate key "a"`) {
		t.Fatalf("error = %v, want a duplicate key error", err)
	}
	long := strings.Repeat("é", 40) // 80 bytes: the quote stops at 64, on a rune boundary
	_, err = Canonical([]byte(`{"` + long + `":1,"` + long + `":2}`))
	if !errors.Is(err, ErrNotJSON) || !strings.Contains(err.Error(), strconv.Quote(strings.Repeat("é", 32))+" ") {
		t.Fatalf("error = %v, want the key clipped to 64 bytes", err)
	}
	if strings.Contains(err.Error(), strings.Repeat("é", 33)) {
		t.Fatalf("error = %v quotes more than 64 bytes of the key", err)
	}
	if got := clip("aé", 2); got != "a" {
		t.Fatalf("clip inside a rune = %q, want %q", got, "a")
	}
}

func TestCanonicalObjectDepthLimit(t *testing.T) {
	nest := func(n int) []byte {
		return []byte(strings.Repeat(`{"a":`, n) + "1" + strings.Repeat("}", n))
	}
	if _, err := Canonical(nest(maxDepth + 1)); !errors.Is(err, ErrNotJSON) {
		t.Fatalf("error = %v, want ErrNotJSON", err)
	}
	if _, err := Canonical(nest(maxDepth)); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
}
