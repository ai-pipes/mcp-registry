package kernel_test

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestAuditContextRoundTrips(t *testing.T) {
	want := kernel.AuditContext{IP: "203.0.113.7", RequestID: "r1", Via: kernel.AuditViaSession}
	got := kernel.AuditContextOf(kernel.WithAuditContext(context.Background(), want))
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// A later call replaces the whole context.
	next := kernel.AuditContext{RequestID: "r2"}
	if got := kernel.AuditContextOf(kernel.WithAuditContext(kernel.WithAuditContext(context.Background(), want), next)); got != next {
		t.Fatalf("replaced: got %+v, want %+v", got, next)
	}
}

func TestWithAuditViaKeepsIPAndRequestID(t *testing.T) {
	ctx := kernel.WithAuditContext(context.Background(), kernel.AuditContext{IP: "198.51.100.1", RequestID: "r1", Via: kernel.AuditViaSession})
	got := kernel.AuditContextOf(kernel.WithAuditVia(ctx, kernel.AuditViaToken))
	want := kernel.AuditContext{IP: "198.51.100.1", RequestID: "r1", Via: kernel.AuditViaToken}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// On a context without one, only Via is set.
	if got := kernel.AuditContextOf(kernel.WithAuditVia(context.Background(), kernel.AuditViaCLI)); got != (kernel.AuditContext{Via: kernel.AuditViaCLI}) {
		t.Fatalf("bare context: %+v", got)
	}
}

func TestAuditContextOfAnEmptyContextIsZero(t *testing.T) {
	if got := kernel.AuditContextOf(context.Background()); got != (kernel.AuditContext{}) {
		t.Fatalf("got %+v", got)
	}
}

func TestAuditViaValuesAreTheStoredOnes(t *testing.T) {
	got := []string{kernel.AuditViaSession, kernel.AuditViaToken, kernel.AuditViaCLI, kernel.AuditViaScheduler, kernel.AuditViaSystem}
	want := []string{"session", "token", "cli", "scheduler", "system"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("via %d = %q, want %q (the check constraint of platform.audit_log.via)", i, got[i], want[i])
		}
	}
}
