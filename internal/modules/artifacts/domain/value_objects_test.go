package domain_test

import (
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	de, ok := kernel.AsDomainError(err)
	if !ok || de.Code != code {
		t.Errorf("want code %q, got %v", code, err)
	}
}

func TestParseSlug(t *testing.T) {
	for _, ok := range []string{"a", "a-b1", strings.Repeat("a", 64), "1", "a-1-b"} {
		if got, err := domain.ParseSlug(ok); err != nil || got != ok {
			t.Errorf("%q: %q %v", ok, got, err)
		}
	}
	for _, bad := range []string{"", "A", "a--b", "-a", "a-", "a b", "a_b", "a\n", strings.Repeat("a", 65)} {
		_, err := domain.ParseSlug(bad)
		wantCode(t, err, domain.CodeInvalidSlug)
	}
}

func TestIsReservedSlug(t *testing.T) {
	if !domain.IsReservedSlug("new") || domain.IsReservedSlug("news") {
		t.Error("only \"new\" is reserved")
	}
}

func TestParsePath(t *testing.T) {
	for raw, want := range map[string]string{
		"SKILL.md": "SKILL.md",
		"./a/b":    "a/b",
		`a\b`:      "a/b",
		"a//b":     "a/b",
		"/a/b/":    "a/b",
		"./.":      "",
	} {
		got, err := domain.ParsePath(raw)
		if want == "" {
			wantCode(t, err, domain.CodeInvalidPath)
			continue
		}
		if err != nil || got != want {
			t.Errorf("%q: %q %v", raw, got, err)
		}
	}
	for _, bad := range []string{
		"a/./b", "../a", "a/..", "a\x00", "", "/", ".",
		"a\x1b]0;title\x07.md", "a\nb", "dir\t/a", "a\x7f", "a\u009b31m", // control characters reach a terminal
		strings.Repeat("a", 101),
		strings.Repeat("a/", 128) + "a", // 255+ characters
	} {
		_, err := domain.ParsePath(bad)
		wantCode(t, err, domain.CodeInvalidPath)
	}
	if _, err := domain.ParsePath(strings.Repeat("a", 100)); err != nil {
		t.Errorf("100-char segment: %v", err)
	}
	// exactly 255 characters is the limit
	if _, err := domain.ParsePath(strings.Repeat("a", 100) + "/" + strings.Repeat("a", 100) + "/" + strings.Repeat("a", 53)); err != nil {
		t.Errorf("255-char path: %v", err)
	}
}

func TestParseSourceRef(t *testing.T) {
	ref := "main"
	empty, spaced, long := "", "a b", strings.Repeat("a", 256)
	ok := domain.SourceRef{Host: "github.com", Repo: "o/r", Path: "./x", Ref: &ref}
	got, err := domain.ParseSourceRef(ok)
	if err != nil || got.Path != "x" || got.Repo != "o/r" || *got.Ref != "main" {
		t.Errorf("ok: %+v %v", got, err)
	}
	got, err = domain.ParseSourceRef(domain.SourceRef{Host: "github.com", Repo: "o/r"})
	if err != nil || got.Path != "" || got.Ref != nil {
		t.Errorf("nil ref / empty path: %+v %v", got, err)
	}
	bad := []domain.SourceRef{
		{Host: "gitlab.com", Repo: "o/r"},
		{Host: "github.com", Repo: "o"},
		{Host: "github.com", Repo: strings.Repeat("a", 199) + "/b"},
		{Host: "github.com", Repo: "o/r", Path: "../x"},
		{Host: "github.com", Repo: "o/r", Ref: &empty},
		{Host: "github.com", Repo: "o/r", Ref: &spaced},
		{Host: "github.com", Repo: "o/r", Ref: &long},
	}
	for _, b := range bad {
		_, err := domain.ParseSourceRef(b)
		wantCode(t, err, domain.CodeInvalidSource)
	}
}

func TestParseSourceCommit(t *testing.T) {
	good := strings.Repeat("a1", 20)
	if got, err := domain.ParseSourceCommit(good); err != nil || got != good {
		t.Errorf("%q %v", got, err)
	}
	for _, bad := range []string{"", strings.ToUpper(good), good + "0", good[:39], strings.Repeat("g", 40)} {
		_, err := domain.ParseSourceCommit(bad)
		wantCode(t, err, domain.CodeInvalidSource)
	}
}
