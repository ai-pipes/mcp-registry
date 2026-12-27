package http_test

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// fakeClock is a clock tests move by hand.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

// fakeOIDC answers with Next; a nil Next makes the exchange fail; Unavailable fails both methods.
type fakeOIDC struct {
	Next         *domain.OIDCClaims
	LastExchange *app.OIDCExchangeInput
	Unavailable  bool
}

func (o *fakeOIDC) AuthorizationURL(_ context.Context, in app.OIDCAuthorizationInput) (*url.URL, error) {
	if o.Unavailable {
		return nil, domain.Err(domain.CodeIDPUnavailable, "provider unreachable")
	}
	u, _ := url.Parse("https://id.example/authorize")
	q := u.Query()
	q.Set("state", in.State.Reveal())
	q.Set("nonce", in.Nonce.Reveal())
	q.Set("code_challenge", in.CodeChallenge)
	u.RawQuery = q.Encode()
	return u, nil
}

func (o *fakeOIDC) Exchange(_ context.Context, in app.OIDCExchangeInput) (domain.OIDCClaims, error) {
	o.LastExchange = &in
	if o.Unavailable {
		return domain.OIDCClaims{}, domain.Err(domain.CodeIDPUnavailable, "provider unreachable")
	}
	if o.Next == nil {
		return domain.OIDCClaims{}, fmt.Errorf("exchange failed")
	}
	return *o.Next, nil
}

// fakeLimiter allows everything unless Deny is set; it records every hit.
type fakeLimiter struct {
	Deny       bool
	RetryAfter int
	Hits       []string
}

func (l *fakeLimiter) Hit(_ context.Context, key string) (bool, int, bool, error) {
	l.Hits = append(l.Hits, key)
	return !l.Deny, l.RetryAfter, false, nil
}

type fakeHasher struct{}

func (fakeHasher) Hex(s string) string       { return "h:" + s }
func (fakeHasher) Base64URL(s string) string { return "b:" + s }
func (fakeHasher) Equal(a, b string) bool    { return a == b }

type fakeRandom struct {
	n    int
	Fail error
}

func (r *fakeRandom) Base64URL(nBytes int) (string, error) {
	if r.Fail != nil {
		return "", r.Fail
	}
	r.n++
	return fmt.Sprintf("r%d-%s", r.n, strings.Repeat("x", nBytes)), nil
}

type fakeAudit struct {
	Entries []kernel.AuditEntry
	Fail    error
}

func (a *fakeAudit) Record(_ context.Context, e kernel.AuditEntry) error {
	if a.Fail != nil {
		return a.Fail
	}
	a.Entries = append(a.Entries, e)
	return nil
}

func (a *fakeAudit) Actions(action string) []kernel.AuditEntry {
	var out []kernel.AuditEntry
	for _, e := range a.Entries {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

// store holds the in-memory state behind every fake repository. Insertion order is kept where the
// real stores order (users by creation).
type store struct {
	nextID   int
	users    []*domain.User
	tokens   []*app.TokenRecord
	sessions map[string]*app.SessionRecord
	pending  map[string]app.PendingLogin
	links    map[string]app.LoginLinkRecord
	calls    []string // repository calls that change state, in order
	// audit is the fixture's audit log: every write appends its records to it (commit).
	audit *fakeAudit
}

// commit ends a fake write's transaction: the audit records are written with it, and a failed
// audit write is the write's error (the caller then leaves its change unapplied).
func (s *store) commit(entries []kernel.AuditEntry) error {
	if s.audit == nil || len(entries) == 0 {
		return nil
	}
	if s.audit.Fail != nil {
		return s.audit.Fail
	}
	s.audit.Entries = append(s.audit.Entries, entries...)
	return nil
}

func auditOf[T any](audit app.AuditFor[T], v T) []kernel.AuditEntry {
	if audit == nil {
		return nil
	}
	return audit(v)
}

func newStore() *store {
	return &store{
		sessions: map[string]*app.SessionRecord{},
		pending:  map[string]app.PendingLogin{},
		links:    map[string]app.LoginLinkRecord{},
	}
}

func (s *store) userByID(id string) *domain.User {
	for _, u := range s.users {
		if u.ID == id {
			return u
		}
	}
	return nil
}

type fakeUsers struct{ s *store }

func (r fakeUsers) FindByID(_ context.Context, id string) (*domain.User, error) {
	if u := r.s.userByID(id); u != nil {
		c := *u
		return &c, nil
	}
	return nil, nil
}

func (r fakeUsers) FindByIDs(_ context.Context, ids []string) ([]domain.User, error) {
	out := []domain.User{}
	for _, u := range r.s.users {
		if slices.Contains(ids, u.ID) {
			out = append(out, *u)
		}
	}
	return out, nil
}

func (r fakeUsers) FindBySub(_ context.Context, sub string) (*domain.User, error) {
	for _, u := range r.s.users {
		if u.OIDCSub == sub {
			c := *u
			return &c, nil
		}
	}
	return nil, nil
}

func (r fakeUsers) UpsertFromLogin(_ context.Context, in app.UpsertLogin, audit app.AuditFor[app.UpsertedUser]) (app.UpsertedUser, error) {
	at := in.At
	for _, u := range r.s.users {
		if u.OIDCSub == in.Claims.Sub {
			next := *u
			next.Name, next.Email, next.Role = in.Claims.Name, in.Claims.Email, in.Role
			next.Groups = slices.Clone(in.Claims.Groups)
			next.LastLoginAt = &at
			next.AccessSuspendedAt = nil
			if err := r.s.commit(auditOf(audit, app.UpsertedUser{User: next})); err != nil {
				return app.UpsertedUser{}, err
			}
			*u = next
			return app.UpsertedUser{User: *u}, nil
		}
	}
	u := &domain.User{
		ID: fmt.Sprintf("00000000-0000-4000-8000-1%011d", r.s.nextID+1), OIDCSub: in.Claims.Sub, Name: in.Claims.Name,
		Email: in.Claims.Email, Groups: slices.Clone(in.Claims.Groups), Role: in.Role,
		CreatedAt: at, LastLoginAt: &at,
	}
	if err := r.s.commit(auditOf(audit, app.UpsertedUser{User: *u, Inserted: true})); err != nil {
		return app.UpsertedUser{}, err
	}
	r.s.nextID++
	r.s.users = append(r.s.users, u)
	return app.UpsertedUser{User: *u, Inserted: true}, nil
}

func (r fakeUsers) CountEnabledPeople(context.Context) (int, error) {
	return 0, nil
}

func (r fakeUsers) List(context.Context) ([]domain.User, error) {
	out := make([]domain.User, 0, len(r.s.users))
	for _, u := range r.s.users {
		out = append(out, *u)
	}
	return out, nil
}

func (r fakeUsers) SetDisabled(_ context.Context, id string, disabled, _ bool, audit []kernel.AuditEntry) (bool, error) {
	u := r.s.userByID(id)
	if u == nil {
		return false, nil
	}
	if err := r.s.commit(audit); err != nil {
		return false, err
	}
	u.Disabled = disabled
	r.s.calls = append(r.s.calls, "users.setDisabled")
	return true, nil
}

// Rekey is not used by the HTTP tests.
func (r fakeUsers) Rekey(context.Context, string, string, []kernel.AuditEntry) (bool, error) {
	return false, nil
}

// SetGroups replaces the groups of a service account only, as the store's "where kind = 'service'".
func (r fakeUsers) SetGroups(_ context.Context, id string, groups []string, audit []kernel.AuditEntry) (bool, error) {
	u := r.s.userByID(id)
	if u == nil || u.Kind != domain.KindService {
		return false, nil
	}
	if err := r.s.commit(audit); err != nil {
		return false, err
	}
	u.Groups = slices.Clone(groups)
	return true, nil
}

// DisableTx is the fake of the one transaction: the flag, sessions, links and live tokens.
func (r fakeUsers) DisableTx(ctx context.Context, id, _ string, now time.Time, audit []kernel.AuditEntry) (bool, error) {
	if ok, err := r.SetDisabled(ctx, id, true, false, audit); !ok || err != nil {
		return false, err
	}
	_ = fakeSessions(r).LogoutAll(ctx, id, nil)
	_ = fakeTokens(r).RevokeAllByUser(ctx, id, now)
	return true, nil
}

func (r fakeUsers) TouchLastLogin(_ context.Context, id string, at time.Time, _ bool, audit []kernel.AuditEntry) error {
	if err := r.s.commit(audit); err != nil {
		return err
	}
	if u := r.s.userByID(id); u != nil {
		u.LastLoginAt = &at
		u.AccessSuspendedAt = nil
	}
	return nil
}

func (r fakeUsers) SuspendAccess(_ context.Context, id string, at time.Time, audit []kernel.AuditEntry) (bool, error) {
	u := r.s.userByID(id)
	if u == nil || u.AccessSuspendedAt != nil {
		return false, nil
	}
	if err := r.s.commit(audit); err != nil {
		return false, err
	}
	u.AccessSuspendedAt = &at
	return true, nil
}

// CreateServiceAccount inserts unless the sub is taken.
func (r fakeUsers) CreateServiceAccount(_ context.Context, in app.NewServiceAccount, audit app.AuditFor[domain.User]) (domain.User, bool, error) {
	for _, u := range r.s.users {
		if u.OIDCSub == in.Sub {
			return domain.User{}, false, nil
		}
	}
	u := &domain.User{
		ID: fmt.Sprintf("00000000-0000-4000-8000-1%011d", r.s.nextID+1), OIDCSub: in.Sub, Name: in.Name,
		Groups: slices.Clone(in.Groups), Role: domain.RoleMember, CreatedAt: in.At,
		Kind: domain.KindService, OwnerID: in.OwnerID,
	}
	if err := r.s.commit(auditOf(audit, *u)); err != nil {
		return domain.User{}, false, err
	}
	r.s.nextID++
	r.s.users = append(r.s.users, u)
	return *u, true, nil
}

type fakeTokens struct{ s *store }

func (r fakeTokens) Insert(_ context.Context, t app.NewToken, audit app.AuditFor[app.TokenRecord]) (*app.TokenRecord, error) {
	if u := r.s.userByID(t.UserID); u == nil || u.Disabled {
		return nil, nil // as the store: no token for an unknown or disabled owner
	}
	rec := &app.TokenRecord{
		ID: fmt.Sprintf("00000000-0000-4000-8000-2%011d", r.s.nextID+1), UserID: t.UserID, Name: t.Name, Prefix: t.Prefix,
		Hash: t.Hash, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt,
	}
	if err := r.s.commit(auditOf(audit, *rec)); err != nil {
		return nil, err
	}
	r.s.nextID++
	r.s.tokens = append(r.s.tokens, rec)
	c := *rec
	return &c, nil
}

// Rotate mirrors the store: the owner's live tokens of the new token's name get the domain
// deadline, then the new token is inserted; nothing changes without a live one.
func (r fakeTokens) Rotate(ctx context.Context, in app.RotateTokens, audit app.AuditFor[app.RotatedTokens]) (app.RotatedTokens, error) {
	if u := r.s.userByID(in.New.UserID); u == nil || u.Disabled {
		return app.RotatedTokens{}, nil
	}
	out := app.RotatedTokens{}
	for _, t := range r.s.tokens {
		if t.UserID == in.New.UserID && t.Name == in.New.Name && t.RevokedAt == nil && t.ExpiresAt.After(in.Now) {
			t.ExpiresAt = domain.RotationDeadline(t.ExpiresAt, in.Now, in.Grace)
			out.Replaced++
			if t.ExpiresAt.After(out.OldUntil) {
				out.OldUntil = t.ExpiresAt
			}
		}
	}
	if out.Replaced == 0 {
		return app.RotatedTokens{}, nil
	}
	rec, err := r.Insert(ctx, in.New, nil)
	out.Record = rec
	if err != nil || rec == nil {
		return out, err
	}
	return out, r.s.commit(auditOf(audit, out))
}

func (r fakeTokens) find(match func(*app.TokenRecord) bool) *app.TokenRecord {
	for _, t := range r.s.tokens {
		if match(t) {
			c := *t
			return &c
		}
	}
	return nil
}

func (r fakeTokens) FindByHash(_ context.Context, hash string) (*app.TokenRecord, error) {
	return r.find(func(t *app.TokenRecord) bool { return t.Hash == hash }), nil
}

func (r fakeTokens) FindByID(_ context.Context, id string) (*app.TokenRecord, error) {
	return r.find(func(t *app.TokenRecord) bool { return t.ID == id }), nil
}

func (r fakeTokens) ListByUser(_ context.Context, userID string) ([]app.TokenRecord, error) {
	var out []app.TokenRecord
	for i := len(r.s.tokens) - 1; i >= 0; i-- { // newest first
		if t := r.s.tokens[i]; t.UserID == userID {
			out = append(out, *t)
		}
	}
	return out, nil
}

// ListOfServiceAccounts mirrors the store: enabled service accounts only, expiring at or after since.
func (r fakeTokens) ListOfServiceAccounts(_ context.Context, since time.Time) ([]domain.ServiceToken, error) {
	var out []domain.ServiceToken
	for _, t := range r.s.tokens {
		if u := r.s.userByID(t.UserID); u != nil && u.Kind == domain.KindService && !u.Disabled && !t.ExpiresAt.Before(since) {
			out = append(out, domain.ServiceToken{
				TokenID: t.ID, UserID: u.ID, UserName: u.Name, Name: t.Name,
				CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt, RevokedAt: t.RevokedAt,
			})
		}
	}
	return out, nil
}

func (r fakeTokens) Revoke(_ context.Context, id string, at time.Time, audit []kernel.AuditEntry) error {
	for _, t := range r.s.tokens {
		if t.ID == id && t.RevokedAt == nil {
			if err := r.s.commit(audit); err != nil {
				return err
			}
			t.RevokedAt = &at
		}
	}
	return nil
}

func (r fakeTokens) RevokeAllByUser(_ context.Context, userID string, at time.Time) error {
	r.s.calls = append(r.s.calls, "tokens.revokeAllByUser")
	for _, t := range r.s.tokens {
		if t.UserID == userID && t.RevokedAt == nil {
			t.RevokedAt = &at
		}
	}
	return nil
}

func (r fakeTokens) Touch(_ context.Context, id string, at time.Time) error {
	for _, t := range r.s.tokens {
		if t.ID == id {
			t.LastUsedAt = &at
		}
	}
	return nil
}

type fakeSessions struct{ s *store }

func (r fakeSessions) Insert(_ context.Context, rec app.SessionRecord, audit []kernel.AuditEntry) error {
	if err := r.s.commit(audit); err != nil {
		return err
	}
	r.s.sessions[rec.IDHash] = &rec
	return nil
}

func (r fakeSessions) FindByHash(_ context.Context, h string) (*app.SessionRecord, error) {
	if rec := r.s.sessions[h]; rec != nil {
		c := *rec
		return &c, nil
	}
	return nil, nil
}

func (r fakeSessions) Touch(_ context.Context, h string, at time.Time) error {
	if rec := r.s.sessions[h]; rec != nil {
		rec.LastSeenAt = at
	}
	return nil
}

func (r fakeSessions) Delete(_ context.Context, h string, audit []kernel.AuditEntry) error {
	if r.s.sessions[h] == nil {
		return nil
	}
	if err := r.s.commit(audit); err != nil {
		return err
	}
	delete(r.s.sessions, h)
	return nil
}

// LogoutAll deletes the person's sessions and sign-in links with the audit records.
func (r fakeSessions) LogoutAll(_ context.Context, userID string, audit []kernel.AuditEntry) error {
	if err := r.s.commit(audit); err != nil {
		return err
	}
	r.s.calls = append(r.s.calls, "sessions.logoutAll")
	for h, l := range r.s.links {
		if l.UserID == userID {
			delete(r.s.links, h)
		}
	}
	for h, rec := range r.s.sessions {
		if rec.UserID == userID {
			delete(r.s.sessions, h)
		}
	}
	return nil
}

func (r fakeSessions) DeleteDead(_ context.Context, c domain.SessionCutoffs) (int, error) {
	n := 0
	for h, rec := range r.s.sessions {
		if !rec.ExpiresAt.After(c.ExpiresAtOrBefore) || rec.LastSeenAt.Before(c.LastSeenBefore) {
			delete(r.s.sessions, h)
			n++
		}
	}
	return n, nil
}

type fakePending struct{ s *store }

func (r fakePending) Insert(_ context.Context, p app.PendingLogin) error {
	r.s.pending[p.State.Reveal()] = p
	return nil
}

func (r fakePending) Consume(_ context.Context, state string) (*app.PendingLogin, error) {
	p, ok := r.s.pending[state]
	delete(r.s.pending, state)
	if !ok {
		return nil, nil
	}
	return &p, nil
}

type fakeLinks struct{ s *store }

// Issue replaces the person's links by l, with the audit records.
func (r fakeLinks) Issue(_ context.Context, l app.LoginLinkRecord, audit []kernel.AuditEntry) error {
	if err := r.s.commit(audit); err != nil {
		return err
	}
	for h, old := range r.s.links {
		if old.UserID == l.UserID {
			delete(r.s.links, h)
		}
	}
	r.s.links[l.CodeHash] = l
	return nil
}

func (r fakeLinks) Consume(_ context.Context, h string) (*app.LoginLinkRecord, error) {
	l, ok := r.s.links[h]
	delete(r.s.links, h)
	if !ok {
		return nil, nil
	}
	return &l, nil
}

func (r fakeLinks) DeleteExpired(_ context.Context, now time.Time) (int, error) {
	n := 0
	for h, l := range r.s.links {
		if !l.ExpiresAt.After(now) {
			delete(r.s.links, h)
			n++
		}
	}
	return n, nil
}

// fixture wires the fakes into app.Deps and keeps handles for assertions.
type fixture struct {
	Deps          app.Deps
	Store         *store
	Clock         *fakeClock
	OIDC          *fakeOIDC
	Audit         *fakeAudit
	TokenLimiter  *fakeLimiter
	LinkLimiter   *fakeLimiter
	CallbackLimit *fakeLimiter
	Random        *fakeRandom
}

func newFixture() *fixture {
	st := newStore()
	f := &fixture{
		Store:         st,
		Clock:         &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
		OIDC:          &fakeOIDC{},
		Audit:         &fakeAudit{},
		TokenLimiter:  &fakeLimiter{},
		LinkLimiter:   &fakeLimiter{},
		CallbackLimit: &fakeLimiter{},
		Random:        &fakeRandom{},
	}
	f.Deps = app.Deps{ //nolint:gosec // G101: TokensURL is a page address of a fake, not a credential
		Users: fakeUsers{st}, Directory: fakeDirectory{s: st}, Tokens: fakeTokens{st}, Sessions: fakeSessions{st},
		PendingLogins: fakePending{st}, LoginLinks: fakeLinks{st}, OIDC: f.OIDC,
		Policy: domain.GroupPolicy{LoginGroup: "mcp-users", AdminGroup: "mcp-admins"},
		Hasher: fakeHasher{}, Random: f.Random,
		TokenLimiter: f.TokenLimiter, LinkLimiter: f.LinkLimiter, CallbackLimiter: f.CallbackLimit,
		Audit: f.Audit, Clock: f.Clock,
		TokenMaxDays: domain.DefaultTokenMaxDays, TokensURL: "https://mcp.example/tokens",
	}
	st.audit = f.Audit
	return f
}

// fakeDirectory is the directory store as far as the HTTP tests reach it: Unlink.
type fakeDirectory struct {
	app.DirectoryRepository
	s *store
}

func (r fakeDirectory) Unlink(_ context.Context, id string, audit []kernel.AuditEntry) (bool, error) {
	u := r.s.userByID(id)
	if u == nil || !u.DirectoryManaged {
		return false, nil
	}
	if err := r.s.commit(audit); err != nil {
		return false, err
	}
	u.DirectoryManaged, u.Blocked, u.DirectoryActive = false, false, true
	return true, nil
}
