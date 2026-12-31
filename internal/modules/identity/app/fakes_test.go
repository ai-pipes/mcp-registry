package app_test

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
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
	// IDToken, AuthTime and IssuedAt are what ExchangeIdentity adds to Next; LastAuthorization is the
	// last request built.
	IDToken            string
	AuthTime, IssuedAt time.Time
	AuthTimeUnreadable bool
	LastAuthorization  *app.OIDCAuthorizationInput
}

func (o *fakeOIDC) ExchangeIdentity(ctx context.Context, in app.OIDCExchangeInput) (app.OIDCIdentity, error) {
	claims, err := o.Exchange(ctx, in)
	if err != nil {
		return app.OIDCIdentity{}, err
	}
	return app.OIDCIdentity{Claims: claims, IDToken: kernel.NewSecret(o.IDToken), AuthTime: o.AuthTime, AuthTimeUnreadable: o.AuthTimeUnreadable, IssuedAt: o.IssuedAt}, nil
}

func (o *fakeOIDC) AuthorizationURL(_ context.Context, in app.OIDCAuthorizationInput) (*url.URL, error) {
	if o.Unavailable {
		return nil, domain.Err(domain.CodeIDPUnavailable, "provider unreachable")
	}
	o.LastAuthorization = &in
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
	// LockNow makes every hit report that it locked the key.
	LockNow bool
	// Err makes every hit fail (a shared limiter's store is down); nothing is counted.
	Err  error
	Hits []string
}

func (l *fakeLimiter) Hit(_ context.Context, key string) (bool, int, bool, error) {
	if l.Err != nil {
		return false, 0, false, l.Err
	}
	l.Hits = append(l.Hits, key)
	return !l.Deny, l.RetryAfter, l.LockNow, nil
}

// fakeCallTokens answers every verification with Claims and Err and records the raw values it got.
type fakeCallTokens struct {
	Claims domain.CallTokenClaims
	Err    error
	Got    []string
}

func (v *fakeCallTokens) Verify(_ context.Context, raw string) (domain.CallTokenClaims, error) {
	v.Got = append(v.Got, raw)
	return v.Claims, v.Err
}

// fakeTrust answers every read with Snap and Err.
type fakeTrust struct {
	Snap app.EcosystemSnapshot
	Err  error
}

func (t *fakeTrust) Current(context.Context) (app.EcosystemSnapshot, error) { return t.Snap, t.Err }

func (*fakeTrust) Invalidate() {}

func (*fakeTrust) CredentialsOf(app.EcosystemLink) (app.ResourceCredentials, bool) {
	return app.ResourceCredentials{}, false
}

// fakeAgents is what the feed has said, by agent id.
type fakeAgents struct {
	byID map[string]*domain.EcosystemAgent
	err  error
}

func (a *fakeAgents) Get(_ context.Context, id string) (*domain.EcosystemAgent, error) {
	return a.byID[id], a.err
}

func (a *fakeAgents) Sweep(context.Context) (int, error) { return 0, nil }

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

// fakeAudit is the audit log: Entries holds every record in the order written, whether through
// Record (also kept in Recorded) or in a fake repository's transaction (store.commit). Fail fails
// every write of a record, FailAction only those of one action; a repository write that carried a
// failing record is not applied (the rollback).
type fakeAudit struct {
	Entries    []kernel.AuditEntry
	Recorded   []kernel.AuditEntry
	Fail       error
	FailAction string
}

func (a *fakeAudit) fails(entries ...kernel.AuditEntry) error {
	if len(entries) > 0 && a.Fail != nil {
		return a.Fail
	}
	for _, e := range entries {
		if a.FailAction != "" && e.Action == a.FailAction {
			return errBoom
		}
	}
	return nil
}

func (a *fakeAudit) Record(_ context.Context, e kernel.AuditEntry) error {
	if err := a.fails(e); err != nil {
		return err
	}
	a.Entries = append(a.Entries, e)
	a.Recorded = append(a.Recorded, e)
	return nil
}

// recordedActions are the actions written through Record, outside any repository write.
func (a *fakeAudit) recordedActions() []string {
	out := []string{}
	for _, e := range a.Recorded {
		out = append(out, e.Action)
	}
	return out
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
	groups   []*fakeGroup
	// groupsErr makes every GroupRepository call fail.
	groupsErr error
	calls     []string // repository calls that change state, in order
	// disables records each DisableTx; disableErr makes it fail; audit is the fixture's audit log,
	// which every write appends its records to (commit).
	disables   []disableCall
	disableErr error
	audit      *fakeAudit
	// writes are the repository writes that took audit records, in order, with what they carried
	// (a write that wrote nothing, or was rolled back, is not listed).
	writes []txWrite
}

type disableCall struct {
	userID, by string
	at         time.Time
}

// txWrite is one committed repository write and the audit records written in its transaction.
type txWrite struct {
	Op    string
	Audit []kernel.AuditEntry
}

// commit ends a fake write's transaction: its audit records are written as auditlog.Append would
// write them on the write's transaction. A failure is the write's error, and the caller must then
// leave its change unapplied (the rollback).
func (s *store) commit(op string, entries []kernel.AuditEntry) error {
	if s.audit != nil {
		if err := s.audit.fails(entries...); err != nil {
			return err
		}
		s.audit.Entries = append(s.audit.Entries, entries...)
	}
	s.writes = append(s.writes, txWrite{Op: op, Audit: entries})
	return nil
}

// lastWrite is the latest committed repository write that took audit records.
func (f *fixture) lastWrite(t *testing.T) txWrite {
	t.Helper()
	if len(f.Store.writes) == 0 {
		t.Fatal("no repository write")
	}
	return f.Store.writes[len(f.Store.writes)-1]
}

// auditOf is what an AuditFor gives for v; nil without one.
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
			// As the store's where kind = 'person': a service account's row is never updated.
			if u.Kind == domain.KindService {
				return app.UpsertedUser{}, domain.Err(domain.CodeServiceAccount, `"`+in.Claims.Sub+`" is a service account, not a person`)
			}
			next := *u
			// As the store's upsert: what the directory owns of a person it owns (the mode on) stays.
			// The name and email are the provider's from the link on; the groups, the role and the
			// suspension only once the directory has set the groups (DirectoryGroupsSet).
			next.Role = in.Role
			if !in.DirectoryMode || !u.DirectoryManaged {
				next.Name, next.Email = in.Claims.Name, in.Claims.Email
			}
			if in.DirectoryMode && u.DirectoryManaged && u.DirectoryGroupsSet {
				next.Role = domain.DirectoryRole(u.Groups, domain.GroupPolicy{AdminGroup: in.AdminGroup})
			} else {
				next.Groups = slices.Clone(in.Claims.Groups)
				next.AccessSuspendedAt = nil
			}
			next.LastLoginAt = &at
			if err := r.s.commit("users.upsertFromLogin", auditOf(audit, app.UpsertedUser{User: next})); err != nil {
				return app.UpsertedUser{}, err
			}
			*u = next
			return app.UpsertedUser{User: *u}, nil
		}
	}
	u := &domain.User{
		ID: fmt.Sprintf("user-%d", r.s.nextID+1), OIDCSub: in.Claims.Sub, Name: in.Claims.Name,
		Email: in.Claims.Email, Groups: slices.Clone(in.Claims.Groups), Role: in.Role,
		CreatedAt: at, LastLoginAt: &at, Kind: domain.KindPerson,
	}
	if err := r.s.commit("users.upsertFromLogin", auditOf(audit, app.UpsertedUser{User: *u, Inserted: true})); err != nil {
		return app.UpsertedUser{}, err
	}
	r.s.nextID++
	r.s.users = append(r.s.users, u)
	return app.UpsertedUser{User: *u, Inserted: true}, nil
}

func (r fakeUsers) List(context.Context) ([]domain.User, error) {
	out := make([]domain.User, 0, len(r.s.users))
	for _, u := range r.s.users {
		out = append(out, *u)
	}
	return out, nil
}

func (r fakeUsers) CountEnabledPeople(context.Context) (int, error) {
	n := 0
	for _, u := range r.s.users {
		if domain.TakesASeat(*u) {
			n++
		}
	}
	return n, nil
}

func (r fakeUsers) SetDisabled(_ context.Context, id string, disabled, directoryMode bool, audit []kernel.AuditEntry) (bool, error) {
	u := r.s.userByID(id)
	if u == nil {
		return false, nil
	}
	if err := r.s.commit("users.setDisabled", audit); err != nil {
		return false, err
	}
	// As the store's statement: a linked person's flag is their block with the mode on; with it off
	// enabling also clears the directory's deactivation.
	switch {
	case u.DirectoryManaged && directoryMode:
		u.Blocked = disabled
		u.Disabled = domain.EffectiveDisabled(disabled, u.DirectoryActive)
	case u.DirectoryManaged:
		u.Blocked, u.Disabled = disabled, disabled
		if !disabled {
			u.DirectoryActive = true
		}
	default:
		u.Disabled = disabled
	}
	r.s.calls = append(r.s.calls, "users.setDisabled")
	return true, nil
}

// SetGroups replaces the groups of a service account only, as the store's "where kind = 'service'".
func (r fakeUsers) SetGroups(_ context.Context, id string, groups []string, audit []kernel.AuditEntry) (bool, error) {
	u := r.s.userByID(id)
	if u == nil || u.Kind != domain.KindService {
		return false, nil
	}
	if err := r.s.commit("users.setGroups", audit); err != nil {
		return false, err
	}
	u.Groups = slices.Clone(groups)
	r.s.calls = append(r.s.calls, "users.setGroups")
	return true, nil
}

// Rekey changes a person's sub as the store's update does: a sub any row holds is ErrSubTaken.
func (r fakeUsers) Rekey(_ context.Context, from, to string, audit []kernel.AuditEntry) (bool, error) {
	var target *domain.User
	for _, u := range r.s.users {
		if u.OIDCSub == to {
			return false, app.ErrSubTaken
		}
		if u.OIDCSub == from && u.Kind != domain.KindService {
			target = u
		}
	}
	if target == nil {
		return false, nil
	}
	if err := r.s.commit("users.rekey", audit); err != nil {
		return false, err
	}
	target.OIDCSub = to
	return true, nil
}

// DisableTx is the one transaction of disabling: the flag, sessions, links, live tokens, the event
// and the audit records.
func (r fakeUsers) DisableTx(_ context.Context, id, by string, now time.Time, audit []kernel.AuditEntry) (bool, error) {
	if r.s.disableErr != nil {
		return false, r.s.disableErr
	}
	u := r.s.userByID(id)
	if u == nil {
		return false, nil
	}
	if err := r.s.commit("users.disableTx", audit); err != nil {
		return false, err
	}
	r.s.calls = append(r.s.calls, "users.disableTx")
	r.s.disables = append(r.s.disables, disableCall{userID: id, by: by, at: now})
	// As the store's statement: a linked person is blocked too, so the directory never lifts it.
	u.Disabled, u.Blocked = true, u.Blocked || u.DirectoryManaged
	for k, sess := range r.s.sessions {
		if sess.UserID == id {
			delete(r.s.sessions, k)
		}
	}
	for k, l := range r.s.links {
		if l.UserID == id {
			delete(r.s.links, k)
		}
	}
	for _, t := range r.s.tokens {
		if t.UserID == id && t.RevokedAt == nil {
			at := now
			t.RevokedAt = &at
		}
	}
	return true, nil
}

func (r fakeUsers) TouchLastLogin(_ context.Context, id string, at time.Time, directoryMode bool, audit []kernel.AuditEntry) error {
	if err := r.s.commit("users.touchLastLogin", audit); err != nil {
		return err
	}
	if u := r.s.userByID(id); u != nil {
		u.LastLoginAt = &at
		if !directoryMode || !u.DirectoryManaged || !u.DirectoryGroupsSet {
			u.AccessSuspendedAt = nil
		}
	}
	return nil
}

func (r fakeUsers) SuspendAccess(_ context.Context, id string, at time.Time, audit []kernel.AuditEntry) (bool, error) {
	u := r.s.userByID(id)
	if u == nil || u.AccessSuspendedAt != nil {
		return false, nil
	}
	if err := r.s.commit("users.suspendAccess", audit); err != nil {
		return false, err
	}
	u.AccessSuspendedAt = &at
	return true, nil
}

// CreateManagedAgent inserts unless the sub is taken, as CreateServiceAccount does.
func (r fakeUsers) CreateManagedAgent(_ context.Context, in app.NewManagedAgent, audit app.AuditFor[domain.User]) (domain.User, bool, error) {
	for _, u := range r.s.users {
		if u.OIDCSub == in.Sub {
			return domain.User{}, false, nil
		}
	}
	u := &domain.User{
		ID: fmt.Sprintf("user-%d", r.s.nextID+1), OIDCSub: in.Sub, Name: in.Name, Groups: []string{},
		Role: domain.RoleMember, CreatedAt: in.At, Kind: domain.KindService,
		EcosystemManaged: true, EcosystemGroups: domain.CopyGroups(in.Groups),
	}
	if err := r.s.commit("users.createManagedAgent", auditOf(audit, *u)); err != nil {
		return domain.User{}, false, err
	}
	r.s.nextID++
	r.s.calls = append(r.s.calls, "users.createManagedAgent")
	r.s.users = append(r.s.users, u)
	return *u, true, nil
}

// SetEcosystemGroups writes a change to an enabled service account only, as the store's where
// clause.
func (r fakeUsers) SetEcosystemGroups(_ context.Context, id string, groups []string, audit []kernel.AuditEntry) (*domain.User, error) {
	u := r.s.userByID(id)
	if u == nil || u.Kind != domain.KindService || u.Disabled || u.EcosystemManaged && slices.Equal(u.EcosystemGroups, groups) {
		return nil, nil
	}
	if err := r.s.commit("users.setEcosystemGroups", audit); err != nil {
		return nil, err
	}
	u.EcosystemManaged = true
	u.EcosystemGroups = domain.CopyGroups(groups)
	r.s.calls = append(r.s.calls, "users.setEcosystemGroups")
	c := *u
	return &c, nil
}

// CreateServiceAccount inserts unless the sub is taken (then false, nothing changed).
func (r fakeUsers) CreateServiceAccount(_ context.Context, in app.NewServiceAccount, audit app.AuditFor[domain.User]) (domain.User, bool, error) {
	for _, u := range r.s.users {
		if u.OIDCSub == in.Sub {
			return domain.User{}, false, nil
		}
	}
	u := &domain.User{
		ID: fmt.Sprintf("user-%d", r.s.nextID+1), OIDCSub: in.Sub, Name: in.Name,
		Groups: slices.Clone(in.Groups), Role: domain.RoleMember, CreatedAt: in.At,
		Kind: domain.KindService, OwnerID: in.OwnerID,
	}
	if err := r.s.commit("users.createServiceAccount", auditOf(audit, *u)); err != nil {
		return domain.User{}, false, err
	}
	r.s.nextID++
	r.s.calls = append(r.s.calls, "users.createServiceAccount")
	r.s.users = append(r.s.users, u)
	return *u, true, nil
}

type fakeTokens struct{ s *store }

func (r fakeTokens) Insert(_ context.Context, t app.NewToken, audit app.AuditFor[app.TokenRecord]) (*app.TokenRecord, error) {
	rec, ok := r.newRecord(t)
	if !ok {
		return nil, nil // as the store: no token for an unknown or disabled owner
	}
	if err := r.s.commit("tokens.insert", auditOf(audit, *rec)); err != nil {
		return nil, err
	}
	return r.store(rec), nil
}

// newRecord is the row an insert of t would store (false: an unknown or disabled owner).
func (r fakeTokens) newRecord(t app.NewToken) (*app.TokenRecord, bool) {
	if u := r.s.userByID(t.UserID); u == nil || u.Disabled {
		return nil, false
	}
	return &app.TokenRecord{
		ID: fmt.Sprintf("tok-%d", r.s.nextID+1), UserID: t.UserID, Name: t.Name, Prefix: t.Prefix,
		Hash: t.Hash, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt,
	}, true
}

func (r fakeTokens) store(rec *app.TokenRecord) *app.TokenRecord {
	r.s.nextID++
	r.s.tokens = append(r.s.tokens, rec)
	c := *rec
	return &c
}

// Rotate mirrors the store: the live tokens of the owner with the new token's name get the domain
// deadline, then the new token is inserted and the audit records written; nothing changes without
// a live one, and nothing when the audit write fails.
func (r fakeTokens) Rotate(_ context.Context, in app.RotateTokens, audit app.AuditFor[app.RotatedTokens]) (app.RotatedTokens, error) {
	rec, ok := r.newRecord(in.New)
	if !ok {
		return app.RotatedTokens{}, nil
	}
	var live []*app.TokenRecord
	for _, t := range r.s.tokens {
		if t.UserID == in.New.UserID && t.Name == in.New.Name && t.RevokedAt == nil && t.ExpiresAt.After(in.Now) {
			live = append(live, t)
		}
	}
	if len(live) == 0 {
		return app.RotatedTokens{}, nil
	}
	out := app.RotatedTokens{Replaced: len(live), Record: rec}
	cuts := make([]time.Time, len(live))
	for i, t := range live {
		cuts[i] = domain.RotationDeadline(t.ExpiresAt, in.Now, in.Grace)
		if cuts[i].After(out.OldUntil) {
			out.OldUntil = cuts[i]
		}
	}
	if err := r.s.commit("tokens.rotate", auditOf(audit, out)); err != nil {
		return app.RotatedTokens{}, err
	}
	for i, t := range live {
		t.ExpiresAt = cuts[i]
	}
	out.Record = r.store(rec)
	return out, nil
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

func (r fakeTokens) Revoke(_ context.Context, id string, at time.Time, audit []kernel.AuditEntry) error {
	r.s.calls = append(r.s.calls, "tokens.revoke")
	for _, t := range r.s.tokens {
		if t.ID == id && t.RevokedAt == nil {
			if err := r.s.commit("tokens.revoke", audit); err != nil {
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
	if err := r.s.commit("sessions.insert", audit); err != nil {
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
	if err := r.s.commit("sessions.delete", audit); err != nil {
		return err
	}
	delete(r.s.sessions, h)
	return nil
}

// LogoutAll deletes the person's sessions and sign-in links with the audit records, all or nothing.
func (r fakeSessions) LogoutAll(_ context.Context, userID string, audit []kernel.AuditEntry) error {
	if err := r.s.commit("sessions.logoutAll", audit); err != nil {
		return err
	}
	r.s.calls = append(r.s.calls, "sessions.logoutAll")
	for h, rec := range r.s.sessions {
		if rec.UserID == userID {
			delete(r.s.sessions, h)
		}
	}
	for h, l := range r.s.links {
		if l.UserID == userID {
			delete(r.s.links, h)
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

// Issue replaces the person's links by l, with the audit records, all or nothing.
func (r fakeLinks) Issue(_ context.Context, l app.LoginLinkRecord, audit []kernel.AuditEntry) error {
	if err := r.s.commit("links.issue", audit); err != nil {
		return err
	}
	r.s.calls = append(r.s.calls, "links.issue")
	for h, old := range r.s.links {
		if old.UserID == l.UserID {
			delete(r.s.links, h)
		}
	}
	r.s.links[l.CodeHash] = l
	return nil
}

// insert puts a link in place directly (a test's setup; the use cases issue through Issue).
func (r fakeLinks) insert(l app.LoginLinkRecord) { r.s.links[l.CodeHash] = l }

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
		Users: fakeUsers{st}, Groups: fakeGroups{st}, Directory: fakeDirectory{st}, Tokens: fakeTokens{st}, Sessions: fakeSessions{st},
		PendingLogins: fakePending{st}, LoginLinks: fakeLinks{st}, OIDC: f.OIDC,
		DirectoryMode: &app.DirectoryMode{},
		Policy:        domain.GroupPolicy{LoginGroup: "mcp-users", AdminGroup: "mcp-admins"},
		Hasher:        fakeHasher{}, Random: f.Random,
		TokenLimiter: f.TokenLimiter, LinkLimiter: f.LinkLimiter, CallbackLimiter: f.CallbackLimit,
		Audit: f.Audit, Clock: f.Clock,
		TokenMaxDays: domain.DefaultTokenMaxDays, TokensURL: "https://mcp.example/tokens",
	}
	st.audit = f.Audit
	return f
}

// directoryModeOn switches the fixture's directory mode on, as the scim extension does.
func (f *fixture) directoryModeOn() *fixture { f.Deps.DirectoryMode.Enable(); return f }
