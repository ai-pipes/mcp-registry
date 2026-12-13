package app_test

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// TestFreeTextWithANULIsRefused: Postgres text and jsonb cannot hold a NUL character, so every
// free text a use case stores is refused with a validation code instead of failing the write.
func TestFreeTextWithANULIsRefused(t *testing.T) {
	ctx := context.Background()
	nul := "a\x00b"
	groupsNUL := kernel.Access{Kind: kernel.AccessGroups, Groups: []string{nul}}
	cases := []struct {
		name string
		code string
		run  func(e *env) error
	}{
		{"create message", domain.CodeInvalidInput, func(e *env) error {
			e.addFolder(t, "general", nil)
			return mustErr(app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{
				Principal: member, Kind: domain.KindSkill, Slug: "alpha", Files: skillFiles("alpha", "v1"), Message: &nul,
			}))
		}},
		{"submit message", domain.CodeInvalidInput, func(e *env) error {
			e.addSkill(t, "alpha", e.addFolder(t, "general", nil))
			return mustErr(app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
				Principal: member, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "v2"), Message: &nul,
			}))
		}},
		{"approve note", domain.CodeInvalidInput, func(e *env) error {
			pe, v := pendingEnv(t)
			*e = *pe
			return mustErr(app.ApproveVersion(ctx, e.deps, app.ReviewCommand{Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID, Note: &nul}))
		}},
		{"reject note", domain.CodeInvalidInput, func(e *env) error {
			pe, v := pendingEnv(t)
			*e = *pe
			return mustErr(app.RejectVersion(ctx, e.deps, app.ReviewCommand{Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID, Note: &nul}))
		}},
		{"folder name", domain.CodeInvalidFolder, func(e *env) error {
			return mustErr(app.CreateFolder(ctx, e.deps, app.CreateFolderCommand{Principal: admin, Slug: "docs", Name: nul, Description: "d"}))
		}},
		{"folder description", domain.CodeInvalidFolder, func(e *env) error {
			e.addFolder(t, "docs", nil)
			return mustErr(app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "docs", Name: "n", Description: nul}))
		}},
		{"policy group", domain.CodeInvalidPolicy, func(e *env) error {
			e.addFolder(t, "docs", nil)
			p := domain.DefaultPolicy()
			p.Publishers = groupsNUL
			return mustErr(app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: &p}))
		}},
		{"policy reviewer group", domain.CodeInvalidPolicy, func(e *env) error {
			e.addFolder(t, "docs", nil)
			p := domain.DefaultPolicy()
			p.Review, p.Reviewers = domain.ReviewRequired, groupsNUL
			return mustErr(app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: &p}))
		}},
		{"baseline group", domain.CodeInvalidPolicy, func(e *env) error {
			e.addSkill(t, "alpha", e.addFolder(t, "general", nil))
			return app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{Principal: admin, Slug: "alpha", Access: groupsNUL, Mode: domain.BaselineDefault})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv()
			err := c.run(e)
			if err == nil {
				t.Fatal("want an error")
			}
			if got := code(t, err); got != c.code {
				t.Fatalf("code = %s (%v), want %s", got, err, c.code)
			}
			want := 0
			if c.name == "approve note" || c.name == "reject note" {
				want = 1 // the submission of pendingEnv
			}
			if len(e.artifacts.writes) != want || len(e.folders.writes) != 0 || len(e.sets.audits) != 0 {
				t.Fatalf("a refused command wrote: %+v %+v %+v", e.artifacts.writes, e.folders.writes, e.sets.audits)
			}
		})
	}
}
