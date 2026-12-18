//go:build integration

package infra

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

const userB = "44444444-4444-4444-8444-444444444444"

func twoSkills(t *testing.T, r Repos) {
	t.Helper()
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	for i, id := range []string{artifactID1, artifactID2} {
		a, blobs := newSkillIn(t, id, fmt.Sprintf("skill-%d", i), folderID1, skillFiles(fmt.Sprintf("skill-%d", i), "x"), false)
		createArtifact(t, r, a, blobs)
	}
}

func baselineRows(t *testing.T, r Repos) []domain.Baseline {
	t.Helper()
	got, err := r.SkillSets.Baselines(context.Background())
	mustOK(t, err)
	return got
}

func TestBaselinesRoundTripWithAudit(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	twoSkills(t, r)
	groups := kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}}

	mustOK(t, r.SkillSets.PutBaseline(ctx, domain.Baseline{ArtifactID: artifactID2, Access: kernel.Access{Kind: kernel.AccessAll}, Mode: domain.BaselineDefault}, nil))
	mustOK(t, r.SkillSets.PutBaseline(ctx, domain.Baseline{ArtifactID: artifactID1, Access: groups, Mode: domain.BaselineDefault},
		[]kernel.AuditEntry{auditEntry("baseline.put", artifactID1)}))
	want := []domain.Baseline{
		{ArtifactID: artifactID1, Access: groups, Mode: domain.BaselineDefault},
		{ArtifactID: artifactID2, Access: kernel.Access{Kind: kernel.AccessAll}, Mode: domain.BaselineDefault},
	}
	if got := baselineRows(t, r); !reflect.DeepEqual(got, want) {
		t.Fatalf("baselines = %+v, want %+v", got, want)
	}

	required := domain.Baseline{ArtifactID: artifactID1, Access: groups, Mode: domain.BaselineRequired}
	mustOK(t, r.SkillSets.PutBaseline(ctx, required, []kernel.AuditEntry{auditEntry("baseline.put", artifactID1)}))
	want[0] = required
	if got := baselineRows(t, r); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the second put baselines = %+v, want %+v", got, want)
	}
	if audit := auditRows(t, pool); len(audit) != 2 || audit[0].Action != "baseline.put" || audit[1].Action != "baseline.put" {
		t.Fatalf("audit = %+v", audit)
	}

	mustOK(t, r.SkillSets.RemoveBaseline(ctx, artifactID1, []kernel.AuditEntry{auditEntry("baseline.remove", artifactID1)}))
	if got := baselineRows(t, r); !reflect.DeepEqual(got, want[1:]) {
		t.Fatalf("after remove baselines = %+v", got)
	}
	if audit := auditRows(t, pool); len(audit) != 3 || audit[2].Action != "baseline.remove" {
		t.Fatalf("audit = %+v", audit)
	}
}

func TestBaselinesAreEmptyAndNonNilWithNone(t *testing.T) {
	_, r := setup(t)
	if got := baselineRows(t, r); got == nil || len(got) != 0 {
		t.Fatalf("baselines = %#v, want empty non-nil", got)
	}
}

func TestBaselineOfAMissingArtifactIsNotFoundAndWritesNoAudit(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	b := domain.Baseline{ArtifactID: artifactID1, Access: kernel.Access{Kind: kernel.AccessAll}, Mode: domain.BaselineDefault}
	for _, id := range []string{artifactID1, "not-a-uuid"} {
		b.ArtifactID = id
		wantCode(t, r.SkillSets.PutBaseline(ctx, b, []kernel.AuditEntry{auditEntry("baseline.put", id)}), domain.CodeNotFound, "")
	}
	mustOK(t, r.SkillSets.RemoveBaseline(ctx, "not-a-uuid", nil))
	if len(auditRows(t, pool)) != 0 || len(baselineRows(t, r)) != 0 {
		t.Fatal("a refused baseline left rows")
	}
}

func TestSubscriptionsAreIdempotentAndPerUser(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	twoSkills(t, r)
	skill := domain.Subscription{ArtifactID: artifactID1}
	folder := domain.Subscription{FolderID: folderID1}
	mustOK(t, r.SkillSets.Subscribe(ctx, leadUser, skill))
	mustOK(t, r.SkillSets.Subscribe(ctx, leadUser, skill))
	mustOK(t, r.SkillSets.Subscribe(ctx, leadUser, folder))
	mustOK(t, r.SkillSets.Subscribe(ctx, leadUser, folder))

	got, err := r.SkillSets.Subscriptions(ctx, leadUser)
	mustOK(t, err)
	if want := []domain.Subscription{skill, folder}; !reflect.DeepEqual(got, want) {
		t.Fatalf("subscriptions of A = %+v, want %+v (artifacts first, as nulls sort last)", got, want)
	}
	other, err := r.SkillSets.Subscriptions(ctx, userB)
	mustOK(t, err)
	if other == nil || len(other) != 0 {
		t.Fatalf("subscriptions of B = %#v, want empty non-nil", other)
	}

	mustOK(t, r.SkillSets.Unsubscribe(ctx, userB, skill))
	mustOK(t, r.SkillSets.Unsubscribe(ctx, leadUser, skill))
	mustOK(t, r.SkillSets.Unsubscribe(ctx, leadUser, skill))
	got, err = r.SkillSets.Subscriptions(ctx, leadUser)
	mustOK(t, err)
	if !reflect.DeepEqual(got, []domain.Subscription{folder}) {
		t.Fatalf("after unsubscribe = %+v", got)
	}
}

func TestSubscriptionsOrderByArtifactThenFolder(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	twoSkills(t, r)
	for _, s := range []domain.Subscription{{ArtifactID: artifactID2}, {FolderID: GeneralFolderID}, {ArtifactID: artifactID1}, {FolderID: folderID1}} {
		mustOK(t, r.SkillSets.Subscribe(ctx, leadUser, s))
	}
	got, err := r.SkillSets.Subscriptions(ctx, leadUser)
	mustOK(t, err)
	want := []domain.Subscription{{ArtifactID: artifactID1}, {ArtifactID: artifactID2}, {FolderID: GeneralFolderID}, {FolderID: folderID1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("subscriptions = %+v, want %+v", got, want)
	}
}

func TestSubscribeRefusesAMissingTargetAndABadShape(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	twoSkills(t, r)
	for _, s := range []domain.Subscription{
		{ArtifactID: "60000000-0000-4000-8000-0000000000ff"},
		{FolderID: "10000000-0000-4000-8000-0000000000ff"},
		{ArtifactID: "not-a-uuid"},
		{FolderID: "not-a-uuid"},
	} {
		wantCode(t, r.SkillSets.Subscribe(ctx, leadUser, s), domain.CodeNotFound, "")
	}
	for _, s := range []domain.Subscription{{}, {ArtifactID: artifactID1, FolderID: folderID1}} {
		wantCode(t, r.SkillSets.Subscribe(ctx, leadUser, s), domain.CodeInvalidInput, "")
	}
	mustOK(t, r.SkillSets.Unsubscribe(ctx, leadUser, domain.Subscription{ArtifactID: "not-a-uuid"}))
	if got, err := r.SkillSets.Subscriptions(ctx, "not-a-uuid"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("subscriptions of a non-uuid user = %#v, %v", got, err)
	}
}

func TestHiddenSetAndCleared(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	twoSkills(t, r)
	got, err := r.SkillSets.Hidden(ctx, leadUser)
	mustOK(t, err)
	if got == nil || len(got) != 0 {
		t.Fatalf("hidden = %#v, want empty non-nil", got)
	}

	mustOK(t, r.SkillSets.SetHidden(ctx, leadUser, artifactID1, true))
	mustOK(t, r.SkillSets.SetHidden(ctx, leadUser, artifactID1, true))
	mustOK(t, r.SkillSets.SetHidden(ctx, leadUser, artifactID2, true))
	got, err = r.SkillSets.Hidden(ctx, leadUser)
	mustOK(t, err)
	if want := map[string]bool{artifactID1: true, artifactID2: true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("hidden = %v, want %v", got, want)
	}
	if other, err := r.SkillSets.Hidden(ctx, userB); err != nil || other == nil || len(other) != 0 {
		t.Fatalf("hidden of B = %#v, %v", other, err)
	}

	mustOK(t, r.SkillSets.SetHidden(ctx, leadUser, artifactID1, false))
	mustOK(t, r.SkillSets.SetHidden(ctx, leadUser, artifactID1, false))
	got, err = r.SkillSets.Hidden(ctx, leadUser)
	mustOK(t, err)
	if !reflect.DeepEqual(got, map[string]bool{artifactID2: true}) {
		t.Fatalf("hidden after clear = %v", got)
	}

	wantCode(t, r.SkillSets.SetHidden(ctx, leadUser, "not-a-uuid", true), domain.CodeNotFound, "")
	mustOK(t, r.SkillSets.SetHidden(ctx, leadUser, "not-a-uuid", false))
	if got, err := r.SkillSets.Hidden(ctx, "not-a-uuid"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("hidden of a non-uuid user = %#v, %v", got, err)
	}
}
