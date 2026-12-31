//go:build integration

package infra

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

const authorB = "66666666-6666-4666-8666-666666666666"

// story is one skill (version 1 published by authorA) and what happens to it, a minute apart.
type story struct {
	t    *testing.T
	pool *pgxpool.Pool
	r    Repos
	id   string
	now  time.Time
}

func (s *story) next() time.Time { s.now = s.now.Add(time.Minute); return s.now }

func (s *story) save(a *domain.Artifact, blobs map[string][]byte) {
	s.t.Helper()
	mustOK(s.t, s.r.Artifacts.Save(context.Background(), a, blobs, kernel.Effects{Events: a.PullEvents()}))
}

// sendAt submits a version by the author at that time: pending in review, else published.
func (s *story) sendAt(author string, review bool, now time.Time) *domain.Version {
	s.t.Helper()
	a := loadArtifact(s.t, s.r, s.id)
	n := nextVersion()
	c, blobs := buildContent(s.t, domain.KindSkill, skillFiles(a.Slug(), fmt.Sprintf("text %d", n)))
	c.AuthorID = author
	v, err := a.Submit(domain.SubmitParams{VersionID: versionID(n), Content: c, BaseVersion: a.CurrentNumber(), Review: review, Now: now})
	mustOK(s.t, err)
	s.save(a, blobs)
	return v
}

func (s *story) send(author string, review bool) *domain.Version {
	s.t.Helper()
	return s.sendAt(author, review, s.next())
}

func (s *story) reject(v *domain.Version, by string) *domain.Version {
	s.t.Helper()
	note := "say what it needs"
	a := loadArtifact(s.t, s.r, s.id)
	out, err := a.Reject(domain.ReviewParams{VersionID: v.ID, ReviewerID: by, Note: &note, Now: s.next()})
	mustOK(s.t, err)
	s.save(a, nil)
	return out
}

func (s *story) approve(v *domain.Version) {
	s.t.Helper()
	a := loadArtifact(s.t, s.r, s.id)
	_, err := a.Approve(domain.ReviewParams{VersionID: v.ID, ReviewerID: reviewerA, Now: s.next()})
	mustOK(s.t, err)
	s.save(a, nil)
}

func TestLastRejected(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	for i, tc := range []struct {
		name string
		// run answers the version authorA is to read again, or nil
		run func(s *story) *domain.Version
	}{
		{"somebody else rejected it", func(s *story) *domain.Version {
			return s.reject(s.send(authorA, true), reviewerA)
		}},
		{"the author withdrew it", func(s *story) *domain.Version {
			s.reject(s.send(authorA, true), authorA)
			return nil
		}},
		{"the author sent another", func(s *story) *domain.Version {
			s.reject(s.send(authorA, true), reviewerA)
			s.send(authorA, true)
			return nil
		}},
		{"the author sent another at the same time by the clock", func(s *story) *domain.Version {
			v := s.send(authorA, true)
			s.reject(v, reviewerA)
			s.sendAt(authorA, true, v.CreatedAt)
			return nil
		}},
		{"the author sent another and withdrew it", func(s *story) *domain.Version {
			s.reject(s.send(authorA, true), reviewerA)
			s.reject(s.send(authorA, true), authorA)
			return nil
		}},
		{"rejected twice", func(s *story) *domain.Version {
			s.reject(s.send(authorA, true), reviewerA)
			return s.reject(s.send(authorA, true), reviewerA)
		}},
		{"another's version waits", func(s *story) *domain.Version {
			v := s.reject(s.send(authorA, true), reviewerA)
			s.send(authorB, true)
			return v
		}},
		{"another's version replaced the author's next one", func(s *story) *domain.Version {
			v := s.reject(s.send(authorA, true), reviewerA)
			s.send(authorA, true)
			s.send(authorB, true)
			return v
		}},
		{"another's version was rejected too", func(s *story) *domain.Version {
			v := s.reject(s.send(authorA, true), reviewerA)
			s.reject(s.send(authorB, true), reviewerA)
			return v
		}},
		{"another's version was approved after it", func(s *story) *domain.Version {
			s.reject(s.send(authorA, true), reviewerA)
			s.approve(s.send(authorB, true))
			return nil
		}},
		{"another's version was published before it", func(s *story) *domain.Version {
			v := s.send(authorA, true)
			s.send(authorB, false)
			return s.reject(v, reviewerA)
		}},
		{"the time of the rejection is not known", func(s *story) *domain.Version {
			v := s.reject(s.send(authorA, true), reviewerA)
			_, err := s.pool.Exec(ctx, `update artifacts.versions set rejected_at = null where id = $1::uuid`, v.ID)
			mustOK(s.t, err)
			return nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &story{t: t, pool: pool, r: r, id: fmt.Sprintf("60000000-0000-4000-8000-0000000001%02d", i), now: t0}
			a, blobs := newSkill(t, s.id, fmt.Sprintf("demo-%d", i), skillFiles(fmt.Sprintf("demo-%d", i), "one"), false)
			createArtifact(t, r, a, blobs)
			want := tc.run(s)
			asStoredVersion(t, domain.KindSkill, want)
			got, err := r.Artifacts.LastRejected(ctx, s.id, authorA)
			mustOK(t, err)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

// The only version of an artifact, and who is not told of it.
func TestLastRejectedIsTheAuthors(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	a, blobs := newSkill(t, artifactID1, "demo", skillFiles("demo", "one"), true)
	createArtifact(t, r, a, blobs)
	s := &story{t: t, pool: pool, r: r, id: artifactID1, now: t0}
	v := s.reject(a.Pending(), reviewerA)
	if got, err := r.Artifacts.LastRejected(ctx, artifactID1, authorA); err != nil || got == nil || got.ID != v.ID || got.Manifest.Entries()[0].Path != "SKILL.md" {
		t.Fatalf("author: %+v, %v", got, err)
	}
	for name, ids := range map[string][2]string{
		"another person":    {artifactID1, authorB},
		"the reviewer":      {artifactID1, reviewerA},
		"another artifact":  {artifactID2, authorA},
		"no uuid of a user": {artifactID1, "nope"},
		"no uuid of one":    {"nope", authorA},
	} {
		if got, err := r.Artifacts.LastRejected(ctx, ids[0], ids[1]); err != nil || got != nil {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}
