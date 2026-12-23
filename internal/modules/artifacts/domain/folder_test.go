package domain

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func newTestFolder(t *testing.T) *Folder {
	t.Helper()
	f, err := NewFolder(NewFolderParams{ID: "f1", Slug: "ops", Name: " Ops ", Description: " desc ", Now: t0})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestNewFolder(t *testing.T) {
	_, err := NewFolder(NewFolderParams{ID: "f", Slug: "new", Name: "n", Description: "d", Now: t0})
	if code(t, err) != CodeInvalidSlug || !strings.Contains(err.Error(), `slug "new" is reserved: /folders/new is the new-folder page`) {
		t.Fatalf("reserved: %v", err)
	}
	_, err = NewFolder(NewFolderParams{ID: "f", Slug: "Bad Slug", Name: "n", Description: "d", Now: t0})
	if code(t, err) != CodeInvalidSlug {
		t.Fatalf("slug: %v", err)
	}
	f := newTestFolder(t)
	if f.Name() != "Ops" || f.Description() != "desc" || f.Status() != FolderActive || f.Slug() != "ops" || f.ID() != "f1" || f.LoadedRevision() != 0 {
		t.Fatalf("folder: %+v", f.State())
	}
	_, err = NewFolder(NewFolderParams{ID: "f", Slug: "ok", Name: strings.Repeat("a", 101), Description: "d", Now: t0})
	if code(t, err) != CodeInvalidFolder || err.Error() != "folder name must be 1-100 characters" {
		t.Fatalf("name: %v", err)
	}
	_, err = NewFolder(NewFolderParams{ID: "f", Slug: "ok", Name: "n", Description: "  ", Now: t0})
	if code(t, err) != CodeInvalidFolder || err.Error() != "folder description must be 1-1000 characters" {
		t.Fatalf("description: %v", err)
	}
}

func TestFolderNameCountsRunes(t *testing.T) {
	mk := func(n int) error {
		_, err := NewFolder(NewFolderParams{ID: "f", Slug: "ok", Name: strings.Repeat("😀", n), Description: "d", Now: t0})
		return err
	}
	if err := mk(100); err != nil {
		t.Fatalf("100 emoji: %v", err)
	}
	if err := mk(101); code(t, err) != CodeInvalidFolder {
		t.Fatalf("101 emoji: %v", err)
	}
}

func TestFolderEditArchive(t *testing.T) {
	f := newTestFolder(t)
	t1 := t0.Add(time.Hour)
	if ch, err := f.Edit("Ops", "desc", t1); err != nil || ch {
		t.Fatalf("no-op edit: %v %v", ch, err)
	}
	if ch, err := f.Edit("", "desc", t1); err == nil || ch || code(t, err) != CodeInvalidFolder {
		t.Fatalf("invalid edit: %v %v", ch, err)
	}
	if ch, err := f.Edit("New", "other", t1); err != nil || !ch || f.Name() != "New" || f.State().UpdatedAt != t1 {
		t.Fatalf("edit: %v %v", ch, err)
	}
	if len(f.PullEvents()) != 0 {
		t.Fatal("edit emits no event")
	}
	if !f.Archive(t1) || f.Archive(t1) || f.Status() != FolderArchived {
		t.Fatal("archive")
	}
	if ev := f.PullEvents(); len(ev) != 1 || ev[0].Type != EventFolderArchived || ev[0].Payload["folderId"] != "f1" {
		t.Fatalf("events: %v", ev)
	}
	if !f.Unarchive(t1) || f.Unarchive(t1) || f.Status() != FolderActive {
		t.Fatal("unarchive")
	}
	if ev := f.PullEvents(); len(ev) != 1 || ev[0].Type != EventFolderUnarchived {
		t.Fatalf("events: %v", ev)
	}
	if len(f.PullEvents()) != 0 {
		t.Fatal("events are pulled once")
	}
}

func TestFolderPolicyDefault(t *testing.T) {
	f := newTestFolder(t)
	member := kernel.Actor{UserID: "u", Groups: []string{"x"}}
	p := f.Policy()
	if f.HasOwnPolicy() || !p.CanSee(member) || !p.CanPublish(member) || p.NeedsReview() {
		t.Fatalf("default policy: %+v", p)
	}
	if p.CanReview(member) || !p.CanReview(kernel.Actor{Admin: true}) {
		t.Fatal("only admins review without a review policy")
	}
	if !DefaultPolicy().Publishers.Equal(kernel.Access{Kind: kernel.AccessAll}) {
		t.Fatal("default publishers")
	}
}

func TestParsePolicy(t *testing.T) {
	all := kernel.Access{Kind: kernel.AccessAll}
	_, err := ParsePolicy(Policy{Visibility: all, Publishers: all, Review: ReviewRequired})
	if code(t, err) != CodeInvalidPolicy {
		t.Fatalf("required without reviewers: %v", err)
	}
	p, err := ParsePolicy(Policy{Visibility: all, Publishers: all, Review: ReviewNone, Reviewers: groups("leads")})
	if err != nil || p.Reviewers.Kind != "" || p.Reviewers.Groups != nil {
		t.Fatalf("none clears reviewers: %+v %v", p, err)
	}
	if _, err = ParsePolicy(Policy{Visibility: all, Publishers: all, Review: "weird"}); code(t, err) != CodeInvalidPolicy {
		t.Fatalf("mode: %v", err)
	}
	if _, err = ParsePolicy(Policy{Visibility: kernel.Access{}, Publishers: all, Review: ReviewNone}); code(t, err) != "invalid_access" {
		t.Fatalf("visibility: %v", err)
	}
	if _, err = ParsePolicy(Policy{Visibility: all, Publishers: kernel.Access{}, Review: ReviewNone}); code(t, err) != "invalid_access" {
		t.Fatalf("publishers: %v", err)
	}
	if _, err = ParsePolicy(Policy{Visibility: all, Publishers: all, Review: ReviewRequired, Reviewers: groups("")}); code(t, err) != "invalid_access" {
		t.Fatalf("reviewers: %v", err)
	}
	p, err = ParsePolicy(Policy{Visibility: groups(" dev "), Publishers: all, Review: ReviewRequired, Reviewers: groups("leads")})
	if err != nil || p.Visibility.Groups[0] != "dev" || !p.NeedsReview() {
		t.Fatalf("required: %+v %v", p, err)
	}
}

func TestPolicyPermissions(t *testing.T) {
	p := Policy{Visibility: groups("dev"), Publishers: groups("dev"), Review: ReviewRequired, Reviewers: groups("leads", "dev")}
	dev := kernel.Actor{UserID: "a", Groups: []string{"dev"}}
	ops := kernel.Actor{UserID: "b", Groups: []string{"ops"}}
	leadsOnly := kernel.Actor{UserID: "c", Groups: []string{"leads"}}
	admin := kernel.Actor{UserID: "d", Admin: true}
	if !p.CanSee(dev) || !p.CanPublish(dev) || !p.CanReview(dev) {
		t.Fatal("dev member")
	}
	if p.CanSee(ops) || p.CanPublish(ops) || p.CanReview(ops) {
		t.Fatal("ops member must not see, publish or review")
	}
	if p.CanReview(leadsOnly) {
		t.Fatal("reviewer outside visibility cannot review")
	}
	if !p.CanSee(admin) || !p.CanPublish(admin) || !p.CanReview(admin) {
		t.Fatal("admin")
	}
	// publishers open to all, but visibility still gates publishing
	q := Policy{Visibility: groups("dev"), Publishers: kernel.Access{Kind: kernel.AccessAll}, Review: ReviewNone}
	if q.CanPublish(ops) {
		t.Fatal("publish requires visibility")
	}
}

func TestPolicyUnreached(t *testing.T) {
	all := kernel.Access{Kind: kernel.AccessAll}
	closed := Policy{Visibility: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}, Users: []string{"named"}}, Publishers: all, Review: ReviewNone}
	people := map[string]kernel.Actor{
		"named":   {UserID: "named"},
		"in-dev":  {UserID: "in-dev", Groups: []string{"dev"}},
		"admin":   {UserID: "admin", Admin: true},
		"outside": {UserID: "outside", Groups: []string{"ops"}},
		"managed": {Groups: []string{"ops"}}, // a grant by name does not count for them
	}
	access := kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev", "ops"}, Users: []string{"named", "in-dev", "admin", "outside", "managed", "unknown"}}
	if got, want := closed.Unreached(access, people), (Unreached{Groups: []string{"ops"}, Users: []string{"outside", "managed"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if got := closed.Unreached(all, nil); !got.Everyone {
		t.Fatal("a baseline for everyone in a closed folder")
	}
	for _, a := range []kernel.Access{all, access} {
		if got := DefaultPolicy().Unreached(a, people); !reflect.DeepEqual(got, Unreached{}) {
			t.Fatalf("an open folder reaches everybody: %+v", got)
		}
	}
}

func TestFolderSetPolicyEvents(t *testing.T) {
	f := newTestFolder(t)
	t1 := t0.Add(time.Minute)
	p := Policy{Visibility: groups("dev"), Publishers: groups("dev"), Review: ReviewNone}
	ch, err := f.SetPolicy(p, t1)
	if err != nil || !ch || !f.HasOwnPolicy() || f.State().UpdatedAt != t1 {
		t.Fatalf("set: %v %v", ch, err)
	}
	if ev := f.PullEvents(); len(ev) != 1 || ev[0].Type != EventFolderPolicyChanged || ev[0].Payload["folderId"] != "f1" {
		t.Fatalf("events: %v", ev)
	}
	if ch, err = f.SetPolicy(p, t1); err != nil || ch || len(f.PullEvents()) != 0 {
		t.Fatalf("same policy: %v %v", ch, err)
	}
	if _, err = f.SetPolicy(Policy{Review: "bad"}, t1); err == nil {
		t.Fatal("invalid policy accepted")
	}
	// each field takes part in the comparison
	for _, np := range []Policy{
		{Visibility: groups("dev", "ops"), Publishers: groups("dev"), Review: ReviewNone},
		{Visibility: groups("dev", "ops"), Publishers: groups("ops"), Review: ReviewNone},
		{Visibility: groups("dev", "ops"), Publishers: groups("ops"), Review: ReviewRequired, Reviewers: groups("a")},
		{Visibility: groups("dev", "ops"), Publishers: groups("ops"), Review: ReviewRequired, Reviewers: groups("b")},
	} {
		if ch, err = f.SetPolicy(np, t1); err != nil || !ch {
			t.Fatalf("policy %+v: %v %v", np, ch, err)
		}
	}
	f.PullEvents()
	if !f.ClearPolicy(t1) || f.HasOwnPolicy() {
		t.Fatal("clear")
	}
	if ev := f.PullEvents(); len(ev) != 1 || ev[0].Type != EventFolderPolicyChanged {
		t.Fatalf("clear events: %v", ev)
	}
	if f.ClearPolicy(t1) || len(f.PullEvents()) != 0 {
		t.Fatal("clear is idempotent")
	}
	// setting the default policy explicitly is a change from "unset"
	if ch, _ = f.SetPolicy(DefaultPolicy(), t1); !ch {
		t.Fatal("explicit default differs from unset")
	}
}

func TestFolderRehydrate(t *testing.T) {
	p := Policy{Visibility: groups("dev"), Publishers: groups("dev"), Review: ReviewNone}
	f := RehydrateFolder(FolderState{ID: "f", Slug: "new", Name: "n", Description: "d", Status: FolderArchived, Policy: &p, Revision: 3, CreatedAt: t0, UpdatedAt: t0})
	if f.LoadedRevision() != 3 {
		t.Fatalf("loaded revision = %d", f.LoadedRevision())
	}
	if _, err := f.Edit("other", "d", t0); err != nil || f.LoadedRevision() != 3 {
		t.Fatalf("an edit moved the loaded revision: %v", err)
	}
	st := f.State()
	if st.Revision != 3 || !f.HasOwnPolicy() || st.Status != FolderArchived || st.Policy == nil || !st.Policy.Visibility.Equal(p.Visibility) {
		t.Fatalf("state: %+v", st)
	}
	st.Policy.Visibility.Groups[0] = "mutated"
	if f.Policy().Visibility.Groups[0] != "dev" {
		t.Fatal("State must copy the policy")
	}
}

// TestNULIsRefusedInStoredFolderText: Postgres text and jsonb cannot hold a NUL character.
func TestNULIsRefusedInStoredFolderText(t *testing.T) {
	for _, p := range []NewFolderParams{
		{ID: "f", Slug: "ok", Name: "a\x00", Description: "d", Now: t0},
		{ID: "f", Slug: "ok", Name: "n", Description: "\x00", Now: t0},
	} {
		if _, err := NewFolder(p); code(t, err) != CodeInvalidFolder {
			t.Fatalf("%q/%q: %v", p.Name, p.Description, err)
		}
	}
	p := DefaultPolicy()
	p.Visibility = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev", "x\x00"}}
	if _, err := ParsePolicy(p); code(t, err) != "invalid_access" {
		t.Fatalf("policy group: %v", err)
	}
	if _, err := ParseBaseline(Baseline{ArtifactID: "a", Access: p.Visibility, Mode: BaselineDefault}); code(t, err) != "invalid_access" {
		t.Fatalf("baseline group: %v", err)
	}
}
