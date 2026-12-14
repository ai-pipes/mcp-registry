package app_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// addArtifact stores an artifact of the kind in the folder: published, or pending only when review
// is set.
func (e *env) addArtifact(t *testing.T, kind domain.Kind, slug string, f *domain.Folder, review bool) *domain.Artifact {
	t.Helper()
	spec, _ := domain.SpecFor(kind)
	content, _, err := app.BuildContent(e.deps, spec, []app.FileInput{{
		Path: spec.EntryFile, Bytes: []byte("---\nname: " + slug + "\ndescription: about " + slug + "\n---\nbody"),
	}}, "u", nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: "a-" + slug, VersionID: "v-" + slug, Kind: kind, Slug: slug, FolderID: f.ID(), Content: content, Review: review, Now: t0,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.PullEvents()
	e.artifacts.byID[a.ID()] = a
	e.artifacts.record(a, nil)
	return a
}

func folderSlugs(list []app.FolderListing) []string {
	out := []string{}
	for _, l := range list {
		out = append(out, l.Slug)
	}
	return out
}

func TestListFolders(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	inX := kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"x"}}
	a := e.addFolder(t, "a", nil)
	e.addFolder(t, "b", &domain.Policy{Visibility: inX, Publishers: inX, Review: domain.ReviewRequired, Reviewers: inX})
	c := e.addFolder(t, "c", nil)
	c.Archive(t0)
	e.addArtifact(t, domain.KindSkill, "published", a, false)
	e.addArtifact(t, domain.KindSkill, "pending-only", a, true)
	e.addArtifact(t, domain.KindSubagent, "old-agent", a, false).Archive(t0)
	// never published, then archived (directly or by a folder archive): no count, as for an
	// active one without a published version
	e.addArtifact(t, domain.KindSubagent, "never-published", a, true).Archive(t0)
	e.addArtifact(t, domain.KindSkill, "elsewhere", c, false)

	memberX := app.Principal{UserID: "mx", Role: identity.RoleMember, Groups: []string{"x"}}
	for status, want := range map[string][]string{"active": {"a", "b"}, "archived": {"c"}, "all": {"a", "b", "c"}} {
		got, err := app.ListFolders(ctx, e.deps, memberX, status)
		if err != nil || !reflect.DeepEqual(folderSlugs(got), want) {
			t.Fatalf("%s = %v, %v; want %v", status, folderSlugs(got), err, want)
		}
	}
	got, err := app.ListFolders(ctx, e.deps, memberX, "active")
	if err != nil {
		t.Fatal(err)
	}
	fa, fb := got[0], got[1]
	if fa.CanReview || !fb.CanReview || !fa.CanPublish || !fb.CanPublish {
		t.Fatalf("permissions a = %+v, b = %+v", fa, fb)
	}
	if fa.Name != "a" || fa.Status != domain.FolderActive || fb.Policy.Review != domain.ReviewRequired {
		t.Fatalf("view a = %+v, b = %+v", fa.FolderView, fb.FolderView)
	}
	wantA := map[domain.Kind]app.FolderCounts{domain.KindSkill: {Active: 1}, domain.KindSubagent: {Archived: 1}}
	if !reflect.DeepEqual(fa.Counts, wantA) {
		t.Fatalf("counts a = %+v", fa.Counts)
	}
	wantB := map[domain.Kind]app.FolderCounts{domain.KindSkill: {}, domain.KindSubagent: {}}
	if !reflect.DeepEqual(fb.Counts, wantB) {
		t.Fatalf("counts b = %+v", fb.Counts)
	}

	// b is visible to group x only: it is absent for anyone else, and its count says nothing
	others, err := app.ListFolders(ctx, e.deps, member, "all")
	if err != nil || !reflect.DeepEqual(folderSlugs(others), []string{"a", "c"}) {
		t.Fatalf("others = %v, %v", folderSlugs(others), err)
	}
	if others[0].CanPublish != true || others[0].CanReview {
		t.Fatalf("member on a = %+v", others[0])
	}
	if _, err := app.ListFolders(ctx, e.deps, memberX, "x"); code(t, err) != domain.CodeInvalidInput {
		t.Fatalf("bad status: %v", err)
	}
}

func TestListFoldersCountsWithoutLoadingArtifacts(t *testing.T) {
	e := newEnv()
	for _, slug := range []string{"a", "b", "c"} {
		e.addSkill(t, "s-"+slug, e.addFolder(t, slug, nil))
	}
	counter := &countingArtifacts{memArtifacts: e.artifacts}
	e.deps.Artifacts = counter
	got, err := app.ListFolders(context.Background(), e.deps, admin, "all")
	if err != nil {
		t.Fatal(err)
	}
	if counter.byKind != 0 || counter.inFolder != 0 || counter.counted != 1 {
		t.Fatalf("ListByKind %d times, ListInFolder %d times, CountPublished %d times", counter.byKind, counter.inFolder, counter.counted)
	}
	if len(got) != 3 || got[0].Counts[domain.KindSkill].Active != 1 {
		t.Fatalf("listings = %+v", got)
	}
}

// countingArtifacts counts the catalog-wide reads; a use case on a per-request path that answers
// about one person must not make them.
type countingArtifacts struct {
	*memArtifacts
	byKind, inFolder, counted int
	// byIDs and published are the arguments of each ListByIDs and ListActivePublished call.
	byIDs     [][]string
	published [][2][]string
}

func (c *countingArtifacts) ListByKind(ctx context.Context, k domain.Kind) ([]*domain.Artifact, error) {
	c.byKind++
	return c.memArtifacts.ListByKind(ctx, k)
}

func (c *countingArtifacts) ListInFolder(ctx context.Context, id string) ([]*domain.Artifact, error) {
	c.inFolder++
	return c.memArtifacts.ListInFolder(ctx, id)
}

func (c *countingArtifacts) CountPublished(ctx context.Context) (map[string]map[domain.Kind]app.FolderCounts, error) {
	c.counted++
	return c.memArtifacts.CountPublished(ctx)
}

func (c *countingArtifacts) ListByIDs(ctx context.Context, ids []string) ([]*domain.Artifact, error) {
	c.byIDs = append(c.byIDs, slices.Clone(ids))
	return c.memArtifacts.ListByIDs(ctx, ids)
}

func (c *countingArtifacts) ListActivePublished(ctx context.Context, k domain.Kind, folderIDs, ids []string) ([]*domain.Artifact, error) {
	c.published = append(c.published, [2][]string{slices.Clone(folderIDs), slices.Clone(ids)})
	return c.memArtifacts.ListActivePublished(ctx, k, folderIDs, ids)
}

func TestFolderMutationsReturnListings(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	created, err := app.CreateFolder(ctx, e.deps, app.CreateFolderCommand{Principal: admin, Slug: "docs", Name: "Docs", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	empty := map[domain.Kind]app.FolderCounts{domain.KindSkill: {}, domain.KindSubagent: {}}
	if created.Slug != "docs" || !created.CanPublish || !created.CanReview || !reflect.DeepEqual(created.Counts, empty) {
		t.Fatalf("created = %+v", created)
	}
	f, _ := e.folders.FindBySlug(ctx, "docs")
	e.addArtifact(t, domain.KindSkill, "one", f, false)
	edited, err := app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "docs", Name: "Documents", Description: "d"})
	if err != nil || edited.Name != "Documents" || edited.Counts[domain.KindSkill] != (app.FolderCounts{Active: 1}) {
		t.Fatalf("edited = %+v, %v", edited, err)
	}
	policy, err := app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: reviewPolicy()})
	if err != nil || !policy.OwnPolicy || policy.Counts[domain.KindSkill] != (app.FolderCounts{Active: 1}) {
		t.Fatalf("policy = %+v, %v", policy, err)
	}
	archived, err := app.ArchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "docs"})
	if err != nil || archived.Status != domain.FolderArchived || archived.Counts[domain.KindSkill] != (app.FolderCounts{Archived: 1}) {
		t.Fatalf("archived = %+v, %v", archived, err)
	}
	again, err := app.ArchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "docs"})
	if err != nil || again.Counts[domain.KindSkill] != (app.FolderCounts{Archived: 1}) {
		t.Fatalf("archived again = %+v, %v", again, err)
	}
	back, err := app.UnarchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "docs"})
	if err != nil || back.Status != domain.FolderActive || back.Counts[domain.KindSkill] != (app.FolderCounts{Archived: 1}) {
		t.Fatalf("unarchived = %+v, %v", back, err)
	}
	unchanged, err := app.UnarchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "docs"})
	if err != nil || unchanged.Counts[domain.KindSkill] != (app.FolderCounts{Archived: 1}) {
		t.Fatalf("unchanged = %+v, %v", unchanged, err)
	}
}

func TestListBaselinesAdminOnly(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	general := e.addFolder(t, "general", nil)
	e.addSkill(t, "deploy", general)
	e.addSkill(t, "alpha", general)
	all := kernel.Access{Kind: kernel.AccessAll}
	if err := app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{Principal: admin, Slug: "deploy", Access: all, Mode: domain.BaselineRequired}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{Principal: admin, Slug: "alpha", Access: all, Mode: domain.BaselineDefault}); err != nil {
		t.Fatal(err)
	}
	// a baseline whose artifact (or the artifact's folder) is gone is skipped
	e.sets.baselines["a-gone"] = domain.Baseline{ArtifactID: "a-gone", Access: all, Mode: domain.BaselineDefault}
	orphan := e.addSkill(t, "orphan", general)
	if err := app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{Principal: admin, Slug: "orphan", Access: all, Mode: domain.BaselineDefault}); err != nil {
		t.Fatal(err)
	}
	st := orphan.State()
	st.FolderID = "f-missing"
	e.artifacts.byID[orphan.ID()] = domain.RehydrateArtifact(st)

	if _, err := app.ListBaselines(ctx, e.deps, member); code(t, err) != domain.CodeForbidden {
		t.Fatalf("member: %v", err)
	}
	got, err := app.ListBaselines(ctx, e.deps, admin)
	want := []app.BaselineView{
		{Slug: "alpha", FolderSlug: "general", FolderName: "general", Access: all, Mode: domain.BaselineDefault},
		{Slug: "deploy", FolderSlug: "general", FolderName: "general", Access: all, Mode: domain.BaselineRequired},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("baselines = %+v, %v", got, err)
	}
	e.sets.baselines = map[string]domain.Baseline{}
	if got, err := app.ListBaselines(ctx, e.deps, admin); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no baselines = %#v, %v", got, err)
	}
}

func TestMyChoicesDropsInvisibleTargets(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	general := e.addFolder(t, "general", nil)
	b := e.addFolder(t, "b", nil)
	e.addSkill(t, "s1", general)
	e.addSkill(t, "s2", general)
	e.addSkill(t, "s3", general)
	e.addSkill(t, "in-b", b)
	for _, cmd := range []app.SubscriptionCommand{
		{Principal: member, SkillSlug: "s1"}, {Principal: member, FolderSlug: "b"}, {Principal: member, SkillSlug: "in-b"},
	} {
		if err := app.Subscribe(ctx, e.deps, cmd); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.SetHidden(ctx, e.deps, app.HideCommand{Principal: member, Slug: "s2", Hidden: true}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetHidden(ctx, e.deps, app.HideCommand{Principal: member, Slug: "s3", Hidden: false}); err != nil {
		t.Fatal(err)
	}
	counter := &countingArtifacts{memArtifacts: e.artifacts}
	e.deps.Artifacts = counter
	got, err := app.MyChoices(ctx, e.deps, member)
	want := app.Choices{Skills: []string{"in-b", "s1"}, Folders: []string{"b"}, Hidden: []string{"s2"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("before = %+v, %v", got, err)
	}
	// only the chosen skills are read, never the catalog
	if counter.byKind != 0 || len(counter.byIDs) != 1 {
		t.Fatalf("ListByKind %d times, ListByIDs %v", counter.byKind, counter.byIDs)
	}
	if ids := slices.Sorted(slices.Values(counter.byIDs[0])); !slices.Equal(ids, []string{"a-in-b", "a-s1", "a-s2", "a-s3"}) {
		t.Fatalf("ListByIDs(%v)", ids)
	}

	// b narrowed away from the user: the folder and the skill in it drop out
	if _, err := e.folders.byID[b.ID()].SetPolicy(*hiddenPolicy(), t0); err != nil {
		t.Fatal(err)
	}
	got, err = app.MyChoices(ctx, e.deps, member)
	want = app.Choices{Skills: []string{"s1"}, Folders: []string{}, Hidden: []string{"s2"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("after = %#v, %v", got, err)
	}

	// a user with no choices gets empty, non-nil lists, without a read of the artifacts
	counter.byIDs = nil
	got, err = app.MyChoices(ctx, e.deps, admin)
	if err != nil || got.Skills == nil || got.Folders == nil || got.Hidden == nil || len(got.Skills)+len(got.Folders)+len(got.Hidden) != 0 {
		t.Fatalf("nobody = %#v, %v", got, err)
	}
	if len(counter.byIDs) != 0 || counter.byKind != 0 {
		t.Fatalf("nobody read %v", counter.byIDs)
	}
}

// TestMyChoicesDropsSkillsTheUserNoLongerKnows: a never-published skill the user knew (a reviewer
// while it waited) and no longer knows (its version was rejected) leaves the user's choices, as
// Unsubscribe and SetHidden now answer it with the not_found of a missing slug: no dead entry.
func TestMyChoicesDropsSkillsTheUserNoLongerKnows(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	f := e.addFolder(t, "reviewed", reviewPolicy())
	a := e.addArtifact(t, domain.KindSkill, "waiting", f, true)
	rev := app.Principal{UserID: "r", Role: identity.RoleMember, Groups: []string{"rev"}}
	if err := app.Subscribe(ctx, e.deps, app.SubscriptionCommand{Principal: rev, SkillSlug: "waiting"}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetHidden(ctx, e.deps, app.HideCommand{Principal: rev, Slug: "waiting", Hidden: true}); err != nil {
		t.Fatal(err)
	}
	got, err := app.MyChoices(ctx, e.deps, rev)
	if want := (app.Choices{Skills: []string{"waiting"}, Folders: []string{}, Hidden: []string{"waiting"}}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("while pending = %+v, %v", got, err)
	}
	if _, err := a.Reject(domain.ReviewParams{VersionID: "v-waiting", ReviewerID: "r", Now: t0}); err != nil {
		t.Fatal(err)
	}
	got, err = app.MyChoices(ctx, e.deps, rev)
	if want := (app.Choices{Skills: []string{}, Folders: []string{}, Hidden: []string{}}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("after the rejection = %+v, %v", got, err)
	}
	wantNotFoundLikeMissing(t, app.Unsubscribe(ctx, e.deps, app.SubscriptionCommand{Principal: rev, SkillSlug: "waiting"}), "waiting")
	// its author still knows it, and so do their choices
	writer := app.Principal{UserID: "u", Role: identity.RoleMember}
	if err := app.Subscribe(ctx, e.deps, app.SubscriptionCommand{Principal: writer, SkillSlug: "waiting"}); err != nil {
		t.Fatal(err)
	}
	if got, err := app.MyChoices(ctx, e.deps, writer); err != nil || !reflect.DeepEqual(got.Skills, []string{"waiting"}) {
		t.Fatalf("author = %+v, %v", got, err)
	}
	boom := errors.New("boom")
	e.artifacts.authorsErr = boom
	if _, err := app.MyChoices(ctx, e.deps, writer); !errors.Is(err, boom) {
		t.Fatalf("lookup failure: %v", err)
	}
}

func TestGetVersion(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	e.addFolder(t, "general", nil)
	e.people.names["author"] = "Author"
	create(t, e, author, "", "alpha")
	if _, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "v2"),
	}); err != nil {
		t.Fatal(err)
	}
	v, err := app.GetVersion(ctx, e.deps, member, domain.KindSkill, "alpha", 2)
	if err != nil || v.Number != 2 || v.State != domain.StatePublished || v.AuthorName == nil || *v.AuthorName != "Author" {
		t.Fatalf("v2 = %+v, %v", v, err)
	}
	if v, err := app.GetVersion(ctx, e.deps, member, domain.KindSkill, "alpha", 1); err != nil || v.Number != 1 {
		t.Fatalf("v1 = %+v, %v", v, err)
	}
	_, err = app.GetVersion(ctx, e.deps, member, domain.KindSkill, "alpha", 9)
	if de, _ := kernel.AsDomainError(err); de == nil || de.Code != domain.CodeNotFound || de.Message != `skill "alpha" version "9" not found` {
		t.Fatalf("v9: %v", err)
	}
	if _, err := app.GetVersion(ctx, e.deps, member, domain.KindSkill, "alpha", 0); code(t, err) != domain.CodeNotFound {
		t.Fatalf("v0: %v", err)
	}
	if _, err := app.GetVersion(ctx, e.deps, member, domain.KindSubagent, "alpha", 1); code(t, err) != domain.CodeNotFound {
		t.Fatalf("other kind: %v", err)
	}
	if _, err := app.GetVersion(ctx, e.deps, member, domain.Kind("widget"), "alpha", 1); err == nil {
		t.Fatal("unknown kind accepted")
	}

	// a pending-only artifact has no version to read, even for its author
	e.addFolder(t, "rev", reviewPolicy())
	create(t, e, author, "rev", "fresh")
	if _, err := app.GetVersion(ctx, e.deps, author, domain.KindSkill, "fresh", 1); code(t, err) != domain.CodeNotFound {
		t.Fatalf("pending-only: %v", err)
	}
	// a hidden folder looks missing
	secret := e.addFolder(t, "secret", hiddenPolicy())
	e.addSkill(t, "hid", secret)
	_, err = app.GetVersion(ctx, e.deps, member, domain.KindSkill, "hid", 1)
	if de, _ := kernel.AsDomainError(err); de == nil || de.Code != domain.CodeNotFound || de.Message != `skill "hid" not found` {
		t.Fatalf("hidden: %v", err)
	}
	// a repository handing out a pending version under a number is not trusted
	e.deps.Artifacts = pendingFinder{e.artifacts}
	if _, err := app.GetVersion(ctx, e.deps, member, domain.KindSkill, "alpha", 1); code(t, err) != domain.CodeNotFound {
		t.Fatalf("pending by number: %v", err)
	}
}

func TestArtifactViewsCarryFolderAndSummary(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	rev := e.addFolder(t, "rev", reviewPolicy())
	if _, err := app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "rev", Name: "Reviewed", Description: "d"}); err != nil {
		t.Fatal(err)
	}
	e.addArtifact(t, domain.KindSkill, "live", rev, false)
	create(t, e, author, "rev", "fresh") // pending only

	live, err := app.GetArtifact(ctx, e.deps, member, domain.KindSkill, "live")
	if err != nil || live.FolderSlug != "rev" || live.FolderName != "Reviewed" || live.Name != "live" || live.Description != "about live" {
		t.Fatalf("live = %+v, %v", live, err)
	}
	// the author sees their pending version's name; anyone else does not see the never-published
	// artifact at all
	mine, err := app.GetArtifact(ctx, e.deps, author, domain.KindSkill, "fresh")
	if err != nil || mine.Name != "fresh" || mine.Description != "d" {
		t.Fatalf("author = %+v, %v", mine, err)
	}
	if _, err := app.GetArtifact(ctx, e.deps, member, domain.KindSkill, "fresh"); code(t, err) != domain.CodeNotFound {
		t.Fatalf("member: %v", err)
	}
	list, err := app.ListArtifacts(ctx, e.deps, author, domain.KindSkill, "")
	if err != nil || len(list) != 2 || list[1].FolderName != "Reviewed" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list, err := app.ListArtifacts(ctx, e.deps, member, domain.KindSkill, ""); err != nil || len(list) != 1 || list[0].Slug != "live" {
		t.Fatalf("member list = %+v, %v", list, err)
	}

	// the skill set names each entry's folder
	if err := app.Subscribe(ctx, e.deps, app.SubscriptionCommand{Principal: member, SkillSlug: "live"}); err != nil {
		t.Fatal(err)
	}
	set, err := app.SkillSetFor(ctx, e.deps, member)
	if err != nil || len(set) != 1 || set[0].FolderSlug != "rev" || set[0].FolderName != "Reviewed" {
		t.Fatalf("set = %+v, %v", set, err)
	}
}
