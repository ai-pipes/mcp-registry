// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	auditapp "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// chainKey is a valid AUDIT_CHAIN_KEY: base64 of 32 bytes.
var chainKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))

func TestAuditExportSettings(t *testing.T) {
	s, err := auditExportSettingsOf(nil)
	if err != nil || s.key.IsSet() || s.rules != nil || s.configured || s.retention {
		t.Fatalf("%+v %v", s, err)
	}
	s, err = auditExportSettingsOf(map[string]string{"AUDIT_CHAIN_KEY": chainKey, "AUDIT_RETENTION": "auth.=90, token.=365"})
	if err != nil || !s.key.IsSet() || !bytes.Equal(s.key.Reveal(), bytes.Repeat([]byte{7}, 32)) || !s.configured || !s.retention ||
		!slices.Equal(s.rules, []domain.Rule{{Prefix: "auth.", Days: 90}, {Prefix: "token.", Days: 365}}) {
		t.Fatalf("%+v %v", s, err)
	}
	// The previous key, after a rotation: the same rules, its own name in a refusal.
	s, err = auditExportSettingsOf(map[string]string{"AUDIT_CHAIN_KEY_PREVIOUS": chainKey})
	if err != nil || !s.previous.IsSet() || s.key.IsSet() || !s.configured {
		t.Fatalf("%+v %v", s, err)
	}
	var prev config.Issue
	if _, err := auditExportSettingsOf(map[string]string{"AUDIT_CHAIN_KEY_PREVIOUS": "c2hvcnQ="}); !errors.As(err, &prev) ||
		err.Error() != "AUDIT_CHAIN_KEY_PREVIOUS: must be base64 of at least 32 bytes (openssl rand -base64 32)" {
		t.Fatalf("%v", err)
	}
	if _, err := auditExportSettingsOf(map[string]string{"AUDIT_CHAIN_KEY_PREVIOUS_FILE": "/run/secrets/k"}); err == nil ||
		!strings.HasPrefix(err.Error(), "AUDIT_CHAIN_KEY_PREVIOUS_FILE: ") {
		t.Fatalf("%v", err)
	}
	long := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 64))
	if s, err := auditExportSettingsOf(map[string]string{"AUDIT_CHAIN_KEY_FILE": "/run/secrets/k"}); err == nil || s.key.IsSet() {
		t.Fatalf("an unreadable file: %v", err)
	}
	if s, err := auditExportSettingsOf(map[string]string{"AUDIT_CHAIN_KEY": long}); err != nil || s.key.Len() != 64 {
		t.Fatalf("a longer key: %v", err)
	}
	for _, e := range []map[string]string{
		{"AUDIT_WEBHOOK_URL": "https://audit.example.com", "AUDIT_WEBHOOK_SECRET": hookKey}, {"AUDIT_SYSLOG_URL": "tls://collector.example.com:6514"},
	} {
		if s, err := auditExportSettingsOf(e); err != nil || !s.configured || s.retention {
			t.Errorf("%v: %+v %v", e, s, err)
		}
	}
	// AUDIT_STDOUT on or off, AUDIT_EXPORT_FROM start or unset.
	for env, want := range map[string][2]bool{"AUDIT_STDOUT=on": {true, false}, "AUDIT_STDOUT=off": {false, false}, "AUDIT_EXPORT_FROM=start": {false, true}} {
		name, value, _ := strings.Cut(env, "=")
		s, err := auditExportSettingsOf(map[string]string{name: value})
		if err != nil || s.stdout != want[0] || s.fromStart != want[1] || !s.configured {
			t.Errorf("%s: %+v %v", env, s, err)
		}
	}
}

// A refusal names the variable and the rule, never the key.
func TestSettingsRefuseABadKeyAndRetention(t *testing.T) {
	short := base64.StdEncoding.EncodeToString([]byte("only-sixteen-byt"))
	for env, want := range map[string]string{
		"AUDIT_CHAIN_KEY=" + short:                            "AUDIT_CHAIN_KEY: must be base64 of at least 32 bytes (openssl rand -base64 32)",
		"AUDIT_CHAIN_KEY=not base64 at all!!!!!!!!":           "AUDIT_CHAIN_KEY: must be base64 of at least 32 bytes (openssl rand -base64 32)",
		"AUDIT_CHAIN_KEY=" + strings.TrimRight(chainKey, "="): "AUDIT_CHAIN_KEY: must be base64 of at least 32 bytes (openssl rand -base64 32)",
		"AUDIT_RETENTION=auth.=0":                             "AUDIT_RETENTION: auth.=0: days must be an integer from 1 to 36500",
		"AUDIT_RETENTION=a=1,,b=2":                            "AUDIT_RETENTION: item 2 is empty",
		"AUDIT_STDOUT=yes":                                    "AUDIT_STDOUT: must be on or off",
		"AUDIT_STDOUT=ON":                                     "AUDIT_STDOUT: must be on or off",
		"AUDIT_EXPORT_FROM=end":                               "AUDIT_EXPORT_FROM: must be start or unset",
	} {
		name, value, _ := strings.Cut(env, "=")
		e := map[string]string{name: value}
		_, err := auditExportSettingsOf(e)
		if err == nil || err.Error() != want {
			t.Errorf("%s: %v", env, err)
		}
		if _, err := Edition().Extensions(e); err == nil || err.Error() != want {
			t.Errorf("Extensions %s: %v", env, err)
		}
		if name == "AUDIT_CHAIN_KEY" && err != nil && strings.Contains(err.Error(), value) {
			t.Errorf("the key shows: %v", err)
		}
	}
	// The _FILE twin: both set, or a file that cannot be read, as LICENSE_KEY_FILE.
	e := map[string]string{"AUDIT_CHAIN_KEY": chainKey, "AUDIT_CHAIN_KEY_FILE": "/run/secrets/k"}
	if _, err := auditExportSettingsOf(e); err == nil || !strings.HasPrefix(err.Error(), "AUDIT_CHAIN_KEY_FILE: ") || strings.Contains(err.Error(), chainKey) {
		t.Errorf("twins: %v", err)
	}
	var issue config.Issue
	if _, err := auditExportSettingsOf(map[string]string{"AUDIT_RETENTION": "x"}); !errors.As(err, &issue) || issue.Name != "AUDIT_RETENTION" {
		t.Errorf("%v", err)
	}
}

// buildAudit builds the audit export module of env with the licence key and clock.
func buildAudit(t *testing.T, env map[string]string, key string, clock kernel.Clock, logs io.Writer) app.Module {
	t.Helper()
	if key != "" {
		env["LICENSE_KEY"] = key
	}
	ext, err := extensionsWith(env, testKeys(t))
	if err != nil || len(ext) != 3 {
		t.Fatalf("%d (%v)", len(ext), err)
	}
	rt := app.Runtime{
		Config: config.Config{AuditRetentionDays: 400}, Clock: clock, Metrics: kernel.NoMetrics,
		Logger: slog.New(slog.NewJSONHandler(logs, nil)),
	}
	return ext[2](rt, app.Core{})
}

func jobNames(m app.Module) []string {
	var out []string
	for _, j := range m.Jobs {
		out = append(out, j.Name+"/"+j.Every.String())
	}
	return out
}

func TestAuditExportWithoutTheFeature(t *testing.T) {
	now := kernel.FixedClock{T: time.Now()}
	for name, key := range map[string]string{
		"no key":        "",
		"other feature": testLicence(t, time.Now().Add(time.Hour), false, "scim"),
		"expired":       testLicence(t, time.Now().Add(-time.Hour), true, "audit_export"),
	} {
		// Nothing of the feature set: no job and no warn; only the policy that records the runs of
		// AUDIT_RETENTION_DAYS (no rules, no hold), so pruning while lapsed never looks like tampering.
		var quiet bytes.Buffer
		m := buildAudit(t, map[string]string{}, key, now, &quiet)
		if m.BeforeServing != nil || len(m.Jobs) != 0 || !slices.Equal(commandNames(m), []string{"verify-audit", "audit-export-status"}) {
			t.Errorf("%s: %+v", name, m)
		}
		if p := m.AuditRetention; p == nil || len(p.Rules) != 0 || p.Hold != nil || p.Applied == nil {
			t.Errorf("%s: policy %+v", name, p)
		}
		// A variable of the feature: one warn; AUDIT_RETENTION also its own.
		for env, want := range map[string][]string{
			"AUDIT_CHAIN_KEY": {msgAuditNotLicensed},
			"AUDIT_RETENTION": {msgAuditNotLicensed, msgAuditRetentionIgnored},
		} {
			value := chainKey
			if env == "AUDIT_RETENTION" {
				value = "auth.=1"
			}
			var logs bytes.Buffer
			m := buildAudit(t, map[string]string{env: value}, key, now, &logs)
			if p := m.AuditRetention; p == nil || len(p.Rules) != 0 || p.Hold != nil || len(m.Jobs) != 0 || m.BeforeServing == nil || len(m.Commands) != 2 {
				t.Fatalf("%s %s: %+v", name, env, m)
			}
			m.BeforeServing(context.Background())
			if got := warnings(t, logs.String()); !slices.Equal(got, want) {
				t.Errorf("%s %s: %v", name, env, got)
			}
		}
	}
}

func TestAuditExportWithTheFeature(t *testing.T) {
	clock := &stepClock{t: time.Now()}
	lic := testLicence(t, time.Now().Add(time.Hour), true, "audit_export")
	var logs bytes.Buffer
	m := buildAudit(t, map[string]string{"AUDIT_RETENTION": "auth.=90"}, lic, clock, &logs)
	if got := jobNames(m); !slices.Equal(got, []string{"audit-seal/5s", "audit-seal-catchup/24h0m0s", "audit-chain-prune/24h0m0s"}) {
		t.Fatalf("jobs %v", got)
	}
	if !slices.Equal(commandNames(m), []string{"verify-audit", "audit-export-status"}) || m.Commands[0].Guard != app.GuardNone || m.Commands[1].Guard != app.GuardNone {
		t.Fatalf("commands %+v", m.Commands)
	}
	p := m.AuditRetention
	if p == nil || !slices.Equal(p.Rules, []app.AuditRetentionRule{{Prefix: "auth.", Days: 90}}) || p.Hold == nil || p.Applied == nil {
		t.Fatalf("policy %+v", p)
	}
	// Without AUDIT_CHAIN_KEY: one warn before serving.
	m.BeforeServing(context.Background())
	if got := warnings(t, logs.String()); !slices.Equal(got, []string{msgAuditNoKey}) {
		t.Fatalf("%v", got)
	}
	// The licence lapses (a trial: no grace): every job returns without touching the database
	// (the runtime has no pool), Hold holds nothing, and the lapse is logged once.
	logs.Reset()
	clock.set(time.Now().Add(2 * time.Hour))
	for _, j := range m.Jobs {
		if err := j.Run(context.Background()); err != nil {
			t.Fatalf("%s: %v", j.Name, err)
		}
	}
	if b, err := p.Hold(context.Background()); err != nil || b != math.MaxInt64 {
		t.Fatalf("hold %d %v", b, err)
	}
	if got := warnings(t, logs.String()); !slices.Equal(got, []string{msgAuditLapsed}) {
		t.Fatalf("%v", got)
	}

	// With AUDIT_STDOUT=on: its job too, every 2 s.
	// The licence lapsing stops it as the others (no pool: it would fail on any database call).
	stdoutClock := &stepClock{t: time.Now()}
	logs.Reset()
	m = buildAudit(t, map[string]string{"AUDIT_CHAIN_KEY": chainKey, "AUDIT_STDOUT": "on"}, lic, stdoutClock, &logs)
	if got := jobNames(m); !slices.Equal(got, []string{"audit-seal/5s", "audit-seal-catchup/24h0m0s", "audit-chain-prune/24h0m0s", "audit-export-stdout/2s"}) {
		t.Fatalf("jobs %v", got)
	}
	// The sealer and the delivery look for records every few seconds: only what they find is a trace.
	for i, j := range m.Jobs {
		if j.OwnSpans != (i == 0 || i == 3) {
			t.Errorf("%s: OwnSpans %v", j.Name, j.OwnSpans)
		}
	}
	stdoutClock.set(time.Now().Add(2 * time.Hour))
	if err := m.Jobs[3].Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := warnings(t, logs.String()); !slices.Equal(got, []string{msgAuditLapsed}) {
		t.Fatalf("%v", got)
	}

	// With a key: no warn.
	logs.Reset()
	m = buildAudit(t, map[string]string{"AUDIT_CHAIN_KEY": chainKey}, lic, kernel.FixedClock{T: time.Now()}, &logs)
	if m.BeforeServing != nil || logs.Len() != 0 || len(m.AuditRetention.Rules) != 0 {
		t.Fatalf("%s %+v", logs.String(), m.AuditRetention)
	}
}

func TestPrunedRunIsHandedOverWhole(t *testing.T) {
	at := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	got := prunedRunOf(app.AuditPrunedRun{RunAt: at, BeforeID: 5, Items: []app.AuditPruned{{Prefix: "a", Cutoff: at, Deleted: 2}, {Cutoff: at}}})
	if got.RunAt != at || got.BeforeID != 5 || len(got.Items) != 2 || got.Items[0].Prefix != "a" || got.Items[0].Deleted != 2 || got.Items[1].Prefix != "" {
		t.Fatalf("%+v", got)
	}
}

// warnings are the messages of the warn records in a JSON log.
func warnings(t *testing.T, log string) []string {
	t.Helper()
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		if line == "" {
			continue
		}
		if !strings.Contains(line, `"level":"WARN"`) {
			t.Fatalf("not a warn: %s", line)
		}
		_, rest, _ := strings.Cut(line, `"msg":"`)
		msg, _, _ := strings.Cut(rest, `"`)
		out = append(out, msg)
	}
	return out
}

// stepClock is a clock a test moves.
type stepClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *stepClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

func (c *stepClock) set(t time.Time) { c.mu.Lock(); defer c.mu.Unlock(); c.t = t }

// The stdout sink writes info records: a LOG_LEVEL that drops them would lose every record while
// the position advances, so the combination is refused at start.
func TestStdoutNeedsALogLevelThatWritesInfo(t *testing.T) {
	const want = "AUDIT_STDOUT: needs LOG_LEVEL info or debug"
	for _, level := range []string{"warn", "error", "fatal", "silent"} {
		e := map[string]string{"AUDIT_STDOUT": "on", "LOG_LEVEL": level}
		var issue config.Issue
		if _, err := auditExportSettingsOf(e); !errors.As(err, &issue) || err.Error() != want || issue.Name != "AUDIT_STDOUT" {
			t.Errorf("%s: %v", level, err)
		}
		if _, err := Edition().Extensions(e); err == nil || err.Error() != want {
			t.Errorf("Extensions %s: %v", level, err)
		}
	}
	for _, level := range []string{"", "info", "debug", "trace"} {
		if s, err := auditExportSettingsOf(map[string]string{"AUDIT_STDOUT": "on", "LOG_LEVEL": level}); err != nil || !s.stdout {
			t.Errorf("%q: %+v %v", level, s, err)
		}
	}
	// With the sink off the level does not matter.
	if _, err := auditExportSettingsOf(map[string]string{"AUDIT_STDOUT": "off", "LOG_LEVEL": "silent"}); err != nil {
		t.Error(err)
	}
}

// A run of a job in a span of the scheduler (the daily catch-up) that is refused by the chain's head
// fails that span each time, while the log has one record of the streak.
func TestARefusedHeadFailsEveryRunAndIsLoggedOnce(t *testing.T) {
	for want, refusal := range map[string]error{"head_unverified": auditapp.ErrHeadUnverified, "head_key_not_held": auditapp.ErrHeadKeyNotHeld} {
		var logs bytes.Buffer
		a := &headAlarm{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
		for range 2 {
			ctx, told := kernel.WithJobRun(context.Background())
			if err := a.judge(ctx, fmt.Errorf("wrapped: %w", refusal)); err != nil || told.Failure() != want {
				t.Errorf("%v, failure %q, want %q", err, told.Failure(), want)
			}
		}
		if n := strings.Count(logs.String(), "\n"); n != 1 {
			t.Errorf("%d records: %s", n, logs.String())
		}
	}
}
