//go:build compat

package compat_test

// Helpers shared by several scenario files.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// browser fetches absolute URLs of the fakes (host.docker.internal) from the test process, as the
// person's browser would, and never follows redirects.
func browser() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{IdleConnTimeout: time.Second, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if host, port, err := net.SplitHostPort(addr); err == nil && host == "host.docker.internal" {
				addr = net.JoinHostPort("127.0.0.1", port)
			}
			return dialer.DialContext(ctx, network, addr)
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// locationAt asks a fake's URL (the person's browser at the provider) and returns the 302 target.
func locationAt(t *testing.T, target string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := browser().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("GET %s: status %d, want 302", target, resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

// sessionCookieName is the session cookie's name on a stack started with COOKIE_SECURE=secure:
// "__Host-mcp_session" when secure, else "mcp_session" (every stack without COOKIE_SECURE, which is
// most of them).
func sessionCookieName(secure bool) string {
	if secure {
		return "__Host-mcp_session"
	}
	return "mcp_session"
}

// loginCookieName is the login binding cookie's name on such a stack: "__Secure-mcp_login" or
// "mcp_login", by the same rule.
func loginCookieName(secure bool) string {
	if secure {
		return "__Secure-mcp_login"
	}
	return "mcp_login"
}

// cookieNamed returns the Set-Cookie of the response with that name, or nil.
func cookieNamed(r harness.Response, name string) *http.Cookie {
	for _, c := range (&http.Response{Header: r.Header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// idpAttempt is a sign-in started at the app and carried through the provider up to the redirect
// back, with the callback not yet visited.
type idpAttempt struct {
	Client *harness.Client // the browser: its jar holds the one-time binding cookie
	Start  harness.Response
	// Binding is the "<name>=<value>" pair of the binding cookie ("" if none was set).
	Binding string
	// Back is the path and query of the callback URL the provider redirected to.
	Back string
	// Code is the authorization code the provider issued.
	Code string
}

// beginIDPLogin starts a sign-in (GET /api/auth/login) in a new browser, lets the provider issue a
// code for claims, and returns the attempt before the callback. returnTo "" sends no returnTo.
func beginIDPLogin(t *testing.T, s *harness.Stack, idp *fakes.FakeIdP, claims fakes.Claims, returnTo string) idpAttempt {
	t.Helper()
	idp.NextLogin(claims)
	c := s.Anonymous()
	path := "/api/auth/login"
	if returnTo != "" {
		path += "?returnTo=" + url.QueryEscape(returnTo)
	}
	start := c.Do(t, "GET", path, nil)
	loc := start.Header.Get("Location")
	if start.Status != 302 || !strings.HasPrefix(loc, idp.Issuer+"/authorize?") {
		t.Fatalf("GET %s: %d Location %q (body %.200q)", path, start.Status, loc, start.Body)
	}
	a := idpAttempt{Client: c, Start: start}
	// The binding under either name: the stack's COOKIE_SECURE decides which one it sets.
	for _, name := range []string{loginCookieName(false), loginCookieName(true)} {
		if b := cookieNamed(start, name); b != nil {
			a.Binding = b.Name + "=" + b.Value
			break
		}
	}
	back := locationAt(t, loc)
	rest, ok := strings.CutPrefix(back, s.BaseURL)
	if !ok {
		t.Fatalf("the provider redirected to %q, not back to %s", back, s.BaseURL)
	}
	a.Back = rest
	u, err := url.Parse(back)
	if err != nil {
		t.Fatal(err)
	}
	a.Code = u.Query().Get("code")
	return a
}

// callback visits the callback URL with the attempt's own browser (its jar sends the binding).
func (a idpAttempt) callback(t *testing.T) harness.Response {
	t.Helper()
	return a.Client.Do(t, "GET", a.Back, nil)
}

// loginViaIDP signs a person in through the whole provider round trip and returns the browser
// with its session. The callback must lead to the returnTo "/" with a session cookie.
func loginViaIDP(t *testing.T, s *harness.Stack, idp *fakes.FakeIdP, claims fakes.Claims) *harness.Client {
	t.Helper()
	a := beginIDPLogin(t, s, idp, claims, "")
	cb := a.callback(t)
	if cb.Status != 302 || cb.Header.Get("Location") != "/" || cookieNamed(cb, "mcp_session") == nil {
		t.Fatalf("callback: %d Location %q session cookie %v (body %.200q)", cb.Status, cb.Header.Get("Location"), cookieNamed(cb, "mcp_session") != nil, cb.Body)
	}
	return a.Client
}

// meBody is the MeResponse contract.
type meBody struct {
	UserID string   `json:"userId"`
	Name   string   `json:"name"`
	Role   string   `json:"role"`
	Groups []string `json:"groups"`
}

// whoami returns GET /api/auth/me of a signed-in client; it fails the test when not signed in.
func whoami(t *testing.T, c *harness.Client) meBody {
	t.Helper()
	r := c.Do(t, "GET", "/api/auth/me", nil)
	if r.Status != 200 {
		t.Fatalf("GET /api/auth/me: %d %s", r.Status, r.Body)
	}
	var m meBody
	r.JSON(t, "MeResponse", &m)
	return m
}

// auditEntry is the AuditEntry contract.
type auditEntry struct {
	ID      string         `json:"id"`
	At      string         `json:"at"`
	ActorID *string        `json:"actorId"`
	Action  string         `json:"action"`
	Target  *string        `json:"target"`
	Meta    map[string]any `json:"meta"`
}

// auditRows runs a select over platform.audit_log (id, at, actor_id, action, target, meta, in that
// order) and returns the entries in the order of the query.
func auditRows(t *testing.T, s *harness.Stack, tail string, args ...any) []auditEntry {
	t.Helper()
	// The id is selected as "audit_id": an output column named "id" would win over the table's
	// bigint column in the caller's "order by id" and sort the entries as text ("10" before "9").
	rows, err := s.DB.Query(t.Context(), `select id::text as audit_id, to_char(at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),
		actor_id::text, action, target, meta::text from platform.audit_log `+tail, args...)
	if err != nil {
		t.Fatalf("select audit_log: %v", err)
	}
	defer rows.Close()
	var out []auditEntry
	for rows.Next() {
		var e auditEntry
		var meta *string
		if err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.Action, &e.Target, &meta); err != nil {
			t.Fatalf("scan audit_log: %v", err)
		}
		if meta != nil {
			if err := json.Unmarshal([]byte(*meta), &e.Meta); err != nil {
				t.Fatalf("audit meta %q: %v", *meta, err)
			}
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("audit_log rows: %v", err)
	}
	return out
}

// auditAll returns the whole audit log, newest first. It reads platform.audit_log through SQL, so a
// scenario that needs completeness does not depend on the endpoint's paging. The shape, the order
// and the paging of the endpoint itself are covered by TestGatewayAuditAPI; auditViaAPI is for that
// test.
func auditAll(t *testing.T, s *harness.Stack) []auditEntry {
	t.Helper()
	return auditRows(t, s, "order by id desc")
}

// auditViaAPI reads the audit log as admin through GET /api/audit?limit=500, one page. It is for
// scenarios about the endpoint on a stack whose whole trail fits in one page: it fails when the
// page is full, because then it could be incomplete. The order of the entries is asserted by
// TestGatewayAuditAPI, not here.
func auditViaAPI(t *testing.T, admin *harness.Client) []auditEntry {
	t.Helper()
	r := admin.Do(t, "GET", "/api/audit?limit=500", nil)
	if r.Status != 200 {
		t.Fatalf("GET /api/audit?limit=500: %d %s", r.Status, r.Body)
	}
	var page []auditEntry
	r.JSON(t, "AuditList", &page)
	if len(page) >= 500 {
		t.Fatal("the audit trail does not fit in one page of 500: use a fresh stack or auditAll")
	}
	return page
}

// auditWhere returns the entries with that action for which keep is true (nil keeps all).
func auditWhere(entries []auditEntry, action string, keep func(auditEntry) bool) []auditEntry {
	var out []auditEntry
	for _, e := range entries {
		if e.Action == action && (keep == nil || keep(e)) {
			out = append(out, e)
		}
	}
	return out
}

// zodBodyPath is the "path: " prefix of a zod body error (the dotted path of the first issue).
var zodBodyPath = regexp.MustCompile(`^([\w.]+): `)

// expectZodBodyError checks a refusal that zod produces while parsing a request body: the status,
// error.code "invalid_request" and the path the message starts with. The wording after the path
// and the choice of the first issue are zod v4's and are not compared (see
// compat/golden/validation/README.md); a domain error keeps its exact message instead.
func expectZodBodyError(t *testing.T, what string, r harness.Response, status int, path string) {
	t.Helper()
	if r.Status != status {
		t.Fatalf("%s: status %d, want %d (body %.300s)", what, r.Status, status, r.Body)
	}
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	r.JSON(t, "ErrorBody", &e)
	m := zodBodyPath.FindStringSubmatch(e.Error.Message)
	if e.Error.Code != "invalid_request" || m == nil || m[1] != path {
		t.Fatalf("%s: error %q with message path %v, want invalid_request at %q", what, e.Error.Code, m, path)
	}
}

func ptrIs(p *string, want string) bool { return p != nil && *p == want }

func sha256hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// countSQL runs a "select count(*)" style query.
func countSQL(t *testing.T, s *harness.Stack, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func execSQL(t *testing.T, s *harness.Stack, query string, args ...any) {
	t.Helper()
	if _, err := s.DB.Exec(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mustString(v any) string {
	s, _ := v.(string)
	return s
}

// firstLine is the first line of a CLI output.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}

// cookieDesc describes a cookie without its value.
func cookieDesc(c *http.Cookie) string {
	if c == nil {
		return "<none>"
	}
	return fmt.Sprintf("%s (value %d chars) path %q httpOnly %v secure %v sameSite %v maxAge %d", c.Name, len(c.Value), c.Path, c.HttpOnly, c.Secure, c.SameSite, c.MaxAge)
}

// ---- the application log, whatever the logger ----

// logRecords parses the JSON lines of an app log; lines that are not JSON are returned apart.
func logRecords(t *testing.T, logs string) (records []map[string]any, other []string) {
	t.Helper()
	for _, line := range strings.Split(logs, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			other = append(other, line)
			continue
		}
		records = append(records, rec)
	}
	return records, other
}

// logLevels is the order of severities; a record's level is read by logLevel whatever spelling the
// logger uses.
var logLevels = []string{"trace", "debug", "info", "warn", "error", "fatal"}

// logLevel names the severity of a record: its "level" as a name (any case; "warning" is warn) or
// as a number (the usual scale: >= 60 fatal, >= 50 error, >= 40 warn, >= 30 info, >= 20 debug,
// below that trace). A record without a level is "".
func logLevel(rec map[string]any) string {
	switch lv := rec["level"].(type) {
	case float64:
		switch {
		case lv >= 60:
			return "fatal"
		case lv >= 50:
			return "error"
		case lv >= 40:
			return "warn"
		case lv >= 30:
			return "info"
		case lv >= 20:
			return "debug"
		default:
			return "trace"
		}
	case string:
		name := strings.ToLower(lv)
		if name == "warning" {
			name = "warn"
		}
		if slices.Contains(logLevels, name) {
			return name
		}
	}
	return ""
}

func logRank(level string) int { return slices.Index(logLevels, level) }

// recordsAt returns the records whose severity is exactly level.
func recordsAt(recs []map[string]any, level string) []map[string]any {
	return slices.DeleteFunc(slices.Clone(recs), func(r map[string]any) bool { return logLevel(r) != level })
}

// recordsFrom returns the records whose severity is level or higher.
func recordsFrom(recs []map[string]any, level string) []map[string]any {
	floor := logRank(level)
	return slices.DeleteFunc(slices.Clone(recs), func(r map[string]any) bool {
		rank := logRank(logLevel(r))
		return rank < 0 || rank < floor
	})
}

// afterRestartLimit bounds a wait for what a restarted app does at start once it may: its first-start
// records and its jobs' at-start runs. A restart in the harness kills the old container, so an image
// whose replicas share a leader lease starts them only once the dead holder's lease has lapsed (up
// to 15 s), then runs them; the reference does them at once. A bound, not an expectation.
const afterRestartLimit = 45 * time.Second

// awaitLogRecords polls the app log until match holds for at least one record (afterRestartLimit at
// most) and returns the records then: the records a restarted app writes once it leads.
func awaitLogRecords(t *testing.T, s *harness.Stack, what string, match func(map[string]any) bool) []map[string]any {
	t.Helper()
	var recs []map[string]any
	harness.EventuallyWithin(t, what, afterRestartLimit, func() bool {
		recs, _ = logRecords(t, s.Logs(t))
		for _, r := range recs {
			if match(r) {
				return true
			}
		}
		return false
	})
	return recs
}

// plantAtStartMarker plants, before a restart, a delivered outbox row older than the outbox
// retention (7 days; columns of 0001_platform.sql, so every image takes it) and returns a wait for
// its deletion. The deletion is the at-start run of the outbox-retention job, which both the
// reference and this tree start only after FirstStart: once the wait returns, FirstStart's records
// are in the log, so an absence check that follows checks something. The wait is bounded by
// afterRestartLimit and logs how long after the restarted app answered the row went.
func plantAtStartMarker(t *testing.T, s *harness.Stack) (awaitAtStartJobsRan func()) {
	t.Helper()
	var id int64
	if err := s.DB.QueryRow(t.Context(), `insert into platform.outbox (type, payload, processed_at)
		values ('compat.at_start_marker', '{}', now() - interval '8 days') returning id`).Scan(&id); err != nil {
		t.Fatalf("planting the at-start marker: %v", err)
	}
	return func() {
		t.Helper()
		healthyAt := time.Now()
		harness.EventuallyWithin(t, "the at-start jobs after the restart (the planted outbox row pruned)", afterRestartLimit, func() bool {
			return countSQL(t, s, "select count(*) from platform.outbox where id = $1", id) == 0
		})
		t.Logf("at-start jobs ran %s after the restarted app answered", time.Since(healthyAt).Round(100*time.Millisecond))
	}
}

// logCountFrom counts the records of the whole app log at level or higher.
func logCountFrom(t *testing.T, s *harness.Stack, level string) int {
	t.Helper()
	recs, _ := logRecords(t, s.Logs(t))
	return len(recordsFrom(recs, level))
}

// recordsWithMsg returns the records with exactly that message. Use it only for the records an
// operator is told to look for (the first-start link, the key-check records, the newer-database
// fatal, starting/listening); any other event is identified by its context fields and severity.
func recordsWithMsg(recs []map[string]any, msg string) []map[string]any {
	var out []map[string]any
	for _, r := range recs {
		if m, _ := r["msg"].(string); m == msg {
			out = append(out, r)
		}
	}
	return out
}

// assertMediaType checks a media type compared as parsed: the type and the charset parameter are matched
// case-insensitively (a server may write charset=UTF-8 or charset=utf-8), other parameters exactly.
func assertMediaType(t *testing.T, what, got, wantType, wantCharset string) {
	t.Helper()
	typ, params, err := mime.ParseMediaType(got)
	if err != nil {
		t.Errorf("%s: Content-Type %q: %v", what, got, err)
		return
	}
	if !strings.EqualFold(typ, wantType) || !strings.EqualFold(params["charset"], wantCharset) || len(params) > 1 {
		t.Errorf("%s: Content-Type %q, want %s with charset %s (case-insensitive)", what, got, wantType, wantCharset)
	}
}

// assertHostRefused judges the refusal of a foreign Host on /mcp: status 403 and nothing served
// (no JSON-RPC result, none of the four meta-tools). The refusal's body text is the MCP SDK's
// wording, not product text, and is not asserted.
func assertHostRefused(t *testing.T, what string, r harness.Response) {
	t.Helper()
	if r.Status != 403 {
		t.Errorf("%s: status %d (%.200s), want 403", what, r.Status, r.Body)
		return
	}
	var msg map[string]json.RawMessage
	if json.Unmarshal(r.Body, &msg) == nil {
		if _, ok := msg["result"]; ok {
			t.Errorf("%s: the refusal carries a JSON-RPC result: %.200s", what, r.Body)
		}
	}
	for _, tool := range []string{"list_servers", "search_tools", "describe_tool", "call_tool"} {
		if strings.Contains(string(r.Body), tool) {
			t.Errorf("%s: the refusal lists the tool %s: %.200s", what, tool, r.Body)
		}
	}
}

// auditPagingProblem judges the ids read page by page from GET /api/audit (concatenated in the
// order they came) against the ids of the trail (platform.audit_log): they must be strictly
// descending by NUMERIC value (newest first), and be exactly the trail, each once. It returns ""
// when they are, else what is wrong.
func auditPagingProblem(read, want []string) string {
	num := func(id string) (int64, bool) {
		n, err := strconv.ParseInt(id, 10, 64)
		return n, err == nil
	}
	for i, id := range read {
		n, ok := num(id)
		if !ok {
			return fmt.Sprintf("id %q is not a number", id)
		}
		if i > 0 {
			prev, _ := num(read[i-1])
			if n == prev {
				return fmt.Sprintf("id %d is read twice in a row", n)
			}
			if n > prev {
				return fmt.Sprintf("id %d follows %d: not newest first by numeric id", n, prev)
			}
		}
	}
	got := map[string]int{}
	for _, id := range read {
		got[id]++
	}
	for _, id := range want {
		switch got[id] {
		case 0:
			return fmt.Sprintf("record %s of the trail is never returned", id)
		case 1:
		default:
			return fmt.Sprintf("record %s is returned %d times", id, got[id])
		}
		delete(got, id)
	}
	for id := range got {
		return fmt.Sprintf("record %s is returned but is not in the trail", id)
	}
	return ""
}
