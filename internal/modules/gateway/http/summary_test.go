package http_test

// GET /api/calls/summary and GET /api/calls/failing: the guards of the /api/calls prefix, the time
// zone, the responses.

import (
	"errors"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

const (
	summaryPath = "/api/calls/summary"
	failingPath = "/api/calls/failing"
)

func TestTheCallsOfEveryoneAreForAdministratorsOnlyBeforeTheQueryIsRead(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{summaryPath, failingPath} {
		for _, c := range []struct {
			name, method, hdr string
			status            int
			code              string
		}{
			{"anonymous", "GET", "X-Test: 1", 401, "unauthenticated|sign in required"},
			{"an administrator's token", "GET", "Authorization: Bearer " + adminToken, 401, "unauthenticated|tokens do not work on the web API"},
			{"a member", "GET", "Cookie: session=member-session", 403, "forbidden|admin only"},
			{"another method", "DELETE", "Cookie: session=admin-session", 404, ""},
		} {
			for _, query := range []string{"", "?tz=UTC"} {
				r := e.do(t, c.method, path+query, "", c.hdr)
				if r.status != c.status || (c.code != "" && errorCode(t, r) != c.code) {
					t.Errorf("%s on %s%s: %d %s", c.name, path, query, r.status, r.body)
				}
			}
		}
	}
	if len(e.gw.summaryAsked) != 0 || len(e.gw.failingAsked) != 0 {
		t.Fatalf("the log was read: %+v %+v", e.gw.summaryAsked, e.gw.failingAsked)
	}
}

func TestCallsSummaryRefusesAMissingOrUnknownZone(t *testing.T) {
	e := newEnv(t)
	for _, query := range []string{"", "?tz=", "?tz=Local", "?tz=Mars/Olympus"} {
		r := e.do(t, "GET", summaryPath+query, "", "Cookie: session=admin-session")
		if r.status != 422 || !strings.HasPrefix(errorCode(t, r), "invalid_request|tz: ") {
			t.Errorf("%s: %d %s", query, r.status, r.body)
		}
	}
	if len(e.gw.summaryAsked) != 0 {
		t.Fatalf("a refused query reached the use case: %+v", e.gw.summaryAsked)
	}
}

func TestTheCallsOfEveryoneAnswerTheContract(t *testing.T) {
	e := newEnv(t)
	get := func(path, schema, want string) {
		t.Helper()
		r := e.do(t, "GET", path, "", "Cookie: session=admin-session")
		if r.status != 200 || string(r.body) != want || r.header.Get("Content-Type") != "application/json" {
			t.Fatalf("%s: %d %s %s", path, r.status, r.header.Get("Content-Type"), r.body)
		}
		schematest.Valid(t, schema, string(r.body))
	}
	const query = summaryPath + "?tz=Europe/Belgrade"

	// Lists are never null.
	get(query, "CallsSummary", `{"days":[],"outcomes":[],"servers":[],"callers":[]}`)
	get(failingPath, "FailingServers", `[]`)

	e.gw.summary = gateway.CallsSummary{
		Days:     []gateway.DayUsage{{Day: "2026-12-26", Calls: 4, Failed: 3}},
		Outcomes: []gateway.OutcomeCount{{Outcome: gateway.OutcomeDeniedQuota, Calls: 3}},
		Servers:  []gateway.ServerCount{{Server: "<a>&b", Calls: 4, Failed: 3}},
		Callers:  []gateway.CallerCount{{UserID: "u-1", Calls: 4, Failed: 3}},
	}
	e.gw.failing = []gateway.FailingServer{{Server: "<a>&b", Calls: 12, Failed: 6, Reason: gateway.OutcomeTransportError}}
	get(query, "CallsSummary", `{"days":[{"day":"2026-12-26","calls":4,"failed":3}],"outcomes":[{"outcome":"denied:quota","calls":3}],`+
		`"servers":[{"server":"<a>&b","calls":4,"failed":3}],"callers":[{"userId":"u-1","calls":4,"failed":3}]}`)
	get(failingPath, "FailingServers", `[{"server":"<a>&b","calls":12,"failed":6,"reason":"transport_error"}]`)
	if q := e.gw.summaryAsked[1]; q.Principal.UserID != "root" || q.Zone.String() != "Europe/Belgrade" || e.gw.failingAsked[1].UserID != "root" {
		t.Fatalf("asked %+v and %+v", q, e.gw.failingAsked[1])
	}

	e.gw.usageErr = errors.New("db down")
	for _, path := range []string{query, failingPath} {
		if r := e.do(t, "GET", path, "", "Cookie: session=admin-session"); r.status != 500 || errorCode(t, r) != "internal|Internal error" {
			t.Errorf("%s: %d %s", path, r.status, r.body)
		}
	}
}
