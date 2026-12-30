//go:build compat

package compat_test

// The upgrade scenario: an image (COMPAT_UPGRADE_FROM) creates the state an operator has in
// production, the app container is swapped for the image under test (COMPAT_IMAGE) on the same
// database, and everything that must survive is checked without a reindex, a reconnect or a new
// token.
//
// COMPAT_UPGRADE_FROM defaults to COMPAT_IMAGE, and COMPAT_UPGRADE_FROM_CLI (the invocation prefix
// of the old image's CLI) to the CLI of the image under test (COMPAT_CLI, see harness.DefaultCLI).
// With the default (the same image on both sides) this is a RESTART test: the app is
// stopped and started again on its database. It is the real upgrade test when COMPAT_UPGRADE_FROM
// names an older release: make compat sets the reference (the published 2.4.0, REFERENCE_IMAGE in
// the Makefile, CLI mcp-registry) with the image built from this tree under test, so every new
// migration of 2.x is judged on the data the last release wrote; under make compat-reference-run
// both sides are the reference and it is a restart test. The scenario assumes nothing about the old
// image beyond its CLI invocation: what it creates goes through the CLI, REST, MCP and the fakes.
//
// What the old image creates: a shared_secret server with a secret, a pat_user server with a
// member's personal token, an oauth_user server with the member's connection (so a sealed access
// and refresh token exist), a member with an sk_ token, an indexed catalog (about thirty tools),
// calls in the call log with quota counters (every server has a daily limit), audit records, and a
// pending sign-in link of another person. After the swap:
//   - the app is healthy (SwapImage waits for /healthz), logs no error and no new first-start link,
//     and leaves the key check as it was;
//   - the token works on /mcp, and call_tool delivers the right credential to each upstream (the
//     shared secret, the member's token, the stored OAuth access token), and an access token that is
//     about to expire is refreshed with the STORED refresh token;
//   - search returns the same refs with the same scores, and search.documents is byte for byte the
//     same (a digest of the 2.x columns of every row, the embedding included; 0027_search_sources.sql
//     adds columns the reference does not have): nothing was reindexed;
//   - the call log, the quota counters and the audit rows of before are unchanged (a digest of every
//     row; of gateway.calls the columns before 0034, whose newer ones stay empty), the quota counter goes on counting;
//   - the pending link still signs in, a NEW sign-in works, and the web sessions of before the swap go
//     on working (the compatibility requirements would allow them to be lost; the images keep them,
//     which is pinned); schema_migrations and the key check are unchanged (decided migrations-2-6: the
//     migrations of this tree the old database lacks, 0020_replicas.sql, 0021_directory.sql, 0022_server_protocol.sql, 0023_call_outcomes.sql, 0024_oauth_client_metadata.sql, 0025_upstream_list_changed.sql, 0026_artifacts.sql, 0027_search_sources.sql, 0028_artifacts_imported_authors.sql, 0029_search_gin_pending.sql, 0030_tool_access.sql, 0031_identity_ecosystem.sql, 0032_catalog_ecosystem.sql, 0033_identity_ecosystem_link.sql, 0034_gateway_call_actor.sql, 0035_identity_bridge.sql, 0036_catalog_a2a.sql and 0037_gateway_call_bridge.sql, are added, nothing else),
//     and the old image's tokens keep working
//     (the enterprise image, COMPAT_EDITION=ee, applies the first migration of its own set and
//     nothing else);
//   - the other direction: a person, a token and a server created by the new image work;
//   - the unusual connection rows the old image leaves (handover_edges_test.go, also judged by the
//     hand-over scenarios between the reference and the image under test): an expired row that
//     keeps its refresh token, a member's refresh, a connect started before the swap and completed
//     after it (one past its window refused), a token without a refresh token from a server that had
//     no revoke URL at issue time, tokens without an expiry;
//   - last, a key rotation after the upgrade: the new image starts with a new SECRETS_KEY and the
//     old one as SECRETS_KEY_OLD, its CLI re-seals everything the old image sealed, it starts on the
//     new key alone, and the credentials of a shared_secret, a pat_user and an oauth_user server
//     still reach their upstreams, a refresh included (handover_edges_test.go).
// The app re-synchronises every server at start; the scenario waits for that to finish (and for the
// outbox to drain) before it compares the index, so a sync that rewrote documents would be seen.

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// upgradeSnapshot is what is recorded before the swap and compared after it.
type upgradeSnapshot struct {
	docs       map[string]string // search.documents: ref -> digest of the 2.x columns of the row (embedding included)
	calls      map[string]string // gateway.calls: id -> digest of the columns it had before 0034
	audit      map[string]string // platform.audit_log: id -> digest of the row
	auditMax   int64
	quota      string // gateway.quota, every row, in a fixed order
	migrations []string
	keyCheck   []byte
	hits       map[string][]catalogHit
}

func upgradeDigests(t *testing.T, s *harness.Stack, query string, args ...any) map[string]string {
	t.Helper()
	rows, err := s.DB.Query(t.Context(), query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		out[k] = v
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

var upgradeQueries = []string{"create an issue", "search tickets by text", "echo the arguments", "list things", "manage work items"}

func upgradeTake(t *testing.T, s *harness.Stack, token string) upgradeSnapshot {
	t.Helper()
	snap := upgradeSnapshot{hits: map[string][]catalogHit{}}
	snap.docs = upgradeDigests(t, s, `select ref, md5(row(d.ref, d.server, d.title, d.description, d.body, d.tsv, d.embedding, d.embed_failed_at, d.updated_at)::text) from search.documents d`)
	snap.calls = upgradeDigests(t, s, `select id::text, md5(row(c.id, c.user_id, c.token_id, c.server, c.tool, c.started_at, c.duration_ms, c.outcome, c.request_id)::text) from gateway.calls c`)
	snap.audit = upgradeDigests(t, s, `select id::text, md5(a::text) from platform.audit_log a`)
	if err := s.DB.QueryRow(t.Context(), `select coalesce(max(id), 0) from platform.audit_log`).Scan(&snap.auditMax); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(t.Context(), `select coalesce(string_agg(q::text, E'\n' order by user_id, server, day), '') from gateway.quota q`).Scan(&snap.quota); err != nil {
		t.Fatal(err)
	}
	rows, err := s.DB.Query(t.Context(), `select name from platform.schema_migrations order by name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		snap.migrations = append(snap.migrations, n)
	}
	rows.Close()
	snap.keyCheck = keyCheckBytes(t, s)
	sess := s.MCP(t, token)
	for _, q := range upgradeQueries {
		snap.hits[q] = catalogSearch(t, sess, q, 10, nil)
	}
	return snap
}

// upgradeExpectSame compares what must not change with what the old image left.
func upgradeExpectSame(t *testing.T, before, after upgradeSnapshot, migrations []string) {
	t.Helper()
	if len(before.docs) == 0 {
		t.Fatal("no documents were indexed before the swap: the comparison proves nothing")
	}
	if len(after.docs) != len(before.docs) {
		t.Errorf("search.documents: %d rows after, %d before", len(after.docs), len(before.docs))
	}
	for ref, digest := range before.docs {
		if after.docs[ref] != digest {
			t.Errorf("search.documents row %s differs from before the swap (the embedding or another column)", ref)
		}
	}
	for _, c := range []struct {
		what          string
		before, after map[string]string
	}{
		{"gateway.calls", before.calls, after.calls},
		{"platform.audit_log", before.audit, after.audit},
	} {
		for id, digest := range c.before {
			if c.after[id] != digest {
				t.Errorf("%s row %s is missing or changed", c.what, id)
			}
		}
	}
	if after.quota != before.quota {
		t.Errorf("gateway.quota changed:\nbefore\n%s\nafter\n%s", before.quota, after.quota)
	}
	// The enterprise image applies its own set (every file of the tree's ee/migrations) to a core
	// database (and nothing to its own, the restart test): the journal gains exactly those names.
	want := migrations
	if harness.EE() {
		want = withEEMigrations(t, want)
	}
	if !slices.Equal(after.migrations, want) {
		t.Errorf("schema_migrations: %v after, %v before, want %v", after.migrations, before.migrations, want)
	}
	if string(after.keyCheck) != string(before.keyCheck) {
		t.Error("the key check was rewritten")
	}
	found := 0
	for _, q := range upgradeQueries {
		b, a := before.hits[q], after.hits[q]
		found += len(b)
		if len(a) != len(b) {
			t.Errorf("search %q: %d hits after, %d before", q, len(a), len(b))
			continue
		}
		for i := range b {
			if a[i].Tool != b[i].Tool || a[i].Score != b[i].Score {
				t.Errorf("search %q, hit %d: %s %v after, %s %v before", q, i, a[i].Tool, a[i].Score, b[i].Tool, b[i].Score)
			}
		}
	}
	if found < 5 {
		t.Errorf("only %d search hits in all: the comparison proves little", found)
	}
}

func TestUpgradeKeepsEverything(t *testing.T) {
	key := newKey(t)
	opts := harness.Options{Env: map[string]string{"SECRETS_KEY": key}}
	if from := os.Getenv("COMPAT_UPGRADE_FROM"); from != "" {
		opts.Image, opts.CLI = from, harness.DefaultCLI()
		if cli := os.Getenv("COMPAT_UPGRADE_FROM_CLI"); cli != "" {
			opts.CLI = cli
		}
	}
	newCLI := harness.DefaultCLI()
	s := harness.Start(t, opts)
	led := newMCPLedger(t, s)

	// ---- the old image creates the state ----
	ownerSub := harness.Unique("up-owner")
	admin := cliSignIn(t, s, ownerSub, "Owner", true)
	member := gwNewPerson(t, s, led)

	sharedSecret, memberPAT := harness.Unique("up-shared-key"), harness.Unique("up-member-pat")
	led.note(sharedSecret, memberPAT)
	sharedTools := append(fakes.Tools("echo"), fakes.FixtureTools("youtrack")...)
	shared := gwNewServer(t, led, admin, sharedTools, "shared_secret", fakes.WithSecret(sharedSecret), fakes.WithDailyLimit(100))
	personal := gwNewServer(t, led, admin, fakes.Tools("echo", "list_things"), "pat_user", fakes.WithHeader("X-Token", "pat {secret}"), fakes.WithDailyLimit(100))
	if msg := savePAT(t, member.c, personal.slug, memberPAT); msg != "" {
		t.Fatal(msg)
	}
	oauth := connNewOAuth(t, s, admin, connOpts{server: []fakes.ServerOpt{fakes.WithDailyLimit(100)}})
	issued := connConnect(t, oauth, member.c)
	led.note(issued.AccessToken, issued.RefreshToken)
	connNote(issued.AccessToken, issued.RefreshToken)
	oauth.up.Reset()

	catalogWaitDocs(t, s, shared.slug, len(sharedTools))
	catalogWaitDocs(t, s, personal.slug, 2)
	catalogWaitDocs(t, s, oauth.slug, 1)

	args := map[string]any{"text": "hi"}
	callEcho := func(what, slug string) {
		t.Helper()
		res := member.call(led, slug+".echo", args)
		if res.IsError || catalogText(res) != `{"text":"hi"}` {
			t.Fatalf("%s: call on %s: isError %v %q", what, slug, res.IsError, catalogText(res))
		}
	}
	for _, slug := range []string{shared.slug, shared.slug, personal.slug, oauth.slug} {
		callEcho("before the swap", slug)
	}
	if c := shared.up.Calls(); len(c) != 2 || c[0].Header.Get("Authorization") != "Bearer "+sharedSecret {
		t.Fatalf("before the swap the shared-secret upstream got %d call(s)", len(c))
	}

	// A pending sign-in link of another person (valid 15 minutes).
	linkSub := harness.Unique("up-link")
	cliOK(t, s, "", "create-user", "--sub", linkSub, "--name", "Link Person")
	linkCode := identityLinkFor(t, s, linkSub)
	led.note(linkCode)

	// The unusual connection rows the old image leaves (checked after the swap) and what the key
	// rotation after the swap must keep usable (the last subtest).
	edges := createHandOverEdges(t, s, admin)
	rotation := createHandOverRotation(t, s, admin)
	led.note(rotation.secret, rotation.patTok, rotation.issued.AccessToken, rotation.issued.RefreshToken)
	for _, slug := range []string{edges.e1.slug, edges.e2.slug, edges.e3.slug, rotation.shared, rotation.pat, rotation.oauth.slug} {
		catalogWaitDocs(t, s, slug, 1)
	}
	// Beyond the ledger's scan (MCP answers and the last app log): every token, personal token and
	// secret noted through the connection helpers in no app log of any container of this scenario
	// and no audit record. Cleanups run last first: the replaced containers' logs are scanned with
	// the ledger's and the connection helpers' values before connLeakCheck consumes the latter.
	kept := &handOverKeptLogs{}
	connLeakCheck(t, s, admin)
	kept.scanAtEnd(t, func() []string {
		led.mu.Lock()
		defer led.mu.Unlock()
		return append(connNoted(), led.secrets...)
	})

	before := upgradeTake(t, s, member.token)
	if len(before.calls) < 4 || before.quota == "" || before.auditMax == 0 {
		t.Fatalf("the state to preserve is too small: %d calls, quota %q, audit max %d", len(before.calls), before.quota, before.auditMax)
	}
	var swapAt string
	if err := s.DB.QueryRow(t.Context(), `select now()::text`).Scan(&swapAt); err != nil {
		t.Fatal(err)
	}
	quotaBefore := gwQuotaCount(t, s, member.id, shared.slug)
	// Decided migrations-2-6: the new image applies the migrations of this tree the old database
	// lacks (none on a restart).
	wantMigrations := before.migrations
	if s.Fixed(harness.DevMigrations26) {
		wantMigrations = withTreeMigrations(t, before.migrations)
	}

	// ---- the swap ----
	kept.keep(t, s)
	atStartJobsRan := plantAtStartMarker(t, s) // on the source's database, before the swap
	s.SwapImage(t, platformImage(), newCLI)
	atStartJobsRan()

	if n := logCountFrom(t, s, "error"); n != 0 {
		t.Fatalf("%d error-level or fatal records in the log after the swap", n)
	}
	if links := linkRecords(t, s.Logs(t)); len(links) != 0 {
		t.Fatalf("the swapped app announced a first-start link (%d records)", len(links))
	}

	// The app synchronises every server at start; wait for that and for the outbox before the
	// index is compared.
	harness.EventuallyWithin(t, "every server to be synchronised after the swap", afterRestartLimit, func() bool {
		var n int
		err := s.DB.QueryRow(t.Context(), `select count(*) from catalog.servers where last_sync_at is null or last_sync_at < $1::timestamptz`, swapAt).Scan(&n)
		return err == nil && n == 0
	})
	catalogWaitDelivered(t, s)

	if r := identityMCPInitialize(t, s.Anonymous(), member.token); r.Status != 200 {
		t.Fatalf("the old image's token after the swap: %d %.200s", r.Status, r.Body)
	}

	after := upgradeTake(t, s, member.token)
	upgradeExpectSame(t, before, after, wantMigrations)
	// The rows written before the swap say nothing of an agent acting for a person (0034) or of a call
	// through the bridge (0037).
	if s.Fixed(harness.DevMigrations26) {
		ids := slices.Collect(maps.Keys(before.calls))
		var empty int
		if err := s.DB.QueryRow(t.Context(), `select count(*) from gateway.calls where id::text = any($1)
			and actor_id is null and delegation_id is null and txn is null and actor_chain = '{}'
			and parent_trace_id is null and jti is null and mcp_client_id is null and mcp_client_name is null`, ids).Scan(&empty); err != nil {
			t.Fatal(err)
		}
		if empty != len(ids) {
			t.Errorf("gateway.calls: %d of %d rows from before the swap have the actor columns empty", empty, len(ids))
		}
	}
	if n := countSQL(t, s, `select count(*) from search.documents where embedding is null`); n != 0 {
		t.Errorf("%d documents without an embedding after the swap", n)
	}

	t.Run("the token works and the person sees their connections", func(t *testing.T) {
		sess := led.session(member.token)
		if names := cliToolNames(t, sess); !slices.Equal(names, cliMetaTools(s)) {
			t.Fatalf("tools of the old token's session: %v", names)
		}
		listed := catalogListServers(t, sess)
		for slug, want := range map[string]string{shared.slug: "not_required", personal.slug: "ready", oauth.slug: "ready"} {
			i := slices.IndexFunc(listed, func(l catalogListed) bool { return l.Slug == slug })
			if i < 0 || listed[i].Connection != want {
				t.Errorf("list_servers: %s is %+v, want connection %s", slug, listed, want)
			}
		}
		// What must work is a NEW sign-in of the same person (the web sessions of before the swap
		// are the next subtest).
		var sub string
		if err := s.DB.QueryRow(t.Context(), `select oidc_sub from identity.users where id = $1::uuid`, member.id).Scan(&sub); err != nil {
			t.Fatal(err)
		}
		code := identityLinkFor(t, s, sub)
		led.note(code)
		fresh := s.Anonymous()
		if r := identityPostLink(t, fresh, code); r.Status != 204 {
			t.Fatalf("a new sign-in after the swap: %d %s", r.Status, r.Body)
		}
		if me := whoami(t, fresh); me.UserID != member.id {
			t.Errorf("the new session after the swap: %+v", me)
		}
		// Control: a token that never existed is refused.
		if r := identityMCPInitialize(t, s.Anonymous(), "sk_"+strings.Repeat("A", 43)); r.Status != 401 {
			t.Errorf("an unknown token: %d", r.Status)
		}
	})

	t.Run("the web sessions of before the swap go on working", func(t *testing.T) {
		// The compatibility requirements would allow them to be lost (the person signs in again);
		// what the images do is keep them, as the hand-over scenarios pin in both directions. Pinned
		// here for the upgrade: the same person, with the same role.
		if me := whoami(t, admin); me.Role != "admin" || me.Name != "Owner" {
			t.Fatalf("the administrator's session of before the swap: %+v", me)
		}
		if r := admin.Do(t, "GET", "/api/users", nil); r.Status != 200 {
			t.Fatalf("the administrator's session on /api/users: %d %s", r.Status, r.Body)
		}
		if me := whoami(t, member.c); me.UserID != member.id || me.Role != "member" {
			t.Fatalf("the member's session of before the swap: %+v, want %s as member", me, member.id)
		}
		if r := member.c.Do(t, "GET", "/api/users", nil); r.Status != 403 {
			t.Fatalf("the member's session on /api/users: %d, want 403", r.Status)
		}
	})

	t.Run("call_tool delivers the stored credentials: the shared secret, the personal token, the OAuth access token", func(t *testing.T) {
		shared.up.Reset()
		personal.up.Reset()
		oauth.up.Reset()
		for _, slug := range []string{shared.slug, personal.slug, oauth.slug} {
			callEcho("after the swap", slug)
		}
		if c := shared.up.Calls(); len(c) != 1 || c[0].Header.Get("Authorization") != "Bearer "+sharedSecret {
			t.Errorf("the shared-secret upstream got %d call(s) with the wrong credential", len(c))
		}
		if c := personal.up.Calls(); len(c) != 1 || c[0].Header.Get("X-Token") != "pat "+memberPAT {
			t.Errorf("the personal-token upstream got %d call(s) with the wrong credential", len(c))
		}
		if c := oauth.up.Calls(); len(c) != 1 || c[0].Header.Get("Authorization") != "Bearer "+issued.AccessToken {
			t.Errorf("the OAuth upstream got %d call(s) with the wrong credential", len(c))
		}
		if got := gwQuotaCount(t, s, member.id, shared.slug); got != quotaBefore+1 {
			t.Errorf("the quota counter of the shared server: %d, want %d (it goes on counting)", got, quotaBefore+1)
		}
	})

	t.Run("an access token about to expire is refreshed with the stored refresh token", func(t *testing.T) {
		requests := len(oauth.provider.Requests())
		connExpireIn(t, s, member.id, oauth.slug, 10)
		oauth.up.Reset()
		callEcho("refresh after the swap", oauth.slug)
		var refreshes []string
		for _, r := range oauth.provider.Requests()[requests:] {
			if r.GrantType == "refresh_token" {
				refreshes = append(refreshes, r.Form.Get("refresh_token"))
			}
		}
		if len(refreshes) != 1 || refreshes[0] != issued.RefreshToken {
			t.Fatalf("refresh requests after the swap: %d, presenting the stored refresh token: %v", len(refreshes), len(refreshes) == 1 && refreshes[0] == issued.RefreshToken)
		}
		c := oauth.up.Calls()
		if len(c) != 1 || c[0].Header.Get("Authorization") == "Bearer "+issued.AccessToken || !strings.HasPrefix(c[0].Header.Get("Authorization"), "Bearer access-") {
			t.Fatalf("the upstream after the refresh: %d call(s)", len(c))
		}
		connNote(strings.TrimPrefix(c[0].Header.Get("Authorization"), "Bearer "))
		if row := connRowOf(t, s, member.id, oauth.slug); row.Status != "ready" {
			t.Fatalf("connection after the refresh: %s", row.Status)
		}
	})

	t.Run("the pending sign-in link still signs in, once", func(t *testing.T) {
		c := s.Anonymous()
		if r := identityPostLink(t, c, linkCode); r.Status != 204 {
			t.Fatalf("the link of before the swap: %d %s", r.Status, r.Body)
		}
		if me := whoami(t, c); me.Name != "Link Person" {
			t.Fatalf("me: %+v", me)
		}
		if r := identityPostLink(t, s.Anonymous(), linkCode); r.Status != 401 {
			t.Fatalf("the link used twice: %d", r.Status)
		}
	})

	t.Run("what the new image creates works too: a person, a token, a server", func(t *testing.T) {
		newSub := harness.Unique("up-new")
		cliOK(t, s, "", "create-user", "--sub", newSub, "--name", "New Person")
		out := cliOK(t, s, "", "create-token", newSub, "--name", "after")
		token := strings.SplitN(out.Stdout, "\n", 2)[0]
		led.note(token)
		sess := led.session(token)
		if names := cliToolNames(t, sess); !slices.Equal(names, cliMetaTools(s)) {
			t.Fatalf("tools of the new token: %v", names)
		}
		up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
		slug := harness.Unique("up-after")
		secret := harness.Unique("up-after-key")
		led.note(secret)
		file := cliServerFile(t, s, up, slug, "shared_secret")
		created := cliOK(t, s, secret+"\n", "create-server", "--json", file, "--as", ownerSub)
		if !strings.HasPrefix(created.Stdout, "created server \""+slug+"\" (shared_secret, secret set); 1 tool(s)") {
			t.Fatalf("create-server: %q", created.Stdout)
		}
		catalogWaitDocs(t, s, slug, 1)
		if hits := catalogHitRefs(catalogSearch(t, sess, "Test tool echo", 10, []string{slug})); !slices.Contains(hits, slug+".echo") {
			t.Fatalf("search finds %v", hits)
		}
		res := led.call(sess, "call_tool", map[string]any{"tool": slug + ".echo", "arguments": args})
		if res.IsError || catalogText(res) != `{"text":"hi"}` {
			t.Fatalf("call on the new server: %q", catalogText(res))
		}
		if c := up.Calls(); len(c) != 1 || c[0].Header.Get("Authorization") != "Bearer "+secret {
			t.Fatalf("the new server's upstream got %d call(s) with the wrong credential", len(c))
		}
		// The old and the new rows live side by side: the audit trail grew, it was not rewritten.
		if n := countSQL(t, s, `select count(*) from platform.audit_log where id <= $1`, before.auditMax); n != len(before.audit) {
			t.Errorf("audit rows up to the old maximum: %d, was %d", n, len(before.audit))
		}
	})

	t.Run("the unusual connection rows the old image left: expired, pending, without a refresh token, revoke URL or expiry", func(t *testing.T) {
		checkHandOverEdges(t, s, edges)
	})

	// Last: the stack's own key stays the old one, so nothing may swap images after this subtest.
	t.Run("the new image's CLI rotates the key the old image sealed with; the new image then runs on the new key alone", func(t *testing.T) {
		checkHandOverRotation(t, s, rotation, platformImage(), newCLI, key, kept)
	})
}
