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
	for _, md := range []string{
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
