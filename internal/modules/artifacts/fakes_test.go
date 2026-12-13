package artifacts_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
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
func (r *repo) ListInFolder(context.Context, string) ([]*domain.Artifact, error) { return nil, nil }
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
func (r *repo) ListPending(context.Context) ([]*domain.Artifact, error) { return nil, nil }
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

type folders struct{ f *domain.Folder }

func (f folders) FindBySlug(_ context.Context, slug string) (*domain.Folder, error) {
	if slug == f.f.Slug() {
		return f.f, nil
	}
	return nil, nil
}
func (f folders) FindByID(context.Context, string) (*domain.Folder, error)   { return f.f, nil }
func (f folders) List(context.Context) ([]*domain.Folder, error)             { return []*domain.Folder{f.f}, nil }
func (folders) Create(context.Context, *domain.Folder, kernel.Effects) error { return nil }
func (folders) Save(context.Context, *domain.Folder, kernel.Effects) error   { return nil }
func (folders) ArchiveWithContents(context.Context, *domain.Folder, []*domain.Artifact, kernel.Effects) error {
	return nil
}

// people knows nobody: every named person is unknown, every author nameless.
type people struct{}

func (people) Existing(context.Context, []string) ([]string, error) { return []string{}, nil }
func (people) Names(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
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
		Artifacts: r, Folders: folders{f}, Blobs: b, Hasher: hasher{}, Decoder: decoder{},
		IDs: &ids{}, Clock: kernel.FixedClock{T: t0}, People: people{},
	}
}
