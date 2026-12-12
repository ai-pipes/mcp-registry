// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

const goodToken = "scim_good"

type hasher struct{}

func (hasher) Hex(s string) string { return "h:" + s }

type store struct {
	err     error
	revoked bool
}

func (s *store) Insert(context.Context, string, string, kernel.AuditFor[app.TokenRecord]) (*app.TokenRecord, error) {
	return nil, errors.New("unused")
}

func (s *store) List(context.Context) ([]app.TokenRecord, error) { return nil, errors.New("unused") }

func (s *store) Revoke(context.Context, string, time.Time, kernel.AuditFor[app.TokenRecord]) (*app.TokenRecord, error) {
	return nil, errors.New("unused")
}

func (s *store) FindByHash(_ context.Context, hash string) (*app.TokenRecord, error) {
	if s.err != nil {
		return nil, s.err
	}
	if hash != "h:"+goodToken {
		return nil, nil
	}
	rec := &app.TokenRecord{ID: "tok-1", Name: "entra", Hash: hash}
	if s.revoked {
		at := time.Unix(0, 0)
		rec.RevokedAt = &at
	}
	return rec, nil
}
func (s *store) Touch(context.Context, string, time.Time) error { return nil }

type limiter struct {
	hits    []string
	allowed bool
	retry   int
}

func (l *limiter) Hit(_ context.Context, key string) (bool, int, bool, error) {
	l.hits = append(l.hits, key)
	return l.allowed, l.retry, !l.allowed, nil
}

type fixture struct {
	store   *store
	limiter *limiter
	logs    *strings.Builder
	audit   *audit
	h       http.Handler
	seen    *app.Caller
	via     string
}

func newFixture() *fixture {
	f := &fixture{store: &store{}, limiter: &limiter{allowed: true}, logs: &strings.Builder{}, audit: &audit{}}
	d := app.Deps{Tokens: f.store, Hasher: hasher{}, AuthLimiter: f.limiter, Audit: f.audit, Clock: kernel.FixedClock{T: time.Unix(100, 0)}}
	logger := slog.New(slog.NewJSONHandler(f.logs, nil))
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := CallerOf(r.Context())
		f.seen = &c
		f.via = kernel.AuditContextOf(r.Context()).Via
		w.WriteHeader(http.StatusNoContent)
	})
	f.h = httpx.Chain(next, httpx.RequestID(logger), httpx.ClientIP(false, 1), RequireSCIMToken(d, logger))
	return f
}

func (f *fixture) do(authorization string, cookie bool) *http.Response {
	r := httptest.NewRequest(http.MethodGet, "/scim/v2/Users", nil)
	r.RemoteAddr = "[2001:db8::1]:1234"
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	if cookie {
		r.Header.Set("Cookie", "mcp_session=sess1")
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w.Result()
}

func bodyOf(t *testing.T, r *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestALiveSCIMTokenIsLetThrough(t *testing.T) {
	for _, v := range []string{"Bearer " + goodToken, "bearer \t" + goodToken, "BEARER " + goodToken, goodToken} {
		f := newFixture()
		if r := f.do(v, false); r.StatusCode != http.StatusNoContent {
			t.Fatalf("%q: %d %s", v, r.StatusCode, bodyOf(t, r))
		}
		if f.seen == nil || f.seen.TokenID != "tok-1" || f.seen.Name != "entra" || f.via != kernel.AuditViaSCIM {
			t.Errorf("%q: caller %+v via %q", v, f.seen, f.via)
		}
		line := f.logs.String()
		if !strings.Contains(line, `"tokenId":"tok-1"`) || !strings.Contains(line, `"userId":""`) || strings.Contains(line, goodToken) {
			t.Errorf("access record %s", line)
		}
	}
}

func TestNoBearerIsRefusedUncounted(t *testing.T) {
	f := newFixture()
	want := `{"detail":"bearer token required","schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"status":"401"}`
	for _, c := range []struct {
		auth   string
		cookie bool
	}{{"", false}, {"", true}, {"Basic abc", false}, {"Bearer", false}, {"Bearer ", false}, {"bearer", false}, {"Bearer scim_good extra", false}, {goodToken + " extra", false}} {
		r := f.do(c.auth, c.cookie)
		if r.StatusCode != 401 || r.Header.Get("Content-Type") != ContentType || r.Header.Get("WWW-Authenticate") != "Bearer" || bodyOf(t, r) != want {
			t.Errorf("%+v: %d %v", c, r.StatusCode, r.Header)
		}
	}
	if len(f.limiter.hits) != 0 || f.seen != nil {
		t.Errorf("counted %v, passed %v", f.limiter.hits, f.seen)
	}
}

func TestOtherBearersAreRefusedAndCounted(t *testing.T) {
	f := newFixture()
	want := `{"detail":"invalid token","schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"status":"401"}`
	for _, v := range []string{"sk_" + strings.Repeat("a", 43), "oat_" + strings.Repeat("a", 43), "scim_unknown"} {
		r := f.do("Bearer "+v, true)
		if r.StatusCode != 401 || r.Header.Get("WWW-Authenticate") != `Bearer error="invalid_token"` || bodyOf(t, r) != want {
			t.Errorf("%s: %d %v", v, r.StatusCode, r.Header)
		}
	}
	f.store.revoked = true
	if r := f.do("Bearer "+goodToken, false); r.StatusCode != 401 {
		t.Errorf("revoked: %d", r.StatusCode)
	}
	// A bare value (Okta's "HTTP Header" mode may send the field as typed) is read as the token.
	for _, v := range []string{"sk_" + strings.Repeat("a", 43), "scim_unknown", "Bearerscim_good"} {
		r := f.do(v, false)
		if r.StatusCode != 401 || r.Header.Get("WWW-Authenticate") != `Bearer error="invalid_token"` || bodyOf(t, r) != want {
			t.Errorf("bare %s: %d %v", v, r.StatusCode, r.Header)
		}
	}
	if len(f.limiter.hits) != 7 || f.limiter.hits[0] != "2001:db8::1" || f.seen != nil {
		t.Errorf("hits %v passed %v", f.limiter.hits, f.seen)
	}
	if strings.Contains(f.logs.String(), "sk_") || strings.Contains(f.logs.String(), "scim_unknown") {
		t.Errorf("a refused credential reached the log: %s", f.logs.String())
	}
}

func TestALockedOutAddressGets429(t *testing.T) {
	f := newFixture()
	f.limiter.allowed, f.limiter.retry = false, 42
	r := f.do("Bearer scim_bad", false)
	want := `{"detail":"too many failed attempts","schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"status":"429"}`
	if r.StatusCode != 429 || r.Header.Get("Retry-After") != "42" || r.Header.Get("WWW-Authenticate") != "" || bodyOf(t, r) != want {
		t.Errorf("%d %v", r.StatusCode, r.Header)
	}
	if len(f.audit.entries) != 1 || f.audit.entries[0].Action != "scim.token_ip_locked" || f.audit.entries[0].IP != "2001:db8::1" {
		t.Errorf("lockout record %+v", f.audit.entries)
	}
}

func TestAStoreFailureIsA500WithoutItsText(t *testing.T) {
	f := newFixture()
	f.store.err = errors.New("secret detail scim_good")
	r := f.do("Bearer "+goodToken, false)
	if r.StatusCode != 500 || !strings.Contains(bodyOf(t, r), `"detail":"Internal error"`) {
		t.Errorf("%d", r.StatusCode)
	}
	if logs := f.logs.String(); !strings.Contains(logs, "scim: unhandled error") || strings.Contains(logs, "secret detail") {
		t.Errorf("log %s", logs)
	}
}

func TestErrorBodyCarriesTheScimType(t *testing.T) {
	w := httptest.NewRecorder()
	writeError(w, domainError400())
	if got := w.Body.String(); got != `{"detail":"bad <filter>","schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"scimType":"invalidFilter","status":"400"}` {
		t.Errorf("body %s", got)
	}
}

func domainError400() domain.Error {
	return domain.Error{Status: 400, ScimType: domain.ScimTypeInvalidFilter, Detail: "bad <filter>"}
}
