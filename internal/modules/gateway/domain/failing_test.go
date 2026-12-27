package domain_test

import (
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

// reached decides for every outcome whether the call got to the server and ended there. A new
// outcome fails the test until it is decided here too.
var reached = map[domain.CallOutcome]bool{
	domain.OutcomeOK:                    true,
	domain.OutcomeCancelled:             true,
	domain.OutcomeTimeout:               true,
	domain.OutcomeTransportError:        true,
	domain.OutcomeUpstreamError:         true,
	domain.OutcomeInputRequired:         false, // not ended: the round that ends the call counts
	domain.OutcomeTask:                  false, // likewise
	domain.OutcomeDeniedNotFound:        false,
	domain.OutcomeDeniedInvalidArgs:     false,
	domain.OutcomeDeniedQuota:           false,
	domain.OutcomeDeniedNeedsConnection: false,
	domain.OutcomeDeniedExpired:         false,
}

func TestReachedOutcomes(t *testing.T) {
	var want []domain.CallOutcome
	for _, o := range domain.AllOutcomes() {
		r, decided := reached[o]
		if !decided {
			t.Errorf("%s: not decided whether the call reached the server", o)
		}
		if r {
			want = append(want, o)
		}
	}
	got := domain.ReachedOutcomes()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestAServerFails(t *testing.T) {
	for _, c := range []struct {
		name string
		day  domain.ServerDay
		want bool
	}{
		{"no calls", domain.ServerDay{}, false},
		{"too few calls to judge", domain.ServerDay{Calls: 9, Transport: 9}, false},
		{"a fifth without an answer", domain.ServerDay{Calls: 10, Transport: 2}, true},
		{"a fifth without an answer, of both kinds", domain.ServerDay{Calls: 10, Timeout: 1, Transport: 1}, true},
		{"less than a fifth without an answer", domain.ServerDay{Calls: 11, Timeout: 1, Transport: 1}, false},
		{"less than half failed", domain.ServerDay{Calls: 10, Transport: 1, Upstream: 3}, false},
		{"half failed, of both kinds", domain.ServerDay{Calls: 10, Transport: 1, Upstream: 4}, true},
		{"errors the server answered, less than half", domain.ServerDay{Calls: 10, Upstream: 4}, false},
		{"errors the server answered, half", domain.ServerDay{Calls: 10, Upstream: 5}, true},
	} {
		if got := c.day.Failing(); got != c.want {
			t.Errorf("%s: %+v: got %v", c.name, c.day, got)
		}
	}
}

func TestTheReasonAServerFails(t *testing.T) {
	for _, c := range []struct {
		day    domain.ServerDay
		reason domain.CallOutcome
		failed int
	}{
		{domain.ServerDay{Timeout: 2, Transport: 2}, domain.OutcomeTransportError, 4},
		{domain.ServerDay{Timeout: 2, Transport: 2, Upstream: 2}, domain.OutcomeTransportError, 6},
		{domain.ServerDay{Timeout: 2, Transport: 1, Upstream: 2}, domain.OutcomeTimeout, 5},
		{domain.ServerDay{Timeout: 3, Transport: 2}, domain.OutcomeTimeout, 5},
		{domain.ServerDay{Timeout: 1, Transport: 2, Upstream: 3}, domain.OutcomeUpstreamError, 6},
	} {
		if got := c.day.Reason(); got != c.reason || c.day.Failed() != c.failed {
			t.Errorf("%+v: got %s, %d failed", c.day, got, c.day.Failed())
		}
	}
}
