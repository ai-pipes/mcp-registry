//go:build compat

package compat_test

// GET /api/calls/summary and GET /api/calls/failing: administrators read the calls of everyone and
// the servers whose calls fail now; a member reads neither.
// Decided (both branches asserted): company-calls; the reference has neither route.

import (
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/harness"
)

type gwOutcomeCalls struct {
	Outcome string
	Calls   int
}

type gwServerCalls struct {
	Server        string
	Calls, Failed int
}

type gwCallerCalls struct {
	UserID        string
	Calls, Failed int
}

type gwCompanyCalls struct {
	Days     []gwDayUsage
	Outcomes []gwOutcomeCalls
	Servers  []gwServerCalls
	Callers  []gwCallerCalls
}

type gwFailingServer struct {
	Server        string
	Calls, Failed int
	Reason        string
}

func gwCompanyCallsOf(t *testing.T, admin *harness.Client) gwCompanyCalls {
	t.Helper()
	r := admin.Do(t, "GET", "/api/calls/summary?tz=UTC", nil)
	if r.Status != 200 {
		t.Fatalf("GET /api/calls/summary: %d %.300s", r.Status, r.Body)
	}
	var c gwCompanyCalls
	r.JSON(t, "CallsSummary", &c)
	if len(c.Days) != 7 {
		t.Fatalf("not seven days: %s", r.Body)
	}
	return c
}

func TestGatewayCompanyCalls(t *testing.T) {
	// A stack of its own: the numbers are those of the whole log.
	s := harness.Start(t, harness.Options{})
	admin := s.Admin(t)
	paths := []string{"/api/calls/summary?tz=UTC", "/api/calls/failing"}
	if !s.Fixed(harness.DevCompanyCalls) {
		for _, path := range paths {
			if r := admin.Do(t, "GET", path, nil); r.Status != 404 {
				t.Fatalf("reference: GET %s: %d %.200s", path, r.Status, r.Body)
			}
		}
		return
	}

	led := newMCPLedger(t, s)
	e := gwNewServer(t, led, admin, nil, "none")
	alice, bob := gwNewPerson(t, s, led), gwNewPerson(t, s, led)

	t.Run("an administrator without calls sees those of others", func(t *testing.T) {
		alice.call(led, e.ref("echo"), map[string]any{"text": "a"})
		alice.call(led, e.ref("nope"), map[string]any{})
		bob.call(led, e.ref("echo"), map[string]any{"text": "b"})
		c := gwCompanyCallsOf(t, admin)
		calls, failed := 0, 0 // of all days: the scenario may run over midnight
		for _, d := range c.Days {
			calls, failed = calls+d.Calls, failed+d.Failed
		}
		if calls != 3 || failed != 1 ||
			!slices.Equal(c.Outcomes, []gwOutcomeCalls{{"denied:not_found", 1}}) ||
			!slices.Equal(c.Servers, []gwServerCalls{{e.slug, 3, 1}}) ||
			!slices.Equal(c.Callers, []gwCallerCalls{{alice.id, 2, 1}, {bob.id, 1, 0}}) {
			t.Errorf("%+v", c)
		}
	})

	t.Run("the servers whose calls fail now", func(t *testing.T) {
		insert := func(server, outcome string, n int, ago time.Duration) {
			t.Helper()
			execSQL(t, s, `insert into gateway.calls (user_id, server, tool, started_at, duration_ms, outcome)
				select $1::uuid, $2, 'x', $3, 1, $4 from generate_series(1, $5::int)`, alice.id, server, time.Now().Add(-ago), outcome, n)
		}
		insert("no-answer", "ok", 8, time.Hour)
		insert("no-answer", "timeout", 1, time.Hour)
		insert("no-answer", "transport_error", 1, time.Hour)
		insert("errors", "ok", 5, time.Hour)
		insert("errors", "upstream_error", 5, time.Hour)
		insert("some-errors", "ok", 6, time.Hour)
		insert("some-errors", "upstream_error", 4, time.Hour)
		insert("few-calls", "timeout", 9, time.Hour)
		insert("refused", "denied:needs_connection", 20, time.Hour)
		insert("yesterday", "timeout", 20, 25*time.Hour)
		var got []gwFailingServer
		r := admin.Do(t, "GET", "/api/calls/failing", nil)
		if r.Status != 200 {
			t.Fatalf("GET /api/calls/failing: %d %.300s", r.Status, r.Body)
		}
		r.JSON(t, "FailingServers", &got)
		if !slices.Equal(got, []gwFailingServer{{"errors", 10, 5, "upstream_error"}, {"no-answer", 10, 2, "transport_error"}}) {
			t.Errorf("%+v", got)
		}
	})

	t.Run("nobody else reads them; the time zone is required", func(t *testing.T) {
		for _, path := range paths {
			if r := alice.c.Do(t, "GET", path, nil); r.Status != 403 || errorCode(t, r) != "forbidden|admin only" {
				t.Errorf("a member, %s: %d %.200s", path, r.Status, r.Body)
			}
			if r := s.Anonymous().Do(t, "GET", path, nil); r.Status != 401 {
				t.Errorf("anonymous, %s: %d %.200s", path, r.Status, r.Body)
			}
			if r := s.Anonymous().Do(t, "GET", path, nil, "Authorization: Bearer "+alice.token); r.Status != 401 {
				t.Errorf("a token, %s: %d %.200s", path, r.Status, r.Body)
			}
		}
		for _, query := range []string{"", "?tz=Mars/Olympus"} {
			expectZodBodyError(t, "GET /api/calls/summary"+query, admin.Do(t, "GET", "/api/calls/summary"+query, nil), 422, "tz")
		}
	})
}
