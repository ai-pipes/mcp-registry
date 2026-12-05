//go:build integration

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

const (
	auditAnn = "11111111-1111-4111-8111-111111111111"
	auditBob = "22222222-2222-4222-8222-222222222222"
)

type auditListRow struct {
	ID        string         `json:"id"`
	At        string         `json:"at"`
	ActorID   *string        `json:"actorId"`
	Action    string         `json:"action"`
	Target    *string        `json:"target"`
	Meta      map[string]any `json:"meta"`
	IP        *string        `json:"ip"`
	RequestID *string        `json:"requestId"`
	Via       *string        `json:"via"`
}

// seedAudit writes five records an hour apart, the newest at base: ann's server.create (with the
// request context), bob's server.update, ann's server.update, an anonymous auth.login_failed and
// bob's server.create.
func seedAudit(t *testing.T, pool *pgxpool.Pool, base time.Time) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `insert into platform.audit_log (at, actor_id, action, target, meta, ip, request_id, via) values
		($1::timestamptz - interval '4 hours', $2, 'server.create', 'gitea', '{"name":"Gitea"}', '203.0.113.7', 'req-1', 'session'),
		($1::timestamptz - interval '3 hours', $3, 'server.update', 'gitea', '{}', null, null, 'cli'),
		($1::timestamptz - interval '2 hours', $2, 'server.update', 'jira', '{}', '2001:db8::1', 'req-3', 'token'),
		($1::timestamptz - interval '1 hours', null, 'auth.login_failed', null, '{}', '198.51.100.2', 'req-4', null),
		($1::timestamptz, $3, 'server.create', 'jira', null, null, null, 'scheduler')`, base, auditAnn, auditBob)
	if err != nil {
		t.Fatal(err)
	}
}

func getAudit(t *testing.T, h http.Handler, query string) (int, []auditListRow, string) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/audit"+query, nil))
	if w.Code != 200 {
		return w.Code, nil, w.Body.String()
	}
	var rows []auditListRow
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
		t.Fatalf("%s: %v (%s)", query, err, w.Body.String())
	}
	return w.Code, rows, w.Body.String()
}

func actions(rows []auditListRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		actor := "-"
		if r.ActorID != nil {
			actor = (*r.ActorID)[:1]
		}
		out[i] = r.Action + "/" + actor
	}
	return out
}

func TestAuditListCarriesTheRequestContext(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	seedAudit(t, pool, time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	_, rows, body := getAudit(t, auditHandler(pool), "")
	if len(rows) != 5 {
		t.Fatalf("%d rows: %s", len(rows), body)
	}
	first, oldest := rows[0], rows[4]
	if first.IP != nil || first.RequestID != nil || first.Via == nil || *first.Via != "scheduler" || len(first.Meta) != 0 {
		t.Errorf("newest: %+v", first)
	}
	if oldest.IP == nil || *oldest.IP != "203.0.113.7" || oldest.RequestID == nil || *oldest.RequestID != "req-1" || oldest.Via == nil || *oldest.Via != "session" {
		t.Errorf("oldest: %+v", oldest)
	}
	if rows[2].IP == nil || *rows[2].IP != "2001:db8::1" {
		t.Errorf("an IPv6 address: %+v", rows[2])
	}
	// Every record names the three fields, null when unknown.
	for _, field := range []string{`"ip":`, `"requestId":`, `"via":`} {
		if strings.Count(body, field) != 5 {
			t.Errorf("%s appears %d times: %s", field, strings.Count(body, field), body)
		}
	}
}

func TestAuditListFilters(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	base := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	seedAudit(t, pool, base)
	h := auditHandler(pool)
	iso := func(d time.Duration) string { return base.Add(d).Format(time.RFC3339) }
	cases := []struct {
		name, query string
		want        []string
	}{
		{"everything, newest first", "", []string{"server.create/2", "auth.login_failed/-", "server.update/1", "server.update/2", "server.create/1"}},
		{"actor", "?actor=" + auditAnn, []string{"server.update/1", "server.create/1"}},
		{"actor in upper case", "?actor=" + strings.ToUpper(auditAnn), []string{"server.update/1", "server.create/1"}},
		{"another actor", "?actor=33333333-3333-4333-8333-333333333333", []string{}},
		{"action", "?action=server.create", []string{"server.create/2", "server.create/1"}},
		{"action is exact", "?action=server", []string{}},
		{"from is inclusive", "?from=" + iso(-time.Hour), []string{"server.create/2", "auth.login_failed/-"}},
		{"to is inclusive", "?to=" + iso(-3*time.Hour), []string{"server.update/2", "server.create/1"}},
		{"from and to", "?from=" + iso(-3*time.Hour) + "&to=" + iso(-2*time.Hour), []string{"server.update/1", "server.update/2"}},
		{"from equal to to", "?from=" + iso(-2*time.Hour) + "&to=" + iso(-2*time.Hour), []string{"server.update/1"}},
		{"an offset", "?from=" + strings.ReplaceAll(base.Add(-time.Hour).In(time.FixedZone("", 2*3600)).Format(time.RFC3339), "+", "%2B"), []string{"server.create/2", "auth.login_failed/-"}},
		{"from in the future", "?from=" + iso(time.Hour), []string{}},
		{"all together", "?actor=" + auditBob + "&action=server.update&from=" + iso(-4*time.Hour) + "&to=" + iso(0), []string{"server.update/2"}},
		{"limit with a filter", "?action=server.update&limit=1", []string{"server.update/1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, rows, body := getAudit(t, h, c.query)
			if code != 200 || !slices.Equal(actions(rows), c.want) {
				t.Fatalf("%s: %d %v, want %v (%s)", c.query, code, actions(rows), c.want, body)
			}
		})
	}
	// before pages together with a filter: the second page of server.update starts after the first.
	_, page1, _ := getAudit(t, h, "?action=server.update&limit=1")
	_, page2, _ := getAudit(t, h, "?action=server.update&limit=1&before="+page1[0].ID)
	_, page3, _ := getAudit(t, h, "?action=server.update&limit=1&before="+page2[0].ID)
	if len(page2) != 1 || page2[0].Action != "server.update" || *page2[0].ActorID != auditBob || len(page3) != 0 {
		t.Fatalf("paging with a filter: %v then %v", actions(page2), actions(page3))
	}
}

func TestAuditListRefusesBadFilters(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	h := auditHandler(pool)
	for _, c := range []struct{ query, want string }{
		{"?actor=x", "actor: must be a UUID"},
		{"?actor=", "actor: must be a UUID"},
		{"?action=" + strings.Repeat("a", 101), "action: must be at most 100 characters"},
		{"?from=yesterday", "from: must be an ISO date-time with an offset"},
		{"?to=2026-12-05", "to: must be an ISO date-time with an offset"},
		{"?from=2026-12-05T10:00:00Z&to=2026-12-05T09:59:59Z", "to: must not be before from"},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/audit"+c.query, nil))
		want := `{"error":{"code":"invalid_request","message":"` + c.want + `"}}`
		if w.Code != 422 || w.Body.String() != want {
			t.Errorf("%s: %d %s, want 422 %s", c.query, w.Code, w.Body.String(), want)
		}
	}
	// An action of exactly 100 characters is fine.
	if code, _, body := getAudit(t, h, "?action="+strings.Repeat("a", 100)); code != 200 {
		t.Errorf("100 characters: %d %s", code, body)
	}
}

// With 10 000 records, each filter is served by an index, never a sequential scan of the table.
func TestAuditFiltersUseTheIndexes(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `insert into platform.audit_log (at, actor_id, action, target)
		select now() - make_interval(secs => g), ('00000000-0000-4000-8000-' || lpad((g % 500)::text, 12, '0'))::uuid,
		       'action.' || (g % 200), 't'
		from generate_series(1, 10000) g`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `analyze platform.audit_log`); err != nil {
		t.Fatal(err)
	}
	from := time.Now().Add(-100 * time.Second)
	for _, f := range []auditFilter{
		{actor: ptr("00000000-0000-4000-8000-000000000007")},
		{action: ptr("action.7")},
		{from: &from},
		{actor: ptr("00000000-0000-4000-8000-000000000007"), action: ptr("action.7"), before: ptr("9000")},
	} {
		query, args := f.sql(100)
		rows, err := pool.Query(ctx, "explain "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, line)
		}
		rows.Close()
		if text := strings.Join(plan, "\n"); strings.Contains(text, "Seq Scan") {
			t.Errorf("%+v is a sequential scan:\n%s", f, text)
		}
	}
}

func ptr(s string) *string { return &s }
