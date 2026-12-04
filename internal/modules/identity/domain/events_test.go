package domain_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestUserDisabledEventCarriesThePersonTheAdminAndTheTimeInUTC(t *testing.T) {
	at := time.Date(2026, 12, 4, 10, 11, 12, 345678900, time.FixedZone("x", 3600))
	e := domain.UserDisabledEvent("u-1", "admin-1", at)
	if domain.EventUserDisabled != "identity.user_disabled" || e.Type != domain.EventUserDisabled {
		t.Fatalf("type %q", e.Type)
	}
	if e.Payload["userId"] != "u-1" || e.Payload["by"] != "admin-1" || e.Payload["at"] != "2026-12-04T09:11:12.3456789Z" {
		t.Fatalf("payload %v", e.Payload)
	}
	if !slices.Equal(domain.EventTypes(), []string{"identity.user_disabled"}) {
		t.Fatalf("EventTypes %v", domain.EventTypes())
	}
}
