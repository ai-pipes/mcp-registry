package github

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

func ptr(s string) *string { return &s }

func TestParseSource(t *testing.T) {
	good := []struct {
		raw  string
		ref  *string
		want Target
	}{
		{"anthropics/skills", nil, Target{Repo: "anthropics/skills"}},
		{"anthropics/skills", ptr("v1.2"), Target{Repo: "anthropics/skills", Ref: ptr("v1.2")}},
		{"https://github.com/o/r", nil, Target{Repo: "o/r", Path: ptr("")}},
		{"https://github.com/o/r.git/", ptr("main"), Target{Repo: "o/r", Ref: ptr("main"), Path: ptr("")}},
		{"https://www.github.com/o/r", nil, Target{Repo: "o/r", Path: ptr("")}},
		{"https://github.com/anthropics/skills/tree/main/skills/mcp-builder", nil, Target{Repo: "anthropics/skills", Ref: ptr("main"), Path: ptr("skills/mcp-builder")}},
		{"https://github.com/o/r/tree/v2", nil, Target{Repo: "o/r", Ref: ptr("v2"), Path: ptr("")}},
		{"https://github.com/o/r/tree/main/a%20b/c/", nil, Target{Repo: "o/r", Ref: ptr("main"), Path: ptr("a b/c")}},
		{"o/r", ptr("feature/x..y"), Target{Repo: "o/r", Ref: ptr("feature/x..y")}},
	}
	for _, c := range good {
		got, err := ParseSource(c.raw, c.ref)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseSource(%q) = %+v, %v; want %+v", c.raw, got, err, c.want)
		}
	}

	const hint = "use owner/repo or https://github.com/owner/repo/tree/<ref>/<path>"
	bad := []struct {
		raw  string
		ref  *string
		want string
	}{
		{"https://github.com/o/r/tree/main/x", ptr("dev"), "--ref cannot be used with a URL that names a ref"},
		{"https://gitlab.com/o/r", nil, `unsupported source "https://gitlab.com/o/r"; ` + hint},
		{"gitlab.com/o/r", nil, `unsupported source "gitlab.com/o/r"; ` + hint},
		{"http://github.com/o/r", nil, `unsupported source "http://github.com/o/r"; ` + hint},
		{"https://github.com:8443/o/r", nil, `unsupported source "https://github.com:8443/o/r"; ` + hint},
		{"https://u@github.com/o/r", nil, `unsupported source "https://u@github.com/o/r"; ` + hint},
		{"https://github.com/o/r?x=1", nil, `unsupported source "https://github.com/o/r?x=1"; ` + hint},
		{"https://github.com/o/r#x", nil, `unsupported source "https://github.com/o/r#x"; ` + hint},
		{"https://github.com/o", nil, `unsupported source "https://github.com/o"; ` + hint},
		{"https://github.com/o/r/blob/main/SKILL.md", nil, `unsupported source "https://github.com/o/r/blob/main/SKILL.md"; ` + hint},
		{"https://github.com/o/r/tree/main/a%5Cb", nil, `invalid path in "https://github.com/o/r/tree/main/a%5Cb"`},
		{"https://github.com/o/r/tree/main/a%0Ab", nil, `invalid path in "https://github.com/o/r/tree/main/a%0Ab"`},
		{"https://github.com/o/r/tree/main/a/../b", nil, `invalid path in "https://github.com/o/r/tree/main/a/../b"`},
		{"https://github.com/o/r/tree/main/%E0%A4%A", nil, `invalid source "https://github.com/o/r/tree/main/%E0%A4%A"; ` + hint},
		{"https://github.com/o/r/tree/main/%FF", nil, `invalid source "https://github.com/o/r/tree/main/%FF"; ` + hint},
		{"https://github.com/o/r/tree/a%01b", nil, `invalid ref "a` + "\x01" + `b"`},
		{"../..", nil, `invalid repository in "../.."; ` + hint},
		{"https://github.com/o/r!x", nil, `invalid repository in "https://github.com/o/r!x"; ` + hint},
		{"https://github.com/" + strings.Repeat("o", 100) + "/" + strings.Repeat("r", 100), nil, `invalid repository in "https://github.com/` + strings.Repeat("o", 100) + "/" + strings.Repeat("r", 100) + `"; ` + hint},
		{"o/r!", nil, `invalid repository in "o/r!"; ` + hint},
		{"a", nil, `unsupported source "a"; ` + hint},
		{"a/b/c", nil, `unsupported source "a/b/c"; ` + hint},
		{"o/r", ptr("a b"), `invalid ref "a b"`},
		{"o/r", ptr(""), `invalid ref ""`},
		{"o/r", ptr(strings.Repeat("r", 256)), `invalid ref "` + strings.Repeat("r", 256) + `"`},
		{"o/r", ptr(".."), `invalid ref ".."`},
		{"o/r", ptr("."), `invalid ref "."`},
		{"o/r", ptr("a/../b"), `invalid ref "a/../b"`},
		{"o/r", ptr("feature/."), `invalid ref "feature/."`},
		{"https://github.com/o/r/tree/../x", nil, `invalid ref ".."`},
		{"https://github.com/o/r/tree/a%2F..%2Fb/x", nil, `invalid ref "a/../b"`},
		{"https://github.com/o/r/tree/.%2Fa", nil, `invalid ref "./a"`},
	}
	for _, c := range bad {
		_, err := ParseSource(c.raw, c.ref)
		var u *usage.Error
		if !errors.As(err, &u) || u.Msg != c.want {
			t.Errorf("ParseSource(%q) err = %v; want usage error %q", c.raw, err, c.want)
		}
	}
	if _, err := ParseSource("o/r", ptr(strings.Repeat("é", 255))); err != nil {
		t.Errorf("a 255-character ref: %v", err)
	}
}

func TestCheckRecorded(t *testing.T) {
	for _, c := range []struct {
		repo string
		ref  *string
		want bool
	}{
		{"anthropics/skills", nil, true},
		{"anthropics/skills", ptr("feature/x"), true},
		{"skills", nil, false},
		{"o/r/x", nil, false},
		{"../..", nil, false},
		{"o/r?x=1", nil, false},
		{"o/r", ptr(""), false},
		{"o/r", ptr("a/../b"), false},
		{"o/r", ptr("a\nb"), false},
	} {
		if got := CheckRecorded(c.repo, c.ref); got != c.want {
			t.Errorf("CheckRecorded(%q, %v) = %v, want %v", c.repo, c.ref, got, c.want)
		}
	}
}
