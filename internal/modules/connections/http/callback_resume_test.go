package http_test

import (
	"html"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

var (
	refreshRE  = regexp.MustCompile(`<meta http-equiv="refresh" content="0;url=([^"]*)">`)
	continueRE = regexp.MustCompile(`<a href="([^"]*)">Continue</a>`)
)

// firstPass visits the callback as a browser coming back from another site does, without the
// SameSite=Strict session cookie, and returns the query of the address the answer's page opens. The
// page must open the callback itself, by the refresh and by the link alike.
func (e *env) firstPass(t testing.TB, query string) string {
	t.Helper()
	target := "/api/connections/callback"
	if query != "" {
		target += "?" + query
	}
	r := e.do(t, "", "GET", target, "")
	if r.Status != 200 || r.Header.Get("Location") != "" {
		t.Fatalf("first pass %q: %d Location %q, want the page", query, r.Status, r.Header.Get("Location"))
	}
	refresh, link := refreshRE.FindAllStringSubmatch(r.Body, -1), continueRE.FindAllStringSubmatch(r.Body, -1)
	if len(refresh) != 1 || len(link) != 1 || refresh[0][1] != link[0][1] {
		t.Fatalf("first pass %q: want one refresh and one link to one address: %s", query, r.Body)
	}
	next, ok := strings.CutPrefix(html.UnescapeString(refresh[0][1]), "/api/connections/callback?")
	if !ok {
		t.Fatalf("first pass %q leads to %q, not to the callback", query, refresh[0][1])
	}
	return next
}

func (e *env) untouched(t testing.TB) {
	t.Helper()
	if e.pending.size() != 1 || len(e.oauth.codes) != 0 || len(e.audit.actions()) != 0 || e.logs.Len() != 0 {
		t.Fatalf("the pass had an effect: %d attempts, codes %q, audit %v, log %s", e.pending.size(), e.oauth.codes, e.audit.actions(), e.logs)
	}
}

func TestCallbackFromAnotherSiteResumesOnTheGatewaysOwnPage(t *testing.T) {
	e := newEnv(t)
	state := e.start(t, "alice", "gitea")
	query := "code=C1&state=" + state
	next := e.firstPass(t, query)
	e.untouched(t)
	// Firefox was seen to send the first request twice: it spends nothing.
	if again := e.firstPass(t, query); again != next {
		t.Fatalf("a repeated first pass leads to %q, before %q", again, next)
	}
	e.untouched(t)
	if loc := e.callback(t, "alice", next); loc != "/connections?connected=gitea" {
		t.Fatalf("second pass: %q", loc)
	}
	if !e.store.has("alice", "gitea") || e.oauth.codes[0] != "C1" {
		t.Fatal("not connected")
	}
	if loc := e.callback(t, "alice", next); loc != "/connections?error=invalid_state" {
		t.Fatalf("replay: %q", loc)
	}
}

func TestCallbackResumePageHeaders(t *testing.T) {
	e := newEnv(t)
	r := e.do(t, "", "GET", "/api/connections/callback?code=C1&state=S1", "")
	for name, want := range map[string]string{
		"Content-Type":    "text/html; charset=utf-8",
		"Cache-Control":   "no-store",
		"Referrer-Policy": "no-referrer",
		"Set-Cookie":      "",
	} {
		if got := r.Header.Get(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	// Nothing the policy would block, and nothing that is loaded with the code in the address.
	for _, tag := range []string{"<script", "<style", "<img", "<link", "<iframe", "<form", "style=", "onload", "://"} {
		if strings.Contains(strings.ToLower(r.Body), tag) {
			t.Errorf("the page holds %q: %s", tag, r.Body)
		}
	}
}

// The second pass is final, whatever its marker says: a browser that still sends no session gets
// the refusal, never the page again.
func TestCallbackResumesOnlyOnce(t *testing.T) {
	e := newEnv(t)
	next := e.firstPass(t, "code=C1&state="+e.start(t, "alice", "gitea"))
	for _, query := range []string{next, "resumed=1", "resumed", "resumed=", "resumed=0&code=C1&state=S", "code=C1&resumed=x"} {
		if loc := e.callback(t, "", query); loc != "/connections?error=unauthenticated" {
			t.Fatalf("%q without a session: %q", query, loc)
		}
	}
	e.untouched(t)
	// Signed in again within the attempt's life, its starter can still finish.
	if loc := e.callback(t, "alice", next); loc != "/connections?connected=gitea" {
		t.Fatal(loc)
	}
}

func TestCallbackSecondPassJudgesTheSession(t *testing.T) {
	t.Run("another person gets nothing and leaves the attempt to its starter", func(t *testing.T) {
		e := newEnv(t)
		next := e.firstPass(t, "code=C1&state="+e.start(t, "alice", "gitea"))
		if loc := e.callback(t, "bob", next); loc != "/connections?error=invalid_state" {
			t.Fatal(loc)
		}
		e.untouched(t)
		if loc := e.callback(t, "alice", next); loc != "/connections?connected=gitea" {
			t.Fatal(loc)
		}
	})
	t.Run("an admin's connect of a service account ends on the account's page", func(t *testing.T) {
		e := newEnv(t)
		started := e.do(t, "root", "POST", "/api/users/svc/connections/gitea/start", "")
		next := e.firstPass(t, "code=C1&state="+stateOf(t, started))
		if loc := e.callback(t, "root2", next); loc != "/connections?error=invalid_state" {
			t.Fatalf("another admin: %q", loc)
		}
		if loc := e.callback(t, "root", next); loc != "/admin/service-accounts/svc?connected=gitea" {
			t.Fatal(loc)
		}
		if !e.store.has("svc", "gitea") || e.store.has("root", "gitea") {
			t.Fatal("the account is not the one connected")
		}
	})
	t.Run("a provider's error answer is a refusal, not a lost session", func(t *testing.T) {
		e := newEnv(t)
		state := e.start(t, "alice", "gitea")
		next := e.firstPass(t, "error=access_denied&error_description=ERRORMARK&state="+state)
		if strings.Contains(next, "ERRORMARK") {
			t.Fatalf("the provider's text is carried on: %q", next)
		}
		if loc := e.callback(t, "alice", next); loc != "/connections?error=denied" {
			t.Fatal(loc)
		}
		e.untouched(t)
	})
	t.Run("a token is no session and gets no page", func(t *testing.T) {
		e := newEnv(t)
		q := "code=C1&state=" + e.start(t, "alice", "gitea")
		for _, user := range []string{"", "alice"} {
			if loc := e.callback(t, user, q, "Authorization", "Bearer sk_abc"); loc != "/connections?error=unauthenticated" {
				t.Fatal(loc)
			}
		}
		e.untouched(t)
	})
}

// The page carries on state and code alone, encoded so that neither ends the attribute, starts a
// tag or adds a parameter, and the second pass reads exactly what the first one did.
func TestCallbackResumePageCarriesOnlyStateAndCode(t *testing.T) {
	e := newEnv(t)
	for _, value := range []string{
		`"><script>alert(1)</script>`, `';url=https://evil.example.com/`, `a&resumed=0&code=other`, "a b+c%2Bd",
		"é漢🙂", "ab%ZZ", "%FF", "a;b,c", "line\r\nLocation: x", "\x00", "#frag", "&quot;",
	} {
		in := url.Values{"code": {value}, "state": {value}}.Encode()
		next := e.firstPass(t, in)
		for _, key := range []string{"code", "state"} {
			if got, _ := httpx.QueryParam(next, key); got != value {
				t.Errorf("%s %q is carried on as %q", key, value, got)
			}
		}
		if strings.ContainsAny(next, "<>\"' \r\n#;") || strings.Count(next, "&") != 2 {
			t.Errorf("%q is carried on in %q", value, next)
		}
	}
	for name, c := range map[string]struct{ in, want string }{
		"nothing":              {"", "resumed=1"},
		"unknown parameters":   {"next=https://evil.example.com/&url=x&iss=y&code=C1&state=S1", "state=S1&code=C1&resumed=1"},
		"an empty value":       {"code=&state=S1", "state=S1&resumed=1"},
		"a code too long":      {"state=S1&code=" + strings.Repeat("c", 4097), "state=S1&resumed=1"},
		"a state too long":     {"code=C1&state=" + strings.Repeat("s", 257), "code=C1&resumed=1"},
		"the first occurrence": {"code=C1&code=C2&state=S1&state=S2", "state=S1&code=C1&resumed=1"},
	} {
		if got := e.firstPass(t, c.in); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestCallbackFirstPassLogsThePathOnly(t *testing.T) {
	e := newEnv(t)
	var logs strings.Builder
	h := httpx.RequestID(slog.New(slog.NewJSONHandler(&logs, nil)))(e.h)
	for _, query := range []string{"code=CODEMARK&state=STATEMARK", "code=CODEMARK&state=STATEMARK&resumed=1"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/connections/callback?"+query, nil))
	}
	got := logs.String() + e.logs.String()
	if strings.Count(got, `"path":"/api/connections/callback"`) != 2 || strings.Contains(got, "CODEMARK") || strings.Contains(got, "STATEMARK") {
		t.Fatalf("access log: %s", got)
	}
}
