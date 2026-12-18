package kit

import "testing"

func TestEncodeJSONIsTheTypeScriptCLIsBytes(t *testing.T) {
	got, err := EncodeJSON(map[string]any{"url": "https://r.example/?a=1&b=<c>", "n": []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"n\": [\n    1\n  ],\n  \"url\": \"https://r.example/?a=1&b=<c>\"\n}\n"
	if string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := EncodeJSON(func() {}); err == nil {
		t.Fatal("a function encoded")
	}
}

func TestIsSlug(t *testing.T) {
	for s, want := range map[string]bool{"pdf": true, "mcp-builder": true, "a1-b2": true, "": false, "-a": false, "a-": false, "a--b": false, "A": false, "a_b": false, "../x": false} {
		if IsSlug(s) != want {
			t.Errorf("IsSlug(%q) = %v", s, !want)
		}
	}
}

func TestSHA256HexAndMaxSafeInteger(t *testing.T) {
	if got := SHA256Hex([]byte("abc")); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("SHA256Hex = %s", got)
	}
	if MaxSafeInteger != 9007199254740991 {
		t.Errorf("MaxSafeInteger = %d", MaxSafeInteger)
	}
}
