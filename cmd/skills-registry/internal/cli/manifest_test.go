package cli

import (
	"reflect"
	"testing"
)

func TestManifestHashFiles(t *testing.T) {
	got := hashFiles(map[string][]byte{"a.md": []byte("abc")})
	want := map[string]string{"a.md": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hashFiles = %v", got)
	}
	if sha256Hex(nil) != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatal("sha256Hex of nothing")
	}
}

func TestManifestDiff(t *testing.T) {
	a := map[string]string{"SKILL.md": "1", "old.md": "2", "same.md": "3", "z.md": "4"}
	b := map[string]string{"SKILL.md": "9", "new.md": "5", "same.md": "3", "a.md": "8", "z.md": "0"}
	added, modified, removed := diffManifests(a, b)
	if !reflect.DeepEqual(added, []string{"a.md", "new.md"}) || !reflect.DeepEqual(modified, []string{"SKILL.md", "z.md"}) || !reflect.DeepEqual(removed, []string{"old.md"}) {
		t.Fatalf("diff = %v, %v, %v", added, modified, removed)
	}
	added, modified, removed = diffManifests(nil, map[string]string{"x": "1"})
	if !reflect.DeepEqual(added, []string{"x"}) || len(modified) != 0 || len(removed) != 0 {
		t.Fatalf("from nothing = %v, %v, %v", added, modified, removed)
	}
}

func TestManifestSame(t *testing.T) {
	m := func(kv ...string) map[string]string {
		out := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			out[kv[i]] = kv[i+1]
		}
		return out
	}
	if !sameManifest(m("a", "1", "b", "2"), m("b", "2", "a", "1")) {
		t.Error("same content in another order")
	}
	if sameManifest(m("a", "1"), m("a", "2")) || sameManifest(m("a", "1"), m("a", "1", "b", "2")) || sameManifest(m("a", "1"), m("b", "1")) {
		t.Error("different manifests are the same")
	}
	if !sameManifest(nil, m()) {
		t.Error("two empty manifests differ")
	}
}

func TestManifestSourceLabel(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	if got := sourceLabel("anthropics/skills", "skills/pdf", sha); got != "anthropics/skills/skills/pdf@0123456" {
		t.Errorf("label = %q", got)
	}
	if got := sourceLabel("o/r", "", sha); got != "o/r@0123456" {
		t.Errorf("root label = %q", got)
	}
	if got := sourceLabel("o/r", "", "abc"); got != "o/r@abc" {
		t.Errorf("short commit label = %q", got)
	}
	if got := sourceName("o/r", "a/b"); got != "o/r/a/b" {
		t.Errorf("name = %q", got)
	}
}
