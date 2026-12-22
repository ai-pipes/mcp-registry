package app_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// people of the access tests; the ids are UUIDs, as a policy names people.
const (
	namedID    = "00000000-0000-4000-8000-0000000000b1"
	managedID  = "00000000-0000-4000-8000-0000000000b2"
	devID      = "00000000-0000-4000-8000-0000000000b3"
	outsideID  = "00000000-0000-4000-8000-0000000000b4"
	reviewerID = "00000000-0000-4000-8000-0000000000b5"
	authorID   = "00000000-0000-4000-8000-0000000000b6"
	adminID    = "00000000-0000-4000-8000-0000000000b7"
	botID      = "00000000-0000-4000-8000-0000000000b8"
	disabledID = "00000000-0000-4000-8000-0000000000b9"
	refusedID  = "00000000-0000-4000-8000-0000000000ba"
)

func groupsOf(groups ...string) kernel.Access {
	return kernel.Access{Kind: kernel.AccessGroups, Groups: groups}
}

// accessEnv is an environment with a folder of every sort, an artifact of every sort and the people.
func accessEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv()
	person := func(id string, groups ...string) app.AccessSubject {
		return app.AccessSubject{Principal: app.Principal{UserID: id, Name: "name-" + id[34:], Role: identity.RoleMember, Groups: groups}}
	}
	named, managed, bot, disabled, refused, root := person(namedID), person(managedID), person(botID, "dev"), person(disabledID, "dev"), person(refusedID, "dev"), person(adminID)
	managed.Principal.ProviderOwned = true
	bot.Kind = identity.KindService
	disabled.Disabled, refused.Suspended = true, true
	root.Principal.Role = identity.RoleAdmin
	e.people.subjects = map[string]app.AccessSubject{
		namedID: named, managedID: managed, devID: person(devID, "dev", "ops"), outsideID: person(outsideID, "qa"),
		reviewerID: person(reviewerID, "dev", "rev"), authorID: person(authorID, "dev"),
		adminID: root, botID: bot, disabledID: disabled, refusedID: refused,
	}
	for id, s := range e.people.subjects {
		e.people.names[id] = s.Principal.Name
	}

	open := e.addFolder(t, "open", nil)
	closed := domain.Policy{
		Visibility: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}, Users: []string{namedID, managedID}},
		Publishers: groupsOf("dev"), Review: domain.ReviewRequired, Reviewers: groupsOf("rev"),
	}
	restricted := e.addFolder(t, "closed", &closed)
	gone := e.addFolder(t, "gone", &closed)
	gone.Archive(t0)
	e.addSkill(t, "in-open", open)
	e.addSkill(t, "in-closed", restricted)
	e.addSkill(t, "in-gone", gone)
	e.addSkill(t, "archived", restricted).Archive(t0)
	for _, kind := range []domain.Kind{domain.KindSkill, domain.KindSubagent} {
		for _, draft := range []bool{true, false} {
			slug := map[bool]string{true: "draft", false: "plain"}[draft]
			if kind == domain.KindSkill && !draft {
				continue
			}
			spec, _ := domain.SpecFor(kind)
			file := app.FileInput{Path: spec.EntryFile, Bytes: []byte("---\nname: " + slug + "\ndescription: d\n---\nbody")}
			content, _, err := app.BuildContent(e.deps, spec, []app.FileInput{file}, authorID, nil)
			if err != nil {
				t.Fatal(err)
			}
			id := fmt.Sprintf("a-%s-%s", kind, slug)
			a, err := domain.NewArtifact(domain.NewArtifactParams{ID: id, VersionID: "v-" + id, Kind: kind, Slug: slug, FolderID: restricted.ID(), Content: content, Review: draft, Now: t0})
			if err != nil {
				t.Fatal(err)
			}
			e.artifacts.byID[id] = a
			e.artifacts.record(a, nil)
		}
	}
	return e
}

func explain(t *testing.T, e *env, kind domain.Kind, slug, user string) app.ArtifactAccess {
	t.Helper()
	got, err := app.ExplainAccess(context.Background(), e.deps, app.AccessQuery{Principal: admin, Kind: kind, Slug: slug, UserID: user})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// The explanation says what the person's own request would get: the artifact by GetArtifact, the
// baseline by SkillSetFor. A disabled or suspended person has no request, so the answer is no.
func TestExplainAccessAgreesWithTheRequestsOfThePerson(t *testing.T) {
	e := accessEnv(t)
	ctx := context.Background()
	for _, slug := range []string{"in-open", "in-closed", "in-gone", "archived", "draft"} {
		access := kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev", "qa"}, Users: []string{namedID, managedID}}
		if err := app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{Principal: admin, Slug: slug, Access: access, Mode: domain.BaselineRequired}); err != nil {
			// named people are checked by Existing, which knows them all
			t.Fatal(err)
		}
	}
	artifacts := []struct {
		kind domain.Kind
		slug string
	}{
		{domain.KindSkill, "in-open"},
		{domain.KindSkill, "in-closed"},
		{domain.KindSkill, "in-gone"},
		{domain.KindSkill, "archived"},
		{domain.KindSkill, "draft"},
		{domain.KindSubagent, "draft"},
		{domain.KindSubagent, "plain"},
	}
	seen := map[bool]int{}
	for id, s := range e.people.subjects {
		set, err := app.SkillSetFor(ctx, e.deps, s.Principal)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range artifacts {
			_, err := app.GetArtifact(ctx, e.deps, s.Principal, a.kind, a.slug)
			blocked := s.Disabled || s.Suspended
			want := err == nil && !blocked
			p := explain(t, e, a.kind, a.slug, id).Person
			if got := p.Denied == ""; got != want {
				t.Errorf("%s %s for %s: sees %v (%s), a request says %v", a.kind, a.slug, id, got, p.Denied, err)
			}
			seen[want]++
			if a.kind != domain.KindSkill {
				if p.Baseline != nil {
					t.Errorf("a subagent has no baseline: %+v", p.Baseline)
				}
				continue
			}
			_, inSet := slugs(set)[a.slug]
			if got := p.Baseline != nil && p.Baseline.Gets; got != (inSet && !blocked) {
				t.Errorf("%s for %s: the baseline gives it %v, the skill set %v", a.slug, id, got, inSet)
			}
		}
	}
	if seen[true] == 0 || seen[false] == 0 {
		t.Fatalf("one-sided matrix: %v", seen)
	}
}

func TestExplainAccessNamesTheReasons(t *testing.T) {
	e := accessEnv(t)
	reason := func(k kernel.AccessReasonKind) kernel.AccessReason { return kernel.AccessReason{Kind: k} }
	dev := kernel.AccessReason{Kind: kernel.ReasonGroup, Group: "dev"}
	for _, c := range []struct {
		name, slug, user string
		denied           app.Denial
		reasons          []kernel.AccessReason
	}{
		{"open to all", "in-open", outsideID, "", []kernel.AccessReason{reason(kernel.ReasonEveryone)}},
		{"a group", "in-closed", devID, "", []kernel.AccessReason{dev}},
		{"named", "in-closed", namedID, "", []kernel.AccessReason{reason(kernel.ReasonNamed)}},
		{"named, but managed by the provider", "in-closed", managedID, app.DeniedFolder, nil},
		{"an administrator", "in-closed", adminID, "", []kernel.AccessReason{reason(kernel.ReasonAdmin)}},
		{"a service account", "in-closed", botID, "", []kernel.AccessReason{dev}},
		{"outside", "in-closed", outsideID, app.DeniedFolder, nil},
		{"disabled", "in-closed", disabledID, app.DeniedDisabled, []kernel.AccessReason{dev}},
		{"suspended", "in-closed", refusedID, app.DeniedSuspended, []kernel.AccessReason{dev}},
		{"a draft for a reader", "draft", devID, app.DeniedUnpublished, []kernel.AccessReason{dev}},
		{"a draft for its author", "draft", authorID, "", []kernel.AccessReason{dev}},
		{"a draft for a reviewer", "draft", reviewerID, "", []kernel.AccessReason{dev}},
		{"an archived folder is still visible", "in-gone", devID, "", []kernel.AccessReason{dev}},
	} {
		p := explain(t, e, domain.KindSkill, c.slug, c.user).Person
		if p.Denied != c.denied || !slices.Equal(p.Folder, c.reasons) {
			t.Errorf("%s: denied %q for %v, want %q for %v", c.name, p.Denied, p.Folder, c.denied, c.reasons)
		}
	}
	if p := explain(t, e, domain.KindSkill, "in-closed", botID).Person; !p.Service || p.Name != "name-b8" || p.ID != botID {
		t.Errorf("service account: %+v", p)
	}
	if p := explain(t, e, domain.KindSkill, "in-closed", managedID).Person; !p.ProviderOwned {
		t.Errorf("managed person: %+v", p)
	}
}

func TestExplainAccessOfTheArtifact(t *testing.T) {
	e := accessEnv(t)
	ctx := context.Background()
	got := explain(t, e, domain.KindSkill, "in-closed", "")
	if got.Folder.Slug != "closed" || !got.Folder.OwnPolicy || !got.Published || got.Status != domain.StatusActive || got.Person != nil || got.Baseline != nil {
		t.Fatalf("got %+v", got)
	}
	if want := map[string]string{namedID: "name-b1", managedID: "name-b2"}; !reflect.DeepEqual(got.Names, want) {
		t.Fatalf("names %v", got.Names)
	}
	access := kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev", "qa"}, Users: []string{devID, outsideID}}
	if err := app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{Principal: admin, Slug: "in-closed", Access: access, Mode: domain.BaselineDefault}); err != nil {
		t.Fatal(err)
	}
	got = explain(t, e, domain.KindSkill, "in-closed", "")
	if want := (domain.Unreached{Groups: []string{"qa"}, Users: []string{outsideID}}); !reflect.DeepEqual(got.Baseline.Unreached, want) || got.Baseline.Mode != domain.BaselineDefault {
		t.Fatalf("baseline %+v", got.Baseline)
	}
	if got.Names[outsideID] != "name-b4" {
		t.Fatalf("names %v", got.Names)
	}

	// As if it were in another folder: a preview of the move, for the baseline and the person too.
	moved, err := app.ExplainAccess(ctx, e.deps, app.AccessQuery{Principal: admin, Kind: domain.KindSkill, Slug: "in-closed", FolderSlug: "open", UserID: outsideID})
	if err != nil || moved.Folder.Slug != "open" || moved.Person.Denied != "" || !reflect.DeepEqual(moved.Baseline.Unreached, domain.Unreached{}) {
		t.Fatalf("moved %+v %v", moved, err)
	}
	if again := explain(t, e, domain.KindSkill, "in-closed", ""); again.Folder.Slug != "closed" {
		t.Fatal("a preview moved the skill")
	}
}

func TestExplainAccessRefusals(t *testing.T) {
	e := accessEnv(t)
	ctx := context.Background()
	q := app.AccessQuery{Principal: admin, Kind: domain.KindSkill, Slug: "in-closed", UserID: devID}
	with := func(change func(*app.AccessQuery)) app.AccessQuery { c := q; change(&c); return c }
	for name, c := range map[string]struct {
		q    app.AccessQuery
		want string
	}{
		"a member":       {with(func(q *app.AccessQuery) { q.Principal = member }), domain.CodeForbidden},
		"unknown skill":  {with(func(q *app.AccessQuery) { q.Slug = "nope" }), domain.CodeNotFound},
		"unknown folder": {with(func(q *app.AccessQuery) { q.FolderSlug = "nope" }), domain.CodeNotFound},
		"unknown person": {with(func(q *app.AccessQuery) { q.UserID = "nope" }), domain.CodeNotFound},
	} {
		if _, err := app.ExplainAccess(ctx, e.deps, c.q); code(t, err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An id is a UUID in any case.
	if got, err := app.ExplainAccess(ctx, e.deps, with(func(q *app.AccessQuery) { q.UserID = "00000000-0000-4000-8000-0000000000B3" })); err != nil || got.Person.ID != devID {
		t.Errorf("upper case: %+v %v", got.Person, err)
	}
	boom := errors.New("boom")
	e.people.subjectsErr = boom
	if _, err := app.ExplainAccess(ctx, e.deps, q); !errors.Is(err, boom) {
		t.Errorf("people failure: %v", err)
	}
	e.people.subjectsErr, e.artifacts.authorsErr = nil, boom
	if _, err := app.ExplainAccess(ctx, e.deps, with(func(q *app.AccessQuery) { q.Slug = "draft" })); !errors.Is(err, boom) {
		t.Errorf("author lookup failure: %v", err)
	}
}

func TestCheckBaseline(t *testing.T) {
	e := accessEnv(t)
	ctx := context.Background()
	check := func(p app.Principal, slug string, a kernel.Access) (app.BaselineCheck, error) {
		return app.CheckBaseline(ctx, e.deps, app.BaselineCheckQuery{Principal: p, Slug: slug, Access: a})
	}
	got, err := check(admin, "in-closed", kernel.Access{Kind: kernel.AccessGroups, Groups: []string{" qa ", "dev"}, Users: []string{outsideID, devID}})
	want := app.BaselineCheck{FolderSlug: "closed", FolderName: "closed", Unreached: domain.Unreached{Groups: []string{"qa"}, Users: []string{outsideID}}, Names: map[string]string{outsideID: "name-b4"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v %v", got, err)
	}
	if got, err := check(admin, "in-closed", kernel.Access{Kind: kernel.AccessAll}); err != nil || !got.Unreached.Everyone {
		t.Fatalf("everyone: %+v %v", got, err)
	}
	if len(e.sets.baselines) != 0 || len(e.sets.audits) != 0 {
		t.Fatal("a check wrote something")
	}
	if _, err := check(member, "in-closed", groupsOf("dev")); code(t, err) != domain.CodeForbidden {
		t.Errorf("a member: %v", err)
	}
	if _, err := check(admin, "nope", groupsOf("dev")); code(t, err) != domain.CodeNotFound {
		t.Errorf("an unknown skill: %v", err)
	}
	if _, err := check(admin, "in-closed", groupsOf()); code(t, err) != "invalid_access" {
		t.Errorf("an empty access: %v", err)
	}
	e.people.subjectsErr = errors.New("boom")
	if _, err := check(admin, "in-closed", kernel.Access{Kind: kernel.AccessGroups, Users: []string{devID}}); err == nil {
		t.Error("people failure")
	}
	delete(e.folders.byID, "f-closed")
	if _, err := check(admin, "in-closed", groupsOf("dev")); err == nil {
		t.Error("a missing folder")
	}
}
