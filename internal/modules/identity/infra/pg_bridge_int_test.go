//go:build integration

package infra

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	delegationA = "aaaaaaaa-1111-4111-8111-111111111111"
	delegationB = "bbbbbbbb-2222-4222-8222-222222222222"
)

func audited(t *testing.T, pool *pgxpool.Pool, action string) int {
	t.Helper()
	return count(t, pool, `select count(*) from platform.audit_log where action = $1`, action)
}

func auditOf(action string) []kernel.AuditEntry { return []kernel.AuditEntry{{Action: action}} }

// badAudit fails the insert of the record, to show that the change rolls back with it.
func badAudit() []kernel.AuditEntry {
	actor := "not-a-uuid"
	return []kernel.AuditEntry{{Action: "ecosystem.broken", ActorID: &actor}}
}

func aBridge(key string) app.Bridge {
	return app.Bridge{
		AgentID: agentA, State: domain.BridgePending, KeySealed: kernel.NewSecretBytes([]byte(key)),
		Thumbprint: "tp", LinkGeneration: 7, Needs: []domain.BridgeNeed{},
	}
}

func getBridge(t *testing.T, r app.BridgeRepository) app.Bridge {
	t.Helper()
	b, err := r.Get(context.Background())
	if err != nil || b == nil {
		t.Fatalf("Get = %v, %v", b, err)
	}
	return *b
}

func TestBridgeRepositoryCreateOnce(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	if b := must(a.Bridge.Get(ctx)); b != nil {
		t.Fatalf("bridge before any: %+v", b)
	}
	if _, err := a.Bridge.Create(ctx, aBridge("k"), badAudit()); err == nil || must(a.Bridge.Get(ctx)) != nil {
		t.Fatalf("a failed audit must store nothing: %v", err)
	}
	for i, want := range []bool{true, false} {
		created, err := a.Bridge.Create(ctx, aBridge("k"), auditOf("ecosystem.bridge_created"))
		if err != nil || created != want {
			t.Fatalf("create %d = %v, %v", i, created, err)
		}
	}
	b := getBridge(t, a.Bridge)
	if b.AgentID != agentA || b.State != domain.BridgePending || string(b.KeySealed.Reveal()) != "k" || b.Thumbprint != "tp" ||
		b.LinkGeneration != 7 || len(b.Needs) != 0 || b.NeedsVersion != 0 || b.RegisteredVersion != nil || b.CardStatus != "" ||
		b.RegisteredAt != nil || audited(t, pool, "ecosystem.bridge_created") != 1 {
		t.Fatalf("bridge %+v", b)
	}

	if err := a.Bridge.RecordRegistration(ctx, "tp", 3, "", false); err != nil {
		t.Fatal(err)
	}
	if b = getBridge(t, a.Bridge); b.RegisteredVersion == nil || *b.RegisteredVersion != 3 || b.CardStatus != "" ||
		b.RegisteredAt == nil || b.State != domain.BridgePending {
		t.Fatalf("after registration %+v", b)
	}
	if err := a.Bridge.RecordRegistration(ctx, "tp", 4, domain.CardPublished, true); err != nil {
		t.Fatal(err)
	}
	if err := a.Bridge.RecordRegistration(ctx, "tp", 5, domain.CardPending, false); err != nil {
		t.Fatal(err)
	}
	if b = getBridge(t, a.Bridge); *b.RegisteredVersion != 5 || b.CardStatus != domain.CardPending || b.State != domain.BridgeActive {
		t.Fatalf("an active bridge stays active: %+v", b)
	}
}

func TestBridgeSetNeedsBumpsVersionOnlyOnChange(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	needs := []domain.BridgeNeed{{Server: "ext", ServerName: "Extractor", AgentID: agentB, Skills: []string{"x", "y"}}}
	set := func(n []domain.BridgeNeed, version int64, changed bool) {
		t.Helper()
		v, c, err := a.Bridge.SetNeeds(ctx, n)
		if err != nil || v != version || c != changed {
			t.Fatalf("SetNeeds = %d, %v, %v, want %d, %v", v, c, err, version, changed)
		}
	}
	set(needs, 0, false) // no bridge
	must(a.Bridge.Create(ctx, aBridge("k"), nil))
	set(nil, 0, false)
	set(needs, 1, true)
	set(needs, 1, false)
	if got := getBridge(t, a.Bridge); !reflect.DeepEqual(got.Needs, needs) || got.NeedsVersion != 1 {
		t.Fatalf("needs %+v", got.Needs)
	}
	set([]domain.BridgeNeed{}, 2, true)
}

// bridgeRows counts what the bridge keeps of one person.
func bridgeRows(t *testing.T, pool *pgxpool.Pool, userID string) [3]int {
	t.Helper()
	return [3]int{
		count(t, pool, `select count(*) from identity.bridge_delegations where user_id = $1`, userID),
		count(t, pool, `select count(*) from identity.bridge_consents where user_id = $1`, userID),
		count(t, pool, `select count(*) from identity.bridge_logins where user_id = $1`, userID),
	}
}

func aConsent(userID, request string, next, expires time.Time) app.BridgeConsent {
	return app.BridgeConsent{
		UserID: userID, ConsentRequestID: request, Server: "ext", AgentID: agentB, Scope: "x y",
		Interval: 5 * time.Second, NextPollAt: next, ExpiresAt: expires,
	}
}

func aLogin(userID, state string, expires time.Time) app.BridgeLogin {
	return app.BridgeLogin{
		State: kernel.NewSecret(state), CodeVerifier: kernel.NewSecret("v-" + state), Nonce: kernel.NewSecret("n-" + state),
		UserID: userID, Server: "ext", StartedAt: expires.Add(-10 * time.Minute), ExpiresAt: expires,
	}
}

// fillBridgeRows gives the person one row in each of the three tables.
func fillBridgeRows(t *testing.T, a Adapters, userID string) {
	t.Helper()
	ctx := context.Background()
	if err := a.BridgeDelegations.Put(ctx, userID, delegationA, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.BridgeConsents.Put(ctx, aConsent(userID, "cr-"+userID, t0, t0.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := a.BridgeLogins.Insert(ctx, aLogin(userID, "dlg."+userID, time.Now().Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
}

func TestBridgeDeleteRemovesPeopleRows(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "bridge-u")
	must(a.Bridge.Create(ctx, aBridge("k"), nil))
	fillBridgeRows(t, a, u.ID)
	if err := a.Bridge.Delete(ctx, "tp", badAudit()); err == nil || must(a.Bridge.Get(ctx)) == nil || bridgeRows(t, pool, u.ID) != [3]int{1, 1, 1} {
		t.Fatalf("a failed audit must delete nothing: %v", err)
	}
	for range 2 { // the second time there is nothing to remove, and nothing to record
		if err := a.Bridge.Delete(ctx, "tp", auditOf("ecosystem.bridge_removed")); err != nil {
			t.Fatal(err)
		}
	}
	if must(a.Bridge.Get(ctx)) != nil || bridgeRows(t, pool, u.ID) != [3]int{} || audited(t, pool, "ecosystem.bridge_removed") != 1 {
		t.Fatalf("rows %v", bridgeRows(t, pool, u.ID))
	}
}

func TestBridgeResealKey(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	oldBox, newBox := testBox{"old"}, testBox{"new"}
	out, err := a.Bridge.ResealKey(ctx, oldBox, newBox)
	if err != nil || out.Kind != "" {
		t.Fatalf("without a bridge: %+v %v", out, err)
	}
	sealed := must(oldBox.Seal("pem"))
	must(a.Bridge.Create(ctx, aBridge(string(sealed)), nil))
	if out, err = a.Bridge.ResealKey(ctx, oldBox, newBox); err != nil || out.Kind != kernel.ResealResealed {
		t.Fatalf("%+v %v", out, err)
	}
	if plain, err := newBox.Open(getBridge(t, a.Bridge).KeySealed.Reveal()); err != nil || plain != "pem" {
		t.Fatalf("the new key does not open it: %v", err)
	}
	if out, err = a.Bridge.ResealKey(ctx, oldBox, newBox); err != nil || out.Kind != kernel.ResealCurrent {
		t.Fatalf("again: %+v %v", out, err)
	}
}

type testBox struct{ key string }

func (b testBox) Seal(p string) ([]byte, error) { return []byte(b.key + ":" + p), nil }

func (b testBox) Open(s []byte) (string, error) {
	pre := b.key + ":"
	if len(s) < len(pre) || string(s[:len(pre)]) != pre {
		return "", errors.New("bad key")
	}
	return string(s[len(pre):]), nil
}

func delegationOf(t *testing.T, a Adapters, userID string) (string, bool) {
	t.Helper()
	id, found, err := a.BridgeDelegations.Get(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return id, found
}

func TestBridgeDelegationsPutDeletesConsent(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "bridge-u")
	if _, found := delegationOf(t, a, u.ID); found {
		t.Fatal("delegation before any")
	}
	if _, found := delegationOf(t, a, "nonsense"); found {
		t.Fatal("delegation of a malformed id")
	}
	if err := a.BridgeConsents.Put(ctx, aConsent(u.ID, "cr-1", t0, t0.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := a.BridgeDelegations.Put(ctx, u.ID, delegationA, badAudit()); err == nil || bridgeRows(t, pool, u.ID) != [3]int{0, 1, 0} {
		t.Fatalf("a failed audit must change nothing: %v", err)
	}
	for _, id := range []string{delegationA, delegationB} {
		if err := a.BridgeDelegations.Put(ctx, u.ID, id, auditOf("ecosystem.delegation_saved")); err != nil {
			t.Fatal(err)
		}
	}
	if id, _ := delegationOf(t, a, u.ID); id != delegationB || bridgeRows(t, pool, u.ID) != [3]int{1, 0, 0} ||
		audited(t, pool, "ecosystem.delegation_saved") != 2 {
		t.Fatalf("delegation %q, rows %v", id, bridgeRows(t, pool, u.ID))
	}
}

func TestBridgeDelegationsForgetOnlySameID(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "bridge-u")
	if err := a.BridgeDelegations.Put(ctx, u.ID, delegationB, nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{delegationA, delegationB, delegationB} {
		if err := a.BridgeDelegations.Forget(ctx, u.ID, id, auditOf("ecosystem.delegation_dropped")); err != nil {
			t.Fatal(err)
		}
		if _, found := delegationOf(t, a, u.ID); found != (id == delegationA) {
			t.Fatalf("after forgetting %s: found %v", id, found)
		}
	}
	if n := audited(t, pool, "ecosystem.delegation_dropped"); n != 1 {
		t.Fatalf("%d records", n)
	}
}

func TestBridgeConsentsDueSkipsDeniedAndDeletesExpired(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	users := map[string]string{}
	for _, name := range []string{"due", "earlier", "later", "denied", "expired"} {
		users[name] = newUser(t, a, "c-"+name).ID
	}
	put := func(name string, next, expires time.Time) {
		t.Helper()
		if err := a.BridgeConsents.Put(ctx, aConsent(users[name], "cr-"+name, next, expires)); err != nil {
			t.Fatal(err)
		}
	}
	hour := t0.Add(time.Hour)
	put("due", t0, hour)
	put("earlier", t0.Add(-time.Minute), hour)
	put("later", t0.Add(time.Minute), hour)
	put("denied", t0.Add(-time.Hour), hour)
	put("expired", t0.Add(-time.Hour), t0)
	if err := a.BridgeConsents.Deny(ctx, users["denied"], "cr-denied"); err != nil {
		t.Fatal(err)
	}
	due := func(limit int) []app.BridgeConsent {
		t.Helper()
		got, err := a.BridgeConsents.Due(ctx, t0, limit)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := due(10)
	want := []app.BridgeConsent{aConsent(users["earlier"], "cr-earlier", t0.Add(-time.Minute), hour), aConsent(users["due"], "cr-due", t0, hour)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("due %+v", got)
	}
	if len(due(1)) != 1 || count(t, pool, `select count(*) from identity.bridge_consents`) != 4 {
		t.Fatal("limit, or the expired one stays")
	}
	denied := must(a.BridgeConsents.Get(ctx, users["denied"]))
	if denied == nil || !denied.Denied || must(a.BridgeConsents.Get(ctx, users["expired"])) != nil {
		t.Fatalf("denied %+v", denied)
	}

	// An answer about an older request leaves its successor alone.
	id := users["due"]
	for _, err := range []error{
		a.BridgeConsents.Reschedule(ctx, id, "cr-old", t0.Add(time.Hour), time.Minute),
		a.BridgeConsents.Deny(ctx, id, "cr-old"),
		a.BridgeConsents.Delete(ctx, id, "cr-old"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if c := must(a.BridgeConsents.Get(ctx, id)); c == nil || !reflect.DeepEqual(*c, want[1]) {
		t.Fatalf("changed by an older answer: %+v", c)
	}
	if err := a.BridgeConsents.Reschedule(ctx, id, "cr-due", t0.Add(10*time.Second), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if c := must(a.BridgeConsents.Get(ctx, id)); !c.NextPollAt.Equal(t0.Add(10*time.Second)) || c.Interval != 10*time.Second {
		t.Fatalf("rescheduled %+v", c)
	}
	// A new request replaces the denied one.
	put("denied", t0, hour)
	if c := must(a.BridgeConsents.Get(ctx, users["denied"])); c.Denied {
		t.Fatal("still denied")
	}
	if err := a.BridgeConsents.Delete(ctx, id, "cr-due"); err != nil || must(a.BridgeConsents.Get(ctx, id)) != nil {
		t.Fatalf("delete: %v", err)
	}
}

func TestBridgeLoginsConsumeOnce(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "bridge-u")
	insert := func(state string, expires time.Time) app.BridgeLogin {
		t.Helper()
		l := aLogin(u.ID, state, expires.UTC().Truncate(time.Microsecond))
		if err := a.BridgeLogins.Insert(ctx, l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	insert("dlg.expired", time.Now().Add(-time.Hour))
	want := insert("dlg.one", time.Now().Add(time.Hour))
	if n := count(t, pool, `select count(*) from identity.bridge_logins`); n != 1 {
		t.Fatalf("expired rows go on insert: %d", n)
	}
	got := must(a.BridgeLogins.Consume(ctx, "dlg.one"))
	if got == nil || got.State.Reveal() != "dlg.one" || got.CodeVerifier.Reveal() != want.CodeVerifier.Reveal() ||
		got.Nonce.Reveal() != want.Nonce.Reveal() || got.UserID != u.ID || got.Server != "ext" ||
		!got.StartedAt.Equal(want.StartedAt) || !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Fatalf("consumed %+v", got)
	}
	if must(a.BridgeLogins.Consume(ctx, "dlg.one")) != nil {
		t.Fatal("consumed twice")
	}
}

// disableOnly flags the person disabled without removing anything of theirs.
func disableOnly(t *testing.T, pool *pgxpool.Pool, userID string) {
	t.Helper()
	exec(t, pool, `update identity.users set disabled = true where id = $1`, userID)
}

func TestBridgeStoresNothingForADisabledOrUnknownPerson(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "bridge-off")
	disableOnly(t, pool, u.ID)
	for _, id := range []string{u.ID, noSuchID, "nonsense"} {
		if err := a.BridgeDelegations.Put(ctx, id, delegationA, auditOf("ecosystem.delegation_saved")); err != nil {
			t.Fatalf("delegation of %s: %v", id, err)
		}
		if err := a.BridgeConsents.Put(ctx, aConsent(id, "cr-1", t0, t0.Add(time.Hour))); err != nil {
			t.Fatalf("consent of %s: %v", id, err)
		}
		if err := a.BridgeLogins.Insert(ctx, aLogin(id, "dlg."+id, time.Now().Add(time.Hour))); err != nil {
			t.Fatalf("sign-in of %s: %v", id, err)
		}
	}
	rows := count(t, pool, `select (select count(*) from identity.bridge_delegations) +
    (select count(*) from identity.bridge_consents) + (select count(*) from identity.bridge_logins)`)
	if rows != 0 || audited(t, pool, "ecosystem.delegation_saved") != 0 {
		t.Fatalf("%d rows, %d records", rows, audited(t, pool, "ecosystem.delegation_saved"))
	}
}

// Rows that outlived a disable, however it came about, are not used.
func TestBridgeIgnoresRowsOfADisabledPerson(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "bridge-left")
	fillBridgeRows(t, a, u.ID)
	disableOnly(t, pool, u.ID)
	if id, found := delegationOf(t, a, u.ID); found {
		t.Errorf("delegation %s", id)
	}
	if c := must(a.BridgeConsents.Get(ctx, u.ID)); c != nil {
		t.Errorf("consent %+v", c)
	}
	if due := must(a.BridgeConsents.Due(ctx, t0, 10)); len(due) != 0 {
		t.Errorf("due %+v", due)
	}
	if l := must(a.BridgeLogins.Consume(ctx, "dlg."+u.ID)); l != nil {
		t.Errorf("sign-in of %s", l.UserID)
	}
}

// A disable that commits while a delegation is being stored wins: the store waits for the person's
// row and then sees the flag.
func TestBridgeDelegationPutWaitsForARunningDisable(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "bridge-race")
	tx := must(pool.Begin(ctx))
	defer func() { _ = tx.Rollback(ctx) }()
	must(tx.Exec(ctx, `update identity.users set disabled = true where id = $1`, u.ID))
	done := make(chan error, 1)
	go func() { done <- a.BridgeDelegations.Put(ctx, u.ID, delegationA, auditOf("ecosystem.delegation_saved")) }()
	select {
	case err := <-done:
		t.Fatalf("stored beside a running disable: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `select count(*) from identity.bridge_delegations`); n != 0 || audited(t, pool, "ecosystem.delegation_saved") != 0 {
		t.Fatalf("%d delegations", n)
	}
}

func TestBridgeWritesAreBoundToTheThumbprint(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	u := newUser(t, a, "bridge-u")
	must(a.Bridge.Create(ctx, aBridge("k"), nil))
	fillBridgeRows(t, a, u.ID)
	if err := a.Bridge.RecordRegistration(ctx, "tp-old", 3, domain.CardPublished, true); err != nil {
		t.Fatal(err)
	}
	if err := a.Bridge.Delete(ctx, "tp-old", auditOf("ecosystem.bridge_removed")); err != nil {
		t.Fatal(err)
	}
	b := getBridge(t, a.Bridge)
	if b.State != domain.BridgePending || b.CardStatus != "" || b.RegisteredAt != nil || b.RegisteredVersion != nil {
		t.Fatalf("an answer to another key was recorded: %+v", b)
	}
	if bridgeRows(t, pool, u.ID) != [3]int{1, 1, 1} || audited(t, pool, "ecosystem.bridge_removed") != 0 {
		t.Fatalf("a removal for another key: %v", bridgeRows(t, pool, u.ID))
	}
}
