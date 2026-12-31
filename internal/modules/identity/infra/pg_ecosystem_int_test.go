//go:build integration

package infra

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	agentA = "11111111-1111-4111-8111-111111111111"
	agentB = "22222222-2222-4222-8222-222222222222"
	agentC = "33333333-3333-4333-8333-333333333333"
	resID  = "44444444-4444-4444-8444-444444444444"
)

func ecoLink(source string) app.EcosystemLink {
	return app.EcosystemLink{
		Source: source, State: domain.LinkLinked,
		Issuer: "https://reg.example", RegistryURL: "https://reg.internal",
		Endpoints: domain.RegistryEndpoints{ //nolint:gosec // G101: addresses of a fake registry, not credentials
			Issuer: "https://reg.example", Token: "https://reg.internal/token", JWKS: "https://reg.internal/jwks",
			Link: "https://reg.internal/link", Sections: "https://reg.internal/sections",
			Events: "https://reg.internal/events", Self: "https://reg.internal/self",
		},
		ResourceID: resID, ResourceName: "gateway", Audience: "https://mcp.example/mcp",
	}
}

// linked makes a standing link with a link string's key.
func linked(t *testing.T, r app.EcosystemLinkRepository, key []byte) {
	t.Helper()
	l := ecoLink(app.EcosystemSourceLink)
	gen, ok, err := r.BeginLink(context.Background(), l)
	if err != nil || !ok {
		t.Fatalf("BeginLink = %v, %v", ok, err)
	}
	l.Generation = gen
	l.KeySealed = kernel.NewSecretBytes(key)
	if err := r.CompleteLink(context.Background(), l, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func getLink(t *testing.T, r app.EcosystemLinkRepository) app.EcosystemLink {
	t.Helper()
	l, err := r.Get(context.Background())
	if err != nil || l == nil {
		t.Fatalf("Get = %v, %v", l, err)
	}
	return *l
}

func getAgent(t *testing.T, a app.EcosystemAgents, id string) *domain.EcosystemAgent {
	t.Helper()
	v, err := a.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// begin starts a link attempt and reports whether it won.
func begin(t *testing.T, r app.EcosystemLinkRepository, l app.EcosystemLink) (int64, bool) {
	t.Helper()
	gen, ok, err := r.BeginLink(context.Background(), l)
	if err != nil {
		t.Fatal(err)
	}
	return gen, ok
}

// abort drops the attempt the row holds now.
func abort(t *testing.T, r app.EcosystemLinkRepository) {
	t.Helper()
	var gen int64
	if l := must(r.Get(context.Background())); l != nil {
		gen = l.Generation
	}
	if err := r.AbortLink(context.Background(), gen); err != nil {
		t.Fatal(err)
	}
}

// current is the link of the attempt the row holds now.
func current(t *testing.T, r app.EcosystemLinkRepository) app.EcosystemLink {
	t.Helper()
	l := ecoLink(app.EcosystemSourceLink)
	l.Generation = generationOf(t, r)
	return l
}

func generationOf(t *testing.T, r app.EcosystemLinkRepository) int64 {
	t.Helper()
	return getLink(t, r).Generation
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func apply(t *testing.T, r app.EcosystemLinkRepository, old *string, next string, ch domain.FeedChanges) bool {
	t.Helper()
	ok, err := r.ApplyFeed(context.Background(), generationOf(t, r), old, next, ch, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// dbThreshold reports whether nb has the form floor(now)+2 of the database's clock, allowing for
// the time the test took.
func dbThreshold(t *testing.T, pool *pgxpool.Pool, nb time.Time) {
	t.Helper()
	var now time.Time
	if err := pool.QueryRow(context.Background(), `select now()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	if nb.Nanosecond() != 0 || nb.Before(now.Add(-10*time.Second)) || nb.After(now.Add(2*time.Second)) {
		t.Fatalf("not_before = %v, database now = %v", nb, now)
	}
}

func TestBeginLinkOnce(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r := a.EcosystemLinks

	if l, err := r.Get(ctx); l != nil || err != nil {
		t.Fatalf("Get of nothing = %v, %v", l, err)
	}
	var wg sync.WaitGroup
	won := make([]bool, 2)
	errs := make([]error, 2)
	for i := range won {
		wg.Go(func() { _, won[i], errs[i] = r.BeginLink(ctx, ecoLink(app.EcosystemSourceLink)) })
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || won[0] == won[1] {
		t.Fatalf("BeginLink twice at once = %v %v", won, errs)
	}
	if l := getLink(t, r); l.State != domain.LinkLinking {
		t.Fatalf("state = %q", l.State)
	}

	exec(t, pool, `update identity.ecosystem_link set updated_at = now() - interval '1 minute'`)
	if _, ok := begin(t, r, ecoLink(app.EcosystemSourceLink)); ok {
		t.Fatal("a fresh linking row was replaced")
	}
	exec(t, pool, `update identity.ecosystem_link set updated_at = now() - interval '6 minutes'`)
	other := ecoLink(app.EcosystemSourceLink)
	other.Issuer = "https://other.example"
	if _, ok := begin(t, r, other); !ok {
		t.Fatal("a stale linking row was kept")
	}
	if l := getLink(t, r); l.Issuer != "https://other.example" || l.State != domain.LinkLinking {
		t.Fatalf("after replacing = %+v", l)
	}

	// It replaced a row, so what it keeps outlives the abort.
	abort(t, r)
	if l := getLink(t, r); l.State != domain.LinkUnlinked || l.NotBefore.IsZero() {
		t.Fatalf("after abort = %+v", l)
	}
	linked(t, r, []byte("sealed"))
	abort(t, r)
	exec(t, pool, `update identity.ecosystem_link set updated_at = now() - interval '6 minutes'`)
	if _, ok := begin(t, r, ecoLink(app.EcosystemSourceLink)); ok {
		t.Fatal("a standing link was replaced")
	}
}

func TestCompleteAndUnlink(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r := a.EcosystemLinks

	l := ecoLink(app.EcosystemSourceLink)
	l.KeySealed = kernel.NewSecretBytes([]byte("sealed"))
	if err := r.CompleteLink(ctx, l, []kernel.AuditEntry{{Action: "ecosystem.linked"}}, nil); err == nil {
		t.Fatal("CompleteLink without a link in progress succeeded")
	}
	if n := count(t, pool, `select count(*) from platform.audit_log`); n != 0 {
		t.Fatalf("%d audit records of a refused write", n)
	}

	l.Generation, _ = begin(t, r, l)
	before := getLink(t, r).Generation
	if l.Generation != before {
		t.Fatalf("BeginLink returned generation %d, stored %d", l.Generation, before)
	}
	// A failing event insert takes the whole write with it.
	bad := []kernel.Event{{Type: "test.event", Payload: map[string]any{"x": make(chan int)}}}
	if err := r.CompleteLink(ctx, l, []kernel.AuditEntry{{Action: "ecosystem.linked"}}, bad); err == nil {
		t.Fatal("CompleteLink with a bad event succeeded")
	}
	if got := getLink(t, r); got.State != domain.LinkLinking || count(t, pool, `select count(*) from platform.audit_log`) != 0 {
		t.Fatalf("a failed CompleteLink wrote: %+v", got)
	}

	if err := r.CompleteLink(ctx, l, []kernel.AuditEntry{{Action: "ecosystem.linked"}},
		[]kernel.Event{{Type: "test.event", Payload: map[string]any{"x": 1}}}); err != nil {
		t.Fatal(err)
	}
	got := getLink(t, r)
	if got.Generation <= before {
		t.Fatalf("generation %d -> %d", before, got.Generation)
	}
	want := l
	want.Generation = got.Generation
	dbThreshold(t, pool, got.NotBefore)
	want.NotBefore = got.NotBefore
	if string(got.KeySealed.Reveal()) != "sealed" {
		t.Fatal("the key is not stored")
	}
	want.KeySealed, got.KeySealed = kernel.SecretBytes{}, kernel.SecretBytes{}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("stored link = %+v, want %+v", got, want)
	}
	got.Generation = want.Generation
	if n := count(t, pool, `select count(*) from platform.audit_log where action = 'ecosystem.linked'`); n != 1 {
		t.Fatalf("audit records: %d", n)
	}
	if n := count(t, pool, `select count(*) from platform.outbox where type = 'test.event'`); n != 1 {
		t.Fatalf("outbox events: %d", n)
	}

	apply(t, r, nil, "c1", domain.FeedChanges{Agents: []domain.AgentChange{{AgentID: agentA, State: domain.AgentRetired}}})
	unlinked := []kernel.AuditEntry{{Action: "ecosystem.unlinked"}}
	exec(t, pool, `update identity.ecosystem_link set not_before = null`)
	if err := r.Unlink(ctx, unlinked); err != nil {
		t.Fatal(err)
	}
	after := getLink(t, r)
	if after.State != domain.LinkUnlinked || after.KeySealed.IsSet() || after.Generation <= got.Generation ||
		after.FeedCursor != nil || after.FeedOKAt != nil {
		t.Fatalf("after unlink = %+v", after)
	}
	dbThreshold(t, pool, after.NotBefore)
	if n := count(t, pool, `select count(*) from identity.ecosystem_link where key_sealed is null`); n != 1 {
		t.Fatal("the key is still stored")
	}
	if n := count(t, pool, `select count(*) from identity.ecosystem_agents`); n != 0 {
		t.Fatalf("%d agents after unlink", n)
	}
	if err := r.Unlink(ctx, unlinked); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `select count(*) from platform.audit_log where action = 'ecosystem.unlinked'`); n != 1 {
		t.Fatalf("unlink audit records: %d", n)
	}

	// Nothing of the feed reaches an unlinked row, and it cannot be moved back.
	if apply(t, r, nil, "late", domain.FeedChanges{Agents: []domain.AgentChange{{AgentID: agentA}}}) {
		t.Fatal("ApplyFeed wrote to an unlinked row")
	}
	if changed := must(r.SetState(ctx, generationOf(t, r), domain.LinkLinked, nil)); changed {
		t.Fatal("SetState revived an unlinked row")
	}
	if _, err := r.Resync(ctx, generationOf(t, r), "head", []kernel.AuditEntry{{Action: "ecosystem.feed_resynced"}}); err != nil {
		t.Fatal(err)
	}
	if l := getLink(t, r); l.FeedCursor != nil || count(t, pool, `select count(*) from platform.audit_log where action = 'ecosystem.feed_resynced'`) != 0 {
		t.Fatalf("Resync wrote to an unlinked row: %+v", l)
	}
	linked(t, r, []byte("sealed again"))

	// Neither raise moves a later threshold back.
	exec(t, pool, `update identity.ecosystem_link set not_before = date_trunc('second', now()) + interval '1 hour'`)
	ahead := getLink(t, r).NotBefore
	if err := r.Unlink(ctx, nil); err != nil {
		t.Fatal(err)
	}
	linked(t, r, []byte("sealed once more"))
	if l := getLink(t, r); !l.NotBefore.Equal(ahead) {
		t.Fatalf("threshold %v moved back to %v", ahead, l.NotBefore)
	}
}

func TestApplyFeedIsCompareAndSet(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r, agents := a.EcosystemLinks, a.EcosystemAgents
	linked(t, r, []byte("sealed"))

	// The link's own threshold is out of the way: this test watches the feed's.
	exec(t, pool, `update identity.ecosystem_link set not_before = null`)

	nb := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	ch := domain.FeedChanges{
		Agents: []domain.AgentChange{
			{AgentID: agentA, State: domain.AgentSuspended, NotBefore: nb},
			{AgentID: agentB, NotBefore: nb}, // no state: a new agent is active
		},
		LinkNotBefore: nb,
	}
	gen := generationOf(t, r)
	var wg sync.WaitGroup
	won := make([]bool, 2)
	errs := make([]error, 2)
	for i := range won {
		wg.Go(func() {
			won[i], errs[i] = r.ApplyFeed(ctx, gen, nil, "c1", ch, []kernel.AuditEntry{{Action: "ecosystem.link_restored"}})
		})
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || won[0] == won[1] {
		t.Fatalf("ApplyFeed twice at once = %v %v", won, errs)
	}
	if n := count(t, pool, `select count(*) from platform.audit_log where action = 'ecosystem.link_restored'`); n != 1 {
		t.Fatalf("changes applied %d times", n)
	}
	l := getLink(t, r)
	if l.FeedCursor == nil || *l.FeedCursor != "c1" || l.FeedOKAt == nil || !l.NotBefore.Equal(nb) {
		t.Fatalf("link = %+v", l)
	}
	for id, state := range map[string]domain.AgentState{agentA: domain.AgentSuspended, agentB: domain.AgentActive} {
		v := getAgent(t, agents, id)
		if v == nil || v.AgentID != id || v.State != state || !v.NotBefore.Equal(nb) {
			t.Fatalf("agent %s = %+v", id, v)
		}
	}
	if v := getAgent(t, agents, agentC); v != nil {
		t.Fatalf("unknown agent = %+v", v)
	}
	if v := getAgent(t, agents, "not-a-uuid"); v != nil {
		t.Fatalf("malformed id = %+v", v)
	}

	c0, c1 := "c0", "c1"
	if apply(t, r, &c0, "c9", ch) || apply(t, r, nil, "c9", ch) {
		t.Fatal("a stale cursor won")
	}

	// Thresholds only grow; a state is overwritten, "" keeps it.
	earlier, later := nb.Add(-time.Hour), nb.Add(time.Minute)
	if !apply(t, r, &c1, "c2", domain.FeedChanges{
		Agents: []domain.AgentChange{
			{AgentID: agentA, State: domain.AgentActive, NotBefore: earlier},
			{AgentID: agentB, NotBefore: later},
			{AgentID: agentC, State: domain.AgentRetired},
		},
		LinkNotBefore: earlier,
	}) {
		t.Fatal("ApplyFeed with the current cursor lost")
	}
	if l := getLink(t, r); !l.NotBefore.Equal(nb) || *l.FeedCursor != "c2" {
		t.Fatalf("link = %+v", l)
	}
	if v := getAgent(t, agents, agentA); v.State != domain.AgentActive || !v.NotBefore.Equal(nb) {
		t.Fatalf("A = %+v", v)
	}
	if v := getAgent(t, agents, agentB); v.State != domain.AgentActive || !v.NotBefore.Equal(later) {
		t.Fatalf("B = %+v", v)
	}
	if v := getAgent(t, agents, agentC); v.State != domain.AgentRetired || !v.NotBefore.IsZero() {
		t.Fatalf("C = %+v", v)
	}

	// Retired is forever; its threshold may still grow. A page without thresholds keeps the link's.
	c2 := "c2"
	for i, state := range []domain.AgentState{domain.AgentActive, domain.AgentSuspended, ""} {
		c3 := "c3-" + string(rune('a'+i))
		if !apply(t, r, &c2, c3, domain.FeedChanges{Agents: []domain.AgentChange{{AgentID: agentC, State: state, NotBefore: nb}}}) {
			t.Fatal("ApplyFeed lost")
		}
		c2 = c3
		if v := getAgent(t, agents, agentC); v.State != domain.AgentRetired || !v.NotBefore.Equal(nb) {
			t.Fatalf("after %q: %+v", state, v)
		}
	}
	if !apply(t, r, &c2, "c4", domain.FeedChanges{Agents: []domain.AgentChange{{AgentID: agentA}}}) {
		t.Fatal("ApplyFeed lost")
	}
	if v := getAgent(t, agents, agentA); v.State != domain.AgentActive || !v.NotBefore.Equal(nb) {
		t.Fatalf("A after an empty change = %+v", v)
	}
	if l := getLink(t, r); !l.NotBefore.Equal(nb) {
		t.Fatalf("link threshold = %v", l.NotBefore)
	}
}

func TestSetStateAndResyncEcosystem(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r := a.EcosystemLinks
	audit := []kernel.AuditEntry{{Action: "ecosystem.link_refused"}}

	if changed := must(r.SetState(ctx, 1, domain.LinkRefused, audit)); changed {
		t.Fatal("SetState without a row changed")
	}
	linked(t, r, []byte("sealed"))
	if changed := must(r.SetState(ctx, generationOf(t, r), domain.LinkRefused, audit)); !changed {
		t.Fatal("linked -> refused did not change")
	}
	if changed := must(r.SetState(ctx, generationOf(t, r), domain.LinkRefused, audit)); changed {
		t.Fatal("refused -> refused changed")
	}
	if n := count(t, pool, `select count(*) from platform.audit_log`); n != 1 {
		t.Fatalf("audit records: %d", n)
	}
	// A refused link still reads the feed.
	if !apply(t, r, nil, "c1", domain.FeedChanges{}) {
		t.Fatal("ApplyFeed on a refused link lost")
	}

	resynced := []kernel.AuditEntry{{Action: "ecosystem.feed_resynced"}}
	exec(t, pool, `update identity.ecosystem_link set feed_ok_at = null`)
	if _, err := r.Resync(ctx, generationOf(t, r), "head", resynced); err != nil {
		t.Fatal(err)
	}
	l := getLink(t, r)
	if l.FeedCursor == nil || *l.FeedCursor != "head" || l.FeedOKAt == nil {
		t.Fatalf("cursor = %+v", l)
	}
	dbThreshold(t, pool, l.NotBefore)
	if n := count(t, pool, `select count(*) from platform.audit_log where action = 'ecosystem.feed_resynced'`); n != 1 {
		t.Fatalf("resync audit records: %d", n)
	}
	// ... and never moves a later threshold back.
	exec(t, pool, `update identity.ecosystem_link set not_before = date_trunc('second', now()) + interval '1 hour'`)
	ahead := getLink(t, r).NotBefore
	if _, err := r.Resync(ctx, generationOf(t, r), "head2", resynced); err != nil {
		t.Fatal(err)
	}
	if l := getLink(t, r); !l.NotBefore.Equal(ahead) || *l.FeedCursor != "head2" {
		t.Fatalf("after the second resync = %+v", l)
	}
}

func TestSyncEnvConflictsWithALink(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r, agents := a.EcosystemLinks, a.EcosystemAgents
	env := ecoLink(app.EcosystemSourceEnv)
	env.ResourceID, env.ResourceName = "", ""

	linked(t, r, []byte("sealed"))
	for _, state := range []string{"linked", "refused", "linking"} {
		exec(t, pool, `update identity.ecosystem_link set state = $1`, state)
		if conflict := must(r.SyncEnv(ctx, env, true)); !conflict {
			t.Fatalf("no conflict with a %s link", state)
		}
		if l := getLink(t, r); l.Source != app.EcosystemSourceLink || string(l.KeySealed.Reveal()) != "sealed" {
			t.Fatalf("a conflict wrote: %+v", l)
		}
	}
	if err := r.Unlink(ctx, nil); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `update identity.ecosystem_link set not_before = null`)
	if conflict := must(r.SyncEnv(ctx, env, true)); conflict {
		t.Fatal("conflict with an unlinked row")
	}
	l := getLink(t, r)
	dbThreshold(t, pool, l.NotBefore)
	if l.Source != app.EcosystemSourceEnv || l.State != domain.LinkLinked || l.KeySealed.IsSet() ||
		l.ResourceID != "" || l.Issuer != env.Issuer || l.Audience != env.Audience {
		t.Fatalf("env over unlinked = %+v", l)
	}

	// The same configuration again keeps the cursor, the agents and a refusal.
	apply(t, r, nil, "c1", domain.FeedChanges{Agents: []domain.AgentChange{{AgentID: agentA, State: domain.AgentRetired}}})
	must(r.SetState(ctx, generationOf(t, r), domain.LinkRefused, nil))
	exec(t, pool, `update identity.ecosystem_link set not_before = null`)
	before := getLink(t, r)
	if conflict := must(r.SyncEnv(ctx, env, true)); conflict {
		t.Fatal("conflict with itself")
	}
	l = getLink(t, r)
	if l.State != domain.LinkRefused || l.FeedCursor == nil || *l.FeedCursor != "c1" || l.Generation != before.Generation ||
		!l.NotBefore.IsZero() || getAgent(t, agents, agentA) == nil {
		t.Fatalf("after the same env = %+v", l)
	}
	moved := env
	moved.Endpoints.Events, moved.RegistryURL = "https://reg2.internal/events", "https://reg2.internal"
	must(r.SyncEnv(ctx, moved, true))
	if l = getLink(t, r); l.Endpoints != moved.Endpoints || l.Generation <= before.Generation || l.FeedCursor == nil {
		t.Fatalf("after new addresses = %+v", l)
	}

	for i, change := range []func(*app.EcosystemLink){
		func(l *app.EcosystemLink) { l.Issuer = "https://new.example" },
		func(l *app.EcosystemLink) { l.Audience = "https://new.example/mcp" },
	} {
		change(&env)
		exec(t, pool, `update identity.ecosystem_link set not_before = null`)
		before = getLink(t, r)
		if conflict := must(r.SyncEnv(ctx, env, true)); conflict {
			t.Fatal("conflict")
		}
		l = getLink(t, r)
		if l.State != domain.LinkLinked || l.FeedCursor != nil || l.FeedOKAt != nil || l.Generation <= before.Generation {
			t.Fatalf("change %d: %+v", i, l)
		}
		if getAgent(t, agents, agentA) != nil {
			t.Fatalf("change %d: the agents were kept", i)
		}
		dbThreshold(t, pool, l.NotBefore)
		apply(t, r, nil, "c1", domain.FeedChanges{Agents: []domain.AgentChange{{AgentID: agentA, State: domain.AgentRetired}}})
	}
}

// A replica without the resource key cannot tell whether revocations were missed: it keeps a refusal
// and its last success. A linked row forgets the success, so that only a keyed replica stores it.
func TestSyncEnvWithoutAKey(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	r := a.EcosystemLinks
	env := ecoLink(app.EcosystemSourceEnv)
	must(r.SyncEnv(ctx, env, true))
	apply(t, r, nil, "c1", domain.FeedChanges{})
	must(r.SetState(ctx, generationOf(t, r), domain.LinkRefused, nil))
	before := getLink(t, r)

	if conflict := must(r.SyncEnv(ctx, env, false)); conflict {
		t.Fatal("conflict with itself")
	}
	l := getLink(t, r)
	if l.State != domain.LinkRefused || l.Generation != before.Generation || !l.NotBefore.Equal(before.NotBefore) ||
		l.FeedCursor == nil || *l.FeedCursor != "c1" || l.FeedOKAt == nil || !l.FeedOKAt.Equal(*before.FeedOKAt) {
		t.Fatalf("refused, without a key = %+v", l)
	}

	must(r.SetState(ctx, generationOf(t, r), domain.LinkLinked, nil))
	must(r.SyncEnv(ctx, env, false))
	if l = getLink(t, r); l.State != domain.LinkLinked || l.FeedOKAt != nil {
		t.Fatalf("linked, without a key = %+v", l)
	}
}

func TestSyncEnvFirstStartAndStaleLinking(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r := a.EcosystemLinks
	env := ecoLink(app.EcosystemSourceEnv)

	if conflict := must(r.SyncEnv(ctx, env, true)); conflict {
		t.Fatal("conflict with nothing")
	}
	l := getLink(t, r)
	if l.Source != app.EcosystemSourceEnv || l.State != domain.LinkLinked || !l.NotBefore.IsZero() || l.FeedCursor != nil {
		t.Fatalf("first env = %+v", l)
	}
	exec(t, pool, `delete from identity.ecosystem_link`)
	begin(t, r, ecoLink(app.EcosystemSourceLink))
	exec(t, pool, `update identity.ecosystem_link set updated_at = now() - interval '6 minutes'`)
	if conflict := must(r.SyncEnv(ctx, env, true)); conflict {
		t.Fatal("conflict with an abandoned linking row")
	}
	l = getLink(t, r)
	if l.Source != app.EcosystemSourceEnv || l.State != domain.LinkLinked {
		t.Fatalf("env over abandoned = %+v", l)
	}
	dbThreshold(t, pool, l.NotBefore)

	if err := r.Unlink(ctx, nil); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `update identity.ecosystem_link set not_before = null`)
	must(r.SyncEnv(ctx, env, true))
	dbThreshold(t, pool, getLink(t, r).NotBefore)
}

// The window is past the longest a call token is accepted: 2 * (60 min + 30 s) = 121 min.
func TestSweepKeepsRetired(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	rows := []struct {
		id, state, notBefore string
		keep                 bool
	}{
		{"a0000000-0000-4000-8000-000000000001", "active", "now() - interval '122 minutes'", false},
		{"a0000000-0000-4000-8000-000000000002", "active", "null", false},
		{"a0000000-0000-4000-8000-000000000003", "active", "now() - interval '120 minutes'", true},
		{"a0000000-0000-4000-8000-000000000004", "suspended", "now() - interval '2 days'", true},
		{"a0000000-0000-4000-8000-000000000005", "suspended", "null", true},
		{"a0000000-0000-4000-8000-000000000006", "retired", "now() - interval '2 days'", true},
		{"a0000000-0000-4000-8000-000000000007", "retired", "null", true},
	}
	for _, row := range rows {
		exec(t, pool, `insert into identity.ecosystem_agents (agent_id, state, not_before) values ($1, $2, `+row.notBefore+`)`, row.id, row.state)
	}
	// One row per statement: the sweep goes on until nothing is left.
	a.EcosystemAgents.(*pgEcosystemAgents).batch = 1
	n, err := a.EcosystemAgents.Sweep(ctx)
	if err != nil || n != 2 {
		t.Fatalf("Sweep = %d, %v", n, err)
	}
	for _, row := range rows {
		if got := getAgent(t, a.EcosystemAgents, row.id) != nil; got != row.keep {
			t.Errorf("%s %s %s: kept = %v", row.id, row.state, row.notBefore, got)
		}
	}
}

func TestGetTellsAnAbandonedEcosystemAttempt(t *testing.T) {
	pool, a := setup(t)
	r := a.EcosystemLinks
	begin(t, r, ecoLink(app.EcosystemSourceLink))
	if getLink(t, r).Abandoned {
		t.Fatal("a fresh attempt is abandoned")
	}
	exec(t, pool, `update identity.ecosystem_link set updated_at = now() - interval '6 minutes'`)
	if !getLink(t, r).Abandoned {
		t.Fatal("an old attempt is not abandoned")
	}
	exec(t, pool, `update identity.ecosystem_link set state = 'linked'`)
	if getLink(t, r).Abandoned {
		t.Fatal("a standing link is abandoned")
	}
}

// An env row left behind by removed CALL_TOKEN_* variables does not block a link string.
func TestBeginLinkReplacesAnEnvRow(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r := a.EcosystemLinks
	must(r.SyncEnv(ctx, ecoLink(app.EcosystemSourceEnv), true))
	for _, state := range []string{"linked", "refused", "unlinked"} {
		exec(t, pool, `update identity.ecosystem_link set source = 'env', state = $1, updated_at = now()`, state)
		before := getLink(t, r)
		if _, ok := begin(t, r, ecoLink(app.EcosystemSourceLink)); !ok {
			t.Fatalf("a %s env row was kept", state)
		}
		l := getLink(t, r)
		if l.Source != app.EcosystemSourceLink || l.State != domain.LinkLinking || l.Generation <= before.Generation {
			t.Fatalf("over a %s env row = %+v", state, l)
		}
	}
}

func TestGenerationIsNeverReused(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r := a.EcosystemLinks
	var highest int64
	grew := func(step string) {
		t.Helper()
		g := generationOf(t, r)
		if g <= highest {
			t.Fatalf("%s: generation %d, seen %d", step, g, highest)
		}
		highest = g
	}
	start := func() {
		t.Helper()
		if _, ok := begin(t, r, ecoLink(app.EcosystemSourceLink)); !ok {
			t.Fatal("BeginLink refused")
		}
	}
	start()
	grew("begin")
	if err := r.CompleteLink(ctx, current(t, r), nil, nil); err != nil {
		t.Fatal(err)
	}
	grew("complete")
	if err := r.Unlink(ctx, nil); err != nil {
		t.Fatal(err)
	}
	grew("unlink")
	start()
	grew("begin again")
	abort(t, r)
	start()
	grew("begin after abort")
	// ... also when the abort deletes the row.
	exec(t, pool, `update identity.ecosystem_link set not_before = null`)
	abort(t, r)
	if l := must(r.Get(ctx)); l != nil {
		t.Fatalf("after abort = %+v", l)
	}
	start()
	grew("begin after a deleted row")
}

// An aborted attempt does not take the revocation state of the earlier link with it.
func TestAbortLinkKeepsTheThreshold(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r := a.EcosystemLinks
	linked(t, r, []byte("sealed"))
	if err := r.Unlink(ctx, nil); err != nil {
		t.Fatal(err)
	}
	threshold := getLink(t, r).NotBefore
	l := ecoLink(app.EcosystemSourceLink)
	l.KeySealed = kernel.NewSecretBytes([]byte("attempt"))
	begin(t, r, l)
	exec(t, pool, `update identity.ecosystem_link set feed_cursor = 'c', feed_ok_at = now()`)
	before := getLink(t, r)
	abort(t, r)
	after := getLink(t, r)
	if after.State != domain.LinkUnlinked || after.KeySealed.IsSet() || after.FeedCursor != nil || after.FeedOKAt != nil ||
		threshold.IsZero() || !after.NotBefore.Equal(threshold) || after.Generation <= before.Generation {
		t.Fatalf("after abort = %+v, threshold was %v", after, threshold)
	}

	// Nothing to keep: the fresh row goes.
	exec(t, pool, `delete from identity.ecosystem_link`)
	begin(t, r, l)
	abort(t, r)
	if l := must(r.Get(ctx)); l != nil {
		t.Fatalf("after aborting a fresh attempt = %+v", l)
	}
}

// A poll of the previous link, still in flight across a relink, writes nothing to the new one.
func TestStaleGenerationWritesNothing(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r, agents := a.EcosystemLinks, a.EcosystemAgents
	linked(t, r, []byte("sealed"))
	old := generationOf(t, r)
	if err := r.Unlink(ctx, nil); err != nil {
		t.Fatal(err)
	}
	linked(t, r, []byte("sealed again"))
	before := getLink(t, r)

	audit := []kernel.AuditEntry{{Action: "ecosystem.stale"}}
	// The new link has no cursor yet either: only the generation tells the two apart.
	ch := domain.FeedChanges{
		Agents:        []domain.AgentChange{{AgentID: agentA, State: domain.AgentRetired}},
		LinkNotBefore: before.NotBefore.Add(time.Minute),
	}
	if must(r.ApplyFeed(ctx, old, nil, "old", ch, audit)) {
		t.Fatal("ApplyFeed with an old generation applied")
	}
	if must(r.SetState(ctx, old, domain.LinkRefused, audit)) {
		t.Fatal("SetState with an old generation changed")
	}
	if must(r.Resync(ctx, old, "old-head", audit)) {
		t.Fatal("Resync with an old generation changed")
	}
	if after := getLink(t, r); after.FeedCursor != nil || after.FeedOKAt != nil || after.State != domain.LinkLinked ||
		!after.NotBefore.Equal(before.NotBefore) || after.Generation != before.Generation {
		t.Fatalf("a stale writer wrote: %+v", after)
	}
	if getAgent(t, agents, agentA) != nil {
		t.Fatal("a stale writer changed an agent")
	}
	if n := count(t, pool, `select count(*) from platform.audit_log where action = 'ecosystem.stale'`); n != 0 {
		t.Fatalf("%d audit records of stale writes", n)
	}
	if !must(r.Resync(ctx, before.Generation, "head", audit)) {
		t.Fatal("Resync with the current generation did not change")
	}
}

// An attempt that took over 5 min and was replaced can neither complete nor abort the newer one.
func TestReplacedLinkAttemptIsLost(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r := a.EcosystemLinks
	slow := ecoLink(app.EcosystemSourceLink)
	slow.KeySealed = kernel.NewSecretBytes([]byte("slow"))
	slow.Generation, _ = begin(t, r, slow)
	exec(t, pool, `update identity.ecosystem_link set updated_at = now() - interval '6 minutes'`)
	newer := ecoLink(app.EcosystemSourceLink)
	newer.Issuer, newer.KeySealed = "https://newer.example", kernel.NewSecretBytes([]byte("newer"))
	gen, ok := begin(t, r, newer)
	if !ok || gen <= slow.Generation {
		t.Fatalf("the newer attempt = %d, %v", gen, ok)
	}
	newer.Generation = gen
	before := getLink(t, r)

	err := r.CompleteLink(ctx, slow, []kernel.AuditEntry{{Action: "ecosystem.linked"}},
		[]kernel.Event{{Type: "test.event", Payload: map[string]any{"x": 1}}})
	if !errors.Is(err, app.ErrLinkAttemptLost) {
		t.Fatalf("CompleteLink of a replaced attempt = %v", err)
	}
	if err := r.AbortLink(ctx, slow.Generation); err != nil {
		t.Fatal(err)
	}
	if after := getLink(t, r); !reflect.DeepEqual(before, after) {
		t.Fatalf("the newer attempt was touched: %+v", after)
	}
	if n := count(t, pool, `select (select count(*) from platform.audit_log) + (select count(*) from platform.outbox)`); n != 0 {
		t.Fatalf("%d records of a lost attempt", n)
	}
	if err := r.CompleteLink(ctx, newer, nil, nil); err != nil {
		t.Fatal(err)
	}
	if l := getLink(t, r); l.State != domain.LinkLinked || l.Issuer != newer.Issuer || string(l.KeySealed.Reveal()) != "newer" {
		t.Fatalf("the newer link = %+v", l)
	}
}

// Attempts racing to replace an abandoned one: one wins, and the abandoned one can do nothing.
func TestConcurrentBeginLinkReplaces(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r := a.EcosystemLinks
	stale := ecoLink(app.EcosystemSourceLink)
	stale.Generation, _ = begin(t, r, stale)
	if l := getLink(t, r); !l.NotBefore.IsZero() {
		t.Fatalf("a first attempt has a threshold: %v", l.NotBefore)
	}
	exec(t, pool, `update identity.ecosystem_link set updated_at = now() - interval '6 minutes'`)

	var wg sync.WaitGroup
	gens := make([]int64, 2)
	won := make([]bool, 2)
	errs := make([]error, 2)
	for i := range won {
		wg.Go(func() { gens[i], won[i], errs[i] = r.BeginLink(ctx, ecoLink(app.EcosystemSourceLink)) })
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || won[0] == won[1] {
		t.Fatalf("BeginLink twice at once = %v %v", won, errs)
	}
	before := getLink(t, r)
	if before.Generation != max(gens[0], gens[1]) {
		t.Fatalf("generations %v, stored %d", gens, before.Generation)
	}
	dbThreshold(t, pool, before.NotBefore)
	if err := r.CompleteLink(ctx, stale, nil, nil); !errors.Is(err, app.ErrLinkAttemptLost) {
		t.Fatalf("stale CompleteLink = %v", err)
	}
	if err := r.AbortLink(ctx, stale.Generation); err != nil {
		t.Fatal(err)
	}
	if after := getLink(t, r); !reflect.DeepEqual(before, after) {
		t.Fatalf("the winner was touched: %+v", after)
	}
}

// Replacing a link refuses the tokens issued under it, even when the new attempt is aborted.
func TestReplacingALinkKeepsRefusing(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r, agents := a.EcosystemLinks, a.EcosystemAgents
	for _, row := range []string{
		`source = 'env', state = 'linked'`,
		`source = 'env', state = 'refused'`,
		`source = 'link', state = 'unlinked'`,
		`source = 'link', state = 'linking', updated_at = now() - interval '6 minutes'`,
	} {
		exec(t, pool, `delete from identity.ecosystem_link`)
		must(r.SyncEnv(ctx, ecoLink(app.EcosystemSourceEnv), true))
		apply(t, r, nil, "c1", domain.FeedChanges{Agents: []domain.AgentChange{{AgentID: agentA, State: domain.AgentRetired}}})
		exec(t, pool, `update identity.ecosystem_link set not_before = null, `+row)

		var replacedAt time.Time
		if err := pool.QueryRow(ctx, `select now()`).Scan(&replacedAt); err != nil {
			t.Fatal(err)
		}
		gen, ok := begin(t, r, ecoLink(app.EcosystemSourceLink))
		if !ok {
			t.Fatalf("%s: not replaced", row)
		}
		if getAgent(t, agents, agentA) != nil {
			t.Fatalf("%s: the agents were kept", row)
		}
		if err := r.AbortLink(ctx, gen); err != nil {
			t.Fatal(err)
		}
		l := getLink(t, r)
		if l.State != domain.LinkUnlinked || l.NotBefore.Before(replacedAt) {
			t.Fatalf("%s: after abort = %+v, replaced at %v", row, l, replacedAt)
		}
	}
}

// fakeBox "seals" by prefixing the name of its key: only that box opens the result.
type fakeBox string

func (b fakeBox) Seal(plain string) ([]byte, error) { return []byte(string(b) + plain), nil }

func (b fakeBox) Open(sealed []byte) (string, error) {
	plain, ok := strings.CutPrefix(string(sealed), string(b))
	if !ok {
		return "", errors.New("sealed with another key")
	}
	return plain, nil
}

func TestResealKeyEcosystem(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	r := a.EcosystemLinks
	old, cur, third := fakeBox("k1:"), fakeBox("k2:"), fakeBox("k3:")

	if out := must(r.ResealKey(ctx, old, cur)); out.Kind != "" {
		t.Fatalf("no row: %+v", out)
	}
	linked(t, r, must(old.Seal("the resource key")))
	before := getLink(t, r)
	if out := must(r.ResealKey(ctx, old, cur)); out.Kind != kernel.ResealResealed {
		t.Fatalf("first run: %+v", out)
	}
	after := getLink(t, r)
	if plain, err := cur.Open(after.KeySealed.Reveal()); err != nil || plain != "the resource key" {
		t.Fatalf("after reseal: %v", err)
	}
	if after.Generation != before.Generation {
		t.Fatal("a re-seal is not a change of the link")
	}
	if out := must(r.ResealKey(ctx, old, cur)); out.Kind != kernel.ResealCurrent {
		t.Fatalf("second run: %+v", out)
	}
	if out := must(r.ResealKey(ctx, old, third)); out.Kind != kernel.ResealUnreadable {
		t.Fatalf("neither key opens: %+v", out)
	}
	if err := r.Unlink(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if out := must(r.ResealKey(ctx, old, cur)); out.Kind != "" {
		t.Fatalf("no key: %+v", out)
	}
}

func TestSetStateOnlyLinkedOrRefused(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	r := a.EcosystemLinks
	linked(t, r, []byte("sealed"))
	before := getLink(t, r)
	for _, s := range []domain.LinkState{domain.LinkLinking, domain.LinkUnlinked, "", "other"} {
		changed, err := r.SetState(ctx, before.Generation, s, []kernel.AuditEntry{{Action: "ecosystem.link_refused"}})
		if err == nil || changed {
			t.Fatalf("SetState(%q) = %v, %v, want an error", s, changed, err)
		}
	}
	if l := getLink(t, r); l.State != domain.LinkLinked {
		t.Fatalf("state = %s", l.State)
	}
	if n := count(t, pool, `select count(*) from platform.audit_log`); n != 0 {
		t.Fatalf("audit records: %d", n)
	}
}

func TestBeginLinkEcosystemSource(t *testing.T) {
	_, a := setup(t)
	r := a.EcosystemLinks
	l := ecoLink(app.EcosystemSourceEnv)
	gen, ok := begin(t, r, l)
	if !ok {
		t.Fatal("BeginLink lost")
	}
	if got := getLink(t, r).Source; got != app.EcosystemSourceLink {
		t.Fatalf("source = %q, want link", got)
	}
	l.Generation = gen
	if err := r.CompleteLink(context.Background(), l, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := getLink(t, r).Source; got != app.EcosystemSourceLink {
		t.Fatalf("source after CompleteLink = %q, want link", got)
	}
}

// The rows are locked in agent id order, as other writers of many of them should, whatever order the
// page has.
func TestApplyFeedEcosystemOrder(t *testing.T) {
	pool, a := setup(t)
	r := a.EcosystemLinks
	linked(t, r, []byte("sealed"))
	exec(t, pool, `create table identity.test_order (n serial, agent_id uuid)`)
	exec(t, pool, `create function identity.test_order() returns trigger language plpgsql as
    $$ begin insert into identity.test_order (agent_id) values (new.agent_id); return new; end $$`)
	exec(t, pool, `create trigger test_order before insert on identity.ecosystem_agents
    for each row execute function identity.test_order()`)

	ch := domain.FeedChanges{Agents: []domain.AgentChange{{AgentID: agentC}, {AgentID: agentA}, {AgentID: agentB}}}
	if !apply(t, r, nil, "c1", ch) {
		t.Fatal("ApplyFeed lost")
	}
	var got string
	if err := pool.QueryRow(context.Background(),
		`select string_agg(agent_id::text, ',' order by n) from identity.test_order`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := agentA + "," + agentB + "," + agentC; got != want {
		t.Fatalf("order = %s, want %s", got, want)
	}
	if ch.Agents[0].AgentID != agentC {
		t.Fatal("the caller's changes were reordered")
	}
}
