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
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

type noNames struct{}

func (noNames) Existing(_ context.Context, ids []string) ([]string, error) { return ids, nil }
func (noNames) Names(context.Context, []string) (map[string]string, error) { return nil, nil }

// listCase is a state an artifact can be in, as the listing must tell them apart.
var listCases = []string{"published", "archived", "pending", "published-pending", "rejected", "archived-pending"}

// seedListing stores, in each of the folders and for each state, two skills whose slugs interleave
// the folders, and one subagent that shares a skill's slug.
func seedListing(t *testing.T, r Repos, folders []string) []string {
	t.Helper()
	ctx := context.Background()
	var slugs []string
	n := 200
	save := func(a *domain.Artifact, blobs map[string][]byte) {
		mustOK(t, r.Artifacts.Save(ctx, a, blobs, kernel.Effects{Events: a.PullEvents()}))
	}
	// Byte order and a linguistic collation disagree about these: "-" sorts before digits and
	// letters in the first and is ignored by the second.
	for _, prefix := range []string{"ab", "a-c"} {
		for _, state := range listCases {
			for i, folder := range folders {
				n++
				slug := fmt.Sprintf("%s-%s-%d", prefix, state, i)
				slugs = append(slugs, slug)
				review := state == "pending" || state == "rejected" || state == "archived-pending"
				a, blobs := newSkillIn(t, artifactUUID(n), slug, folder, skillFiles(slug, "b"), review)
				createArtifact(t, r, a, blobs)
				a = loadArtifact(t, r, artifactUUID(n))
				switch state {
				case "archived", "archived-pending":
					a.Archive(t1)
					save(a, nil)
				case "published-pending":
					_, blobs := submit(t, a, "two", true)
					save(a, blobs)
				case "rejected":
					_, err := a.Reject(domain.ReviewParams{VersionID: a.Pending().ID, ReviewerID: reviewerA, Now: t1})
					mustOK(t, err)
					save(a, nil)
				}
			}
		}
	}
	content, blobs := buildContent(t, domain.KindSubagent, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte("---\nname: " + slugs[0] + "\ndescription: d\n---\n")}})
	agent, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: artifactUUID(199), VersionID: versionID(nextVersion()), Kind: domain.KindSubagent, Slug: slugs[0], FolderID: folders[0], Content: content, Now: t0,
	})
	mustOK(t, err)
	createArtifact(t, r, agent, blobs)
	slices.Sort(slugs)
	return slugs
}

func (noNames) Subjects(context.Context, app.Principal, []string) (map[string]app.AccessSubject, error) {
	return map[string]app.AccessSubject{}, nil
}

// TestListingIsWhatCanBeRead: for every viewer, folder filter, status and page size, the pages of
// a listing hold exactly the artifacts GetArtifact gives that viewer (its rules run over loaded
// aggregates, the listing's in SQL), as GetArtifact shows them, in byte order, every page but the
// last full. So a page neither leaks a hidden or never-published artifact nor is short for one.
func TestListingIsWhatCanBeRead(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	groups := func(names ...string) kernel.Access { return kernel.Access{Kind: kernel.AccessGroups, Groups: names} }
	everyone := kernel.Access{Kind: kernel.AccessAll}
	folders := []string{GeneralFolderID, folderID1, folderID2}
	for _, f := range []struct {
		id, slug string
		policy   domain.Policy
	}{
		{folderID1, "team", domain.Policy{Visibility: groups("team"), Publishers: everyone, Review: domain.ReviewNone}},
		{folderID2, "reviewed", domain.Policy{Visibility: everyone, Publishers: everyone, Review: domain.ReviewRequired, Reviewers: groups("leads")}},
	} {
		x := newFolder(t, f.id, f.slug)
		_, err := x.SetPolicy(f.policy, t0)
		mustOK(t, err)
		createFolder(t, r, x)
	}
	slugs := seedListing(t, r, folders)
	deps := contentDeps()
	deps.Artifacts, deps.Folders, deps.People = r.Artifacts, r.Folders, noNames{}

	member := identity.RoleMember
	for name, tc := range map[string]struct {
		p    app.Principal
		want int // of the 36 skills, whatever status
	}{
		"admin":              {app.Principal{UserID: adminA, Role: identity.RoleAdmin}, 36},
		"author in no group": {app.Principal{UserID: authorA, Role: member}, 24},
		"author in team":     {app.Principal{UserID: authorA, Role: member, Groups: []string{"team"}}, 36},
		"outsider":           {app.Principal{UserID: adminA, Role: member}, 12},
		"team member":        {app.Principal{UserID: adminA, Role: member, Groups: []string{"team"}}, 18},
		"reviewer":           {app.Principal{UserID: reviewerA, Role: member, Groups: []string{"leads"}}, 16},
		"no user id":         {app.Principal{Role: member}, 12},
		"no uuid":            {app.Principal{UserID: "x", Role: member}, 12},
	} {
		t.Run(name, func(t *testing.T) {
			readable := []app.ArtifactSummary{}
			for _, slug := range slugs {
				v, err := app.GetArtifact(ctx, deps, tc.p, domain.KindSkill, slug)
				if de, ok := kernel.AsDomainError(err); ok && de.Code == domain.CodeNotFound {
					continue
				}
				mustOK(t, err)
				s := app.ArtifactSummary{
					Kind: v.Kind, Slug: v.Slug, FolderSlug: v.FolderSlug, FolderName: v.FolderName, Name: v.Name,
					Description: v.Description, Status: v.Status, HasPending: v.Pending != nil, UpdatedAt: v.UpdatedAt,
				}
				if v.Current != nil {
					s.Version = v.Current.Number
				}
				readable = append(readable, s)
			}
			if len(readable) != tc.want {
				t.Fatalf("%d readable, want %d", len(readable), tc.want)
			}
			for _, folder := range []string{"", "general", "reviewed"} {
				for _, status := range []domain.Status{"", domain.StatusActive, domain.StatusArchived} {
					want := slices.DeleteFunc(slices.Clone(readable), func(s app.ArtifactSummary) bool {
						return folder != "" && s.FolderSlug != folder || status != "" && s.Status != status
					})
					for _, limit := range []int{1, 5, len(want), 500} {
						if limit == 0 {
							continue
						}
						got := []app.ArtifactSummary{}
						for after := ""; ; {
							page, err := app.ListArtifacts(ctx, deps, app.ListQuery{Principal: tc.p, Kind: domain.KindSkill, FolderSlug: folder, Status: status, After: after, Limit: limit})
							mustOK(t, err)
							got = append(got, page.Artifacts...)
							if after = page.Next; after == "" {
								break
							}
							if len(page.Artifacts) != limit {
								t.Fatalf("folder %q status %q limit %d: a page of %d leads on", folder, status, limit, len(page.Artifacts))
							}
						}
						if !reflect.DeepEqual(got, want) {
							t.Fatalf("folder %q status %q limit %d:\n%+v\nwant\n%+v", folder, status, limit, got, want)
						}
					}
				}
			}
		})
	}

	agents, err := app.ListArtifacts(ctx, deps, app.ListQuery{Principal: app.Principal{UserID: adminA, Role: member}, Kind: domain.KindSubagent, Limit: 5})
	mustOK(t, err)
	if len(agents.Artifacts) != 1 || agents.Artifacts[0].Slug != "ab-published-0" || agents.Artifacts[0].Kind != domain.KindSubagent {
		t.Fatalf("subagents = %+v", agents)
	}
	if rows, err := r.Artifacts.ListPage(ctx, app.ListPageQuery{Kind: domain.KindSkill, FolderIDs: []string{"x"}, KnowsAll: true, Limit: 5}); err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("no folder = %v, %v", rows, err)
	}
}
