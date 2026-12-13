package app_test

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

func specOf(t *testing.T, k domain.Kind) domain.KindSpec {
	t.Helper()
	s, err := domain.SpecFor(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const skillMD = "---\nname: demo\ndescription: d\n---\nbody"

func TestBuildContent(t *testing.T) {
	e := newEnv()
	skill, sub := specOf(t, domain.KindSkill), specOf(t, domain.KindSubagent)
	subMD := "---\nname: demo\ndescription: d\ntools: [Read, Bash]\nskills: [one]\n---\nbody"
	entry := app.FileInput{Path: "SKILL.md", Bytes: []byte(skillMD)}

	many := make([]app.FileInput, 501)
	for i := range many {
		many[i] = app.FileInput{Path: strings.Repeat("a", 3) + string(rune('a'+i%26)) + "/" + string(rune('a'+i/26%26)) + string(rune('a'+i/676)), Bytes: []byte("x")}
	}
	bigFile := app.FileInput{Path: "big.bin", Bytes: bytes.Repeat([]byte("a"), 1_048_577)}
	var total []app.FileInput
	total = append(total, entry)
	for i := range 11 {
		total = append(total, app.FileInput{Path: "f" + string(rune('a'+i)), Bytes: bytes.Repeat([]byte("a"), 1_000_000)})
	}
	bigSub := app.FileInput{Path: "SUBAGENT.md", Bytes: []byte("---\nname: demo\ndescription: " + strings.Repeat("a", 70000) + "\n---\n")}

	cases := []struct {
		name  string
		spec  domain.KindSpec
		files []app.FileInput
		code  string
		msg   string
	}{
		{"too many files", skill, many, domain.CodeLimitExceeded, "a skill may contain at most 500 files"},
		{"file too big", skill, []app.FileInput{entry, bigFile}, domain.CodeLimitExceeded, `file "big.bin" exceeds 1048576 bytes`},
		{"total too big", skill, total, domain.CodeLimitExceeded, "skill exceeds 10485760 bytes in total"},
		{"subagent extra file", sub, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte(subMD)}, {Path: "x.md", Bytes: []byte("x")}}, domain.CodeInvalidPath, "only SUBAGENT.md is allowed"},
		{"subagent entry too big", sub, []app.FileInput{bigSub}, domain.CodeLimitExceeded, "SUBAGENT.md exceeds 65536 bytes"},
		{"NUL entry", skill, []app.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: demo\x00\n---\n")}}, domain.CodeInvalidFrontmatter, "SKILL.md must be UTF-8 text"},
		{"invalid UTF-8 entry", skill, []app.FileInput{{Path: "SKILL.md", Bytes: []byte{0xff, 0xfe}}}, domain.CodeInvalidFrontmatter, "SKILL.md must be UTF-8 text"},
		{"no entry file", skill, []app.FileInput{{Path: "other.md", Bytes: []byte("x")}}, domain.CodeMissingEntryFile, ""},
		{"duplicate path", skill, []app.FileInput{entry, {Path: "a.md", Bytes: nil}, {Path: "A.md", Bytes: nil}}, domain.CodeDuplicatePath, ""},
		{"bad path", skill, []app.FileInput{entry, {Path: "../x", Bytes: nil}}, domain.CodeInvalidPath, ""},
		{"no frontmatter", skill, []app.FileInput{{Path: "SKILL.md", Bytes: []byte("hello")}}, domain.CodeInvalidFrontmatter, ""},
		{"bad yaml", skill, []app.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nnot yaml\n---\n")}}, domain.CodeInvalidFrontmatter, "line 1"},
		{"empty frontmatter", skill, []app.FileInput{{Path: "SKILL.md", Bytes: []byte("---\n---\n")}}, domain.CodeInvalidFrontmatter, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := app.BuildContent(e.deps, c.spec, c.files, "u", nil)
			if err == nil {
				t.Fatal("want an error")
			}
			if got := code(t, err); got != c.code {
				t.Fatalf("code = %s (%v), want %s", got, err, c.code)
			}
			if !strings.Contains(err.Error(), c.msg) {
				t.Fatalf("message %q lacks %q", err, c.msg)
			}
		})
	}

	t.Run("skill with extra files", func(t *testing.T) {
		msg := "m"
		content, blobs, err := app.BuildContent(e.deps, skill, []app.FileInput{entry, {Path: `.\docs\a.md`, Bytes: []byte("a")}}, "u1", &msg)
		if err != nil {
			t.Fatal(err)
		}
		if content.Parsed.Name != "demo" || content.AuthorID != "u1" || *content.Message != "m" {
			t.Fatalf("content = %+v", content)
		}
		if e, ok := content.Manifest.Get("docs/a.md"); !ok || e.Size != 1 || e.Binary || len(blobs[e.SHA256]) != 1 {
			t.Fatalf("manifest entry = %+v, %v", e, ok)
		}
	})

	t.Run("binary extra file is flagged", func(t *testing.T) {
		content, _, err := app.BuildContent(e.deps, skill, []app.FileInput{entry, {Path: "img.png", Bytes: []byte{0, 1, 2}}}, "u", nil)
		if err != nil {
			t.Fatal(err)
		}
		if e, _ := content.Manifest.Get("img.png"); !e.Binary {
			t.Fatal("img.png should be binary")
		}
	})

	t.Run("BOM and CRLF parse like LF", func(t *testing.T) {
		lf, _, err := app.BuildContent(e.deps, sub, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte(subMD)}}, "u", nil)
		if err != nil {
			t.Fatal(err)
		}
		crlf := "\ufeff" + strings.ReplaceAll(subMD, "\n", "\r\n")
		got, _, err := app.BuildContent(e.deps, sub, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte(crlf)}}, "u", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Parsed, lf.Parsed) {
			t.Fatalf("parsed differs: %+v vs %+v", got.Parsed, lf.Parsed)
		}
	})
}

// fixedYAML decodes every frontmatter block to the same mapping.
type fixedYAML map[string]any

func (f fixedYAML) Decode(string) (map[string]any, error) { return f, nil }

func TestBuildContentRefusesValuesThatCannotBeStored(t *testing.T) {
	skill := specOf(t, domain.KindSkill)
	base := func(extra map[string]any) fixedYAML {
		m := fixedYAML{"name": "demo", "description": "d"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cases := []struct {
		name string
		data fixedYAML
		msg  string
	}{
		{"infinite number", base(map[string]any{"limit": math.Inf(1)}), `SKILL.md frontmatter "limit" has a value that cannot be stored`},
		{"NaN in a list", base(map[string]any{"list": []any{"a", math.NaN()}}), `"list"`},
		{"negative infinity nested", base(map[string]any{"meta": map[string]any{"x": []any{map[string]any{"y": math.Inf(-1)}}}}), `"meta"`},
		{"NUL in a value", base(map[string]any{"note": "a\x00b"}), `"note"`},
		{"NUL in a nested key", base(map[string]any{"meta": map[string]any{"a\x00": 1}}), `"meta"`},
		{"NUL in a key", base(map[string]any{"k\x00": 1}), `"k\x00"`},
		{"NUL in the description", fixedYAML{"name": "demo", "description": "d\x00"}, `"description"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps := newEnv().deps
			deps.Decoder = c.data
			_, _, err := app.BuildContent(deps, skill, []app.FileInput{{Path: "SKILL.md", Bytes: []byte(skillMD)}}, "u", nil)
			if err == nil {
				t.Fatal("want an error")
			}
			if got := code(t, err); got != domain.CodeInvalidFrontmatter {
				t.Fatalf("code = %s (%v)", got, err)
			}
			if !strings.Contains(err.Error(), c.msg) {
				t.Fatalf("message %q lacks %q", err, c.msg)
			}
		})
	}

	t.Run("finite numbers, booleans and null are stored", func(t *testing.T) {
		deps := newEnv().deps
		deps.Decoder = base(map[string]any{"f": 1.5, "i": 7, "b": true, "n": nil, "l": []any{1, "x"}})
		if _, _, err := app.BuildContent(deps, skill, []app.FileInput{{Path: "SKILL.md", Bytes: []byte(skillMD)}}, "u", nil); err != nil {
			t.Fatal(err)
		}
	})
}
