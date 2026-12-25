package kernel

import "time"

// Metrics is the narrow port through which the modules report what the Prometheus metrics count
// (implemented by internal/platform/metrics, the only package that imports the Prometheus client).
// Every label is an enumerated value or the slug of a server found in the catalog: never a person,
// a token, an argument or a name an agent typed (the number of series must stay bounded).
type Metrics interface {
	// CallFinished counts one call_tool and its duration. server is the slug of the catalog server
	// the call reached, "" when the tool was not found (denied:not_found); outcome is the
	// CallOutcome written to the call log.
	CallFinished(server, outcome string, d time.Duration)
	// UpstreamError counts one failed request to an upstream (kind is the UpstreamErrorKind).
	UpstreamError(server, kind string)
	// LimiterHit counts one request a limiter refused, or one audit record it held back (one of the
	// Limiter* values).
	LimiterHit(limiter string)
	// CallLogWriteFailed counts one call-log row that could not be written.
	CallLogWriteFailed()
	// LeaseHeld reports whether this process holds the lease name (a fixed name such as "leader",
	// never a value a person or an agent chose).
	LeaseHeld(name string, held bool)
	// EmbedWait observes how long one text waited for a run slot of the local embedder before its
	// run started; lane is EmbedLaneQuery or EmbedLanePassage.
	EmbedWait(lane string, d time.Duration)
	// EcosystemFeedPolled counts one poll of the agents registry's events feed; outcome is ok,
	// unavailable, refused or resynced.
	EcosystemFeedPolled(outcome string)
	// EcosystemFeedSucceeded records when the events feed was last read and applied.
	EcosystemFeedSucceeded(at time.Time)
}

// The values of EmbedWait's label: a search query, or a document being indexed.
const (
	EmbedLaneQuery   = "query"
	EmbedLanePassage = "passage"
)

// The values of LimiterHit's label. They are stable within 3.x (the metric names and labels are
// part of the stable surface): add new ones, never rename.
const (
	// LimiterTokenAuth: failed sk_ checks per client address on /mcp.
	LimiterTokenAuth = "token_auth"
	// LimiterLinkLogin: failed sign-in link redemptions per client address.
	LimiterLinkLogin = "link_login"
	// LimiterCallbackAudit: failed OIDC code exchanges past the audited number per client address.
	LimiterCallbackAudit = "callback_audit"
	// LimiterConcurrency: a person's call_tool calls in flight (MCP_MAX_CONCURRENT_PER_USER).
	LimiterConcurrency = "concurrency"
	// LimiterQuota: a server's daily limit per person.
	LimiterQuota = "quota"
	// LimiterOAuthRegister: OAuth client registrations (/oauth/register) per client address.
	LimiterOAuthRegister = "oauth_register"
	// LimiterOAuthToken: failed requests to the OAuth token endpoint per client address.
	LimiterOAuthToken = "oauth_token" //nolint:gosec // G101: a metric label value, not a credential
	// LimiterSCIMAuth: failed bearer checks on /scim/v2 per client address.
	LimiterSCIMAuth = "scim_auth"
)

// NoMetrics counts nothing: the metrics of a process without METRICS_PORT, of the CLI and of tests.
var NoMetrics Metrics = noMetrics{}

// MetricsOr is m, or NoMetrics when m is nil.
func MetricsOr(m Metrics) Metrics {
	if m == nil {
		return NoMetrics
	}
	return m
}

type noMetrics struct{}

func (noMetrics) CallFinished(string, string, time.Duration) {}
func (noMetrics) UpstreamError(string, string)               {}
func (noMetrics) LimiterHit(string)                          {}
func (noMetrics) CallLogWriteFailed()                        {}
func (noMetrics) LeaseHeld(string, bool)                     {}
func (noMetrics) EmbedWait(string, time.Duration)            {}
func (noMetrics) EcosystemFeedPolled(string)                 {}
func (noMetrics) EcosystemFeedSucceeded(time.Time)           {}
