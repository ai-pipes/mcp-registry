// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/tracing/tracingtest"
)

// The enterprise half of the acceptance of "every case can be traced" (the core's is in
// internal/platform/app): SCIM requests, the sealing of the audit log and its export, on one server
// whose whole export and log are judged; nothing private is in either's spans.
func TestEveryEnterpriseCaseIsTraceable(t *testing.T) {
	recv := &hookReceiver{fail: 1}
	hook := httptest.NewServer(recv)
	defer hook.Close()
	env := webhookEnv(hook.URL + "/hook-path-marker?key=hook-query-marker")
	env["SCIM"], env["AUDIT_CHAIN_KEY"] = "on", chainKey
	env["LICENSE_KEY"] = testLicence(t, time.Now().Add(24*time.Hour), false, "scim", "audit_export")
	s := newEEStack(t, env, nil)
	collector := tracingtest.Start(t)
	s.cfg.Tracing = config.Tracing{Endpoint: collector.URL, ServiceName: "mcp-registry", Sampler: "always_on", SamplerRatio: 1}
	stop := s.serveStoppable()
	token := s.mustCLI("create-scim-token", "--name", "idp")

	auth := []string{"Authorization", "Bearer " + token, "Content-Type", "application/scim+json"}
	send := func(want int, method, path, body string) (requestID, answer string) {
		code, text, h := s.request(method, path, body, auth...)
		if code != want {
			t.Fatalf("%s: %d, want %d", method, code, want)
		}
		return h.Get("X-Request-Id"), text
	}
	created, answer := send(201, "POST", "/scim/v2/Users", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"externalId":"SUB-MARKER",
		"userName":"user-marker@example.test","name":{"formatted":"NAME-MARKER"},"emails":[{"primary":true,"value":"email-marker@example.test"}],"active":true}`)
	_, rest, _ := strings.Cut(answer, `"id":"`)
	userID, _, _ := strings.Cut(rest, `"`)
	read, _ := send(200, "GET", "/scim/v2/Users/"+userID, "")
	found, _ := send(200, "GET", "/scim/v2/Users?filter=userName+eq+%22user-marker@example.test%22", "")
	code, _, h := s.request("GET", "/scim/v2/Users", "", "Authorization", "Bearer scim_unknown-marker")
	if code != 401 {
		t.Fatalf("an unknown token: %d", code)
	}
	refused := h.Get("X-Request-Id")
	waitFor(t, 60*time.Second, func() bool { return strings.Contains(s.logs.String(), "audit export: webhook recovered") }, func() string { return "no recovery of the webhook" })
	// The records of the streak came after the catch-up of the start: a pass of the sealer took them.
	waitFor(t, 60*time.Second, func() bool {
		var unsealed int
		err := s.db.QueryRow(t.Context(), `select count(*) from platform.audit_log a where not exists (select from ee_auditexport.chain c where c.audit_id = a.id)`).Scan(&unsealed)
		return err == nil && unsealed == 0
	}, func() string { return "records left unsealed" })
	// Two failures that are logged by those who ran the work, after its root span has ended: a batch
	// that was sent and cannot be marked as sent, and a chain whose head does not verify.
	batchFailed := `"job":"audit-export-webhook"` // only the scheduler's record of a failed run names a job
	s.exec(`create function test_refuse() returns trigger language plpgsql as $$ begin raise exception 'store-internal-detail'; end $$`)
	s.exec(`create trigger test_refuse before update on ee_auditexport.sinks for each row execute function test_refuse()`)
	insertAudit(t, s.db, "test.not_advanced")
	waitFor(t, 60*time.Second, func() bool { return strings.Contains(s.logs.String(), batchFailed) }, func() string { return "no failed batch" })
	s.exec(`drop trigger test_refuse on ee_auditexport.sinks`)
	s.exec(`update ee_auditexport.state set head_mac = '\x00'`)
	insertAudit(t, s.db, "test.unverified_head")
	waitFor(t, 60*time.Second, func() bool { return strings.Contains(s.logs.String(), msgAuditHeadUnverified) }, func() string { return "no refused sealing" })
	stop()

	spans := collector.Spans()
	spans.Connected(t)
	spans.CheckLog(t, s.logs.String(), outsideSpans)
	s.failedIn(spans, batchFailed, "audit_export.batch", "pgconn.PgError: P0001")
	s.failedIn(spans, `"msg":"`+msgAuditHeadUnverified+`"`, "audit_export.seal", "head_unverified")

	for _, c := range []struct{ id, name, inside string }{
		{created, "POST /scim/v2/Users", "INSERT identity.users"},
		{read, "GET /scim/v2/Users/{id}", "SELECT ee_scim.users"},
		{found, "GET /scim/v2/Users", "SELECT ee_scim.users"},
		{refused, "GET /scim/v2/Users", "INSERT identity.rate_limits"},
	} {
		root := spans.Request(t, c.id)
		if root.Name != c.name || root.ParentID != "" {
			t.Errorf("root %+v, want %q", root, c.name)
		}
		spans.Expect(t, root, c.inside)
		if c.id != refused {
			spans.Expect(t, root, "SELECT ee_scim.tokens") // the SCIM stores have a pool of their own
		}
	}

	seals, batches := spans.Named("audit_export.seal"), spans.Named("audit_export.batch").With("mcp_registry.sink", "webhook")
	if len(seals) == 0 || len(batches) < 2 {
		t.Fatalf("%d sealings and %d batches, want one and two at least", len(seals), len(batches))
	}
	for _, x := range slices.Concat(seals, batches) {
		if n, _ := x.Attrs["mcp_registry.records"].(int64); x.ParentID != "" || n < 1 {
			t.Errorf("root %+v", x)
		}
	}
	// The catch-up may have been faster with the first records, so not every pass wrote.
	if !slices.ContainsFunc(seals, func(x tracingtest.Span) bool { return len(spans.At(x, "INSERT ee_auditexport.chain")) > 0 }) {
		t.Errorf("no sealing wrote the chain:\n%s", spans.Tree(seals[0]))
	}
	slices.SortFunc(batches, func(a, b tracingtest.Span) int { return a.Start.Compare(b.Start) })
	for i, b := range batches {
		spans.Expect(t, b, "HTTP POST [audit_webhook]")
		refused, unmarked := i == 0, b.Attrs["error.type"] == "pgconn.PgError: P0001"
		if b.Failed != (refused || unmarked) {
			t.Errorf("batch %d: failed %v %v", i, b.Failed, b.Attrs)
		}
	}

	if leaks := tracingtest.Leaks(collector.Raw(), map[string]string{
		"subject": "SUB-MARKER", "user name": "user-marker@example.test", "display name": "NAME-MARKER", "email": "email-marker@example.test",
		"person id": userID, "SCIM token": token, "unknown token": "unknown-marker", "chain key": chainKey, "licence": env["LICENSE_KEY"],
		"webhook path": "hook-path-marker", "webhook query": "hook-query-marker", "webhook secret": testWebhookSecret,
		"webhook authorization": testWebhookAuthorization, "receiver's error text": "receiver-internal-detail", "database's error text": "store-internal-detail",
	}); len(leaks) != 0 {
		t.Errorf("the export carries: %s", strings.Join(leaks, ", "))
	}
}

// outsideSpans says that a record is one of the process itself or of a probe, and so of no span.
func outsideSpans(r map[string]any) bool {
	switch r["msg"] {
	case "starting", "tracing enabled", "migrations applied", "listening", "shutting down", "stopped", "licence valid",
		"secrets key check created: SECRETS_KEY is now verified at every start",
		"first start: open this one-time link within 15 minutes to sign in as admin",
		"search: local embedder unavailable, search is text-only until it loads",
		"leader: lease acquired", "leader: lease released":
		return true
	}
	return r["msg"] == "request" && r["path"] == "/healthz"
}

func (s *eeStack) exec(sql string) {
	s.t.Helper()
	if _, err := s.db.Exec(s.t.Context(), sql); err != nil {
		s.t.Fatal(err)
	}
}

// failedIn checks that every record with that text names a span of that name which failed with
// errorType; there must be one at least.
func (s *eeStack) failedIn(spans tracingtest.Spans, text, span, errorType string) {
	s.t.Helper()
	found := 0
	for _, line := range strings.Split(s.logs.String(), "\n") {
		if !strings.Contains(line, text) {
			continue
		}
		found++
		var r struct{ TraceID, SpanID string }
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			s.t.Fatal(err)
		}
		if in := spans.Trace(r.TraceID).Where(func(x tracingtest.Span) bool { return x.SpanID == r.SpanID }); len(in) != 1 ||
			in[0].Name != span || !in[0].Failed || in[0].Attrs["error.type"] != errorType {
			s.t.Errorf("the record %s names %+v, want a failed %s (%s)", text, in, span, errorType)
		}
	}
	if found == 0 {
		s.t.Errorf("no record %s", text)
	}
}
