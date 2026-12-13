package app_test

import (
	"context"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

type sha struct{}

// SHA256 is a stand-in digest (depguard keeps crypto out of the core, tests included): equal bytes
// give equal hashes, different bytes (almost surely) different ones.
func (sha) SHA256(b []byte) string {
	h := fnv.New64a()
	_, _ = h.Write(b)
	return fmt.Sprintf("%016x-%d", h.Sum64(), len(b))
}

// miniYAML decodes `key: value` and `key: [a, b]` lines.
type miniYAML struct{}

func (miniYAML) Decode(text string) (map[string]any, error) {
	out := map[string]any{}
	for i, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("line %d", i+1)
		}
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, "[") {
			list := []any{}
			for _, item := range strings.Split(strings.Trim(v, "[]"), ",") {
				if item = strings.TrimSpace(item); item != "" {
					list = append(list, item)
				}
			}
			out[strings.TrimSpace(k)] = list
			continue
		}
		out[strings.TrimSpace(k)] = v
	}
	return out, nil
}

type seqIDs struct{ n int }

func (s *seqIDs) New() string { s.n++; return fmt.Sprintf("id-%d", s.n) }

type nopBlobs struct{}

func (nopBlobs) Get(context.Context, string) ([]byte, error) { return nil, nil }

// write records one repository write.
type write struct {
	what string
	eff  kernel.Effects
}

type memArtifacts struct {
	byID   map[string]*domain.Artifact
	writes []write
}

func (m *memArtifacts) all() []*domain.Artifact {
	out := make([]*domain.Artifact, 0, len(m.byID))
	for _, a := range m.byID {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

func (m *memArtifacts) FindBySlug(_ context.Context, k domain.Kind, slug string) (*domain.Artifact, error) {
	for _, a := range m.all() {
		if a.Kind() == k && a.Slug() == slug {
			return a, nil
		}
	}
	return nil, nil
}

func (m *memArtifacts) FindByID(_ context.Context, id string) (*domain.Artifact, error) {
	return m.byID[id], nil
}

func (m *memArtifacts) ListInFolder(_ context.Context, folderID string) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range m.all() {
		if a.FolderID() == folderID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (m *memArtifacts) ListByKind(_ context.Context, k domain.Kind) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range m.all() {
		if a.Kind() == k {
			out = append(out, a)
		}
	}
	return out, nil
}

func (m *memArtifacts) ListPending(context.Context) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range m.all() {
		if a.Pending() != nil {
			out = append(out, a)
		}
	}
	return out, nil
}

func (m *memArtifacts) FindVersion(context.Context, string, int) (*domain.Version, error) {
	return nil, nil
}

func (m *memArtifacts) History(context.Context, string) ([]domain.Version, error) { return nil, nil }

func (m *memArtifacts) Create(ctx context.Context, a *domain.Artifact, _ map[string][]byte, eff kernel.Effects) error {
	if found, _ := m.FindBySlug(ctx, a.Kind(), a.Slug()); found != nil {
		return kernel.NewDomainError(domain.CodeExists, "exists")
	}
	m.byID[a.ID()] = a
	m.writes = append(m.writes, write{"create " + a.Slug(), eff})
	return nil
}

func (m *memArtifacts) Save(_ context.Context, a *domain.Artifact, _ map[string][]byte, eff kernel.Effects) error {
	stored := m.byID[a.ID()]
	if stored == nil || stored.CurrentNumber() != a.LoadedNumber() || stored.FolderID() != a.LoadedFolderID() {
		return kernel.NewDomainError(domain.CodeVersionConflict, "stale")
	}
	m.byID[a.ID()] = a
	m.writes = append(m.writes, write{"save " + a.Slug(), eff})
	return nil
}

type memFolders struct {
	byID   map[string]*domain.Folder
	writes []write
}

func (m *memFolders) FindBySlug(_ context.Context, slug string) (*domain.Folder, error) {
	for _, f := range m.byID {
		if f.Slug() == slug {
			return f, nil
		}
	}
	return nil, nil
}

func (m *memFolders) FindByID(_ context.Context, id string) (*domain.Folder, error) {
	return m.byID[id], nil
}

func (m *memFolders) List(context.Context) ([]*domain.Folder, error) {
	var out []*domain.Folder
	for _, f := range m.byID {
		out = append(out, f)
	}
	return out, nil
}

func (m *memFolders) Create(ctx context.Context, f *domain.Folder, eff kernel.Effects) error {
	if found, _ := m.FindBySlug(ctx, f.Slug()); found != nil {
		return kernel.NewDomainError(domain.CodeExists, "exists")
	}
	m.byID[f.ID()] = f
	m.writes = append(m.writes, write{"create " + f.Slug(), eff})
	return nil
}

func (m *memFolders) Save(_ context.Context, f *domain.Folder, eff kernel.Effects) error {
	m.byID[f.ID()] = f
	m.writes = append(m.writes, write{"save " + f.Slug(), eff})
	return nil
}

func (m *memFolders) ArchiveWithContents(_ context.Context, f *domain.Folder, as []*domain.Artifact, eff kernel.Effects) error {
	m.byID[f.ID()] = f
	m.writes = append(m.writes, write{fmt.Sprintf("archive %s with %d", f.Slug(), len(as)), eff})
	return nil
}

type memSkillSets struct {
	baselines map[string]domain.Baseline
	subs      map[string][]domain.Subscription
	hidden    map[string]map[string]bool
	audits    []kernel.AuditEntry
}

func (m *memSkillSets) Baselines(context.Context) ([]domain.Baseline, error) {
	var out []domain.Baseline
	for _, b := range m.baselines {
		out = append(out, b)
	}
	return out, nil
}

func (m *memSkillSets) PutBaseline(_ context.Context, b domain.Baseline, audit []kernel.AuditEntry) error {
	m.baselines[b.ArtifactID] = b
	m.audits = append(m.audits, audit...)
	return nil
}

func (m *memSkillSets) RemoveBaseline(_ context.Context, id string, audit []kernel.AuditEntry) error {
	delete(m.baselines, id)
	m.audits = append(m.audits, audit...)
	return nil
}

func (m *memSkillSets) Subscriptions(_ context.Context, u string) ([]domain.Subscription, error) {
	return m.subs[u], nil
}

func (m *memSkillSets) Subscribe(_ context.Context, u string, s domain.Subscription) error {
	m.subs[u] = append(m.subs[u], s)
	return nil
}

func (m *memSkillSets) Unsubscribe(_ context.Context, u string, s domain.Subscription) error {
	var keep []domain.Subscription
	for _, x := range m.subs[u] {
		if x != s {
			keep = append(keep, x)
		}
	}
	m.subs[u] = keep
	return nil
}

func (m *memSkillSets) Hidden(_ context.Context, u string) (map[string]bool, error) {
	return m.hidden[u], nil
}

func (m *memSkillSets) SetHidden(_ context.Context, u, id string, hidden bool) error {
	if m.hidden[u] == nil {
		m.hidden[u] = map[string]bool{}
	}
	m.hidden[u][id] = hidden
	return nil
}

type env struct {
	deps      app.Deps
	artifacts *memArtifacts
	folders   *memFolders
	sets      *memSkillSets
}

func newEnv() *env {
	e := &env{
		artifacts: &memArtifacts{byID: map[string]*domain.Artifact{}},
		folders:   &memFolders{byID: map[string]*domain.Folder{}},
		sets: &memSkillSets{
			baselines: map[string]domain.Baseline{}, subs: map[string][]domain.Subscription{},
			hidden: map[string]map[string]bool{},
		},
	}
	e.deps = app.Deps{
		Artifacts: e.artifacts, Folders: e.folders, SkillSets: e.sets, Blobs: nopBlobs{},
		Hasher: sha{}, Decoder: miniYAML{}, IDs: &seqIDs{}, Clock: kernel.FixedClock{T: t0},
	}
	return e
}

var (
	admin  = app.Principal{UserID: "admin", Role: identity.RoleAdmin}
	member = app.Principal{UserID: "member", Role: identity.RoleMember, Groups: []string{"dev"}}
)

func code(t *testing.T, err error) string {
	t.Helper()
	de, ok := kernel.AsDomainError(err)
	if !ok {
		t.Fatalf("not a domain error: %v", err)
	}
	return de.Code
}

// addFolder stores an active folder; policy nil leaves it on the default.
func (e *env) addFolder(t *testing.T, slug string, policy *domain.Policy) *domain.Folder {
	t.Helper()
	f, err := domain.NewFolder(domain.NewFolderParams{ID: "f-" + slug, Slug: slug, Name: slug, Description: slug, Now: t0})
	if err != nil {
		t.Fatal(err)
	}
	if policy != nil {
		if _, err := f.SetPolicy(*policy, t0); err != nil {
			t.Fatal(err)
		}
		f.PullEvents()
	}
	e.folders.byID[f.ID()] = f
	return f
}

// addSkill stores a published skill in the folder.
func (e *env) addSkill(t *testing.T, slug string, f *domain.Folder) *domain.Artifact {
	t.Helper()
	spec, _ := domain.SpecFor(domain.KindSkill)
	md := "---\nname: " + slug + "\ndescription: d\n---\nbody"
	content, _, err := app.BuildContent(e.deps, spec, []app.FileInput{{Path: "SKILL.md", Bytes: []byte(md)}}, "u", nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: "a-" + slug, VersionID: "v-" + slug, Kind: domain.KindSkill, Slug: slug, FolderID: f.ID(), Content: content, Now: t0,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.PullEvents()
	e.artifacts.byID[a.ID()] = a
	return a
}
