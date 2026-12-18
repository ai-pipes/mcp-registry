package domain_test

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

var allFailures = []domain.SyncFailure{
	domain.FailureNeedsConnection, domain.FailureNoSecret, domain.FailureUnauthorized, domain.FailureTimeout,
	domain.FailureTooLarge, domain.FailureTransport, domain.FailureCredentialsUnavailable, domain.FailureRejected,
	domain.FailureInternal, domain.FailureTooManyTools,
}

func TestSyncFailureTextExactAndDistinct(t *testing.T) {
	want := map[domain.SyncFailure]string{
		domain.FailureNeedsConnection:        "An administrator needs to connect this server",
		domain.FailureCredentialsUnavailable: "The OAuth provider is unavailable",
		domain.FailureNoSecret:               "The server secret is not set",
		domain.FailureInternal:               "Internal sync error",
		domain.FailureUnauthorized:           "Upstream rejected the credentials (HTTP 401)",
		domain.FailureTimeout:                "Upstream did not respond in time",
		domain.FailureTooLarge:               "The upstream response exceeds the allowed size",
		domain.FailureTransport:              "Could not reach the upstream",
		domain.FailureRejected:               "Upstream answered tools/list with a JSON-RPC error",
		domain.FailureTooManyTools:           "Upstream lists more tools than SYNC_MAX_TOOLS allows",
	}
	seen := map[string]bool{}
	letters := regexp.MustCompile(`[A-Za-z]`)
	for _, f := range allFailures {
		got := domain.SyncFailureText(f)
		if got != want[f] || !letters.MatchString(got) || seen[got] {
			t.Errorf("%s: %q", f, got)
		}
		seen[got] = true
	}
	if len(want) != len(allFailures) {
		t.Fatal("table")
	}
	if domain.SyncFailureText("nonsense") != "Internal sync error" {
		t.Fatal("an unknown failure reads as internal")
	}
}

func TestSyncFailureStrings(t *testing.T) {
	want := map[domain.SyncFailure]string{
		domain.FailureNeedsConnection: "needs_connection", domain.FailureCredentialsUnavailable: "credentials_unavailable",
		domain.FailureNoSecret: "no_secret", domain.FailureInternal: "internal", domain.FailureUnauthorized: "unauthorized",
		domain.FailureTimeout: "timeout", domain.FailureTooLarge: "too_large", domain.FailureTransport: "transport",
		domain.FailureRejected: "rejected", domain.FailureTooManyTools: "too_many_tools",
	}
	for f, s := range want {
		if string(f) != s {
			t.Errorf("%q != %q", f, s)
		}
	}
}

func TestSyncFailureOfUpstream(t *testing.T) {
	kinds := map[kernel.UpstreamErrorKind]domain.SyncFailure{
		kernel.UpstreamUnauthorized: domain.FailureUnauthorized, kernel.UpstreamTimeout: domain.FailureTimeout,
		kernel.UpstreamTooLarge: domain.FailureTooLarge, kernel.UpstreamTransport: domain.FailureTransport,
		kernel.UpstreamRejected: domain.FailureRejected,
	}
	for k, want := range kinds {
		if got := domain.SyncFailureOfUpstream(k); got != want {
			t.Errorf("%s: %s", k, got)
		}
	}
	if domain.SyncFailureOfUpstream("weird") != domain.FailureTransport {
		t.Fatal("an unknown kind is a transport failure")
	}
}

func TestSyncRecords(t *testing.T) {
	if got := domain.SyncSuccess(ptr("admin-1"), t0, ""); !reflect.DeepEqual(got, domain.SyncRecord{StartedAt: t0, SyncedBy: ptr("admin-1")}) {
		t.Fatalf("%+v", got)
	}
	got := domain.SyncFailureRecord(domain.Problem(domain.FailureNoSecret), t0)
	if got.Error == nil || *got.Error != "The server secret is not set" || got.SyncedBy != nil || !got.StartedAt.Equal(t0) {
		t.Fatalf("%+v", got)
	}
	if r := domain.SyncSuccess(nil, t0, ""); r.SyncedBy != nil || r.Error != nil {
		t.Fatal("scheduled success")
	}
}

func TestMayLend(t *testing.T) {
	if !domain.MayLend(ptr("admin-1"), true) {
		t.Fatal("enabled admin lends")
	}
	if domain.MayLend(ptr("admin-1"), false) {
		t.Fatal("demoted or disabled admin does not")
	}
	if domain.MayLend(nil, true) {
		t.Fatal("nobody lends nothing")
	}
}

func TestFailureOfPersonalCredential(t *testing.T) {
	cases := map[domain.PersonalCredentialFailure]domain.SyncFailure{
		domain.CredentialNeedsConnection: domain.FailureNeedsConnection,
		domain.CredentialExpired:         domain.FailureNeedsConnection,
		domain.CredentialUnavailable:     domain.FailureCredentialsUnavailable,
	}
	for in, want := range cases {
		if got := domain.FailureOfCredential(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestSyncFailureTextOfTooManyTools(t *testing.T) {
	if got := domain.SyncFailureText(domain.FailureTooManyTools); got != "Upstream lists more tools than SYNC_MAX_TOOLS allows" {
		t.Fatalf("text = %q", got)
	}
	if domain.MaxDescriptionUnits != 8000 {
		t.Fatalf("MaxDescriptionUnits = %d", domain.MaxDescriptionUnits)
	}
}

func described(name, description string) domain.ToolSnapshot {
	return domain.ToolSnapshot{Name: name, Description: description, InputSchema: []byte(`{"type":"object"}`)}
}

func snapshotNames(in []domain.ToolSnapshot) []string {
	out := []string{}
	for _, s := range in {
		out = append(out, s.Name)
	}
	return out
}

func TestLimitSnapshotsRefusesMoreThanTheMaximum(t *testing.T) {
	in := []domain.ToolSnapshot{described("a", ""), described("b", ""), described("c", "")}
	kept, skipped, failure := domain.LimitSnapshots(in, 2)
	if failure != domain.FailureTooManyTools || len(kept) != 0 || len(skipped) != 0 {
		t.Fatalf("kept %v, skipped %v, failure %q", snapshotNames(kept), skipped, failure)
	}
	// Exactly the maximum is allowed.
	kept, skipped, failure = domain.LimitSnapshots(in, 3)
	if failure != "" || len(kept) != 3 || len(skipped) != 0 {
		t.Fatalf("at the maximum: kept %v, skipped %v, failure %q", snapshotNames(kept), skipped, failure)
	}
}

func TestLimitSnapshotsSkipsOnlyTheLongDescription(t *testing.T) {
	in := []domain.ToolSnapshot{
		described("a", strings.Repeat("x", 8000)), described("b", strings.Repeat("x", 8001)), described("c", ""),
	}
	kept, skipped, failure := domain.LimitSnapshots(in, 10)
	if failure != "" || !reflect.DeepEqual(snapshotNames(kept), []string{"a", "c"}) || !reflect.DeepEqual(skipped, []string{"b"}) {
		t.Fatalf("kept %v, skipped %v, failure %q", snapshotNames(kept), skipped, failure)
	}

	t.Run("UTF-16 units: 4001 characters outside the BMP are 8002 units", func(t *testing.T) {
		astral := []domain.ToolSnapshot{described("emoji", strings.Repeat("\U0001F600", 4001)), described("fits", strings.Repeat("\U0001F600", 4000))}
		kept, skipped, failure := domain.LimitSnapshots(astral, 10)
		if failure != "" || !reflect.DeepEqual(snapshotNames(kept), []string{"fits"}) || !reflect.DeepEqual(skipped, []string{"emoji"}) {
			t.Fatalf("kept %v, skipped %v, failure %q", snapshotNames(kept), skipped, failure)
		}
	})

	t.Run("skipped names keep the upstream order", func(t *testing.T) {
		long := strings.Repeat("y", 9000)
		kept, skipped, _ := domain.LimitSnapshots([]domain.ToolSnapshot{described("z", long), described("m", ""), described("a", long)}, 10)
		if !reflect.DeepEqual(skipped, []string{"z", "a"}) || !reflect.DeepEqual(snapshotNames(kept), []string{"m"}) {
			t.Fatalf("kept %v, skipped %v", snapshotNames(kept), skipped)
		}
	})
}

// Postgres stores no NUL in text or jsonb (SQLSTATE 22021, 22P05): one such tool must not fail the
// synchronisation of the others, and the name reported for it must itself be storable.
func TestLimitSnapshotsSkipsWhatPostgresCannotStore(t *testing.T) {
	nul := "a\x00b"
	with := func(name string, change func(*domain.ToolSnapshot)) domain.ToolSnapshot {
		s := described(name, "")
		change(&s)
		return s
	}
	in := []domain.ToolSnapshot{
		described("first", "fine"),
		described("descr", nul),
		described("na\x00me", ""),
		with("title", func(s *domain.ToolSnapshot) { s.Title = &nul }),
		with("value", func(s *domain.ToolSnapshot) { s.InputSchema = []byte(`{"type":"object","description":"a\u0000b"}`) }),
		with("key", func(s *domain.ToolSnapshot) { s.InputSchema = []byte(`{"type":"object","properties":{"a\u0000":{}}}`) }),
		with("output", func(s *domain.ToolSnapshot) { s.OutputSchema = []byte(`{"enum":["x",["\u0000"]]}`) }),
		// An escaped backslash before u0000 is the six characters, not a NUL.
		with("escaped", func(s *domain.ToolSnapshot) { s.InputSchema = []byte(`{"type":"object","pattern":"\\u0000"}`) }),
	}
	kept, skipped, failure := domain.LimitSnapshots(in, 10)
	if failure != "" || !reflect.DeepEqual(snapshotNames(kept), []string{"first", "escaped"}) ||
		!reflect.DeepEqual(skipped, []string{"descr", "na\uFFFDme", "title", "value", "key", "output"}) {
		t.Fatalf("kept %q, skipped %q, failure %q", snapshotNames(kept), skipped, failure)
	}
	if got := domain.MergeSkipped(nil, []kernel.UpstreamDroppedTool{{Name: nul}}); !reflect.DeepEqual(got, []string{"a\uFFFDb"}) {
		t.Fatalf("dropped names = %q", got)
	}
}

func TestSyncAuditNamesCutsAtFifty(t *testing.T) {
	refs := make([]string, 60)
	want := make([]string, 50)
	for i := range refs {
		refs[i] = fmt.Sprintf("srv.t%d", i)
		if i < 50 {
			want[i] = fmt.Sprintf("t%d", i)
		}
	}
	if got := domain.SyncAuditNames(refs, 50); !reflect.DeepEqual(got, want) {
		t.Fatalf("names = %v", got)
	}
	if got := domain.SyncAuditNames([]string{"srv.a.b"}, 50); !reflect.DeepEqual(got, []string{"a.b"}) {
		t.Fatalf("a dotted tool name: %v", got)
	}
	if got := domain.SyncAuditNames(nil, 50); got == nil || len(got) != 0 {
		t.Fatalf("no refs: %#v, want an empty list (a JSON array, not null)", got)
	}
	if domain.SyncAuditNameLimit != 50 {
		t.Fatalf("SyncAuditNameLimit = %d", domain.SyncAuditNameLimit)
	}
}

func TestScheduledFailureIsAuditedOnlyWhenItsTextIsNew(t *testing.T) {
	text := func(f domain.SyncFailure) *string { s := domain.SyncFailureText(f); return &s }
	stored := func(s string) *string { return &s }
	cases := []struct {
		name     string
		previous *string
		failure  domain.SyncFailure
		want     bool
	}{
		{"never synchronised", nil, domain.FailureTransport, true},
		{"after a success (no error stored)", nil, domain.FailureNeedsConnection, true},
		{"the same failure again", text(domain.FailureTransport), domain.FailureTransport, false},
		{"another failure", text(domain.FailureTransport), domain.FailureTimeout, true},
		{"an internal failure after an internal failure", text(domain.FailureInternal), domain.FailureInternal, false},
		{"a stored text no failure has now", stored("Something older"), domain.FailureTransport, true},
		{"an empty stored text", stored(""), domain.FailureTransport, true},
	}
	for _, c := range cases {
		if got := domain.ScheduledFailureIsNew(c.previous, domain.Problem(c.failure)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// Every failure's text is distinct, so a change of failure is always news.
	for _, a := range allFailures {
		for _, b := range allFailures {
			if got := domain.ScheduledFailureIsNew(text(a), domain.Problem(b)); got != (a != b) {
				t.Errorf("%s after %s: %v", b, a, got)
			}
		}
	}
}

func TestUnsupportedProtocolProblemText(t *testing.T) {
	cases := []struct {
		versions []string
		want     string
	}{
		{[]string{"2027-01-01", "2028-02-02"}, "the server supports no MCP version the gateway knows (server: 2027-01-01, 2028-02-02)"},
		{[]string{}, "the server supports no MCP version the gateway knows (server: )"},
		{nil, "the server supports no MCP version the gateway knows (server: )"},
	}
	for _, c := range cases {
		p := domain.SyncProblem{Failure: domain.FailureUnsupportedProtocol, Versions: c.versions}
		if got := p.Text(); got != c.want {
			t.Errorf("%v: %q", c.versions, got)
		}
	}
	if string(domain.FailureUnsupportedProtocol) != "unsupported_protocol" {
		t.Fatal("the audit label changed")
	}
	if got := domain.Problem(domain.FailureTimeout).Text(); got != domain.SyncFailureText(domain.FailureTimeout) {
		t.Fatalf("%q", got)
	}
	rec := domain.SyncFailureRecord(domain.SyncProblem{Failure: domain.FailureUnsupportedProtocol, Versions: []string{"2027-01-01"}}, t0)
	if rec.Error == nil || *rec.Error != "the server supports no MCP version the gateway knows (server: 2027-01-01)" {
		t.Fatalf("%v", rec.Error)
	}
}

func TestSyncProblemOfUpstream(t *testing.T) {
	if p := domain.SyncProblemOfUpstream(kernel.UnsupportedProtocolError([]string{"2027-01-01", "x"})); p.Failure != domain.FailureUnsupportedProtocol || !reflect.DeepEqual(p.Versions, []string{"2027-01-01"}) {
		t.Fatalf("%+v", p)
	}
	if p := domain.SyncProblemOfUpstream(kernel.NewUpstreamError(kernel.UpstreamTimeout)); p.Failure != domain.FailureTimeout || p.Versions != nil {
		t.Fatalf("%+v", p)
	}
	// A repeated failure with another version list is news.
	a, b := domain.SyncProblem{Failure: domain.FailureUnsupportedProtocol, Versions: []string{"2027-01-01"}}, domain.SyncProblem{Failure: domain.FailureUnsupportedProtocol, Versions: []string{"2028-01-01"}}
	text := a.Text()
	if domain.ScheduledFailureIsNew(&text, a) || !domain.ScheduledFailureIsNew(&text, b) {
		t.Fatal("full texts decide")
	}
}

func TestMergeSkipped(t *testing.T) {
	got := domain.MergeSkipped([]string{"long", "a"}, []kernel.UpstreamDroppedTool{{Name: "bad"}, {Name: "a"}, {Name: "bad"}})
	if !reflect.DeepEqual(got, []string{"long", "a", "bad"}) {
		t.Fatalf("%v", got)
	}
	if got := domain.MergeSkipped([]string{}, nil); got == nil || len(got) != 0 {
		t.Fatalf("%#v", got)
	}
}

func TestProtocolChange(t *testing.T) {
	s := func(v string) *string { return &v }
	cases := []struct {
		old     *string
		now     string
		changed bool
	}{
		{nil, "2026-07-28", false},
		{s(""), "2026-07-28", false},
		{s("2025-11-25"), "", false},
		{s("2025-11-25"), "2025-11-25", false},
		{s("2025-11-25"), "2026-07-28", true},
	}
	for _, c := range cases {
		if got := domain.ProtocolChanged(c.old, c.now); got != c.changed {
			t.Errorf("%v -> %q: %v", c.old, c.now, got)
		}
	}
}
