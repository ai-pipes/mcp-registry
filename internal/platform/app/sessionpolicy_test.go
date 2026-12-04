package app

import (
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func TestSessionPolicyFollowsTheConfiguration(t *testing.T) {
	p := sessionPolicyOf(config.Config{SessionIdleHours: 2, SessionMaxDays: 3})
	if p.Idle != 2*time.Hour || p.Absolute != 72*time.Hour {
		t.Fatalf("policy = %+v", p)
	}
	if z := sessionPolicyOf(config.Config{}); z.Idle != 0 || z.Absolute != 0 {
		t.Fatalf("unset configuration must give the zero policy: %+v", z)
	}
}
