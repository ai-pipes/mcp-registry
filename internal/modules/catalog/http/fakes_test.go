package http_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
	cathttp "github.com/ai-pipes/mcp-registry/internal/modules/catalog/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// t0 has digits below the millisecond: the API shows them cut (toISOString), not rounded.
var t0 = time.Date(2026, 10, 30, 10, 0, 0, 123_987_654, time.UTC)

// nulErr is what Postgres answers to a text with a NUL byte: a plain error, not a refusal.
func nulErr(parts ...string) error {
	for _, p := range parts {
		if strings.ContainsRune(p, 0) {
			return errors.New("invalid byte sequence for encoding \"UTF8\": 0x00")
		}
	}
	return nil
}

type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { return c.t }

// fakeServers keeps servers like the Postgres repository: Save writes only at the version the
// aggregate was read at.
type fakeServers struct {
	audit *fakeAudit
	mu    sync.Mutex
	rows  map[string]domain.ServerState
	tools *fakeTools
	// failFind makes FindBySlug and List fail with this error.
	failFind error
	// beforeSave runs inside Save before the version check.
	beforeSave func(slug string)
}

func stateOf(s *domain.Server, version int64) domain.ServerState {
	return domain.ServerState{
		Slug: s.Slug(), Version: version, Name: s.Name(), Description: s.Description(), URL: s.URL(), Auth: s.Auth(),
		SealedSecret: domain.SealedSecretOf(s.SealedSecret()), Access: s.Access(), TimeoutMs: s.TimeoutMs(), DailyLimit: s.DailyLimit(), NewTools: s.NewTools(),
		Status: s.Status(), LastSyncAt: s.LastSyncAt(), LastSyncError: s.LastSyncError(), SyncUserID: s.SyncUserID(),
		CreatedAt: s.CreatedAt(), UpdatedAt: s.UpdatedAt(),
	}
}

func (r *fakeServers) FindBySlug(_ context.Context, slug string) (*domain.Server, error) {
	if err := nulErr(slug); err != nil {
		return nil, err
	}
	if r.failFind != nil {
		return nil, r.failFind
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.rows[slug]
	if !ok {
		return nil, nil
	}
	return domain.RehydrateServer(st), nil
}

func (r *fakeServers) List(context.Context) ([]app.ServerListing, error) {
	if r.failFind != nil {
		return nil, r.failFind
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	slugs := make([]string, 0, len(r.rows))
	for slug := range r.rows {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	out := make([]app.ServerListing, 0, len(slugs))
	for _, slug := range slugs {
		out = append(out, app.ServerListing{Server: domain.RehydrateServer(r.rows[slug]), ToolCount: r.tools.visibleCount(slug)})
	}
	return out, nil
}

func (r *fakeServers) Create(_ context.Context, s *domain.Server, eff kernel.Effects) error {
	if err := nulErr(s.Slug(), s.Name(), s.Description(), s.URL()); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, taken := r.rows[s.Slug()]; taken {
		return kernel.NewDomainError(domain.CodeServerExists, `server "`+s.Slug()+`" already exists`)
	}
	r.rows[s.Slug()] = stateOf(s, 0)
	r.audit.add(eff.Audit)
	return nil
}

func (r *fakeServers) Save(_ context.Context, s *domain.Server, eff kernel.Effects) error {
	if err := nulErr(s.Slug()); err != nil {
		return err
	}
	if r.beforeSave != nil {
		r.beforeSave(s.Slug())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, ok := r.rows[s.Slug()]
	if !ok {
		return kernel.NewDomainError(domain.CodeNotFound, `server "`+s.Slug()+`" not found`)
	}
	if stored.Version != s.Version() {
		return kernel.NewDomainError(domain.CodeServerConflict, `server "`+s.Slug()+`" was changed meanwhile; reload it and try again`)
	}
	next := stateOf(s, stored.Version+1)
	next.LastSyncAt, next.LastSyncError, next.SyncUserID = stored.LastSyncAt, stored.LastSyncError, stored.SyncUserID
	if !s.SecretChanged() {
		next.SealedSecret = stored.SealedSecret
	}
	r.rows[s.Slug()] = next
	r.audit.add(eff.Audit)
	return nil
}

func (r *fakeServers) SaveSyncState(_ context.Context, slug string, rec domain.SyncRecord, audit []kernel.AuditEntry) error {
	if err := nulErr(slug); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.rows[slug]
	if !ok {
		return kernel.NewDomainError(domain.CodeNotFound, `server "`+slug+`" not found`)
	}
	s := domain.RehydrateServer(st)
	s.ApplySync(rec)
	st.LastSyncAt, st.LastSyncError, st.SyncUserID = s.LastSyncAt(), s.LastSyncError(), s.SyncUserID()
	r.rows[slug] = st
	r.audit.add(audit)
	return nil
}

func (r *fakeServers) ReplaceSealedSecret(context.Context, string, []byte, []byte) (bool, error) {
	return false, nil
}

func (r *fakeServers) row(slug string) (domain.ServerState, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.rows[slug]
	return st, ok
}

type fakeTools struct {
	audit *fakeAudit
	mu    sync.Mutex
	rows  map[string]domain.ToolState
	// exists says whether a server is stored (ApplySnapshot refuses an unknown one).
	exists func(string) bool
}

func toolKey(server, name string) string { return server + "\x00" + name }

func toolStateOf(t *domain.Tool) domain.ToolState {
	return domain.ToolState{ToolSnapshot: t.Snapshot(), Server: t.Server(), Hidden: t.Hidden(), Access: t.Access(), RemovedAt: t.RemovedAt(), SyncedAt: t.SyncedAt()}
}

func (r *fakeTools) visibleCount(server string) int {
	n := 0
	for _, st := range r.rows {
		if st.Server == server && domain.RehydrateTool(st).Visible() {
			n++
		}
	}
	return n
}

func (r *fakeTools) Find(_ context.Context, server, name string) (*domain.Tool, error) {
	if err := nulErr(server, name); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.rows[toolKey(server, name)]
	if !ok {
		return nil, nil
	}
	return domain.RehydrateTool(st), nil
}

func (r *fakeTools) list(server string) []*domain.Tool {
	var out []*domain.Tool
	for _, st := range r.rows {
		if st.Server == server {
			out = append(out, domain.RehydrateTool(st))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

func (r *fakeTools) ListByServer(_ context.Context, server string) ([]*domain.Tool, error) {
	if err := nulErr(server); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.list(server), nil
}

func (r *fakeTools) Save(_ context.Context, t *domain.Tool, eff kernel.Effects) error {
	if err := nulErr(t.Server(), t.Name()); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.rows[toolKey(t.Server(), t.Name())]; !ok {
		return kernel.NewDomainError(domain.CodeNotFound, `tool "`+t.Ref()+`" not found`)
	}
	r.rows[toolKey(t.Server(), t.Name())] = toolStateOf(t)
	r.audit.add(eff.Audit)
	return nil
}

func (r *fakeTools) ListRules(context.Context) ([]app.ToolRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []app.ToolRule
	for _, key := range slices.Sorted(maps.Keys(r.rows)) {
		if t := domain.RehydrateTool(r.rows[key]); t.Visible() && t.Access() != nil {
			out = append(out, app.ToolRule{Server: t.Server(), Name: t.Name(), Access: *t.Access()})
		}
	}
	return out, nil
}

func (r *fakeTools) EditTools(_ context.Context, server string, names []string, edit func([]*domain.Tool) ([]*domain.Tool, kernel.Effects, error)) error {
	if err := nulErr(append([]string{server}, names...)...); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exists != nil && !r.exists(server) {
		return kernel.NewDomainError(domain.CodeNotFound, `server "`+server+`" not found`)
	}
	tools := make([]*domain.Tool, len(names))
	for i, name := range names {
		st, ok := r.rows[toolKey(server, name)]
		if !ok {
			return kernel.NewDomainError(domain.CodeNotFound, `tool "`+server+"."+name+`" not found`)
		}
		tools[i] = domain.RehydrateTool(st)
	}
	changed, eff, err := edit(tools)
	if err != nil || len(changed) == 0 {
		return err
	}
	for _, t := range changed {
		r.rows[toolKey(server, t.Name())] = toolStateOf(t)
	}
	r.audit.add(eff.Audit)
	return nil
}

func (r *fakeTools) ApplySnapshot(_ context.Context, server string, snaps []domain.ToolSnapshot, now time.Time) (app.SnapshotResult, error) {
	if err := nulErr(server); err != nil {
		return app.SnapshotResult{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exists != nil && !r.exists(server) {
		return app.SnapshotResult{}, kernel.NewDomainError(domain.CodeNotFound, `server "`+server+`" not found`)
	}
	rec := domain.ReconcileTools(server, domain.ShowNewTools, r.list(server), snaps, now)
	for _, t := range rec.Upserts {
		r.rows[toolKey(t.Server(), t.Name())] = toolStateOf(t)
	}
	return app.SnapshotResult{ChangedRefs: rec.ChangedRefs, AddedRefs: rec.AddedRefs, RemovedRefs: rec.RemovedRefs}, nil
}

// fakeBox is reversible so a test can see what was sealed.
type fakeBox struct{}

func (fakeBox) Seal(plain string) ([]byte, error) {
	return []byte("k1:" + base64.StdEncoding.EncodeToString([]byte(plain))), nil
}

func (fakeBox) Open(sealed []byte) (string, error) {
	plain, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(string(sealed), "k1:"))
	return string(plain), err
}

// fakeAudit is the audit table behind the fake repositories: a write adds the records it carries.
type fakeAudit struct {
	mu      sync.Mutex
	entries []kernel.AuditEntry
}

func (a *fakeAudit) add(entries []kernel.AuditEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, entries...)
}

func (a *fakeAudit) actions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []string{}
	for _, e := range a.entries {
		out = append(out, e.Action)
	}
	return out
}

// fakeUpstream answers tools/list with Tools, or fails with Err.
type fakeUpstream struct {
	mu    sync.Mutex
	Tools []kernel.UpstreamTool
	Err   error
	// onList runs at the start of ListTools (to cancel the request while a sync is running).
	onList func()
	calls  int
}

func (u *fakeUpstream) ListTools(ctx context.Context, t kernel.UpstreamTarget) (kernel.UpstreamToolList, error) {
	tools, err := u.listTools(ctx, t)
	return kernel.UpstreamToolList{Tools: tools}, err
}

func (u *fakeUpstream) listTools(ctx context.Context, _ kernel.UpstreamTarget) ([]kernel.UpstreamTool, error) {
	u.mu.Lock()
	u.calls++
	hook := u.onList
	u.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return u.Tools, u.Err
}

func (u *fakeUpstream) CallTool(context.Context, kernel.UpstreamTarget, kernel.UpstreamCall) (kernel.UpstreamCallAnswer, error) {
	return kernel.UpstreamCallAnswer{}, errors.New("not used")
}

func (u *fakeUpstream) TaskRequest(context.Context, kernel.UpstreamTarget, string, json.RawMessage, json.RawMessage) (json.RawMessage, error) {
	return nil, errors.New("not used")
}

// noCredentials never has a personal secret.
type noCredentials struct{}

func (noCredentials) IsActiveAdmin(context.Context, string) (bool, error) { return false, nil }
func (noCredentials) PersonalSecret(context.Context, app.ServerCallTarget, string) (app.PersonalCredential, error) {
	return app.PersonalCredential{Failure: domain.CredentialNeedsConnection}, nil
}

// ---- the session guards, faked: identity's own live in identity and need its application layer ----

type principalKey struct{}

// who is the header that says who is signed in: "admin", "member", "dev-member" (a member in the
// group dev); absent is nobody.
const who = "X-Test-Who"

var people = map[string]identity.Principal{
	"admin":  {UserID: "00000000-0000-4000-8000-000000000001", Name: "Ada", Role: identity.RoleAdmin, Groups: []string{}},
	"member": {UserID: "00000000-0000-4000-8000-000000000002", Name: "Max", Role: identity.RoleMember, Groups: []string{}},
	"dev":    {UserID: "00000000-0000-4000-8000-000000000003", Name: "Dev", Role: identity.RoleMember, Groups: []string{"dev"}},
}

// knownPeople knows the ids of people.
type knownPeople struct{}

func (knownPeople) Existing(_ context.Context, ids []string) ([]string, error) {
	out := []string{}
	for _, id := range ids {
		for _, p := range people {
			if p.UserID == id {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

func (knownPeople) Subject(_ context.Context, _ identity.Principal, id string) (*identity.Principal, error) {
	for _, p := range people {
		if p.UserID == id {
			return &p, nil
		}
	}
	return nil, nil
}

func testGuards() cathttp.Guards {
	return cathttp.Guards{
		Session: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if len(r.Header.Values("Authorization")) > 0 {
					httpx.WriteError(w, "unauthenticated", "tokens do not work on the web API")
					return
				}
				p, ok := people[r.Header.Get(who)]
				if !ok {
					httpx.WriteError(w, "unauthenticated", "sign in required")
					return
				}
				if r.Header.Get("X-Probe") != "" {
					w.Header().Add("X-Guards", "session")
				}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
			})
		},
		Admin: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				p, _ := r.Context().Value(principalKey{}).(identity.Principal)
				if r.Header.Get("X-Probe") != "" {
					// A probe only asks which guards stand in front of a route.
					w.Header().Add("X-Guards", "admin")
					w.WriteHeader(http.StatusNoContent)
					return
				}
				if p.Role != identity.RoleAdmin {
					httpx.WriteError(w, "forbidden", "admin only")
					return
				}
				next.ServeHTTP(w, r)
			})
		},
		Principal: func(r *http.Request) (identity.Principal, bool) {
			p, ok := r.Context().Value(principalKey{}).(identity.Principal)
			return p, ok
		},
	}
}

// env is the route table over in-memory ports.
type env struct {
	t        *testing.T
	h        http.Handler
	deps     app.Deps
	servers  *fakeServers
	tools    *fakeTools
	audit    *fakeAudit
	upstream *fakeUpstream
	logs     *bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	audit := &fakeAudit{}
	tools := &fakeTools{rows: map[string]domain.ToolState{}, audit: audit}
	servers := &fakeServers{rows: map[string]domain.ServerState{}, tools: tools, audit: audit}
	tools.exists = func(slug string) bool { _, ok := servers.row(slug); return ok }
	e := &env{t: t, servers: servers, tools: tools, audit: audit, upstream: &fakeUpstream{}, logs: &bytes.Buffer{}}
	e.deps = app.Deps{
		Servers: servers, Tools: tools, Box: fakeBox{}, Clock: &fixedClock{t: t0},
		Upstream: e.upstream, Credentials: noCredentials{}, MaxResponseBytes: 1 << 20, MaxTools: 2000,
		People: knownPeople{},
	}
	e.rebuild()
	return e
}

func (e *env) rebuild() {
	logger := slog.New(slog.NewJSONHandler(e.logs, nil))
	routes, prefixes := cathttp.RoutesWith(testGuards(), e.deps)
	// In the server this is identity's prefix.
	g := testGuards()
	prefixes = append(prefixes, httpx.Prefix{Path: "/api/users", Middleware: []httpx.Middleware{g.Session, g.Admin}})
	e.h = httpx.Chain(httpx.NewRouter(routes, prefixes, httpx.NotFound()), httpx.RequestID(logger))
}

type reply struct {
	Status int
	Body   string
	Header http.Header
}

func (e *env) do(user, method, path string, body any, headers ...string) reply {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rd)
	if user != "" {
		req.Header.Set(who, user)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	res := rec.Result()
	defer func() { _ = res.Body.Close() }()
	out, _ := io.ReadAll(res.Body)
	return reply{Status: res.StatusCode, Body: string(out), Header: res.Header}
}

func (e *env) admin(method, path string, body any) reply { return e.do("admin", method, path, body) }

// addServer stores a server (and tools) through the use case, as an admin would.
func (e *env) addServer(slug string, secret *string, tools ...string) {
	e.t.Helper()
	_, err := app.CreateServer(context.Background(), e.deps, app.CreateServerCommand{
		Principal: people["admin"],
		Input: app.ServerInput{Slug: slug, Fields: app.ServerFields{
			Name: "Gitea", Description: "Git hosting", URL: "https://mcp.example.com/gitea",
			Auth: domain.AuthMode{Kind: domain.AuthNone}, Access: domain.Access{Kind: domain.AccessAll},
		}},
		Secret: secretFromPtr(secret),
	})
	if err != nil {
		e.t.Fatalf("create %s: %v", slug, err)
	}
	e.applyTools(slug, tools...)
}

func (e *env) applyTools(slug string, names ...string) {
	e.t.Helper()
	snaps := []domain.ToolSnapshot{}
	for _, n := range names {
		snaps = append(snaps, domain.ToolSnapshot{Name: n, Description: "does " + n, InputSchema: []byte(`{"type":"object"}`)})
	}
	if _, err := e.tools.ApplySnapshot(context.Background(), slug, snaps, t0); err != nil {
		e.t.Fatal(err)
	}
}

// errBody is the JSON error body for a code and message.
func errBody(code, message string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]map[string]string{"error": {"code": code, "message": message}})
	return strings.TrimRight(buf.String(), "\n")
}

func wantReply(t *testing.T, got reply, status int, body string) {
	t.Helper()
	if got.Status != status || got.Body != body {
		t.Fatalf("got %d %s\nwant %d %s", got.Status, got.Body, status, body)
	}
}

// validServer is a body that every test starts from.
func validServer(slug string) map[string]any {
	return map[string]any{
		"slug": slug, "name": "Gitea", "description": "Git hosting", "url": "https://mcp.example.com/gitea",
		"auth": map[string]any{"kind": "none"}, "access": map[string]any{"kind": "all"},
	}
}

func ptr[T any](v T) *T { return &v }

// secretFromPtr is the secret a *string stands for: nil is unset.
func secretFromPtr(p *string) kernel.Secret {
	if p == nil {
		return kernel.Secret{}
	}
	return kernel.NewSecret(*p)
}
