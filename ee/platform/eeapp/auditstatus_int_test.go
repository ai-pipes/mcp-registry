// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"context"
	"testing"
	"time"
)

// audit-export-status is judged through the CLI of the edition over the module's own tables; the
// licence is not needed.

func TestAuditExportStatusBeforeTheFirstSeal(t *testing.T) {
	s := verifyStack(t, map[string]string{"AUDIT_CHAIN_KEY": ""})
	insertAudit(t, s.db, "test.one")
	code, out, errOut := s.cli("audit-export-status")
	want := "chain: last seq 0, unsealed 1, segment - (no key)\n" +
		"webhook: not configured, position -, behind -, last success -, failing since -, last error -\n" +
		"syslog: not configured, position -, behind -, last success -, failing since -, last error -\n" +
		"stdout: not configured, position -, behind -, last success -, failing since -, last error -\n"
	if code != 0 || errOut != "" || out != want {
		t.Fatalf("exit %d, stderr %q\n%s\nwant\n%s", code, errOut, out, want)
	}
}

func TestAuditExportStatusReportsTheChainAndEverySink(t *testing.T) {
	s := verifyStack(t, map[string]string{
		"AUDIT_STDOUT": "on", "AUDIT_WEBHOOK_URL": "https://collector.example.com/audit", "AUDIT_WEBHOOK_SECRET": "0123456789abcdef",
	})
	ctx := context.Background()
	for range 3 {
		insertAudit(t, s.db, "test.status")
	}
	sealAll(t, auditDeps(t, s.db)) // 3 and audit.chain_started: last seq 4
	insertAudit(t, s.db, "test.late")
	since := time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)
	ok := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	if _, err := s.db.Exec(ctx, `insert into ee_auditexport.sinks (name, position, last_error, last_success_at, failing_since) values
		('stdout', 1, 'timeout', $1, $2), ('syslog', 4, null, $1, null)`, ok, since); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := s.cli("audit-export-status")
	want := "chain: last seq 4, unsealed 1, segment 1 (key)\n" +
		"webhook: configured, position -, behind -, last success -, failing since -, last error -\n" +
		"syslog: not configured, position 4, behind 0, last success 2026-12-08T09:00:00Z, failing since -, last error -\n" +
		"stdout: configured, position 1, behind 3, last success 2026-12-08T09:00:00Z, failing since 2026-12-08T09:30:00Z, last error timeout\n"
	if code != 0 || errOut != "" || out != want {
		t.Fatalf("exit %d, stderr %q\n%s\nwant\n%s", code, errOut, out, want)
	}
	// Arguments are a usage error.
	if code, _, _ := s.cli("audit-export-status", "x"); code != 2 {
		t.Fatalf("exit %d", code)
	}
}
