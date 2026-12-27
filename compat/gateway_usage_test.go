//go:build compat

package compat_test

// GET /api/usage: everyone with a session reads a summary of their own calls and of nobody else's.
// Decided (both branches asserted): own-calls; the reference has no such route.

import (
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/harness"
)

type gwDayUsage struct {
	Day           string
	Calls, Failed int
}

type gwServerUsage struct {
	Server                         string
	Calls, Failed, SignIn, Timeout int
}

type gwUsage struct {
	HasCalls bool
	Days     []gwDayUsage
	Servers  []gwServerUsage
}

// gwUsageOf reads the summary and checks what holds for every one: seven consecutive days.
func gwUsageOf(t *testing.T, c *harness.Client, query string) gwUsage {
	t.Helper()
	r := c.Do(t, "GET", "/api/usage?"+query, nil)
	if r.Status != 200 {
		t.Fatalf("GET /api/usage?%s: %d %.300s", query, r.Status, r.Body)
	}
	var u gwUsage
	r.JSON(t, "UsageResponse", &u)
	if len(u.Days) != 7 || u.Servers == nil {
		t.Fatalf("GET /api/usage?%s: %s", query, r.Body)
	}
	last, err := time.Parse(time.DateOnly, u.Days[6].Day)
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range u.Days {
		if d.Day != last.AddDate(0, 0, i-6).Format(time.DateOnly) {
			t.Fatalf("the days are not seven in a row, oldest first: %+v", u.Days)
		}
	}
	return u
}

// sum is the calls and failures of all seven days (a scenario may run over midnight).
func (u gwUsage) sum() (calls, failed int) {
	for _, d := range u.Days {
		calls, failed = calls+d.Calls, failed+d.Failed
	}
	return calls, failed
}

func TestGatewayOwnCalls(t *testing.T) {
	s := harness.Shared(t)
	admin := s.Admin(t)
	if !s.Fixed(harness.DevOwnCalls) {
		if r := admin.Do(t, "GET", "/api/usage?tz=UTC", nil); r.Status != 404 {
			t.Fatalf("reference: GET /api/usage: %d %.200s", r.Status, r.Body)
		}
		return
	}

	led := newMCPLedger(t, s)
	e := gwNewServer(t, led, admin, nil, "none")
	alice, bob := gwNewPerson(t, s, led), gwNewPerson(t, s, led)
	name := harness.Unique("usage-bot")
	cliOK(t, s, "", "create-service-account", "--name", name)
	botToken, _, _ := strings.Cut(cliOK(t, s, "", "create-token", "svc-"+name, "--name", "ci").Stdout, "\n")
	bot := led.session(botToken)

	expect := func(t *testing.T, who string, c *harness.Client, calls, failed int, servers ...gwServerUsage) {
		t.Helper()
		u := gwUsageOf(t, c, "tz=UTC")
		gotCalls, gotFailed := u.sum()
		if u.HasCalls != (calls > 0) || gotCalls != calls || gotFailed != failed || !slices.Equal(u.Servers, servers) {
			t.Errorf("%s: %+v, want %d calls, %d failed, %+v", who, u, calls, failed, servers)
		}
	}

	expect(t, "alice before her first call", alice.c, 0, 0)
	t.Run("a person sees the calls of their own agents and nobody else's", func(t *testing.T) {
		alice.call(led, e.ref("echo"), map[string]any{"text": "a"})
		alice.call(led, e.ref("echo"), map[string]any{"text": "b"})
		alice.call(led, e.ref("nope"), map[string]any{})
		expect(t, "bob while only alice has called", bob.c, 0, 0)
		bob.call(led, e.ref("echo"), map[string]any{"text": "c"})
		led.call(bot, "call_tool", map[string]any{"tool": "ghost.nope", "arguments": map[string]any{}})
		if rows := gwRowsWhere(t, s, "server = $1", "ghost"); len(rows) == 0 {
			t.Fatal("the service account's call is not in the log: the scenario proves nothing about it")
		}

		expect(t, "alice", alice.c, 3, 1, gwServerUsage{Server: e.slug, Calls: 3, Failed: 1})
		expect(t, "bob", bob.c, 1, 0, gwServerUsage{Server: e.slug, Calls: 1})
		expect(t, "an administrator without calls", admin, 0, 0)
		// No parameter names another person.
		if got, own := gwUsageOf(t, bob.c, "tz=UTC&user="+alice.id+"&userId="+alice.id), gwUsageOf(t, bob.c, "tz=UTC"); !reflect.DeepEqual(got, own) {
			t.Errorf("with alice's id bob reads %+v, his own is %+v", got, own)
		}
	})

	insert := func(user, server, outcome string, at time.Time) {
		t.Helper()
		execSQL(t, s, `insert into gateway.calls (user_id, server, tool, started_at, duration_ms, outcome)
			values ($1::uuid, $2, 'x', $3, 1, $4)`, user, server, at, outcome)
	}

	t.Run("what an outcome counts as, and the order of the servers", func(t *testing.T) {
		p := gwNewPerson(t, s, led)
		now := time.Now()
		insert(p.id, "waiting", "input_required", now)
		insert(p.id, "waiting", "task", now)
		if u := gwUsageOf(t, p.c, "tz=UTC"); !u.HasCalls || len(u.Servers) != 0 {
			t.Errorf("only interim records: %+v, want hasCalls and no call", u)
		}
		for _, o := range []string{"ok", "cancelled", "upstream_error", "timeout", "transport_error", "denied:not_found", "denied:invalid_arguments", "denied:quota", "denied:needs_connection", "denied:expired"} {
			insert(p.id, "many", o, now)
		}
		insert(p.id, "b", "ok", now)
		insert(p.id, "a", "timeout", now)
		expect(t, "every outcome", p.c, 12, 9,
			gwServerUsage{Server: "many", Calls: 10, Failed: 8, SignIn: 2, Timeout: 1},
			gwServerUsage{Server: "a", Calls: 1, Failed: 1, Timeout: 1}, gwServerUsage{Server: "b", Calls: 1})
	})

	t.Run("the days are those of the time zone", func(t *testing.T) {
		p := gwNewPerson(t, s, led)
		const name = "Asia/Kathmandu" // +05:45, no clock changes
		zone := time.FixedZone(name, 5*3600+45*60)
		query := "tz=" + url.QueryEscape(name)
		day := gwUsageOf(t, p.c, query).Days[3].Day
		start, err := time.ParseInLocation(time.DateOnly, day, zone)
		if err != nil {
			t.Fatal(err)
		}
		insert(p.id, "s", "ok", start.Add(-time.Second))
		insert(p.id, "s", "ok", start)
		insert(p.id, "s", "timeout", start.Add(24*time.Hour-time.Second))
		insert(p.id, "s", "ok", start.AddDate(0, 0, -30))
		for _, d := range gwUsageOf(t, p.c, query).Days {
			want := gwDayUsage{Day: d.Day}
			switch d.Day {
			case day:
				want.Calls, want.Failed = 2, 1
			case start.AddDate(0, 0, -1).Format(time.DateOnly):
				want.Calls = 1
			}
			if d != want {
				t.Errorf("%+v, want %+v", d, want)
			}
		}
	})

	t.Run("the time zone is required and must exist; a session is required first", func(t *testing.T) {
		for _, query := range []string{"", "?tz=", "?tz=Local", "?tz=Mars/Olympus", "?tz=../UTC"} {
			expectZodBodyError(t, "GET /api/usage"+query, alice.c.Do(t, "GET", "/api/usage"+query, nil), 422, "tz")
		}
		// Names from before a zone was renamed, which browsers still send.
		for _, name := range []string{"Asia/Calcutta", "Europe/Kiev"} {
			gwUsageOf(t, alice.c, "tz="+url.QueryEscape(name))
		}
		if r := s.Anonymous().Do(t, "GET", "/api/usage", nil); r.Status != 401 {
			t.Errorf("anonymous: %d %.200s", r.Status, r.Body)
		}
		const refused = "unauthenticated|tokens do not work on the web API"
		if r := s.Anonymous().Do(t, "GET", "/api/usage?tz=UTC", nil, "Authorization: Bearer "+alice.token); r.Status != 401 || errorCode(t, r) != refused {
			t.Errorf("a token: %d %.200s", r.Status, r.Body)
		}
	})
}
