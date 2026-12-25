package kernel_test

import (
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

type countingMetrics struct{ calls int }

func (m *countingMetrics) CallFinished(string, string, time.Duration) { m.calls++ }
func (m *countingMetrics) UpstreamError(string, string)               { m.calls++ }
func (m *countingMetrics) LimiterHit(string)                          { m.calls++ }
func (m *countingMetrics) CallLogWriteFailed()                        { m.calls++ }
func (m *countingMetrics) LeaseHeld(string, bool)                     { m.calls++ }
func (m *countingMetrics) EmbedWait(string, time.Duration)            { m.calls++ }

func TestNoMetricsCountsNothingAndNeverPanics(_ *testing.T) {
	m := kernel.NoMetrics
	m.CallFinished("", "ok", time.Second)
	m.UpstreamError("s", "timeout")
	m.LimiterHit(kernel.LimiterQuota)
	m.CallLogWriteFailed()
	m.LeaseHeld("leader", true)
	m.EmbedWait(kernel.EmbedLanePassage, time.Second)
}

func TestMetricsOrFallsBackToNoMetrics(t *testing.T) {
	if got := kernel.MetricsOr(nil); got != kernel.NoMetrics {
		t.Fatalf("MetricsOr(nil) = %#v, want NoMetrics", got)
	}
	c := &countingMetrics{}
	kernel.MetricsOr(c).LimiterHit(kernel.LimiterConcurrency)
	if c.calls != 1 {
		t.Fatalf("MetricsOr(m) does not hand back m")
	}
}

// The limiter label values are stable surface within 3.x.
func TestLimiterLabelsAreStable(t *testing.T) {
	got := []string{
		kernel.LimiterTokenAuth, kernel.LimiterLinkLogin, kernel.LimiterCallbackAudit, kernel.LimiterConcurrency, kernel.LimiterQuota,
		kernel.LimiterOAuthRegister, kernel.LimiterOAuthToken, kernel.LimiterSCIMAuth,
	}
	want := []string{"token_auth", "link_login", "callback_audit", "concurrency", "quota", "oauth_register", "oauth_token", "scim_auth"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("limiter %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func (m *countingMetrics) EcosystemFeedPolled(string)       { m.calls++ }
func (m *countingMetrics) EcosystemFeedSucceeded(time.Time) { m.calls++ }
