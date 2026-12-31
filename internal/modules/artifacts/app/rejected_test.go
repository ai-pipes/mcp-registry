package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

const rejectNote = "say what it needs"

// at sets the clock n minutes after t0.
func (e *env) at(n int) { e.deps.Clock = kernel.FixedClock{T: t0.Add(time.Duration(n) * time.Minute)} }

// rejectedEnv is pendingEnv after a reviewer rejected the author's version with a note.
func rejectedEnv(t *testing.T) (*env, app.VersionView) {
	t.Helper()
	e, v := pendingEnv(t)
	e.people.names = map[string]string{"author": "Ann", "rev": "Rob"}
	e.at(5)
	reject(t, e, reviewer, "alpha", v.ID)
	return e, v
}

func reject(t *testing.T, e *env, p app.Principal, slug, id string) {
	t.Helper()
	if _, err := app.RejectVersion(context.Background(), e.deps, app.ReviewCommand{
		Principal: p, Kind: domain.KindSkill, Slug: slug, VersionID: id, Note: str(rejectNote),
	}); err != nil {
		t.Fatal(err)
	}
}

func rejectedOf(t *testing.T, e *env, p app.Principal, slug string) *app.RejectedView {
	t.Helper()
	v, err := app.GetArtifact(context.Background(), e.deps, p, domain.KindSkill, slug)
	if err != nil {
		t.Fatal(err)
	}
	return v.Rejected
}

func TestTheAuthorReadsTheRejectedVersion(t *testing.T) {
	e, v := rejectedEnv(t)
	got := rejectedOf(t, e, author, "alpha")
	if got == nil {
		t.Fatal("the author is not shown the rejected version")
	}
	if got.ID != v.ID || got.State != domain.StateRejected || got.BaseVersion != 1 || len(got.Files) != 1 ||
		got.ReviewNote == nil || *got.ReviewNote != rejectNote || !got.RejectedAt.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("rejected = %+v", got)
	}
	if got.ReviewerName == nil || *got.ReviewerName != "Rob" || got.AuthorName == nil || *got.AuthorName != "Ann" {
		t.Fatalf("names: reviewer %v, author %v", got.ReviewerName, got.AuthorName)
	}

	delete(e.people.names, "rev")
	if got = rejectedOf(t, e, author, "alpha"); got == nil || got.ReviewerName != nil {
		t.Fatalf("a reviewer identity does not know: %+v", got)
	}
}

// Neither an administrator nor the reviewer who rejected it is shown another person's version.
func TestOnlyTheAuthorReadsTheRejectedVersion(t *testing.T) {
	e, _ := rejectedEnv(t)
	for _, p := range []app.Principal{admin, reviewer, member, {Role: author.Role}} {
		if got := rejectedOf(t, e, p, "alpha"); got != nil {
			t.Errorf("%q is shown %+v", p.UserID, got)
		}
	}
}

func TestARejectedVersionGoesWhenItIsAnswered(t *testing.T) {
	t.Run("the author sent another", func(t *testing.T) {
		e, _ := rejectedEnv(t)
		e.at(6)
		v := diffSubmit(t, e, author, 1, skillFiles("alpha", "v3"))
		if got := rejectedOf(t, e, author, "alpha"); got != nil {
			t.Fatalf("still shown: %+v", got)
		}
		// withdrawing one's own version is no rejection
		e.at(7)
		reject(t, e, author, "alpha", v.ID)
		if got := rejectedOf(t, e, author, "alpha"); got != nil {
			t.Fatalf("a withdrawal is shown: %+v", got)
		}
	})
	t.Run("another version was published", func(t *testing.T) {
		e, _ := rejectedEnv(t)
		e.at(6)
		v := diffSubmit(t, e, member, 1, skillFiles("alpha", "other"))
		if rejectedOf(t, e, author, "alpha") == nil {
			t.Fatal("gone while another version only waits")
		}
		if _, err := app.ApproveVersion(context.Background(), e.deps, app.ReviewCommand{
			Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID,
		}); err != nil {
			t.Fatal(err)
		}
		if got := rejectedOf(t, e, author, "alpha"); got != nil {
			t.Fatalf("still shown: %+v", got)
		}
	})
}

// An artifact whose only version was rejected exists for its author, who reads the version there.
func TestTheRejectedVersionOfAnArtifactNeverPublished(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", reviewPolicy())
	v := create(t, e, author, "general", "draft")
	reject(t, e, reviewer, "draft", v.ID)
	if got := rejectedOf(t, e, author, "draft"); got == nil || got.ID != v.ID {
		t.Fatalf("rejected = %+v", got)
	}
	diff := func(p app.Principal) ([]app.FileDiff, error) {
		return app.DiffVersions(context.Background(), e.deps, app.DiffQuery{Principal: p, Kind: domain.KindSkill, Slug: "draft", RejectedID: v.ID})
	}
	if got, err := diff(author); err != nil || len(got) != 1 || got[0].Status != app.DiffAdded {
		t.Fatalf("diff = %+v, %v", got, err)
	}
	_, err := diff(member)
	wantNotFoundLikeMissing(t, err, "draft")
}

func TestDiffToTheRejectedVersion(t *testing.T) {
	e, v := rejectedEnv(t)
	diff := func(p app.Principal, from int, id string) ([]app.FileDiff, error) {
		return app.DiffVersions(context.Background(), e.deps, app.DiffQuery{
			Principal: p, Kind: domain.KindSkill, Slug: "alpha", From: from, RejectedID: id,
		})
	}
	got, err := diff(author, 0, v.ID)
	if err != nil || len(got) != 1 || got[0].Status != app.DiffAdded || !strings.Contains(*got[0].Patch, "+v2") {
		t.Fatalf("the text = %+v, %v", got, err)
	}
	if got, err = diff(author, 1, v.ID); err != nil || len(got) != 1 || got[0].Status != app.DiffModified {
		t.Fatalf("against version 1 = %+v, %v", got, err)
	}

	e.at(6)
	waiting := diffSubmit(t, e, member, 1, skillFiles("alpha", "other"))
	// what the author gets while nothing was ever rejected
	none, w := pendingEnv(t)
	_, missing := app.DiffVersions(context.Background(), none.deps, app.DiffQuery{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", RejectedID: w.ID,
	})
	if code(t, missing) != domain.CodeNotFound {
		t.Fatalf("nothing rejected: %v", missing)
	}
	for name, tc := range map[string]struct {
		p  app.Principal
		id string
	}{
		"an id of no version":         {author, "nope"},
		"the published version":       {author, "v-alpha"},
		"another's waiting version":   {author, waiting.ID},
		"one's own waiting version":   {member, waiting.ID},
		"the administrator":           {admin, v.ID},
		"the reviewer who decided it": {reviewer, v.ID},
		"a member":                    {member, v.ID},
		"nobody signed in by id":      {app.Principal{Role: author.Role}, v.ID},
	} {
		if _, err := diff(tc.p, 0, tc.id); err == nil || code(t, err) != domain.CodeNotFound || err.Error() != missing.Error() {
			t.Errorf("%s: %v, want %v", name, err, missing)
		}
	}
}

func TestNoListingCarriesTheRejectedVersion(t *testing.T) {
	e, _ := rejectedEnv(t)
	e.at(6)
	diffSubmit(t, e, member, 1, skillFiles("alpha", "other"))
	self := author
	self.Groups = reviewer.Groups // an author who also reviews
	e.artifacts.rejectedCalls = 0
	items, err := app.PendingReviews(context.Background(), e.deps, self)
	if err != nil || len(items) != 1 || items[0].Artifact.Rejected != nil {
		t.Fatalf("reviews = %+v, %v", items, err)
	}
	e.search.ids = []string{"a-alpha"}
	found, err := app.SearchArtifacts(context.Background(), e.deps, app.SearchQuery{Principal: self, Kind: domain.KindSkill, Query: "alpha", Limit: 5})
	if err != nil || len(found.Hits) != 1 || found.Hits[0].Artifact.Rejected != nil {
		t.Fatalf("search = %+v, %v", found, err)
	}
	if e.artifacts.rejectedCalls != 0 {
		t.Fatalf("%d lookups", e.artifacts.rejectedCalls)
	}
}

func TestRejectedLookupFailure(t *testing.T) {
	e, v := rejectedEnv(t)
	boom := errors.New("boom")
	e.artifacts.rejectedErr = boom
	if _, err := app.GetArtifact(context.Background(), e.deps, author, domain.KindSkill, "alpha"); !errors.Is(err, boom) {
		t.Fatalf("get: %v", err)
	}
	if _, err := app.DiffVersions(context.Background(), e.deps, app.DiffQuery{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", RejectedID: v.ID,
	}); !errors.Is(err, boom) {
		t.Fatalf("diff: %v", err)
	}
}
