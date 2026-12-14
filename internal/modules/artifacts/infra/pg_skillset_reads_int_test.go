//go:build integration

package infra

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// skillSetCatalog is a catalog with one of every case a skill set read must tell apart, plus many
// unrelated skills in a folder nobody asks for.
type skillSetCatalog struct {
	inTeam, pendingInTeam, archivedInTeam, agentInTeam, picked, inOther string
	unrelated                                                           []string
}

func artifactUUID(n int) string { return fmt.Sprintf("61000000-0000-4000-8000-%012d", n) }

func seedSkillSetCatalog(t *testing.T, r Repos) skillSetCatalog {
	t.Helper()
	ctx := context.Background()
	createFolder(t, r, newFolder(t, folderID1, "team"))
	createFolder(t, r, newFolder(t, folderID2, "crowd"))
	createFolder(t, r, newFolder(t, folderID3, "other"))
	c := skillSetCatalog{
		inTeam: artifactUUID(1), pendingInTeam: artifactUUID(2), archivedInTeam: artifactUUID(3),
		agentInTeam: artifactUUID(4), picked: artifactUUID(5), inOther: artifactUUID(6),
	}
	skill := func(id, slug, folder string, review bool) *domain.Artifact {
		a, blobs := newSkillIn(t, id, slug, folder, skillFiles(slug, "b"), review)
		createArtifact(t, r, a, blobs)
		return loadArtifact(t, r, id)
	}
	skill(c.inTeam, "in-team", folderID1, false)
	skill(c.pendingInTeam, "pending-in-team", folderID1, true)
	archived := skill(c.archivedInTeam, "archived-in-team", folderID1, false)
	archived.Archive(t1)
	mustOK(t, r.Artifacts.Save(ctx, archived, nil, kernel.Effects{Events: archived.PullEvents()}))
	content, blobs := buildContent(t, domain.KindSubagent, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte("---\nname: helper\ndescription: d\n---\n")}})
	agent, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: c.agentInTeam, VersionID: versionID(nextVersion()), Kind: domain.KindSubagent, Slug: "helper", FolderID: folderID1, Content: content, Now: t0,
	})
	mustOK(t, err)
	createArtifact(t, r, agent, blobs)
	skill(c.picked, "picked", folderID2, false)
	skill(c.inOther, "in-other", folderID3, false)
	for i := range 60 {
		id := artifactUUID(100 + i)
		skill(id, fmt.Sprintf("crowd-%03d", i), folderID2, false)
		c.unrelated = append(c.unrelated, id)
	}
	return c
}

func artifactIDs(list []*domain.Artifact) []string {
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, a.ID())
	}
	slices.Sort(out)
	return out
}

// TestListActivePublishedReadsOnlyTheSkillSetSources: the candidates of a skill set are the active
// skills with a published version in the folders asked for or with the ids asked for; nothing else
// of the catalog (the 60 skills of the crowd folder, another folder, a subagent, a pending-only or
// an archived skill) is loaded.
func TestListActivePublishedReadsOnlyTheSkillSetSources(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	c := seedSkillSetCatalog(t, r)

	got, err := r.Artifacts.ListActivePublished(ctx, domain.KindSkill, []string{folderID1}, []string{c.picked, c.archivedInTeam, c.pendingInTeam, c.agentInTeam, "not-a-uuid", artifactUUID(999)})
	mustOK(t, err)
	if ids := artifactIDs(got); !slices.Equal(ids, []string{c.inTeam, c.picked}) {
		t.Fatalf("candidates = %v, want %v", ids, []string{c.inTeam, c.picked})
	}
	for _, a := range got {
		if a.Current() == nil || len(a.Current().Manifest.Entries()) != 1 {
			t.Fatalf("%s is not a whole aggregate: %+v", a.Slug(), a.State())
		}
		if want := loadArtifact(t, r, a.ID()); !reflect.DeepEqual(a.State(), want.State()) {
			t.Fatalf("%s = %+v\nwant %+v", a.Slug(), a.State(), want.State())
		}
	}

	got, err = r.Artifacts.ListActivePublished(ctx, domain.KindSubagent, []string{folderID1}, nil)
	mustOK(t, err)
	if ids := artifactIDs(got); !slices.Equal(ids, []string{c.agentInTeam}) {
		t.Fatalf("subagents = %v", ids)
	}
	for name, args := range map[string][2][]string{
		"nothing": {nil, nil}, "non-uuids only": {{"x"}, {"y"}}, "unknown": {{folderID3[:35] + "9"}, {artifactUUID(998)}},
	} {
		got, err := r.Artifacts.ListActivePublished(ctx, domain.KindSkill, args[0], args[1])
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("%s = %v, %v; want empty, non-nil", name, artifactIDs(got), err)
		}
	}
}

func TestListByIDsLoadsTheNamedArtifactsInAnyState(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	c := seedSkillSetCatalog(t, r)

	got, err := r.Artifacts.ListByIDs(ctx, []string{c.pendingInTeam, c.archivedInTeam, c.agentInTeam, "not-a-uuid", artifactUUID(999)})
	mustOK(t, err)
	want := []string{c.pendingInTeam, c.archivedInTeam, c.agentInTeam}
	slices.Sort(want)
	if ids := artifactIDs(got); !slices.Equal(ids, want) {
		t.Fatalf("ListByIDs = %v, want %v", ids, want)
	}
	for _, a := range got {
		if want := loadArtifact(t, r, a.ID()); !reflect.DeepEqual(a.State(), want.State()) {
			t.Fatalf("%s = %+v\nwant %+v", a.Slug(), a.State(), want.State())
		}
	}
	if got, err := r.Artifacts.ListByIDs(ctx, []string{"x"}); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("non-uuid = %v, %v", got, err)
	}
}

// TestCountPublishedMatchesTheLoadedAggregates: the database counts what countInto counts over the
// loaded aggregates (a current published version; active and archived apart), per folder and kind.
func TestCountPublishedMatchesTheLoadedAggregates(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	seedSkillSetCatalog(t, r)
	// archived without ever being published: not counted
	never, blobs := newSkillIn(t, artifactUUID(7), "never", folderID3, skillFiles("never", "b"), true)
	createArtifact(t, r, never, blobs)
	stored := loadArtifact(t, r, artifactUUID(7))
	stored.Archive(t1)
	mustOK(t, r.Artifacts.Save(ctx, stored, nil, kernel.Effects{Events: stored.PullEvents()}))

	got, err := r.Artifacts.CountPublished(ctx)
	mustOK(t, err)
	want := map[string]map[domain.Kind]app.FolderCounts{}
	for _, kind := range domain.Kinds() {
		all, err := r.Artifacts.ListByKind(ctx, kind)
		mustOK(t, err)
		for _, a := range all {
			if a.Current() == nil {
				continue
			}
			if want[a.FolderID()] == nil {
				want[a.FolderID()] = map[domain.Kind]app.FolderCounts{}
			}
			n := want[a.FolderID()][kind]
			if a.Status() == domain.StatusArchived {
				n.Archived++
			} else {
				n.Active++
			}
			want[a.FolderID()][kind] = n
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("counts = %+v\nwant %+v", got, want)
	}
	if team := got[folderID1]; team[domain.KindSkill] != (app.FolderCounts{Active: 1, Archived: 1}) || team[domain.KindSubagent] != (app.FolderCounts{Active: 1}) {
		t.Fatalf("team = %+v", team)
	}
	if crowd := got[folderID2][domain.KindSkill]; crowd.Active != 61 {
		t.Fatalf("crowd = %+v", crowd)
	}
}
