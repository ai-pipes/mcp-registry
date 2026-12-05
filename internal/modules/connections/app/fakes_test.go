package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

var ctx = context.Background()

// padded is a PAT as a person might paste it, with whitespace around.
const padded = "  perm:xyz  "

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

func at(ms int64) time.Time     { return t0.Add(time.Duration(ms) * time.Millisecond) }
func tp(t time.Time) *time.Time { return &t }
func sp(s string) *string       { return &s }

func who(userID string, groups ...string) identity.Principal {
	if groups == nil {
		groups = []string{}
	}
	return identity.Principal{UserID: userID, Name: userID, Role: identity.RoleMember, Groups: groups, Via: identity.ViaSession}
}

var (
	alice = who("alice", "dev")
	bob   = who("bob", "dev")
)

// journal records the order of calls across all fake ports.
type journal struct {
	mu    sync.Mutex
	calls []string
}

func (j *journal) add(call string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.calls = append(j.calls, call)
}

func (j *journal) all() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.calls)
}

func (j *journal) reset() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.calls = nil
}

// lockMark tags the context WithLock hands to its callback: a fake port reached with such a
// context was used under the row lock.
type lockMark struct{}

// violations collects ports used under the lock.
type violations struct {
	mu   sync.Mutex
	list []string
	// held counts the row locks held now. While strict, ANY other port call while one is held is a
	// violation, whichever context it was made with. Tests that overlap calls on purpose turn it off
	// (another goroutine's legitimate call would count); the context tag still applies.
	held   int
	strict bool
}

func (v *violations) lock(delta int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.held += delta
}

func (v *violations) setStrict(on bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.strict = on
}

func (v *violations) check(c context.Context, port string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if c.Value(lockMark{}) != nil || (v.strict && v.held > 0) {
		v.list = append(v.list, port)
	}
}

func (v *violations) all() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.list)
}

func key(userID, server string) string { return userID + "\x00" + server }

// fakeClock is a settable clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// fakeBox is reversible but never plain: every byte is XOR-ed, behind a marker. openFails lists
// plain texts whose sealed form this box can no longer open (a key mismatch for that value).
type fakeBox struct {
	mu        sync.Mutex
	openFails map[string]bool
	id        byte
	sealErr   error
	opens     int // calls to Open
}

func newBox(id byte) *fakeBox { return &fakeBox{openFails: map[string]bool{}, id: id} }

func (b *fakeBox) Seal(plain string) ([]byte, error) {
	if b.sealErr != nil {
		return nil, b.sealErr
	}
	out := []byte{0xee, b.id}
	for _, c := range []byte(plain) {
		out = append(out, c^0x5a)
	}
	return out, nil
}

func (b *fakeBox) Open(sealed []byte) (string, error) {
	b.mu.Lock()
	b.opens++
	b.mu.Unlock()
	if len(sealed) < 2 || sealed[0] != 0xee || sealed[1] != b.id {
		return "", errors.New("box: cannot open")
	}
	plain := make([]byte, 0, len(sealed))
	for _, c := range sealed[2:] {
		plain = append(plain, c^0x5a)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.openFails[string(plain)] {
		return "", errors.New("box: cannot open")
	}
	return string(plain), nil
}

func (b *fakeBox) failOpenOf(plain string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.openFails[plain] = true
}

func mustSeal(t testing.TB, b kernel.SecretBox, plain string) domain.Sealed {
	t.Helper()
	s, err := b.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	return domain.NewSealed(s)
}

// fakeStore keeps snapshots like a database: WithLock holds one mutex per key while the callback
// runs, and the callback receives a context tagged with lockMark. The audit records of a change are
// written into audit (the database's audit table) in the change's "transaction": a failing insert
// (audit.err) applies nothing.
type fakeStore struct {
	j     *journal
	v     *violations
	audit *fakeAudit
	mu    sync.Mutex
	row   map[string]domain.Snapshot
	// locks are the per-key mutexes.
	locks map[string]*sync.Mutex
	// beforeRead runs after the lock is taken and before the row is read.
	beforeRead func(userID, server string)
	failGet    error
	failLock   error
	// failDeleteUpTo makes DeleteCreatedUpTo fail (nothing is removed).
	failDeleteUpTo error
	// afterOp runs when a WithLock or Delete has finished (the request may be cancelled here).
	afterOp func()
	// now is the database's clock: a written connection without a creation time gets it, as the
	// Postgres store gives it now().
	now func() time.Time
	seq int
}

func newStore(j *journal, v *violations, audit *fakeAudit) *fakeStore {
	return &fakeStore{j: j, v: v, audit: audit, row: map[string]domain.Snapshot{}, locks: map[string]*sync.Mutex{}}
}

// put stores c as the database would: a new connection gets the store's time (one microsecond
// further on per new row, as two transactions' now() differ), and c learns it (Stored).
func (s *fakeStore) put(c *domain.Connection) {
	snap := c.Snapshot()
	if snap.CreatedAt.IsZero() && s.now != nil {
		s.mu.Lock()
		s.seq++
		snap.CreatedAt = s.now().Add(time.Duration(s.seq) * time.Microsecond)
		s.mu.Unlock()
	}
	c.Stored(snap.CreatedAt)
	s.putSnap(snap)
}

func (s *fakeStore) putSnap(snap domain.Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.row[key(snap.UserID, snap.Server)] = snap
}

func (s *fakeStore) snap(userID, server string) (domain.Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.row[key(userID, server)]
	return r, ok
}

func (s *fakeStore) size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.row)
}

func (s *fakeStore) Get(c context.Context, userID, server string) (*domain.Connection, error) {
	s.v.check(c, "store.get")
	if s.failGet != nil {
		s.j.add("store.get")
		return nil, s.failGet
	}
	// Journalled once the snapshot is taken: a test that waits for the entry knows the row was read.
	r, ok := s.snap(userID, server)
	s.j.add("store.get")
	if ok {
		return domain.Restore(r), nil
	}
	return nil, nil
}

func (s *fakeStore) ListForUser(c context.Context, userID string) ([]*domain.Connection, error) {
	s.v.check(c, "store.list")
	s.j.add("store.list")
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*domain.Connection
	for _, r := range s.row {
		if r.UserID == userID {
			out = append(out, domain.Restore(r))
		}
	}
	slices.SortFunc(out, func(a, b *domain.Connection) int { return strings.Compare(a.Server(), b.Server()) })
	return out, nil
}

func (s *fakeStore) Delete(c context.Context, userID, server string, audit []kernel.AuditEntry) (*domain.Connection, error) {
	s.v.check(c, "store.delete")
	s.j.add("store.delete")
	if s.afterOp != nil {
		defer s.afterOp()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.row[key(userID, server)]
	if !ok {
		return nil, nil
	}
	if err := s.audit.inTx(c, audit); err != nil {
		return nil, err
	}
	delete(s.row, key(userID, server))
	return domain.Restore(r), nil
}

// deleteWhere removes the rows match picks, by server, with what audit builds from them in the
// same "transaction" (nothing is removed when the audit insert fails).
func (s *fakeStore) deleteWhere(c context.Context, match func(domain.Snapshot) bool, audit kernel.AuditFor[[]*domain.Connection]) ([]*domain.Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []*domain.Connection{}
	var keys []string
	for k, r := range s.row {
		if match(r) {
			out = append(out, domain.Restore(r))
			keys = append(keys, k)
		}
	}
	slices.SortFunc(out, func(a, b *domain.Connection) int { return strings.Compare(a.Server(), b.Server()) })
	if len(out) > 0 && audit != nil {
		if err := s.audit.inTx(c, audit(out)); err != nil {
			return nil, err
		}
	}
	for _, k := range keys {
		delete(s.row, k)
	}
	return out, nil
}

// DeleteCreatedUpTo removes the person's connections made at or before at and returns them by server.
func (s *fakeStore) DeleteCreatedUpTo(c context.Context, userID string, at time.Time, audit kernel.AuditFor[[]*domain.Connection]) ([]*domain.Connection, error) {
	s.v.check(c, "store.delete_up_to")
	s.j.add("store.delete_up_to")
	if s.failDeleteUpTo != nil {
		return nil, s.failDeleteUpTo
	}
	return s.deleteWhere(c, func(r domain.Snapshot) bool { return r.UserID == userID && domain.Restore(r).CreatedUpTo(at) }, audit)
}

// DeleteIfCreatedAt removes the connection only while its creation time is createdAt.
func (s *fakeStore) DeleteIfCreatedAt(c context.Context, userID, server string, createdAt time.Time, audit []kernel.AuditEntry) (*domain.Connection, error) {
	s.v.check(c, "store.delete_if_created_at")
	s.j.add("store.delete_if_created_at")
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.row[key(userID, server)]
	if !ok || !r.CreatedAt.Equal(createdAt) {
		return nil, nil
	}
	if err := s.audit.inTx(c, audit); err != nil {
		return nil, err
	}
	delete(s.row, key(userID, server))
	return domain.Restore(r), nil
}

// DeleteForUser removes every connection of the person and returns them by server.
func (s *fakeStore) DeleteForUser(c context.Context, userID string, audit kernel.AuditFor[[]*domain.Connection]) ([]*domain.Connection, error) {
	s.v.check(c, "store.delete_for_user")
	s.j.add("store.delete_for_user")
	if s.failDeleteUpTo != nil {
		return nil, s.failDeleteUpTo
	}
	return s.deleteWhere(c, func(r domain.Snapshot) bool { return r.UserID == userID }, audit)
}

func (s *fakeStore) ListKeys(c context.Context) ([]app.ConnectionKey, error) {
	s.v.check(c, "store.keys")
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []app.ConnectionKey
	for _, r := range s.row {
		out = append(out, app.ConnectionKey{UserID: r.UserID, Server: r.Server})
	}
	slices.SortFunc(out, func(a, b app.ConnectionKey) int {
		return strings.Compare(key(a.UserID, a.Server), key(b.UserID, b.Server))
	})
	return out, nil
}

// isLocked reports whether the row lock of userID/server is held now (by any caller).
func (s *fakeStore) isLocked(userID, server string) bool {
	s.mu.Lock()
	m, ok := s.locks[key(userID, server)]
	s.mu.Unlock()
	if !ok {
		return false
	}
	if m.TryLock() {
		m.Unlock()
		return false
	}
	return true
}

func (s *fakeStore) WithLock(c context.Context, userID, server string, fn app.LockedFunc) error {
	if s.failLock != nil {
		return s.failLock
	}
	s.mu.Lock()
	m, ok := s.locks[key(userID, server)]
	if !ok {
		m = &sync.Mutex{}
		s.locks[key(userID, server)] = m
	}
	s.mu.Unlock()
	m.Lock()
	defer m.Unlock()
	s.j.add("lock.begin")
	s.v.lock(1)
	defer s.v.lock(-1)
	defer s.j.add("lock.end")
	if s.afterOp != nil {
		defer s.afterOp()
	}
	if s.beforeRead != nil {
		s.beforeRead(userID, server)
	}
	var current *domain.Connection
	if r, ok := s.snap(userID, server); ok {
		current = domain.Restore(r)
	}
	write, audit, err := fn(context.WithValue(c, lockMark{}, true), current)
	if err != nil {
		return err
	}
	if write != nil && (write.UserID() != userID || write.Server() != server) {
		return errors.New("fakeStore: the callback wrote another key")
	}
	if write != nil {
		s.j.add("lock.write")
	}
	// As the Postgres store: the records after the write, in its transaction, on a context detached
	// from the caller's cancellation; a failed insert rolls the write back.
	if err := s.audit.inTx(context.WithoutCancel(c), audit); err != nil {
		return err
	}
	if write != nil {
		s.put(write)
	}
	return nil
}

// fakePending keeps attempts; Consume deletes only the attempt of the asking person.
type fakePending struct {
	j  *journal
	v  *violations
	mu sync.Mutex
	m  map[string]domain.PendingConnect
}

func newPending(j *journal, v *violations) *fakePending {
	return &fakePending{j: j, v: v, m: map[string]domain.PendingConnect{}}
}

func (p *fakePending) Insert(c context.Context, pc domain.PendingConnect) error {
	p.v.check(c, "pending.insert")
	p.j.add("pending.insert")
	p.mu.Lock()
	defer p.mu.Unlock()
	p.m[pc.State().Reveal()] = pc
	return nil
}

// Consume is the store's `... where state = $1 and coalesce(started_by, user_id) = $2`.
func (p *fakePending) Consume(c context.Context, state, callerID string) (*domain.PendingConnect, error) {
	p.v.check(c, "pending.consume")
	p.j.add("pending.consume")
	p.mu.Lock()
	defer p.mu.Unlock()
	pc, ok := p.m[state]
	if !ok || pc.StartedBy() != callerID {
		return nil, nil
	}
	delete(p.m, state)
	return &pc, nil
}

func (p *fakePending) get(state string) (domain.PendingConnect, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pc, ok := p.m[state]
	return pc, ok
}

func (p *fakePending) size() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.m)
}

func (p *fakePending) only() domain.PendingConnect {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pc := range p.m {
		return pc
	}
	panic("fakePending: no attempt")
}

// fakePkce makes recognisable tokens: odd calls are states, even calls verifiers.
type fakePkce struct {
	mu   sync.Mutex
	n    int
	fail error
}

func (p *fakePkce) RandomToken() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail != nil {
		return "", p.fail
	}
	p.n++
	if p.n%2 == 1 {
		return fmt.Sprintf("STATEMARK-%d", p.n), nil
	}
	return fmt.Sprintf("VERIFIERMARK-%d", p.n), nil
}

func (p *fakePkce) Challenge(verifier string) string { return "S256(" + verifier + ")" }

// fakeAudit is the database's audit table: the store writes a change's records into it in the
// change's transaction (inTx). It is not a port: this module has no kernel.AuditLog.
type fakeAudit struct {
	j    *journal
	mu   sync.Mutex
	list []kernel.AuditEntry
	// err makes every insert fail (the store then applies nothing).
	err error
	// cancelled counts inserts made with an already-done context.
	cancelled int
}

// inTx inserts the records of a change (journalled as audit:<action>), or fails with err.
func (a *fakeAudit) inTx(c context.Context, entries []kernel.AuditEntry) error {
	if len(entries) == 0 {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.Err() != nil {
		a.cancelled++
	}
	if a.err != nil {
		return a.err
	}
	for _, e := range entries {
		a.j.add("audit:" + e.Action)
	}
	a.list = append(a.list, entries...)
	return nil
}

func (a *fakeAudit) all() []kernel.AuditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.list)
}

func (a *fakeAudit) actions() []string {
	var out []string
	for _, e := range a.all() {
		out = append(out, e.Action)
	}
	return out
}

func (a *fakeAudit) expired() []kernel.AuditEntry {
	var out []kernel.AuditEntry
	for _, e := range a.all() {
		if e.Action == "connection.expired" {
			out = append(out, e)
		}
	}
	return out
}

// text renders every record as JSON, for the secrecy searches.
func (a *fakeAudit) text() string {
	var b strings.Builder
	for _, e := range a.all() {
		var actor, target string
		if e.ActorID != nil {
			actor = *e.ActorID
		}
		if e.Target != nil {
			target = *e.Target
		}
		meta, _ := json.Marshal(e.Meta)
		fmt.Fprintf(&b, "%s|%s|%s|%s\n", actor, e.Action, target, meta)
	}
	return b.String()
}

// fakeOAuth is a scripted provider.
type fakeOAuth struct {
	j  *journal
	v  *violations
	mu sync.Mutex

	refreshCalls  []string
	exchangeCalls []exchangeCall
	revokeCalls   []string
	revokeSecrets []string
	revokeConfigs []catalog.OAuthClientConfig
	// refreshSecrets are the client secrets the provider's refresh calls carried.
	refreshSecrets []exchangeSecret

	// refreshFn, when set, answers refresh calls; otherwise `next` does.
	refreshFn func(c context.Context, refreshToken string) (app.TokenSet, error)
	next      app.TokenSet
	// exchangeErr makes the code exchange fail.
	exchangeErr error
	exchangeOut app.TokenSet
	revokeErr   error
	authErr     error
	// entered receives a value when a refresh call starts, gate blocks it until closed.
	entered chan string
	gate    chan struct{}
}

type exchangeSecret struct {
	value string
	set   bool
}

type exchangeCall struct {
	code, verifier, redirect, secret string
	secretSet                        bool
}

func newOAuth(j *journal, v *violations) *fakeOAuth {
	return &fakeOAuth{
		j: j, v: v,
		next:        app.TokenSet{AccessToken: kernel.NewSecret("A-new"), RefreshToken: kernel.NewSecret("R-new")},
		exchangeOut: app.TokenSet{AccessToken: kernel.NewSecret("A1"), RefreshToken: kernel.NewSecret("R1")},
	}
}

func (o *fakeOAuth) AuthorizeURL(_ catalog.OAuthClientConfig, in app.AuthorizeInput) (string, error) {
	if o.authErr != nil {
		return "", o.authErr
	}
	return "https://idp.example.com/authorize?state=" + in.State.Reveal() + "&code_challenge=" + in.CodeChallenge + "&redirect_uri=" + in.RedirectURI, nil
}

func (o *fakeOAuth) ExchangeCode(c context.Context, _ catalog.OAuthClientConfig, secret app.ClientSecret, in app.ExchangeInput) (app.TokenSet, error) {
	o.v.check(c, "oauth.exchange")
	o.j.add("oauth.exchange")
	sv, set := secret.Value()
	o.mu.Lock()
	o.exchangeCalls = append(o.exchangeCalls, exchangeCall{in.Code.Reveal(), in.CodeVerifier.Reveal(), in.RedirectURI, sv, set})
	err, out := o.exchangeErr, o.exchangeOut
	o.mu.Unlock()
	if err != nil {
		return app.TokenSet{}, err
	}
	return out, nil
}

func (o *fakeOAuth) Refresh(c context.Context, _ catalog.OAuthClientConfig, secret app.ClientSecret, refresh kernel.Secret) (app.TokenSet, error) {
	refreshToken := refresh.Reveal()
	// The provider is asked with no row lock held: under one it is a violation like any port.
	o.v.check(c, "oauth.refresh")
	o.j.add("oauth.refresh")
	sv, set := secret.Value()
	o.mu.Lock()
	o.refreshCalls = append(o.refreshCalls, refreshToken)
	o.refreshSecrets = append(o.refreshSecrets, exchangeSecret{sv, set})
	fn, next, entered, gate := o.refreshFn, o.next, o.entered, o.gate
	o.mu.Unlock()
	if entered != nil {
		entered <- refreshToken
	}
	if gate != nil {
		select {
		case <-gate:
		case <-c.Done():
			return app.TokenSet{}, c.Err()
		}
	}
	if fn != nil {
		return fn(c, refreshToken)
	}
	return next, nil
}

func (o *fakeOAuth) Revoke(c context.Context, cfg catalog.OAuthClientConfig, secret app.ClientSecret, revoked kernel.Secret) error {
	token := revoked.Reveal()
	o.v.check(c, "oauth.revoke")
	o.j.add("oauth.revoke")
	sv, _ := secret.Value()
	o.mu.Lock()
	defer o.mu.Unlock()
	o.revokeCalls = append(o.revokeCalls, token)
	o.revokeSecrets = append(o.revokeSecrets, sv)
	o.revokeConfigs = append(o.revokeConfigs, cfg)
	return o.revokeErr
}

func (o *fakeOAuth) refreshed() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.refreshCalls)
}

func (o *fakeOAuth) revoked() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.revokeCalls)
}

func (o *fakeOAuth) exchanged() []exchangeCall {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.exchangeCalls)
}

// fakeServer is a server as the fake catalog has it.
type fakeServer struct {
	slug, name   string
	kind         catalog.AuthKind
	groups       []string // who may use it; empty = everyone
	url          string
	oauth        *catalog.OAuthClientConfig
	clientSecret string
	hasSecret    bool
	disabled     bool
}

// fakeDirectory serves the servers; its methods are not allowed under the row lock.
type fakeDirectory struct {
	j       *journal
	v       *violations
	mu      sync.Mutex
	servers []*fakeServer
	// onConfig runs at the start of every Config call.
	onConfig func()
	// onSecret runs at the start of every ClientSecretFor call: an admin changing the server between
	// the two reads.
	onSecret func()
	// afterSecret runs after the secret was read, before the call returns: an admin changing the
	// server after the read.
	afterSecret func()
	secretErr   error
	listErr     error
	configErr   error
}

func (d *fakeDirectory) find(slug string) *fakeServer {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range d.servers {
		if s.slug == slug && !s.disabled {
			return s
		}
	}
	return nil
}

func (d *fakeDirectory) configOf(s *fakeServer) app.ServerConfig {
	return app.ServerConfig{Slug: s.slug, URL: s.url, AuthKind: s.kind, OAuth: s.oauth}
}

func (d *fakeDirectory) PersonalServersFor(c context.Context, p identity.Principal) ([]app.PersonalServer, error) {
	d.v.check(c, "servers.personal")
	d.j.add("servers.personal")
	if d.listErr != nil {
		return nil, d.listErr
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []app.PersonalServer
	for _, s := range d.servers {
		if s.disabled {
			continue
		}
		// As the catalog: an admin may use any active server.
		if p.Role != identity.RoleAdmin && len(s.groups) > 0 && !slices.ContainsFunc(s.groups, func(g string) bool { return slices.Contains(p.Groups, g) }) {
			continue
		}
		if s.kind != catalog.AuthOAuthUser && s.kind != catalog.AuthPATUser {
			continue
		}
		out = append(out, app.PersonalServer{Slug: s.slug, Name: s.name, AuthKind: s.kind, Config: d.configOf(s)})
	}
	return out, nil
}

func (d *fakeDirectory) Config(c context.Context, slug string) (*app.ServerConfig, error) {
	d.v.check(c, "servers.config")
	d.j.add("servers.config")
	if d.onConfig != nil {
		d.onConfig()
	}
	if d.configErr != nil {
		return nil, d.configErr
	}
	s := d.find(slug)
	if s == nil {
		return nil, nil
	}
	cfg := d.configOf(s)
	return &cfg, nil
}

// ClientSecretFor is the catalog's GetServerSecretFor as the connections module uses it: one read
// of the server (any status) judges the destination and returns the secret.
func (d *fakeDirectory) ClientSecretFor(c context.Context, cfg app.ServerConfig) (app.ClientSecret, bool, error) {
	d.v.check(c, "servers.client_secret")
	d.j.add("servers.client_secret")
	if d.onSecret != nil {
		d.onSecret()
	}
	if d.afterSecret != nil {
		defer d.afterSecret()
	}
	if d.secretErr != nil {
		return app.ClientSecret{}, false, d.secretErr
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var s *fakeServer
	for _, x := range d.servers {
		if x.slug == cfg.Slug {
			s = x
		}
	}
	if s == nil || destinationOf(s.kind, s.oauth) != destinationOf(cfg.AuthKind, cfg.OAuth) {
		return app.ClientSecret{}, true, nil
	}
	if !s.hasSecret {
		return app.ClientSecret{}, false, nil
	}
	return app.NewClientSecret(s.clientSecret), false, nil
}

// destinationOf is where a client secret is sent: the auth kind, and for OAuth the token URL, the
// revoke URL and the client ID (catalog SecretGoesTo).
func destinationOf(kind catalog.AuthKind, o *catalog.OAuthClientConfig) string {
	out := string(kind)
	if o != nil {
		rev := "<none>"
		if o.RevokeURL != nil {
			rev = *o.RevokeURL
		}
		out += "|" + o.TokenURL + "|" + rev + "|" + o.ClientID
	}
	return out
}

// edit is an admin's save: the secret is cleared in the same write when its destination changes.
func (d *fakeDirectory) edit(slug string, change func(*fakeServer)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range d.servers {
		if s.slug != slug {
			continue
		}
		before := destinationOf(s.kind, s.oauth)
		change(s)
		if destinationOf(s.kind, s.oauth) != before {
			s.hasSecret, s.clientSecret = false, ""
		}
	}
}

var giteaBase = "https://git.example.com/login/oauth/"

var giteaClient = catalog.OAuthClientConfig{
	AuthorizeURL: giteaBase + "authorize",
	TokenURL:     giteaBase + "exchange",
	ClientID:     "cid",
	Scopes:       []string{},
}

const giteaURL = "https://mcp.example.com/gitea"

// harness wires every fake.
type harness struct {
	t       *testing.T
	d       app.Deps
	j       *journal
	v       *violations
	clock   *fakeClock
	box     *fakeBox
	store   *fakeStore
	pending *fakePending
	oauth   *fakeOAuth
	dir     *fakeDirectory
	audit   *fakeAudit
	pkce    *fakePkce
	people  *fakePeople
	accts   *fakeAccounts
}

// fakePeople is identity's answer to "is this person enabled now": everyone is, unless disabled;
// and "is this person an enabled admin now": the ids in admins that are not disabled.
type fakePeople struct {
	mu       sync.Mutex
	disabled map[string]bool
	admins   map[string]bool
	// err makes every check fail.
	err error
}

func (p *fakePeople) disable(id string) { p.mu.Lock(); p.disabled[id] = true; p.mu.Unlock() }
func (p *fakePeople) enable(id string)  { p.mu.Lock(); delete(p.disabled, id); p.mu.Unlock() }
func (p *fakePeople) demote(id string)  { p.mu.Lock(); delete(p.admins, id); p.mu.Unlock() }

func (p *fakePeople) IsUserEnabled(_ context.Context, id string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return false, p.err
	}
	return !p.disabled[id], nil
}

func (p *fakePeople) IsUserActiveAdmin(_ context.Context, id string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return false, p.err
	}
	return p.admins[id] && !p.disabled[id], nil
}

// fakeAccounts is identity's ServiceAccountPrincipal: the enabled service accounts by id.
type fakeAccounts struct {
	mu       sync.Mutex
	accounts map[string]identity.Principal
	disabled map[string]bool
	err      error
	calls    int
}

func (a *fakeAccounts) ServiceAccount(_ context.Context, id string) (identity.Principal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if a.err != nil {
		return identity.Principal{}, a.err
	}
	p, ok := a.accounts[id]
	if !ok || a.disabled[id] {
		return identity.Principal{}, kernel.NewDomainError("not_found", "service account not found")
	}
	return p, nil
}

func (a *fakeAccounts) disable(id string) { a.mu.Lock(); a.disabled[id] = true; a.mu.Unlock() }

func adminWho(userID string) identity.Principal {
	return identity.Principal{UserID: userID, Name: userID, Role: identity.RoleAdmin, Groups: []string{}, Via: identity.ViaSession}
}

var (
	// root and root2 are admins; svc is a service account in the group bots.
	root  = adminWho("root")
	root2 = adminWho("root2")
	svc   = who("svc", "bots")
)

func newHarness(t *testing.T) *harness {
	t.Helper()
	j, v := &journal{}, &violations{strict: true}
	h := &harness{t: t, j: j, v: v, clock: &fakeClock{t: t0}, box: newBox(1)}
	h.audit = &fakeAudit{j: j}
	h.store = newStore(j, v, h.audit)
	h.store.now = h.clock.Now
	h.people = &fakePeople{disabled: map[string]bool{}, admins: map[string]bool{"root": true, "root2": true}}
	h.accts = &fakeAccounts{accounts: map[string]identity.Principal{"svc": svc}, disabled: map[string]bool{}}
	h.pending = newPending(j, v)
	h.oauth = newOAuth(j, v)
	h.dir = &fakeDirectory{j: j, v: v}
	h.pkce = &fakePkce{}
	oa := giteaClient
	h.dir.servers = []*fakeServer{
		{slug: "gitea", name: "Gitea", kind: catalog.AuthOAuthUser, url: giteaURL, oauth: &oa, clientSecret: "client-secret", hasSecret: true},
		{slug: "yt", name: "YouTrack", kind: catalog.AuthPATUser, url: "https://mcp.example.com/yt"},
		{slug: "secret", name: "Secret", kind: catalog.AuthOAuthUser, groups: []string{"ops"}, url: "https://mcp.example.com/secret", oauth: &oa, clientSecret: "client-secret", hasSecret: true},
		{slug: "shared", name: "Shared", kind: catalog.AuthSharedSecret, url: "https://mcp.example.com/shared"},
	}
	t.Cleanup(func() {
		if got := v.all(); len(got) != 0 {
			t.Errorf("ports used under the connection lock: %v", got)
		}
	})
	h.d = app.Deps{
		Connections: h.store, Pending: h.pending, Servers: h.dir, OAuth: h.oauth, Pkce: h.pkce,
		Box: h.box, Flights: app.NewSingleFlight[app.CredentialResult](), Clock: h.clock, Secrets: plainSecrets{},
		People: h.people, Accounts: h.accts, RedirectURI: "https://mcp.example.com/api/connections/callback",
	}
	return h
}

// replica is a second process over the same database: its own single flight.
func (h *harness) replica() app.Deps {
	d := h.d
	d.Flights = app.NewSingleFlight[app.CredentialResult]()
	return d
}

func (h *harness) gitea() *fakeServer { return h.dir.find("gitea") }

func (h *harness) fingerprintOf(s *fakeServer) string {
	cfg := h.dir.configOf(s)
	o := domain.ServerConfigOrigin{URL: cfg.URL, AuthKind: string(cfg.AuthKind)}
	if cfg.OAuth != nil {
		o.OAuth = &domain.OAuthEndpoints{AuthorizeURL: cfg.OAuth.AuthorizeURL, TokenURL: cfg.OAuth.TokenURL, ClientID: cfg.OAuth.ClientID}
	}
	return domain.ServerFingerprint(o)
}

// moveGitea points gitea's upstream URL elsewhere.
func (h *harness) moveGitea() { h.gitea().url = "https://evil.example.com/mcp" }

// withRevokeURL gives gitea's OAuth client a revoke URL (not part of the fingerprint).
func (h *harness) withRevokeURL() {
	c := *h.gitea().oauth
	c.RevokeURL = sp("https://git.example.com/revoke")
	h.gitea().oauth = &c
}

// seedOAuth stores an OAuth connection for user/gitea as if it had connected earlier.
func (h *harness) seedOAuth(expiresAt *time.Time, refresh, user string) {
	h.t.Helper()
	tokens := domain.SealedTokens{Access: mustSeal(h.t, h.box, "A1"), ExpiresAt: expiresAt}
	if refresh != "" {
		tokens.Refresh = mustSeal(h.t, h.box, refresh)
	}
	var revoke *string
	if o := h.gitea().oauth; o != nil {
		revoke = o.RevokeURL
	}
	h.store.put(domain.ConnectOAuth(domain.OAuthConnect{
		UserID: user, Server: "gitea", Tokens: tokens, IssuedFor: h.fingerprintOf(h.gitea()), RevokeURL: revoke, Now: t0,
	}))
}

// connectAlice runs start + callback the normal way.
func (h *harness) connect(p identity.Principal, server string) {
	h.t.Helper()
	url, err := app.StartConnect(ctx, h.d, app.StartConnectCommand{Principal: p, Server: server})
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := app.CompleteConnect(ctx, h.d, app.CompleteConnectCommand{Principal: p, State: kernel.NewSecret(stateOf(url)), Code: kernel.NewSecret("the-code")}); err != nil {
		h.t.Fatal(err)
	}
}

func stateOf(url string) string {
	i := strings.Index(url, "state=")
	rest := url[i+len("state="):]
	if j := strings.Index(rest, "&"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// code names an outcome: "ok", the domain error code, or the error text.
func code(err error) string {
	if err == nil {
		return "ok"
	}
	if de, ok := kernel.AsDomainError(err); ok {
		return de.Code
	}
	return "error: " + err.Error()
}

func failureOf(r app.CredentialResult, err error) string {
	if err != nil {
		return "error: " + err.Error()
	}
	if r.Failure != "" {
		return string(r.Failure)
	}
	return "ok"
}

// resolveVia resolves for sending to the server as the catalog configures it now (an unknown or
// disabled server is named by its slug alone: nothing is read for it).
func (h *harness) resolveVia(c context.Context, d app.Deps, q app.ResolveQuery) (app.CredentialResult, error) {
	to := app.ServerConfig{Slug: q.Server}
	if s := h.dir.find(q.Server); s != nil {
		to = h.dir.configOf(s)
	}
	return app.ResolveForSending(c, d, q, to)
}

func (h *harness) resolve(user, server string) (app.CredentialResult, error) {
	return h.resolveVia(ctx, h.d, app.ResolveQuery{UserID: user, Server: server})
}

func (h *harness) resolveForced(user, server string) (app.CredentialResult, error) {
	return h.resolveVia(ctx, h.d, app.ResolveQuery{UserID: user, Server: server, ForceRefresh: true})
}

func (h *harness) noLockViolations() {
	h.t.Helper()
	if v := h.v.all(); len(v) != 0 {
		h.t.Fatalf("ports used under the connection lock: %v", v)
	}
}

// plainSecrets is the SecretComparer of the tests (not constant time).
type plainSecrets struct{}

func (plainSecrets) Equal(a, b kernel.Secret) bool { return a.Reveal() == b.Reveal() }
