package github

import "testing"

func TestParseFrontmatter(t *testing.T) {
	name, desc, ok := ParseFrontmatter([]byte("\uFEFF---\r\nname: x\r\ndescription: \"d: e\"\r\n---\r\nbody"))
	if !ok || name != "x" || desc != "d: e" {
		t.Fatalf("= %q, %q, %v", name, desc, ok)
	}
	if name, desc, ok := ParseFrontmatter([]byte("---\nname: y\ndescription: \"\"\n---")); !ok || name != "y" || desc != "" {
		t.Fatalf("at the end of the file = %q, %q, %v", name, desc, ok)
	}
	// Scalars the registry keeps as text (infra/yaml.go: !!str, !!timestamp, !!binary, custom
	// tags) are kept verbatim; an alias is followed.
	for md, want := range map[string][2]string{
		"---\nname: x\ndescription: 2024-01-02\n---\n":            {"x", "2024-01-02"},
		"---\nname: x\ndescription: 2024-01-02T10:00:00Z\n---\n":  {"x", "2024-01-02T10:00:00Z"},
		"---\nname: x\ndescription: !!binary aGk=\n---\n":         {"x", "aGk="},
		"---\nname: x\ndescription: !custom text\n---\n":          {"x", "text"},
		"---\nname: &n x\ndescription: *n\n---\n":                 {"x", "x"},
		"---\nname: x\ndescription: d\nother: [1, {a: b}]\n---\n": {"x", "d"},
		"---\nname: x\ndescription: >\n  folded\n  text\n---\n":   {"x", "folded text"},
	} {
		name, desc, ok := ParseFrontmatter([]byte(md))
		if !ok || name != want[0] || desc != want[1] {
			t.Errorf("%q = %q, %q, %v; want %q", md, name, desc, ok, want)
		}
	}
	for _, md := range []string{
		"---\nname: x\ndescription: true\n---\n",
		"---\nname: x\ndescription: 1.5\n---\n",
		"---\nname: x\ndescription: ~\n---\n",
		"---\nname: x\ndescription: d\n1: y\n---\n",
		"---\nname: x\ndescription: d\n[a]: y\n---\n",
		"---\nname: x\ndescription: d\nname: x\n---\n",
		"---\nname: x\ndescription: d\nother: 1\nother: 2\n---\n",
		"# none",
		"---\nname: x\n---\n",
		"---\n- a\n---\n",
		"---\nname: [\n---\n",
		"---\nname: \"\"\ndescription: d\n---\n",
		"---\nname: 1\ndescription: d\n---\n",
		"---\nname: x\ndescription: [d]\n---\n",
		"---\nname: x\nname: y\ndescription: d\n---\n",
		"---\n\n---\n",
		"x\n---\nname: x\ndescription: d\n---\n",
	} {
		if _, _, ok := ParseFrontmatter([]byte(md)); ok {
			t.Errorf("%q: ok", md)
		}
	}
}

// The whole document is judged as the registry decodes it (infra/yaml.go): keys of nested
// mappings are unique strings, a value tagged !!int, !!bool or !!float must decode as one, and
// the nodes visited (aliases followed) stay within the registry's budget.
func TestParseFrontmatterJudgesTheWholeDocumentAsTheRegistry(t *testing.T) {
	const head = "---\nname: x\ndescription: d\n"
	for _, body := range []string{
		"other: {a: 1, b: [x, {c: d}]}\n",
		"other: !!int 12\n",
		"other: !!float 1.5\n",
		"other: !!bool true\n",
		"k: &k key\nother: {*k : v}\n",
	} {
		if name, desc, ok := ParseFrontmatter([]byte(head + body + "---\n")); !ok || name != "x" || desc != "d" {
			t.Errorf("%q = %q, %q, %v", body, name, desc, ok)
		}
	}
	laughs := "a: &a [x, x, x, x, x, x, x, x, x, x]\nb: &b [*a, *a, *a, *a, *a, *a, *a, *a, *a, *a]\n" +
		"c: &c [*b, *b, *b, *b, *b, *b, *b, *b, *b, *b]\nd: &d [*c, *c, *c, *c, *c, *c, *c, *c, *c, *c]\n"
	for _, body := range []string{
		"other: {1: a}\n",
		"other: {[a]: b}\n",
		"other: {a: 1, a: 2}\n",
		"other: [{a: 1}, {true: 2}]\n",
		"other: !!int abc\n",
		"other: !!bool maybe\n",
		"other: !!float x\n",
		"other: [!!int 1.5]\n",
		laughs,
	} {
		if _, _, ok := ParseFrontmatter([]byte(head + body + "---\n")); ok {
			t.Errorf("%q: ok", body)
		}
	}
}
