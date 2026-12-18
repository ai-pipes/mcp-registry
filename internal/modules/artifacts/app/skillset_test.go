package app_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

func slugs(entries []app.SkillSetEntry) map[string]bool {
	out := map[string]bool{}
	for _, e := range entries {
		out[e.Slug] = e.Required
	}
	return out
}

func TestSkillSetFor(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	open := e.addFolder(t, "open", nil)
	private := e.addFolder(t, "private", func() *domain.Policy {
		p := domain.DefaultPolicy()
		p.Visibility = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"ops"}}
		return &p
	}())
	archivedFolder := e.addFolder(t, "gone", nil)
	e.addSkill(t, "required-one", open)
	e.addSkill(t, "default-one", open)
	e.addSkill(t, "subscribed", open)
	e.addSkill(t, "unrelated", open)
	e.addSkill(t, "secret", private)
	e.addSkill(t, "in-gone", archivedFolder)
	archivedFolder.Archive(t0)
	arch := e.addSkill(t, "archived", open)
	arch.Archive(t0)
	// an artifact without a published version is not a candidate
	spec, _ := domain.SpecFor(domain.KindSkill)
	content, _, _ := app.BuildContent(e.deps, spec, []app.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: draft\ndescription: d\n---\n")}}, "u", nil)
	draft, err := domain.NewArtifact(domain.NewArtifactParams{ID: "a-draft", VersionID: "v", Kind: domain.KindSkill, Slug: "draft", FolderID: open.ID(), Content: content, Review: true, Now: t0})
	if err != nil {
		t.Fatal(err)
	}
	e.artifacts.byID[draft.ID()] = draft

	all := kernel.Access{Kind: kernel.AccessAll}
	for _, c := range []app.SetBaselineCommand{
		{Principal: admin, Slug: "required-one", Access: all, Mode: domain.BaselineRequired},
		{Principal: admin, Slug: "default-one", Access: all, Mode: domain.BaselineDefault},
		{Principal: admin, Slug: "secret", Access: all, Mode: domain.BaselineRequired},
		{Principal: admin, Slug: "in-gone", Access: all, Mode: domain.BaselineRequired},
		{Principal: admin, Slug: "archived", Access: all, Mode: domain.BaselineRequired},
		{Principal: admin, Slug: "draft", Access: all, Mode: domain.BaselineRequired},
	} {
		if err := app.SetBaseline(ctx, e.deps, c); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Subscribe(ctx, e.deps, app.SubscriptionCommand{Principal: member, SkillSlug: "subscribed"}); err != nil {
		t.Fatal(err)
	}

	got, err := app.SkillSetFor(ctx, e.deps, member)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"required-one": true, "default-one": false, "subscribed": false}
	if g := slugs(got); !reflect.DeepEqual(g, want) {
		t.Fatalf("set = %v, want %v", g, want)
	}
	if got[0].FolderSlug != "open" || got[0].Current.Number != 1 || got[0].Current.State != domain.StatePublished || got[0].Current.Parsed.Name != got[0].Slug {
		t.Fatalf("entry = %+v", got[0])
	}

	// hiding a default drops it; hiding a required one does not
	for _, slug := range []string{"default-one", "required-one"} {
		if err := app.SetHidden(ctx, e.deps, app.HideCommand{Principal: member, Slug: slug, Hidden: true}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ = app.SkillSetFor(ctx, e.deps, member)
	if g := slugs(got); len(g) != 2 || !g["required-one"] {
		t.Fatalf("after hiding = %v", g)
	}

	// a folder subscription brings its visible skills; an admin sees the private one too
	if err := app.Subscribe(ctx, e.deps, app.SubscriptionCommand{Principal: admin, FolderSlug: "private"}); err != nil {
		t.Fatal(err)
	}
	got, _ = app.SkillSetFor(ctx, e.deps, admin)
	if _, ok := slugs(got)["secret"]; !ok {
		t.Fatalf("admin must get secret: %v", slugs(got))
	}
	if _, ok := slugs(got)["unrelated"]; ok {
		t.Fatal("unrelated must not be in the set")
	}
}

func TestSubscriptions(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	open := e.addFolder(t, "open", nil)
	hidden := e.addFolder(t, "hidden", func() *domain.Policy {
		p := domain.DefaultPolicy()
		p.Visibility = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"ops"}}
		return &p
	}())
	old := e.addFolder(t, "old", nil)
	old.Archive(t0)
	s := e.addSkill(t, "s", open)
	e.addSkill(t, "h", hidden)
	e.addSkill(t, "in-old", old)
	sub := func(skill, folder string) app.SubscriptionCommand {
		return app.SubscriptionCommand{Principal: member, SkillSlug: skill, FolderSlug: folder}
	}

	for name, c := range map[string]struct {
		cmd  app.SubscriptionCommand
		code string
	}{
		"neither":                  {sub("", ""), domain.CodeInvalidInput},
		"both":                     {sub("s", "open"), domain.CodeInvalidInput},
		"missing skill":            {sub("zzz", ""), domain.CodeNotFound},
		"invisible skill":          {sub("h", ""), domain.CodeNotFound},
		"missing folder":           {sub("", "zzz"), domain.CodeNotFound},
		"invisible folder":         {sub("", "hidden"), domain.CodeNotFound},
		"archived folder":          {sub("", "old"), domain.CodeArchived},
		"skill in archived folder": {sub("in-old", ""), domain.CodeArchived},
	} {
		if got := code(t, app.Subscribe(ctx, e.deps, c.cmd)); got != c.code {
			t.Errorf("%s: code = %s, want %s", name, got, c.code)
		}
	}

	if err := app.Subscribe(ctx, e.deps, sub("s", "")); err != nil {
		t.Fatal(err)
	}
	if err := app.Subscribe(ctx, e.deps, sub("", "open")); err != nil {
		t.Fatal(err)
	}
	if len(e.sets.subs["member"]) != 2 || e.sets.subs["member"][0].ArtifactID != s.ID() {
		t.Fatalf("subs = %+v", e.sets.subs)
	}
	if err := app.Unsubscribe(ctx, e.deps, sub("s", "")); err != nil {
		t.Fatal(err)
	}
	if err := app.Unsubscribe(ctx, e.deps, sub("", "old")); err != nil {
		t.Fatal(err)
	}
	// a hidden target answers exactly like a missing one
	for name, c := range map[string]app.SubscriptionCommand{
		"missing folder": sub("", "zzz"), "invisible folder": sub("", "hidden"),
		"missing skill": sub("zzz", ""), "invisible skill": sub("h", ""),
	} {
		err := app.Unsubscribe(ctx, e.deps, c)
		if got := code(t, err); got != domain.CodeNotFound {
			t.Errorf("unsubscribe %s: %s", name, got)
		}
	}
	if got := code(t, app.Unsubscribe(ctx, e.deps, sub("", ""))); got != domain.CodeInvalidInput {
		t.Fatalf("unsubscribe neither: %s", got)
	}
	if len(e.sets.subs["member"]) != 1 {
		t.Fatalf("subs = %+v", e.sets.subs)
	}
	if got := code(t, app.SetHidden(ctx, e.deps, app.HideCommand{Principal: member, Slug: "h", Hidden: true})); got != domain.CodeNotFound {
		t.Fatalf("hide invisible: %s", got)
	}
}

func TestBaselines(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	open := e.addFolder(t, "open", nil)
	s := e.addSkill(t, "s", open)
	all := kernel.Access{Kind: kernel.AccessAll}

	if got := code(t, app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{Principal: admin, Slug: "zzz", Access: all, Mode: domain.BaselineDefault})); got != domain.CodeNotFound {
		t.Fatalf("missing: %s", got)
	}
	if got := code(t, app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{Principal: admin, Slug: "s", Access: all, Mode: "weird"})); got != domain.CodeInvalidPolicy {
		t.Fatalf("mode: %s", got)
	}
	if err := app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{Principal: admin, Slug: "s", Access: all, Mode: domain.BaselineDefault}); err != nil {
		t.Fatal(err)
	}
	if e.sets.baselines[s.ID()].Mode != domain.BaselineDefault || e.sets.audits[0].Action != "skillset.baseline_set" || *e.sets.audits[0].Target != "s" {
		t.Fatalf("baselines = %+v audits = %+v", e.sets.baselines, e.sets.audits)
	}
	if err := app.RemoveBaseline(ctx, e.deps, app.BaselineCommand{Principal: admin, Slug: "s"}); err != nil {
		t.Fatal(err)
	}
	if len(e.sets.baselines) != 0 || e.sets.audits[1].Action != "skillset.baseline_remove" {
		t.Fatalf("baselines = %+v audits = %+v", e.sets.baselines, e.sets.audits)
	}
	if got := code(t, app.RemoveBaseline(ctx, e.deps, app.BaselineCommand{Principal: admin, Slug: "zzz"})); got != domain.CodeNotFound {
		t.Fatalf("remove missing: %s", got)
	}
}

// allKinds is a repository whose ListActivePublished ignores the kind, the status and the
// published version: SkillSetFor must not trust it.
type allKinds struct{ *memArtifacts }

func (r allKinds) ListActivePublished(context.Context, domain.Kind, []string, []string) ([]*domain.Artifact, error) {
	return copies(r.all()), nil
}

func TestSkillSetForOnlyTakesSkills(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	open := e.addFolder(t, "open", nil)
	e.addSkill(t, "real", open)
	st := e.addSkill(t, "agent", open).State()
	st.Kind = domain.KindSubagent
	e.artifacts.byID[st.ID] = domain.RehydrateArtifact(st)
	all := kernel.Access{Kind: kernel.AccessAll}
	e.sets.baselines[st.ID] = domain.Baseline{ArtifactID: st.ID, Access: all, Mode: domain.BaselineRequired}
	e.sets.baselines["a-real"] = domain.Baseline{ArtifactID: "a-real", Access: all, Mode: domain.BaselineRequired}
	e.deps.Artifacts = allKinds{e.artifacts}
	got, err := app.SkillSetFor(ctx, e.deps, member)
	if err != nil {
		t.Fatal(err)
	}
	if g := slugs(got); !reflect.DeepEqual(g, map[string]bool{"real": true}) {
		t.Fatalf("set = %v", g)
	}
}

func TestSetBaselineChecksNamedPeople(t *testing.T) {
	e := newEnv()
	s := e.addSkill(t, "s", e.addFolder(t, "open", nil))
	e.people.names[u2] = "Two"
	ctx := context.Background()
	set := func(users ...string) error {
		return app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{
			Principal: admin, Slug: "s", Mode: domain.BaselineDefault,
			Access: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}, Users: users},
		})
	}

	if err := set(u1); code(t, err) != domain.CodeInvalidAccess || err.Error() != "unknown user "+u1 {
		t.Fatalf("unknown person: %v", err)
	}
	if len(e.sets.baselines) != 0 || len(e.sets.audits) != 0 {
		t.Fatalf("a refused baseline was written: %+v", e.sets.baselines)
	}

	e.people.names[u1] = "One"
	if err := set(u1); err != nil || len(e.sets.baselines[s.ID()].Access.Users) != 1 {
		t.Fatalf("known person: %v, %+v", err, e.sets.baselines)
	}

	delete(e.people.names, u1)
	e.people.existingCalls = nil
	if err := set(u1); err != nil || len(e.sets.audits) != 2 {
		t.Fatalf("kept person: %v, audits %d", err, len(e.sets.audits))
	}
	if len(e.people.existingCalls) != 0 {
		t.Fatalf("looked up %v", e.people.existingCalls)
	}

	// A person kept on another skill's baseline is no grant here: they are looked up and refused.
	e.addSkill(t, "other", e.folders.byID["f-open"])
	err := app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{
		Principal: admin, Slug: "other", Mode: domain.BaselineDefault,
		Access: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}, Users: []string{u1}},
	})
	if code(t, err) != domain.CodeInvalidAccess || err.Error() != "unknown user "+u1 {
		t.Fatalf("person from another baseline: %v", err)
	}
}

// TestSkillSetForIsOrderedBySlug: the set is in slug order, not in the order of the artifact ids
// the resolution works in (REST and skills/list show it as it is).
func TestSkillSetForIsOrderedBySlug(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	open := e.addFolder(t, "open", nil)
	e.addSkill(t, "beta", open)
	spec, _ := domain.SpecFor(domain.KindSkill)
	content, _, err := app.BuildContent(e.deps, spec, []app.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: alpha\ndescription: d\n---\n")}}, "u", nil)
	if err != nil {
		t.Fatal(err)
	}
	alpha, err := domain.NewArtifact(domain.NewArtifactParams{ID: "z-last-id", VersionID: "v-alpha", Kind: domain.KindSkill, Slug: "alpha", FolderID: open.ID(), Content: content, Now: t0})
	if err != nil {
		t.Fatal(err)
	}
	e.artifacts.byID[alpha.ID()] = alpha
	if err := app.Subscribe(ctx, e.deps, app.SubscriptionCommand{Principal: member, FolderSlug: "open"}); err != nil {
		t.Fatal(err)
	}
	got, err := app.SkillSetFor(ctx, e.deps, member)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Slug != "alpha" || got[1].Slug != "beta" {
		t.Fatalf("set = %+v", got)
	}
}

// TestSkillSetForReadsOnlyItsSources: the set is resolved from the skills the user's choices can
// reach (their subscribed folders the user is served from, the baselines and subscriptions by id),
// never from the catalog, and comes out as the full resolution would: overlapping choices once,
// hidden defaults out, archived folders, unpublished drafts and folders no longer visible
// contribute nothing.
func TestSkillSetForReadsOnlyItsSources(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	team := e.addFolder(t, "team", nil)
	other := e.addFolder(t, "other", nil)
	old := e.addFolder(t, "old", nil)
	narrowed := e.addFolder(t, "narrowed", nil)
	for _, slug := range []string{"t1", "t2", "t3"} {
		e.addSkill(t, slug, team)
	}
	for i := range 100 {
		e.addSkill(t, fmt.Sprintf("unrelated-%03d", i), other)
	}
	e.addSkill(t, "base-default", other)
	e.addSkill(t, "base-hidden", other)
	e.addSkill(t, "base-required-hidden", other)
	e.addSkill(t, "picked", other)
	e.addSkill(t, "in-old", old)
	e.addSkill(t, "in-narrowed", narrowed)
	draft := e.addArtifact(t, domain.KindSkill, "draft", team, true) // never published
	if draft.Current() != nil {
		t.Fatal("draft must be unpublished")
	}

	all := kernel.Access{Kind: kernel.AccessAll}
	for _, c := range []app.SetBaselineCommand{
		{Principal: admin, Slug: "t1", Access: all, Mode: domain.BaselineRequired}, // also in the subscribed folder
		{Principal: admin, Slug: "base-default", Access: all, Mode: domain.BaselineDefault},
		{Principal: admin, Slug: "base-hidden", Access: all, Mode: domain.BaselineDefault},
		{Principal: admin, Slug: "base-required-hidden", Access: all, Mode: domain.BaselineRequired},
		{Principal: admin, Slug: "in-old", Access: all, Mode: domain.BaselineRequired},
		{Principal: admin, Slug: "unrelated-000", Access: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"ops"}}, Mode: domain.BaselineRequired},
	} {
		if err := app.SetBaseline(ctx, e.deps, c); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []app.SubscriptionCommand{
		{Principal: member, FolderSlug: "team"},
		{Principal: member, SkillSlug: "t2"},
		{Principal: member, SkillSlug: "picked"},
		{Principal: member, FolderSlug: "old"},
		{Principal: member, FolderSlug: "narrowed"},
		{Principal: member, SkillSlug: "in-narrowed"},
	} {
		if err := app.Subscribe(ctx, e.deps, c); err != nil {
			t.Fatal(err)
		}
	}
	for _, slug := range []string{"base-hidden", "base-required-hidden"} {
		if err := app.SetHidden(ctx, e.deps, app.HideCommand{Principal: member, Slug: slug, Hidden: true}); err != nil {
			t.Fatal(err)
		}
	}
	old.Archive(t0)
	if _, err := narrowed.SetPolicy(*hiddenPolicy(), t0); err != nil {
		t.Fatal(err)
	}

	counter := &countingArtifacts{memArtifacts: e.artifacts}
	e.deps.Artifacts = counter
	got, err := app.SkillSetFor(ctx, e.deps, member)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"t1": true, "t2": false, "t3": false, "base-default": false, "base-required-hidden": true, "picked": false}
	if g := slugs(got); !reflect.DeepEqual(g, want) {
		t.Fatalf("set = %v, want %v", g, want)
	}
	if counter.byKind != 0 || len(counter.published) != 1 {
		t.Fatalf("ListByKind %d times, ListActivePublished %v", counter.byKind, counter.published)
	}
	folders, ids := counter.published[0][0], counter.published[0][1]
	if !slices.Equal(folders, []string{team.ID()}) {
		t.Fatalf("folders read = %v", folders)
	}
	wantIDs := []string{"a-base-default", "a-base-required-hidden", "a-in-narrowed", "a-in-old", "a-picked", "a-t1", "a-t2"}
	if !slices.Equal(ids, wantIDs) {
		t.Fatalf("ids read = %v, want %v", ids, wantIDs)
	}

	// the same set as resolving over every candidate of the catalog
	whole := wholeCatalogSet(t, e, member)
	if g := slugs(got); !reflect.DeepEqual(g, whole) {
		t.Fatalf("set = %v, whole catalog = %v", g, whole)
	}

	// a user without subscriptions reads only the baselines that allow them (not the ops-only one)
	counter.published = nil
	nobody := app.Principal{UserID: "nobody", Groups: []string{"none"}}
	if _, err := app.SkillSetFor(ctx, e.deps, nobody); err != nil {
		t.Fatal(err)
	}
	wantIDs = []string{"a-base-default", "a-base-hidden", "a-base-required-hidden", "a-in-old", "a-t1"}
	if len(counter.published) != 1 || len(counter.published[0][0]) != 0 || !slices.Equal(counter.published[0][1], wantIDs) {
		t.Fatalf("nobody read %v", counter.published)
	}

	// with no baseline and no subscription nothing is read at all
	e.sets.baselines = map[string]domain.Baseline{}
	counter.published = nil
	if got, err := app.SkillSetFor(ctx, e.deps, nobody); err != nil || len(got) != 0 || len(counter.published) != 0 {
		t.Fatalf("empty = %v, %v, reads %v", got, err, counter.published)
	}
}

// wholeCatalogSet resolves p's set over every skill of the catalog, as SkillSetFor did before it
// read only the sources.
func wholeCatalogSet(t *testing.T, e *env, p app.Principal) map[string]bool {
	t.Helper()
	ctx := context.Background()
	actor := kernel.Actor{UserID: p.UserID, Groups: p.Groups, Admin: p.Role == identity.RoleAdmin}
	var cands []domain.Candidate
	bySlug := map[string]string{}
	for _, a := range e.artifacts.all() {
		if a.Kind() != domain.KindSkill || a.Status() != domain.StatusActive || a.Current() == nil {
			continue
		}
		f := e.folders.byID[a.FolderID()]
		visible := f != nil && f.Status() == domain.FolderActive && f.Policy().CanSee(actor)
		cands = append(cands, domain.Candidate{ArtifactID: a.ID(), FolderID: a.FolderID(), Visible: visible})
		bySlug[a.ID()] = a.Slug()
	}
	bases, _ := e.sets.Baselines(ctx)
	subs, _ := e.sets.Subscriptions(ctx, p.UserID)
	hidden, _ := e.sets.Hidden(ctx, p.UserID)
	out := map[string]bool{}
	for _, it := range domain.ResolveSkillSet(actor, cands, bases, subs, hidden) {
		out[bySlug[it.ArtifactID]] = it.Required
	}
	return out
}
