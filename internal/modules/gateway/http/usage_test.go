package http_test

// GET /api/usage: the guards, the time zone, whose calls are asked for, the response.

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

func TestUsageNeedsASession(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		name, path, method string
		hdr                []string
		status             int
		code               string
	}{
		{"anonymous", "/api/usage?tz=UTC", "GET", nil, 401, "unauthenticated|sign in required"},
		{"anonymous without a zone", "/api/usage", "GET", nil, 401, "unauthenticated|sign in required"},
		{"a bearer token", "/api/usage?tz=UTC", "GET", []string{"Authorization: Bearer " + aliceToken}, 401, "unauthenticated|tokens do not work on the web API"},
		{"a member below the prefix", "/api/usage/x", "GET", []string{"Cookie: session=member-session"}, 404, ""},
		{"another method", "/api/usage?tz=UTC", "DELETE", []string{"Cookie: session=member-session"}, 404, ""},
	} {
		r := e.do(t, c.method, c.path, "", c.hdr...)
		if r.status != c.status || (c.code != "" && errorCode(t, r) != c.code) {
			t.Errorf("%s: %d %s", c.name, r.status, r.body)
		}
	}
	if len(e.gw.usageAsked) != 0 {
		t.Fatalf("the log was read: %+v", e.gw.usageAsked)
	}
}

func TestUsageRefusesAMissingOrUnknownZone(t *testing.T) {
	e := newEnv(t)
	for _, query := range []string{
		"", "?tz=", "?tz=Local", "?tz=Mars/Olympus", "?tz=%2B02:00", "?tz=../../etc/passwd", "?tz=/etc/localtime",
		"?tz=Europe", "?tz=zone.tab", "?tz=%00", "?tz=" + strings.Repeat("z", 5000), "?TZ=UTC", "?tz=Mars/Olympus&tz=UTC",
	} {
		r := e.do(t, "GET", "/api/usage"+query, "", "Cookie: session=member-session")
		if r.status != 422 || !strings.HasPrefix(errorCode(t, r), "invalid_request|tz: ") {
			t.Errorf("%.40s: %d %s", query, r.status, r.body)
		}
	}
	if len(e.gw.usageAsked) != 0 {
		t.Fatalf("a refused query reached the use case: %+v", e.gw.usageAsked)
	}
}

func TestUsageIsThePersonsOwnAndAnswersTheContract(t *testing.T) {
	e := newEnv(t)
	e.gw.usage = gateway.Usage{
		HasCalls: true,
		Days:     []gateway.DayUsage{{Day: "2026-12-25"}, {Day: "2026-12-26", Calls: 4, Failed: 3}},
		Servers:  []gateway.ServerUsage{{Server: "<a>&b", Calls: 4, Failed: 3, SignIn: 1, Timeout: 2}},
	}
	// No parameter names another person.
	r := e.do(t, "GET", "/api/usage?tz="+url.QueryEscape("America/Argentina/Buenos_Aires")+"&user=root&userId=root", "", "Cookie: session=member-session")
	want := `{"hasCalls":true,"days":[{"day":"2026-12-25","calls":0,"failed":0},{"day":"2026-12-26","calls":4,"failed":3}],` +
		`"servers":[{"server":"<a>&b","calls":4,"failed":3,"signIn":1,"timeout":2}]}`
	if r.status != 200 || string(r.body) != want || r.header.Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s %s", r.status, r.header.Get("Content-Type"), r.body)
	}
	schematest.Valid(t, "UsageResponse", string(r.body))
	if q := e.gw.usageAsked[0]; q.Principal.UserID != "alice" || q.Zone.String() != "America/Argentina/Buenos_Aires" {
		t.Fatalf("asked %+v", q)
	}

	// Lists are never null.
	e.gw.usage = gateway.Usage{}
	r = e.do(t, "GET", "/api/usage?tz=UTC", "", "Cookie: session=admin-session")
	if r.status != 200 || string(r.body) != `{"hasCalls":false,"days":[],"servers":[]}` || e.gw.usageAsked[1].Principal.UserID != "root" {
		t.Fatalf("%d %s", r.status, r.body)
	}

	e.gw.usageErr = errors.New("db down")
	if r := e.do(t, "GET", "/api/usage?tz=UTC", "", "Cookie: session=member-session"); r.status != 500 || errorCode(t, r) != "internal|Internal error" {
		t.Fatalf("%d %s", r.status, r.body)
	}
}
