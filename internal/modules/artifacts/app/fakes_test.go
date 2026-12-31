package app_test

import (
	"context"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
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

// memBlobs keeps the blobs the repository was given.
type memBlobs struct{ byHash map[string][]byte }

func (m *memBlobs) Get(_ context.Context, hash string) ([]byte, error) { return m.byHash[hash], nil }

// write records one repository write.
type write struct {
	what string
	eff  kernel.Effects
}

type memArtifacts struct {
	byID     map[string]*domain.Artifact
	versions map[string][]domain.Version // published versions per artifact id, by number
	authors  map[string][]string         // authors of every version per artifact id (AuthoredAmong)
	stored   map[string][]domain.Version // every version stored per artifact id, any state (LastRejected)
	blobs    *memBlobs
	folders  *memFolders // Move compares their revisions
	writes   []write
	// beforeWrite, when set, runs once at the start of the next write: a competing write that
	// lands between the use case's load and its write.
	beforeWrite func()
	// findByIDErr, when set, is what FindByID answers (a store failure).
	findByIDErr error
	// authorsErr, when set, is what AuthoredAmong answers.
	authorsErr error
	// rejectedErr, when set, is what LastRejected answers; rejectedCalls counts its calls.
	rejectedErr   error
	rejectedCalls int
	// authoredCalls is the ids each AuthoredAmong call asked about, in call order.
	authoredCalls [][]string
	// pages is the query of each ListPage call; listErr, when set, is what it answers.
	pages   []app.ListPageQuery
	listErr error
	// imports is every Import call that stored an artifact.
	imports []importCall
}

// importCall is one Import the repository accepted.
type importCall struct {
	history   []domain.Version
	createdAt time.Time
	eff       kernel.Effects
}

// runOnce runs and clears the hook (cleared first, so the competing write does not re-enter it).
func runOnce(hook *func()) {
	if h := *hook; h != nil {
		*hook = nil
		h()
	}
}

// record remembers the artifact's current version, the authors of every version it has held
// (current, pending, rejected) and the blobs written with it.
func (m *memArtifacts) record(a *domain.Artifact, blobs map[string][]byte) {
	for _, v := range []*domain.Version{a.Current(), a.Pending(), a.Rejected()} {
		if v != nil && !slices.Contains(m.authors[a.ID()], v.AuthorID) {
			m.authors[a.ID()] = append(m.authors[a.ID()], v.AuthorID)
		}
	}
	for _, v := range []*domain.Version{a.Current(), a.Pending(), a.Rejected()} {
		if v != nil {
			m.stored[a.ID()] = append(slices.DeleteFunc(m.stored[a.ID()], func(s domain.Version) bool { return s.ID == v.ID }), *v)
		}
	}
	// a replaced pending version is deleted
	pending := a.Pending()
	m.stored[a.ID()] = slices.DeleteFunc(m.stored[a.ID()], func(s domain.Version) bool {
		return s.State == domain.StatePending && (pending == nil || s.ID != pending.ID)
	})
	if cur := a.Current(); cur != nil {
		vs := m.versions[a.ID()]
		if len(vs) < cur.Number {
			m.versions[a.ID()] = append(vs, *cur)
		}
	}
	for h, b := range blobs {
		m.blobs.byHash[h] = b
	}
}

// copyOf is what a database gives: a fresh aggregate loaded from the stored state, so a change the
// caller makes is lost unless it is saved (and the compare-and-set sees the loaded revision).
func copyOf(a *domain.Artifact) *domain.Artifact {
	if a == nil {
		return nil
	}
	return domain.RehydrateArtifact(a.State())
}

// written is the stored form of a written artifact: its state at the next revision.
func written(a *domain.Artifact) *domain.Artifact {
	st := a.State()
	st.Revision = a.LoadedRevision() + 1
	return domain.RehydrateArtifact(st)
}

// stale reports whether the stored artifact moved on since a was loaded.
func (m *memArtifacts) stale(a *domain.Artifact) bool {
	stored := m.byID[a.ID()]
	return stored == nil || stored.LoadedRevision() != a.LoadedRevision()
}

func conflict() error { return kernel.NewDomainError(domain.CodeVersionConflict, "stale") }

func copies(in []*domain.Artifact) []*domain.Artifact {
	out := make([]*domain.Artifact, len(in))
	for i, a := range in {
		out[i] = copyOf(a)
	}
	return out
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
			return copyOf(a), nil
		}
	}
	return nil, nil
}

func (m *memArtifacts) FindByID(_ context.Context, id string) (*domain.Artifact, error) {
	if m.findByIDErr != nil {
		return nil, m.findByIDErr
	}
	return copyOf(m.byID[id]), nil
}

func (m *memArtifacts) ListInFolder(_ context.Context, folderID string) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range m.all() {
		if a.FolderID() == folderID {
			out = append(out, a)
		}
	}
	return copies(out), nil
}

func (m *memArtifacts) ListByKind(_ context.Context, k domain.Kind) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range m.all() {
		if a.Kind() == k {
			out = append(out, a)
		}
	}
	return copies(out), nil
}

// ListPage applies the rules of ListPageQuery to the stored aggregates, as the Postgres
// repository's statement does (TestListPageMatchesTheLoadedAggregates compares that one with the
// same rules).
func (m *memArtifacts) ListPage(_ context.Context, q app.ListPageQuery) ([]app.ListedArtifact, error) {
	m.pages = append(m.pages, q)
	if m.listErr != nil {
		return nil, m.listErr
	}
	all := m.all()
	slices.SortFunc(all, func(a, b *domain.Artifact) int { return strings.Compare(a.Slug(), b.Slug()) })
	var out []app.ListedArtifact
	for _, a := range all {
		if len(out) == q.Limit {
			break
		}
		if a.Kind() != q.Kind || a.Slug() <= q.After || !slices.Contains(q.FolderIDs, a.FolderID()) || (q.Status != "" && a.Status() != q.Status) {
			continue
		}
		l := app.ListedArtifact{Slug: a.Slug(), FolderID: a.FolderID(), Status: a.Status(), UpdatedAt: a.State().UpdatedAt}
		if p := a.Pending(); p != nil && (p.AuthorID == q.ViewerID || slices.Contains(q.ReviewFolderIDs, a.FolderID())) {
			l.HasPending, l.Name, l.Description = true, p.Parsed.Name, p.Parsed.Description
		}
		if c := a.Current(); c != nil {
			l.Version, l.Name, l.Description = c.Number, c.Parsed.Name, c.Parsed.Description
		}
		if l.Version == 0 && !l.HasPending && !q.KnowsAll && !slices.Contains(m.authors[a.ID()], q.ViewerID) {
			continue
		}
		out = append(out, l)
	}
	return out, nil
}

func (m *memArtifacts) ListByIDs(_ context.Context, ids []string) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range m.all() {
		if slices.Contains(ids, a.ID()) {
			out = append(out, a)
		}
	}
	return copies(out), nil
}

func (m *memArtifacts) ListActivePublished(_ context.Context, k domain.Kind, folderIDs, ids []string) ([]*domain.Artifact, error) {
	var out []*domain.Artifact
	for _, a := range m.all() {
		if a.Kind() == k && a.Status() == domain.StatusActive && a.Current() != nil &&
			(slices.Contains(folderIDs, a.FolderID()) || slices.Contains(ids, a.ID())) {
			out = append(out, a)
		}
	}
	return copies(out), nil
}

func (m *memArtifacts) CountPublished(context.Context) (map[string]map[domain.Kind]app.FolderCounts, error) {
	out := map[string]map[domain.Kind]app.FolderCounts{}
	for _, a := range m.all() {
		if a.Current() == nil {
			continue
		}
		byKind := out[a.FolderID()]
		if byKind == nil {
			byKind = map[domain.Kind]app.FolderCounts{}
			out[a.FolderID()] = byKind
		}
		c := byKind[a.Kind()]
		if a.Status() == domain.StatusArchived {
			c.Archived++
		} else {
			c.Active++
		}
		byKind[a.Kind()] = c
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
	return copies(out), nil
}

func (m *memArtifacts) FindVersion(_ context.Context, id string, number int) (*domain.Version, error) {
	for _, v := range m.versions[id] {
		if v.Number == number {
			return &v, nil
		}
	}
	return nil, nil
}

func (m *memArtifacts) History(_ context.Context, id string) ([]domain.Version, error) {
	return append([]domain.Version(nil), m.versions[id]...), nil
}

func (m *memArtifacts) AuthoredAmong(_ context.Context, ids []string, userID string) (map[string]bool, error) {
	m.authoredCalls = append(m.authoredCalls, slices.Clone(ids))
	if m.authorsErr != nil {
		return nil, m.authorsErr
	}
	out := map[string]bool{}
	for _, id := range ids {
		if slices.Contains(m.authors[id], userID) {
			out[id] = true
		}
	}
	return out, nil
}

func (m *memArtifacts) LastRejected(_ context.Context, id, userID string) (*domain.Version, error) {
	m.rejectedCalls++
	if m.rejectedErr != nil {
		return nil, m.rejectedErr
	}
	var last *domain.Version
	for _, v := range m.stored[id] {
		if v.AuthorID == userID && (last == nil || v.CreatedAt.After(last.CreatedAt) || v.CreatedAt.Equal(last.CreatedAt) && v.ID > last.ID) {
			last = &v
		}
	}
	if last == nil || last.State != domain.StateRejected || last.RejectedAt == nil || *last.ReviewerID == userID {
		return nil, nil
	}
	for _, v := range m.stored[id] {
		if v.PublishedAt != nil && v.PublishedAt.After(*last.RejectedAt) {
			return nil, nil
		}
	}
	return last, nil
}

func (m *memArtifacts) Create(ctx context.Context, a *domain.Artifact, blobs map[string][]byte, eff kernel.Effects) error {
	if found, _ := m.FindBySlug(ctx, a.Kind(), a.Slug()); found != nil {
		return kernel.NewDomainError(domain.CodeExists, "exists")
	}
	m.byID[a.ID()] = written(a)
	m.record(a, blobs)
	m.writes = append(m.writes, write{"create " + a.Slug(), eff})
	return nil
}

func (m *memArtifacts) Save(_ context.Context, a *domain.Artifact, blobs map[string][]byte, eff kernel.Effects) error {
	runOnce(&m.beforeWrite)
	if m.stale(a) {
		return conflict()
	}
	m.byID[a.ID()] = written(a)
	m.record(a, blobs)
	m.writes = append(m.writes, write{"save " + a.Slug(), eff})
	return nil
}

func (m *memArtifacts) Move(ctx context.Context, a *domain.Artifact, seen []app.FolderRevision, eff kernel.Effects) error {
	runOnce(&m.beforeWrite)
	for _, f := range seen {
		if stored := m.folders.byID[f.ID]; stored == nil || stored.LoadedRevision() != f.Revision {
			return conflict()
		}
	}
	return m.Save(ctx, a, nil, eff)
}

// Import stores an imported artifact with its whole history; a taken id or (kind, slug) is
// exists, as the Postgres repository answers.
func (m *memArtifacts) Import(ctx context.Context, a *domain.Artifact, history []domain.Version, createdAt time.Time, blobs map[string][]byte, eff kernel.Effects) error {
	if found, _ := m.FindBySlug(ctx, a.Kind(), a.Slug()); found != nil || m.byID[a.ID()] != nil {
		return kernel.NewDomainError(domain.CodeExists, "exists")
	}
	m.byID[a.ID()] = written(a)
	m.versions[a.ID()] = slices.Clone(history)
	for _, v := range history {
		if v.AuthorID != "" && !slices.Contains(m.authors[a.ID()], v.AuthorID) {
			m.authors[a.ID()] = append(m.authors[a.ID()], v.AuthorID)
		}
	}
	for h, b := range blobs {
		m.blobs.byHash[h] = b
	}
	m.imports = append(m.imports, importCall{slices.Clone(history), createdAt, eff})
	m.writes = append(m.writes, write{"import " + a.Slug(), eff})
	return nil
}

type memFolders struct {
	byID      map[string]*domain.Folder
	artifacts *memArtifacts // ArchiveWithContents stores the archived artifacts here
	writes    []write
	// beforeWrite: see memArtifacts.beforeWrite.
	beforeWrite func()
}

// folderCopy is a fresh folder loaded from the stored state.
func folderCopy(f *domain.Folder) *domain.Folder {
	if f == nil {
		return nil
	}
	return domain.RehydrateFolder(f.State())
}

// writtenFolder is the stored form of a written folder: its state at the next revision.
func writtenFolder(f *domain.Folder) *domain.Folder {
	st := f.State()
	st.Revision = f.LoadedRevision() + 1
	return domain.RehydrateFolder(st)
}

func (m *memFolders) stale(f *domain.Folder) bool {
	stored := m.byID[f.ID()]
	return stored == nil || stored.LoadedRevision() != f.LoadedRevision()
}

func (m *memFolders) FindBySlug(_ context.Context, slug string) (*domain.Folder, error) {
	for _, f := range m.byID {
		if f.Slug() == slug {
			return folderCopy(f), nil
		}
	}
	return nil, nil
}

func (m *memFolders) FindByID(_ context.Context, id string) (*domain.Folder, error) {
	return folderCopy(m.byID[id]), nil
}

func (m *memFolders) List(context.Context) ([]*domain.Folder, error) {
	var out []*domain.Folder
	for _, f := range m.byID {
		out = append(out, folderCopy(f))
	}
	return out, nil
}

func (m *memFolders) Create(ctx context.Context, f *domain.Folder, eff kernel.Effects) error {
	if found, _ := m.FindBySlug(ctx, f.Slug()); found != nil {
		return kernel.NewDomainError(domain.CodeExists, "exists")
	}
	m.byID[f.ID()] = writtenFolder(f)
	m.writes = append(m.writes, write{"create " + f.Slug(), eff})
	return nil
}

func (m *memFolders) Save(_ context.Context, f *domain.Folder, eff kernel.Effects) error {
	runOnce(&m.beforeWrite)
	if m.stale(f) {
		return conflict()
	}
	m.byID[f.ID()] = writtenFolder(f)
	m.writes = append(m.writes, write{"save " + f.Slug(), eff})
	return nil
}

func (m *memFolders) ArchiveWithContents(_ context.Context, f *domain.Folder, as []*domain.Artifact, eff kernel.Effects) error {
	runOnce(&m.beforeWrite)
	if m.stale(f) {
		return conflict()
	}
	for _, a := range as {
		if m.artifacts.stale(a) {
			return conflict()
		}
	}
	m.byID[f.ID()] = writtenFolder(f)
	for _, a := range as {
		m.artifacts.byID[a.ID()] = written(a)
	}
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

// memPeople is identity's people: id → name. It records every lookup.
type memPeople struct {
	names         map[string]string
	subjects      map[string]app.AccessSubject
	subjectsErr   error
	existingCalls [][]string
	namesCalls    [][]string
}

func (m *memPeople) Existing(_ context.Context, ids []string) ([]string, error) {
	m.existingCalls = append(m.existingCalls, ids)
	out := []string{}
	for _, id := range ids {
		if _, ok := m.names[id]; ok {
			out = append(out, id)
		}
	}
	return out, nil
}

func (m *memPeople) Names(_ context.Context, ids []string) (map[string]string, error) {
	m.namesCalls = append(m.namesCalls, ids)
	out := map[string]string{}
	for _, id := range ids {
		if n, ok := m.names[id]; ok {
			out[id] = n
		}
	}
	return out, nil
}

func (m *memPeople) Subjects(_ context.Context, by app.Principal, ids []string) (map[string]app.AccessSubject, error) {
	if by.Role != identity.RoleAdmin {
		return nil, kernel.NewDomainError(domain.CodeForbidden, "admin only")
	}
	out := map[string]app.AccessSubject{}
	for _, id := range ids {
		if s, ok := m.subjects[id]; ok {
			out[id] = s
		}
	}
	return out, m.subjectsErr
}

// searchCall is one call of the search port.
type searchCall struct {
	query            string
	limit            int
	kinds, folderIDs []string
}

// fakeSearch is the search index: it answers the ids it is given (scores 1, 1/2, 1/3, ...), as a
// stale index would, and records every call.
type fakeSearch struct {
	ids   []string
	err   error
	calls []searchCall
}

func (f *fakeSearch) Search(_ context.Context, query string, limit int, kinds, folderIDs []string) ([]app.SearchHit, error) {
	f.calls = append(f.calls, searchCall{query, limit, kinds, folderIDs})
	if f.err != nil {
		return nil, f.err
	}
	out := make([]app.SearchHit, 0, len(f.ids))
	for i, id := range f.ids {
		out = append(out, app.SearchHit{ID: id, Score: 1 / float64(i+1)})
	}
	return out, nil
}

type env struct {
	deps      app.Deps
	artifacts *memArtifacts
	folders   *memFolders
	sets      *memSkillSets
	people    *memPeople
	search    *fakeSearch
}

func newEnv() *env {
	blobs := &memBlobs{byHash: map[string][]byte{}}
	e := &env{
		artifacts: &memArtifacts{byID: map[string]*domain.Artifact{}, versions: map[string][]domain.Version{}, authors: map[string][]string{}, stored: map[string][]domain.Version{}, blobs: blobs},
		folders:   &memFolders{byID: map[string]*domain.Folder{}},
		sets: &memSkillSets{
			baselines: map[string]domain.Baseline{}, subs: map[string][]domain.Subscription{},
			hidden: map[string]map[string]bool{},
		},
		people: &memPeople{names: map[string]string{}},
		search: &fakeSearch{},
	}
	e.folders.artifacts, e.artifacts.folders = e.artifacts, e.folders
	e.deps = app.Deps{
		Artifacts: e.artifacts, Folders: e.folders, SkillSets: e.sets, Blobs: blobs,
		Hasher: sha{}, Decoder: miniYAML{}, IDs: &seqIDs{}, Clock: kernel.FixedClock{T: t0}, People: e.people,
		Search: e.search, Imports: e.artifacts, Checks: app.NewCheckRuns(),
	}
	return e
}

var (
	admin  = app.Principal{UserID: "admin", Role: identity.RoleAdmin, Via: identity.ViaSession}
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
	content, blobs, err := app.BuildContent(e.deps, spec, []app.FileInput{{Path: "SKILL.md", Bytes: []byte(md)}}, "u", nil)
	if err != nil {
		t.Fatal(err)
	}
	maps.Copy(e.artifacts.blobs.byHash, blobs)
	a, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: "a-" + slug, VersionID: "v-" + slug, Kind: domain.KindSkill, Slug: slug, FolderID: f.ID(), Content: content, Now: t0,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.PullEvents()
	e.artifacts.byID[a.ID()] = a
	e.artifacts.record(a, nil)
	return a
}

// skillFiles is the files of a skill whose body is body.
func skillFiles(slug, body string) []app.FileInput {
	return []app.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: " + slug + "\ndescription: d\n---\n" + body)}}
}

// reviewPolicy requires review by the "rev" group; everybody sees and publishes.
func reviewPolicy() *domain.Policy {
	p := domain.DefaultPolicy()
	p.Review = domain.ReviewRequired
	p.Reviewers = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"rev"}}
	return &p
}

// hiddenPolicy is visible to the "hidden-group" group only (nobody in the test principals).
func hiddenPolicy() *domain.Policy {
	p := domain.DefaultPolicy()
	p.Visibility = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"hidden-group"}}
	return &p
}
