// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/audit"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/jackc/pgx/v5/pgxpool"
)

// hookReceiver answers the first fail requests 500, then 200, and keeps the seqs of the accepted
// deliveries in the order received.
type hookReceiver struct {
	mu       sync.Mutex
	fail     int
	requests int
	accepted []int64
}

func (h *hookReceiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.requests++
	if h.requests <= h.fail {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "receiver-internal-detail")
		return
	}
	sc := bufio.NewScanner(strings.NewReader(string(body)))
	for sc.Scan() {
		var rec struct {
			Seq int64 `json:"seq"`
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		h.accepted = append(h.accepted, rec.Seq)
	}
	w.WriteHeader(http.StatusOK)
}

func (h *hookReceiver) state() (requests int, accepted []int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.requests, slices.Clone(h.accepted)
}

// webhookEnv is the environment of a webhook sink at url with the tests' secrets.
func webhookEnv(url string) map[string]string {
	return map[string]string{
		"AUDIT_WEBHOOK_URL": url, "AUDIT_WEBHOOK_SECRET": testWebhookSecret, "AUDIT_WEBHOOK_AUTHORIZATION": testWebhookAuthorization,
		"AUDIT_EXPORT_FROM": "start",
	}
}

// sinkModuleAt is sinkModule with the clock (the back-off's and the licence's).
func sinkModuleAt(t *testing.T, pool *pgxpool.Pool, env map[string]string, logs *logSink, clock kernel.Clock) app.Module {
	t.Helper()
	env["LICENSE_KEY"] = testLicence(t, time.Now().Add(24*time.Hour), false, "audit_export")
	env["AUDIT_CHAIN_KEY"] = chainKey
	ext, err := extensionsWith(env, testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	return ext[2](app.Runtime{
		Pool: pool, Clock: clock, Config: config.Config{}, Audit: audit.NewPgAuditLog(pool),
		Logger: logging.New("info", logs), Metrics: kernel.NoMetrics,
	}, app.Core{})
}

// noSecretPieces fails when any 9-character piece of the webhook's secrets is in text.
func noSecretPieces(t *testing.T, what, text string) {
	t.Helper()
	for _, secret := range []string{testWebhookSecret, testWebhookAuthorization} {
		for i := 0; i+9 <= len(secret); i++ {
			if piece := secret[i : i+9]; strings.Contains(text, piece) {
				t.Fatalf("%s shows %q of a webhook secret", what, piece)
			}
		}
	}
}

// auditText is every audit record's action and meta.
func auditText(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), `select coalesce(string_agg(action || ' ' || coalesce(meta::text, ''), E'\n' order by id), '') from platform.audit_log`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// A receiver answering 500 three times, then 200: the same batch is retried after the back-off
// (nothing earlier), the position moves only on the success, every record is accepted once and
// in order, the streak is logged and audited once with the label (never the body), its recovery
// once, and no secret reaches the log or the audit log.
func TestAWebhookAnswering500IsRetriedWithoutLoss(t *testing.T) {
	pool := eeDatabase(t)
	ctx := context.Background()
	recv := &hookReceiver{fail: 3}
	srv := httptest.NewServer(recv)
	defer srv.Close()
	logs := &logSink{}
	clock := &stepClock{t: time.Now()}
	m := sinkModuleAt(t, pool, webhookEnv(srv.URL+"/audit"), logs, clock)
	for range 3 {
		insertAudit(t, pool, "x.hook")
	}
	runJob(t, m, jobAuditSeal)
	sealed := chainSeqs(t, pool, 0)
	for i, wait := range []time.Duration{0, 3 * time.Second, 5 * time.Second} {
		clock.set(clock.Now().Add(wait))
		runJob(t, m, "audit-export-webhook")
		if n, _ := recv.state(); n != i+1 {
			t.Fatalf("attempt %d: %d requests", i+1, n)
		}
		runJob(t, m, "audit-export-webhook") // the back-off: nothing yet
		if n, _ := recv.state(); n != i+1 || sinkPosition(t, pool, "webhook") != 0 {
			t.Fatalf("attempt %d: %d requests, position %d", i+1, n, sinkPosition(t, pool, "webhook"))
		}
	}
	var label string
	if err := pool.QueryRow(ctx, `select last_error from ee_auditexport.sinks where name = 'webhook'`).Scan(&label); err != nil || label != "status_500" {
		t.Fatalf("%q %v", label, err)
	}
	clock.set(clock.Now().Add(9 * time.Second))
	runJob(t, m, "audit-export-webhook")
	if _, got := recv.state(); !slices.Equal(got, sealed) || sinkPosition(t, pool, "webhook") != int64(len(sealed)) {
		t.Fatalf("accepted %v, sealed %v", got, sealed)
	}
	// The streak's records are sealed and sent in turn; each record went once, in order.
	runJob(t, m, jobAuditSeal)
	runJob(t, m, "audit-export-webhook")
	all := chainSeqs(t, pool, 0)
	if _, got := recv.state(); !slices.Equal(got, all) || len(all) != len(sealed)+3 {
		t.Fatalf("accepted %v, chain %v", got, all)
	}
	log := logs.String()
	if strings.Count(log, "audit export: webhook failing") != 1 || !strings.Contains(log, `"reason":"status_500"`) ||
		strings.Count(log, "audit export: webhook recovered") != 1 || strings.Contains(log, "receiver-internal-detail") {
		t.Fatalf("%s", log)
	}
	text := auditText(t, pool)
	if strings.Count(text, "audit.sink_failing") != 1 || !strings.Contains(text, `"reason": "status_500"`) || strings.Count(text, "audit.sink_recovered") != 1 {
		t.Fatalf("%s", text)
	}
	noSecretPieces(t, "the log", log)
	noSecretPieces(t, "the audit log", text)
}

// A webhook that never answers: its job waits out the 10 s timeout on its own while the stdout
// sink keeps delivering records written meanwhile and /healthz answers; the failure is logged
// once as timeout, and the webhook's position stays.
func TestAHangingWebhookDoesNotHoldBackTheOthers(t *testing.T) {
	arrived := make(chan struct{}, 16)
	release := make(chan struct{})
	var mu sync.Mutex
	inFlight := 0
	hang := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		inFlight++
		mu.Unlock()
		defer func() { mu.Lock(); inFlight--; mu.Unlock() }()
		arrived <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(hang.Close)
	t.Cleanup(func() { close(release) })
	env := webhookEnv(hang.URL)
	env["LICENSE_KEY"] = testLicence(t, time.Now().Add(time.Hour), false, "audit_export")
	env["AUDIT_CHAIN_KEY"] = chainKey
	env["AUDIT_STDOUT"] = "on"
	s := newEEStack(t, env, nil)
	s.migrate()
	insertAudit(t, s.db, "x.first")
	stop := s.serveStoppable()
	defer stop()
	select {
	case <-arrived:
	case <-time.After(30 * time.Second):
		t.Fatalf("the webhook was never asked: %s", s.logs.String())
	}
	started := time.Now()
	insertAudit(t, s.db, "x.meanwhile")
	waitFor(t, 8*time.Second, func() bool { return strings.Contains(s.logs.String(), `"action":"x.meanwhile"`) }, s.logs.String)
	resp, err := http.Get(s.base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	mu.Lock()
	still := inFlight
	mu.Unlock()
	if resp.StatusCode != http.StatusOK || still == 0 || time.Since(started) > 9*time.Second {
		t.Fatalf("healthz %d, webhook requests in flight %d, after %v", resp.StatusCode, still, time.Since(started))
	}
	if sinkPosition(t, s.db, "webhook") != 0 || sinkPosition(t, s.db, "stdout") < 2 {
		t.Fatalf("webhook %d, stdout %d", sinkPosition(t, s.db, "webhook"), sinkPosition(t, s.db, "stdout"))
	}
	waitFor(t, 20*time.Second, func() bool { return strings.Contains(s.logs.String(), "audit export: webhook failing") }, s.logs.String)
	log := s.logs.String()
	if strings.Count(log, "audit export: webhook failing") != 1 || !strings.Contains(log, `"reason":"timeout"`) {
		t.Fatalf("%s", log)
	}
	noSecretPieces(t, "the log", log)
	noSecretPieces(t, "the audit log", auditText(t, s.db))
}
