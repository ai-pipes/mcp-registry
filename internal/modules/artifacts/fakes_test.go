package artifacts_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func jsonRoundTrip(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func mustManifest(t *testing.T) domain.Manifest {
	t.Helper()
	m, err := domain.NewManifest([]domain.ManifestEntry{{Path: "SKILL.md", SHA256: "h", Size: 1}}, "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The smallest fakes the delegation test needs; the use cases themselves are tested in app.
type hasher struct{}

func (hasher) SHA256(b []byte) string { return fmt.Sprintf("h%d-%s", len(b), b) }

type decoder struct{}

func (decoder) Decode(string) (map[string]any, error) {
	return map[string]any{"name": "alpha", "description": "d"}, nil
}

type ids struct{ n int }

func (i *ids) New() string { i.n++; return fmt.Sprintf("id-%d", i.n) }

type blobs map[string][]byte

func (b blobs) Get(_ context.Context, h string) ([]byte, error) { return b[h], nil }

type repo struct {
	byID     map[string]*domain.Artifact
	versions map[string][]domain.Version
	blobs    blobs
}

func (r *repo) FindBySlug(_ context.Context, k domain.Kind, slug string) (*domain.Artifact, error) {
	for _, a := range r.byID {
		if a.Kind() == k && a.Slug() == slug {
			return domain.RehydrateArtifact(a.State()), nil
		}
	}
	return nil, nil
}

func (r *repo) FindByID(_ context.Context, id string) (*domain.Artifact, error) {
	if a := r.byID[id]; a != nil {
		return domain.RehydrateArtifact(a.State()), nil
	}
	return nil, nil
}

func (r *repo) ListInFolder(_ context.Context, folderID string) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range r.byID {
		if a.FolderID() == folderID {
			out = append(out, domain.RehydrateArtifact(a.State()))
		}
	}
	return out, nil
}

func (r *repo) ListByKind(_ context.Context, k domain.Kind) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range r.byID {
		if a.Kind() == k {
			out = append(out, domain.RehydrateArtifact(a.State()))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug() < out[j].Slug() })
	return out, nil
}

func (r *repo) ListPage(_ context.Context, q app.ListPageQuery) ([]app.ListedArtifact, error) {
	var out []app.ListedArtifact
	for _, a := range r.byID {
		if a.Kind() == q.Kind && slices.Contains(q.FolderIDs, a.FolderID()) {
			out = append(out, app.ListedArtifact{Slug: a.Slug(), FolderID: a.FolderID(), Status: a.Status(), Version: a.CurrentNumber()})
		}
	}
	return out, nil
}

func (r *repo) ListByIDs(_ context.Context, ids []string) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range r.byID {
		if slices.Contains(ids, a.ID()) {
			out = append(out, domain.RehydrateArtifact(a.State()))
		}
	}
	return out, nil
}

func (r *repo) ListActivePublished(_ context.Context, k domain.Kind, folderIDs, ids []string) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range r.byID {
		if a.Kind() == k && a.Status() == domain.StatusActive && a.Current() != nil &&
			(slices.Contains(folderIDs, a.FolderID()) || slices.Contains(ids, a.ID())) {
			out = append(out, domain.RehydrateArtifact(a.State()))
		}
	}
	return out, nil
}

func (r *repo) CountPublished(context.Context) (map[string]map[domain.Kind]artifacts.FolderCounts, error) {
	out := map[string]map[domain.Kind]artifacts.FolderCounts{}
	for _, a := range r.byID {
		if a.Current() == nil {
			continue
		}
		if out[a.FolderID()] == nil {
			out[a.FolderID()] = map[domain.Kind]artifacts.FolderCounts{}
		}
		c := out[a.FolderID()][a.Kind()]
		if a.Status() == domain.StatusArchived {
			c.Archived++
		} else {
			c.Active++
		}
		out[a.FolderID()][a.Kind()] = c
	}
	return out, nil
}

func (r *repo) ListPending(context.Context) ([]*domain.Artifact, error) { return nil, nil }

func (r *repo) AuthoredAmong(context.Context, []string, string) (map[string]bool, error) {
	return map[string]bool{}, nil
}

func (r *repo) LastRejected(context.Context, string, string) (*domain.Version, error) {
	return nil, nil
}

func (r *repo) FindVersion(_ context.Context, id string, n int) (*domain.Version, error) {
	for _, v := range r.versions[id] {
		if v.Number == n {
			return &v, nil
		}
	}
	return nil, nil
}

func (r *repo) History(_ context.Context, id string) ([]domain.Version, error) {
	return r.versions[id], nil
}

func (r *repo) store(a *domain.Artifact, b map[string][]byte) {
	st := a.State()
	st.Revision = a.LoadedRevision() + 1
	r.byID[a.ID()] = domain.RehydrateArtifact(st)
	if cur := a.Current(); cur != nil && len(r.versions[a.ID()]) < cur.Number {
		r.versions[a.ID()] = append(r.versions[a.ID()], *cur)
	}
	for h, c := range b {
		r.blobs[h] = c
	}
}

func (r *repo) Create(_ context.Context, a *domain.Artifact, b map[string][]byte, _ kernel.Effects) error {
	r.store(a, b)
	return nil
}

func (r *repo) Save(_ context.Context, a *domain.Artifact, b map[string][]byte, _ kernel.Effects) error {
	if stored := r.byID[a.ID()]; stored == nil || stored.LoadedRevision() != a.LoadedRevision() {
		return kernel.NewDomainError(domain.CodeVersionConflict, "stale")
	}
	r.store(a, b)
	return nil
}

func (r *repo) Move(ctx context.Context, a *domain.Artifact, _ []app.FolderRevision, eff kernel.Effects) error {
	return r.Save(ctx, a, nil, eff)
}

// folders keeps folders by id and hands out fresh copies, as a database would.
type folders struct{ byID map[string]*domain.Folder }

func folderCopy(f *domain.Folder) *domain.Folder {
	if f == nil {
		return nil
	}
	return domain.RehydrateFolder(f.State())
}

func (f folders) store(x *domain.Folder) {
	st := x.State()
	st.Revision = x.LoadedRevision() + 1
	f.byID[x.ID()] = domain.RehydrateFolder(st)
}

func (f folders) FindBySlug(_ context.Context, slug string) (*domain.Folder, error) {
	for _, x := range f.byID {
		if x.Slug() == slug {
			return folderCopy(x), nil
		}
	}
	return nil, nil
}

func (f folders) FindByID(_ context.Context, id string) (*domain.Folder, error) {
	return folderCopy(f.byID[id]), nil
}

func (f folders) List(context.Context) ([]*domain.Folder, error) {
	out := make([]*domain.Folder, 0, len(f.byID))
	for _, x := range f.byID {
		out = append(out, folderCopy(x))
	}
	return out, nil
}

func (f folders) Create(_ context.Context, x *domain.Folder, _ kernel.Effects) error {
	f.store(x)
	return nil
}

func (f folders) Save(_ context.Context, x *domain.Folder, _ kernel.Effects) error {
	f.store(x)
	return nil
}

func (f folders) ArchiveWithContents(_ context.Context, x *domain.Folder, _ []*domain.Artifact, _ kernel.Effects) error {
	f.store(x)
	return nil
}

// skillSets keeps baselines, subscriptions and hidden defaults in memory, handing out copies.
type skillSets struct {
	baselines map[string]domain.Baseline
	subs      map[string][]domain.Subscription
	hidden    map[string]map[string]bool
}

// cloneBaseline copies the slices of the access, so a caller never shares them with the store.
func cloneBaseline(b domain.Baseline) domain.Baseline {
	b.Access.Groups = slices.Clone(b.Access.Groups)
	b.Access.Users = slices.Clone(b.Access.Users)
	return b
}

func (s *skillSets) Baselines(context.Context) ([]domain.Baseline, error) {
	out := make([]domain.Baseline, 0, len(s.baselines))
	for _, b := range s.baselines {
		out = append(out, cloneBaseline(b))
	}
	return out, nil
}

func (s *skillSets) PutBaseline(_ context.Context, b domain.Baseline, _ []kernel.AuditEntry) error {
	s.baselines[b.ArtifactID] = cloneBaseline(b)
	return nil
}

func (s *skillSets) RemoveBaseline(_ context.Context, id string, _ []kernel.AuditEntry) error {
	delete(s.baselines, id)
	return nil
}

func (s *skillSets) Subscriptions(_ context.Context, u string) ([]domain.Subscription, error) {
	return append([]domain.Subscription(nil), s.subs[u]...), nil
}

func (s *skillSets) Subscribe(_ context.Context, u string, x domain.Subscription) error {
	s.subs[u] = append(s.subs[u], x)
	return nil
}

func (s *skillSets) Unsubscribe(_ context.Context, u string, x domain.Subscription) error {
	var keep []domain.Subscription
	for _, y := range s.subs[u] {
		if y != x {
			keep = append(keep, y)
		}
	}
	s.subs[u] = keep
	return nil
}

func (s *skillSets) Hidden(_ context.Context, u string) (map[string]bool, error) {
	out := map[string]bool{}
	for k, v := range s.hidden[u] {
		out[k] = v
	}
	return out, nil
}

func (s *skillSets) SetHidden(_ context.Context, u, id string, hidden bool) error {
	if s.hidden[u] == nil {
		s.hidden[u] = map[string]bool{}
	}
	s.hidden[u][id] = hidden
	return nil
}

// people knows nobody: every named person is unknown, every author nameless.
type people struct{}

func (people) Existing(context.Context, []string) ([]string, error) { return []string{}, nil }
func (people) Names(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (people) Subjects(context.Context, artifacts.Principal, []string) (map[string]artifacts.AccessSubject, error) {
	return map[string]artifacts.AccessSubject{}, nil
}

// search answers every id it holds, with score 1, whatever the query (artifacts.ArtifactSearch).
type search struct{ ids []string }

var _ artifacts.ArtifactSearch = (*search)(nil)

func (s *search) Search(context.Context, string, int, []string, []string) ([]artifacts.SearchHit, error) {
	out := []artifacts.SearchHit{}
	for _, id := range s.ids {
		out = append(out, artifacts.SearchHit{ID: id, Score: 1})
	}
	return out, nil
}

func newDeps(t *testing.T) artifacts.Deps {
	t.Helper()
	f, err := domain.NewFolder(domain.NewFolderParams{ID: "f", Slug: "general", Name: "General", Description: "g", Now: t0})
	if err != nil {
		t.Fatal(err)
	}
	b := blobs{}
	r := &repo{byID: map[string]*domain.Artifact{}, versions: map[string][]domain.Version{}, blobs: b}
	return artifacts.Deps{
		Artifacts: r, Folders: folders{byID: map[string]*domain.Folder{f.ID(): f}}, Blobs: b,
		SkillSets: &skillSets{baselines: map[string]domain.Baseline{}, subs: map[string][]domain.Subscription{}, hidden: map[string]map[string]bool{}}, Hasher: hasher{}, Decoder: decoder{},
		IDs: &ids{}, Clock: kernel.FixedClock{T: t0}, People: people{}, Search: &search{},
	}
}
