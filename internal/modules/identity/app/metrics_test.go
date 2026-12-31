package app_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// limiterMetrics records LimiterHit; the other kernel.Metrics methods are not identity's.
type limiterMetrics struct{ hits []string }

func (m *limiterMetrics) CallFinished(string, string, time.Duration) {}
func (m *limiterMetrics) UpstreamError(string, string)               {}
func (m *limiterMetrics) LimiterHit(l string)                        { m.hits = append(m.hits, l) }
func (m *limiterMetrics) CallLogWriteFailed()                        {}
func (m *limiterMetrics) LeaseHeld(string, bool)                     {}
func (m *limiterMetrics) EmbedWait(string, time.Duration)            {}

func withLimiterMetrics(f *fixture) *limiterMetrics {
	m := &limiterMetrics{}
	f.Deps.Metrics = m
	return m
}

func wantHits(t *testing.T, m *limiterMetrics, want ...string) {
	t.Helper()
	if !slices.Equal(m.hits, want) {
		t.Fatalf("limiter hits %q, want %q", m.hits, want)
	}
}

// A refusal by the sk_ limiter is counted as token_auth; a failure within the budget is not.
func TestTokenLimiterRefusalsAreCounted(t *testing.T) {
	f := newFixture()
	m := withLimiterMetrics(f)
	_, err := app.AuthenticateToken(ctx, f.Deps, "sk_nope", "203.0.113.1")
	_ = wantCode(t, err, domain.CodeInvalidToken)
	wantHits(t, m)
	f.TokenLimiter.Deny = true
	_, err = app.AuthenticateToken(ctx, f.Deps, "sk_nope", "203.0.113.1")
	_ = wantCode(t, err, domain.CodeRateLimited)
	wantHits(t, m, kernel.LimiterTokenAuth)
}

func TestLinkLimiterRefusalsAreCounted(t *testing.T) {
	f := newFixture()
	m := withLimiterMetrics(f)
	_, err := redeem(f, "ll_nope", "203.0.113.1")
	_ = wantCode(t, err, domain.CodeInvalidLink)
	wantHits(t, m)
	f.LinkLimiter.Deny = true
	_, err = redeem(f, "ll_nope", "203.0.113.1")
	_ = wantCode(t, err, domain.CodeRateLimited)
	wantHits(t, m, kernel.LimiterLinkLogin)
}

// The callback limiter only holds back the audit record of a failed exchange: that is what counts.
func TestCallbackAuditLimiterRefusalsAreCounted(t *testing.T) {
	f := newFixture()
	m := withLimiterMetrics(f)
	f.OIDC.Next = nil
	fail := func() {
		state := start(t, f, "/").Query().Get("state")
		_, err := callback(f, state, "203.0.113.1")
		_ = wantCode(t, err, domain.CodeInvalidState)
	}
	fail()
	wantHits(t, m)
	f.CallbackLimit.Deny = true
	fail()
	wantHits(t, m, kernel.LimiterCallbackAudit)
}

// Without Deps.Metrics a refusal is still a refusal.
func TestLimiterRefusalsNeedNoMetrics(t *testing.T) {
	f := newFixture()
	f.TokenLimiter.Deny = true
	_, err := app.AuthenticateToken(ctx, f.Deps, "sk_nope", "203.0.113.1")
	_ = wantCode(t, err, domain.CodeRateLimited)
}

func (m *limiterMetrics) EcosystemFeedPolled(string)       {}
func (m *limiterMetrics) EcosystemFeedSucceeded(time.Time) {}
