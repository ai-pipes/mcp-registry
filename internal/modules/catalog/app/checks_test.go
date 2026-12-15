package app_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// fakeChecker finds the word "bad".
type fakeChecker struct{ err error }

func (c fakeChecker) CheckTool(_ context.Context, texts []domain.ToolText) (domain.ToolChecks, error) {
	var out domain.ToolChecks
	for _, t := range texts {
		if strings.Contains(t.Text, "bad") {
			out.High++
			out.Findings = append(out.Findings, domain.ToolFinding{Rule: "r", Severity: "high", Field: t.Field, Description: "d"})
		}
	}
	return out, c.err
}

// A finding only warns: the tool is stored, the audit record names it, the admin's list shows why.
// A run that changes nothing says nothing again.
func TestToolsWithFindingsAreFlaggedNotRefused(t *testing.T) {
	h := newSyncHarness()
	h.deps.Checker = fakeChecker{}
	h.seed(t, authNone, "gitea", nil)
	h.audit.reset()
	h.upstream.tools = []kernel.UpstreamTool{utool("fine"), utool("evil", func(u *kernel.UpstreamTool) { u.Description = ptr("bad") })}
	if counts, err := h.sync(&admin, "gitea"); err != nil || counts.Added != 2 {
		t.Fatalf("counts = %+v, err = %v", counts, err)
	}
	if got := h.audit.entries[0].Meta["flagged"]; !reflect.DeepEqual(got, []string{"evil"}) {
		t.Fatalf("flagged = %v", got)
	}
	if _, err := h.sync(&admin, "gitea"); err != nil {
		t.Fatal(err)
	}
	if got, ok := h.audit.entries[1].Meta["flagged"]; ok {
		t.Fatalf("an unchanged tool was flagged again: %v", got)
	}
	tools, err := app.ListServerTools(ctx, h.deps, admin, "gitea")
	if err != nil || len(tools) != 2 {
		t.Fatalf("tools = %+v, err = %v", tools, err)
	}
	for _, v := range tools {
		if v.Checks.Found() != (v.Name == "evil") {
			t.Errorf("%s: checks = %+v", v.Name, v.Checks)
		}
	}
	h.deps.Checker = fakeChecker{err: errors.New("stopped")}
	if _, err := app.ListServerTools(ctx, h.deps, admin, "gitea"); err == nil {
		t.Fatal("the checker's error was lost")
	}
}

// Of two tools with one name the first is stored, so the first is the one to check: a clean
// duplicate after it must not hide it from the audit record.
func TestADuplicateNameDoesNotHideAFinding(t *testing.T) {
	h := newSyncHarness()
	h.deps.Checker = fakeChecker{}
	h.seed(t, authNone, "gitea", nil)
	h.audit.reset()
	h.upstream.tools = []kernel.UpstreamTool{utool("evil", func(u *kernel.UpstreamTool) { u.Description = ptr("bad") }), utool("evil")}
	if _, err := h.sync(&admin, "gitea"); err != nil {
		t.Fatal(err)
	}
	if got := h.audit.entries[0].Meta["flagged"]; !reflect.DeepEqual(got, []string{"evil"}) {
		t.Fatalf("flagged = %v", got)
	}
	if row, _ := h.tools.row("gitea", "evil"); row.Description != "bad" {
		t.Fatalf("stored %q", row.Description)
	}
}
