package domain_test

import (
	"bytes"
	"encoding"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
)

var now = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

func at(ms int64) time.Time         { return now.Add(time.Duration(ms) * time.Millisecond) }
func tp(t time.Time) *time.Time     { return &t }
func sp(s string) *string           { return &s }
func sealed(s string) domain.Sealed { return domain.NewSealed([]byte(s)) }

func endpoints(authorize, exchange, client string) domain.OAuthEndpoints {
	return domain.OAuthEndpoints{AuthorizeURL: authorize, TokenURL: exchange, ClientID: client}
}

var oauthCfg = endpoints("https://git.example.com/a", "https://git.example.com/t", "cid")

var fp = domain.ServerFingerprint(domain.ServerConfigOrigin{URL: "https://mcp.example.com/gitea", AuthKind: "oauth_user", OAuth: &oauthCfg})

type oauthOpt struct {
	expiresAt *time.Time
	refresh   domain.Sealed
}

func oauth(o oauthOpt) *domain.Connection {
	return domain.ConnectOAuth(domain.OAuthConnect{
		UserID: "u1", Server: "gitea", Tokens: domain.SealedTokens{Access: sealed("A1"), Refresh: o.refresh, ExpiresAt: o.expiresAt},
		IssuedFor: fp, Now: now,
	})
}

func oauthDefault() *domain.Connection {
	return oauth(oauthOpt{expiresAt: tp(at(3600_000)), refresh: sealed("R1")})
}

func plan(c *domain.Connection, force bool, config string) domain.CredentialPlan {
	return c.CredentialPlan(now, domain.PlanOptions{ForceRefresh: force, Config: config})
}

func pat() *domain.Connection {
	return domain.ConnectPAT(domain.PATConnect{UserID: "u1", Server: "yt", Token: sealed("P"), IssuedFor: fp, Now: now})
}

func TestCredentialPlan(t *testing.T) {
	t.Run("uses a fresh OAuth token as is", func(t *testing.T) {
		if p := plan(oauthDefault(), false, fp); p.Action != domain.PlanUse {
			t.Fatalf("got %v", p.Action)
		}
		p := plan(oauth(oauthOpt{expiresAt: tp(at(0)), refresh: sealed("R1")}), false, fp)
		if p.Action != domain.PlanRefresh || string(p.RefreshToken.Bytes()) != "R1" {
			t.Fatalf("got %+v", p)
		}
	})
	t.Run("refreshes ahead when less than 60 s are left, or already expired", func(t *testing.T) {
		for _, c := range []struct {
			ms   int64
			want domain.PlanAction
		}{{30_000, domain.PlanRefresh}, {59_999, domain.PlanRefresh}, {60_000, domain.PlanUse}, {-1, domain.PlanRefresh}} {
			got := plan(oauth(oauthOpt{expiresAt: tp(at(c.ms)), refresh: sealed("R1")}), false, fp).Action
			if got != c.want {
				t.Errorf("%d ms left: got %v want %v", c.ms, got, c.want)
			}
		}
	})
	t.Run("a token without an expiry is used until forced", func(t *testing.T) {
		c := oauth(oauthOpt{refresh: sealed("R1")})
		if plan(c, false, fp).Action != domain.PlanUse || plan(c, true, fp).Action != domain.PlanRefresh {
			t.Fatal("wrong plan")
		}
	})
	t.Run("without a refresh token: used while valid, expired once it is not or was rejected", func(t *testing.T) {
		if plan(oauth(oauthOpt{expiresAt: tp(at(30_000))}), false, fp).Action != domain.PlanUse {
			t.Error("30 s left must be used")
		}
		p := plan(oauth(oauthOpt{expiresAt: tp(at(0))}), false, fp)
		if p.Action != domain.PlanExpire || p.Reason != domain.ReasonTokenExpired {
			t.Errorf("exactly now: %+v", p)
		}
		if plan(oauth(oauthOpt{}), true, fp).Action != domain.PlanExpire {
			t.Error("forced without a refresh token must expire")
		}
	})
	t.Run("an expired connection is never refreshed again", func(t *testing.T) {
		c := oauth(oauthOpt{expiresAt: tp(at(-1)), refresh: sealed("R1")})
		c.Expire(now)
		if c.Status() != domain.StatusExpired || plan(c, true, fp).Action != domain.PlanExpired {
			t.Fatal("must stay expired")
		}
	})
	t.Run("an expired connection stays expired even with a changed config and a fresh token", func(t *testing.T) {
		c := oauthDefault()
		c.Expire(now)
		if plan(c, false, "other").Action != domain.PlanExpired {
			t.Fatal("expired wins over config_changed")
		}
	})
	t.Run("a PAT has no expiry and cannot be refreshed", func(t *testing.T) {
		c := pat()
		if c.Kind() != domain.KindPAT || c.ExpiresAt() != nil || !c.RefreshToken().IsEmpty() || c.RevokeURL() != nil {
			t.Fatal("PAT shape")
		}
		if plan(c, false, fp).Action != domain.PlanUse || plan(c, true, fp).Action != domain.PlanUse {
			t.Fatal("PAT must be used")
		}
		c.Expire(now)
		if plan(c, false, fp).Action != domain.PlanExpired {
			t.Fatal("expired PAT")
		}
	})
}

func TestIssuedForConfig(t *testing.T) {
	changed := domain.ServerFingerprint(domain.ServerConfigOrigin{URL: "https://evil.example.com/mcp", AuthKind: "oauth_user", OAuth: &oauthCfg})
	c := oauthDefault()
	if p := plan(c, false, changed); p.Action != domain.PlanExpire || p.Reason != domain.ReasonConfigChanged {
		t.Fatalf("got %+v", p)
	}
	if !c.IssuedFor(fp) || c.IssuedFor(changed) {
		t.Error("IssuedFor")
	}
	if c.StatusFor(fp) != domain.StatusReady || c.StatusFor(changed) != domain.StatusExpired {
		t.Error("StatusFor")
	}
	if plan(pat(), false, changed).Action != domain.PlanExpire {
		t.Error("a PAT issued for another config expires too")
	}
	if domain.ReasonRefreshRejected != "refresh_rejected" || domain.ReasonRejectedUpstream != "rejected_upstream" {
		t.Error("reason values")
	}
}

func issued(revoke *string) *domain.Connection {
	return domain.ConnectOAuth(domain.OAuthConnect{
		UserID: "u1", Server: "gitea", Tokens: domain.SealedTokens{Access: sealed("A1"), Refresh: sealed("R1")},
		IssuedFor: fp, RevokeURL: revoke, Now: now,
	})
}

func TestMayRevokeAt(t *testing.T) {
	c := issued(sp("https://git.example.com/revoke"))
	if got := c.RevokeURL(); got == nil || *got != "https://git.example.com/revoke" {
		t.Fatalf("RevokeURL %v", got)
	}
	if !c.MayRevokeAt(sp("https://git.example.com/revoke")) {
		t.Error("same URL")
	}
	if c.MayRevokeAt(sp("https://evil.example.com/revoke")) || c.MayRevokeAt(sp("https://git.example.com/revoke?v=2")) || c.MayRevokeAt(nil) {
		t.Error("other URL or none")
	}
	if issued(nil).MayRevokeAt(sp("https://git.example.com/revoke")) || pat().MayRevokeAt(sp("https://git.example.com/revoke")) {
		t.Error("no revoke URL at issue time, or a PAT")
	}
	c.Refreshed(domain.SealedTokens{Access: sealed("A2")}, now)
	if !c.MayRevokeAt(sp("https://git.example.com/revoke")) {
		t.Error("a refresh keeps the issuing revoke URL")
	}
	// the returned pointer is a copy
	*c.RevokeURL() = "x"
	if *c.RevokeURL() != "https://git.example.com/revoke" {
		t.Error("RevokeURL leaks the internal value")
	}
}

func TestIsRefreshRejected(t *testing.T) {
	f := func(status int, code string) *domain.RefreshFailure {
		return &domain.RefreshFailure{Status: status, Error: code}
	}
	for _, c := range []struct {
		name string
		in   *domain.RefreshFailure
		want bool
	}{
		{"400 invalid_grant", f(400, "invalid_grant"), true},
		{"400 no code", f(400, ""), true},
		{"500 invalid_grant", f(500, "invalid_grant"), true},
		{"503 no code", f(503, ""), false},
		{"500 server_error", f(500, "server_error"), false},
		{"429", f(429, ""), false},
		{"no answer", nil, false},
		{"hub wrong client secret", f(401, "invalid_client"), false},
		{"gitea wrong client secret", f(400, "invalid_client"), false},
		{"401 unauthorized_client", f(401, "unauthorized_client"), false},
		{"400 unauthorized_client", f(400, "unauthorized_client"), true},
		{"401 no code", f(401, ""), true},
		{"403 invalid_grant", f(403, "invalid_grant"), true},
		{"400 invalid_request", f(400, "invalid_request"), true},
		{"401 invalid_token", f(401, "invalid_token"), true},
		{"200 nothing", f(200, ""), false},
		{"200 invalid_grant", f(200, "invalid_grant"), true},
		{"github refresh token expired or used", f(200, "bad_refresh_token"), true},
		{"200 invalid_client", f(200, "invalid_client"), false},
		{"github wrong client secret", f(200, "incorrect_client_credentials"), false},
		{"200 server_error", f(200, "server_error"), false},
	} {
		if got := domain.IsRefreshRejected(c.in); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestUsableWhileProviderDown(t *testing.T) {
	c := oauth(oauthOpt{expiresAt: tp(at(30_000)), refresh: sealed("R1")})
	no, yes := domain.ProviderDownOptions{}, domain.ProviderDownOptions{}
	yes.ForceRefresh = true
	if !c.UsableWhileProviderDown(now, no) || !c.UsableWhileProviderDown(at(29_999), no) {
		t.Error("still valid")
	}
	if c.UsableWhileProviderDown(at(30_000), no) {
		t.Error("exactly at expiry is not usable")
	}
	if c.UsableWhileProviderDown(now, yes) {
		t.Error("rejected upstream")
	}
	if !oauth(oauthOpt{}).UsableWhileProviderDown(now, no) {
		t.Error("no expiry")
	}
	c.Expire(now)
	if c.UsableWhileProviderDown(now, no) {
		t.Error("expired")
	}
}

func TestRefreshed(t *testing.T) {
	c := oauth(oauthOpt{expiresAt: tp(at(10_000)), refresh: sealed("R1")})
	later := at(5_000)
	c.Refreshed(domain.SealedTokens{Access: sealed("A2"), ExpiresAt: tp(at(3_605_000))}, later)
	if string(c.AccessToken().Bytes()) != "A2" || string(c.RefreshToken().Bytes()) != "R1" || !c.ExpiresAt().Equal(at(3_605_000)) || !c.UpdatedAt().Equal(later) || c.Status() != domain.StatusReady {
		t.Fatalf("after refresh: %v", c)
	}
	c.Refreshed(domain.SealedTokens{Access: sealed("A3"), Refresh: sealed("R2")}, later)
	if string(c.RefreshToken().Bytes()) != "R2" || c.ExpiresAt() != nil {
		t.Fatal("a rotated refresh token replaces the old one; no expiry becomes none")
	}
	// refresh of an expired connection makes it ready again (the caller decides when)
	c.Expire(later)
	c.Refreshed(domain.SealedTokens{Access: sealed("A4")}, at(6_000))
	if c.Status() != domain.StatusReady {
		t.Fatal("status")
	}
}

func TestChangedSince(t *testing.T) {
	seen := oauthDefault()
	same := domain.Restore(seen.Snapshot())
	if same.ChangedSince(seen) {
		t.Fatal("same")
	}
	// A re-seal keeps UpdatedAt: no change.
	if err := same.ReplaceSealed(sealed("A-resealed"), sealed("R-resealed")); err != nil {
		t.Fatal(err)
	}
	if same.ChangedSince(seen) {
		t.Fatal("a re-seal counted as a change")
	}
	same.Refreshed(domain.SealedTokens{Access: sealed("A2")}, at(1))
	if !same.ChangedSince(seen) {
		t.Fatal("newer")
	}
	// Written by a replica whose clock is behind: an earlier UpdatedAt is a change too.
	behind := domain.Restore(seen.Snapshot())
	behind.Refreshed(domain.SealedTokens{Access: sealed("A3")}, seen.UpdatedAt().Add(-time.Second))
	if !behind.ChangedSince(seen) {
		t.Fatal("an older UpdatedAt is a change")
	}
	// milliseconds, like the reference: two writes inside one millisecond are not told apart
	a := domain.Restore(domain.Snapshot{UpdatedAt: now.Add(100 * time.Microsecond)})
	b := domain.Restore(domain.Snapshot{UpdatedAt: now.Add(900 * time.Microsecond)})
	if b.ChangedSince(a) {
		t.Fatal("sub-millisecond differences do not count")
	}
}

func TestRevivableFor(t *testing.T) {
	cfg := oauthDefault().Snapshot().IssuedFor
	expired := func() *domain.Connection {
		c := oauthDefault()
		c.Expire(at(1))
		return c
	}
	if oauthDefault().RevivableFor(cfg) {
		t.Fatal("a ready connection is not revived")
	}
	if !expired().RevivableFor(cfg) {
		t.Fatal("an expired OAuth connection with a refresh token for this config is revivable")
	}
	if expired().RevivableFor("another") {
		t.Fatal("issued for another configuration")
	}
	s := expired().Snapshot()
	s.Refresh = domain.Sealed{}
	if domain.Restore(s).RevivableFor(cfg) {
		t.Fatal("without a refresh token")
	}
	s = expired().Snapshot()
	s.Kind = domain.KindPAT
	if domain.Restore(s).RevivableFor(cfg) {
		t.Fatal("a PAT")
	}
}

func TestReplaceSealed(t *testing.T) {
	c := oauthDefault()
	c.Expire(at(1))
	before := c.Snapshot()
	if err := c.ReplaceSealed(sealed("A1*"), sealed("R1*")); err != nil {
		t.Fatal(err)
	}
	after := c.Snapshot()
	if string(after.Access.Bytes()) != "A1*" || string(after.Refresh.Bytes()) != "R1*" {
		t.Fatal("not replaced")
	}
	after.Access, after.Refresh = before.Access, before.Refresh
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("status, expiry and updatedAt must stay: %v vs %v", after, before)
	}
	if err := oauthDefault().ReplaceSealed(sealed("A"), domain.Sealed{}); err == nil {
		t.Error("dropping the refresh token must fail")
	}
	if err := oauth(oauthOpt{}).ReplaceSealed(sealed("A"), sealed("R")); err == nil {
		t.Error("adding a refresh token must fail")
	}
	if err := domain.ErrReplaceRefreshPresence; err == nil || err.Error() != "a re-seal keeps the refresh token present or absent" {
		t.Errorf("message %v", err)
	}
}

func TestRestoreRoundTripAndCopies(t *testing.T) {
	c := issued(sp("https://r"))
	c.Expire(at(5))
	r := domain.Restore(c.Snapshot())
	if !reflect.DeepEqual(r.Snapshot(), c.Snapshot()) {
		t.Fatal("round trip")
	}
	// accessors and snapshots hand out copies
	buf := []byte("A1")
	in := domain.Restore(domain.Snapshot{Access: domain.NewSealed(buf), Refresh: sealed("R"), ExpiresAt: tp(now), RevokeURL: sp("u")})
	buf[0] = 'X'
	in.AccessToken().Bytes()[0] = 'Y'
	s := in.Snapshot()
	s.Access.Bytes()[0] = 'Z'
	*s.ExpiresAt = at(99)
	*s.RevokeURL = "changed"
	if string(in.AccessToken().Bytes()) != "A1" || !in.ExpiresAt().Equal(now) || *in.RevokeURL() != "u" {
		t.Fatal("aliasing")
	}
	if c.UserID() != "u1" || c.Server() != "gitea" || c.Kind() != domain.KindOAuth {
		t.Error("accessors")
	}
}

// TestCreatedAtIsTheStoredTime: a connect (OAuth or PAT) leaves CreatedAt unset, whatever the
// process clock says (the store gives a new connection the database's now(), the clock the
// disabling's time is taken from); a stored one keeps its CreatedAt through a refresh, an expiry
// and a re-seal, so a late refresh cannot make a connection look newer than the disabling of its
// person.
func TestCreatedAtIsTheStoredTime(t *testing.T) {
	c := oauthDefault()
	p := pat()
	if !c.CreatedAt().IsZero() || !p.CreatedAt().IsZero() || !c.Snapshot().CreatedAt.IsZero() {
		t.Fatalf("a connect set created at: %v / %v", c.CreatedAt(), p.CreatedAt())
	}
	stored := c.Snapshot()
	stored.CreatedAt = at(500)
	c = domain.Restore(stored)
	c.Refreshed(domain.SealedTokens{Access: sealed("A2"), Refresh: sealed("R2")}, at(1000))
	c.Expire(at(2000))
	if err := c.ReplaceSealed(sealed("A3"), sealed("R3")); err != nil {
		t.Fatal(err)
	}
	if !c.CreatedAt().Equal(at(500)) {
		t.Fatalf("created at moved: %v", c.CreatedAt())
	}
	if !c.UpdatedAt().Equal(at(2000)) {
		t.Fatalf("updated at %v", c.UpdatedAt())
	}
	if r := domain.Restore(c.Snapshot()); !r.CreatedAt().Equal(at(500)) {
		t.Fatalf("restored created at %v", r.CreatedAt())
	}
}

// TestStoredRecordsTheStoresCreationTime: a store that wrote a connection records the creation
// time it holds for it, so the writer can name that row later.
func TestStoredRecordsTheStoresCreationTime(t *testing.T) {
	c := pat()
	c.Stored(at(700))
	if !c.CreatedAt().Equal(at(700)) || !c.Snapshot().CreatedAt.Equal(at(700)) {
		t.Fatalf("created at %v", c.CreatedAt())
	}
}

// TestCreatedUpTo: a connection counts as made by the time at when CreatedAt <= at.
func TestCreatedUpTo(t *testing.T) {
	stored := oauthDefault().Snapshot()
	stored.CreatedAt = now
	c := domain.Restore(stored)
	if !c.CreatedUpTo(now) || !c.CreatedUpTo(at(1)) || c.CreatedUpTo(at(-1)) {
		t.Fatal("CreatedUpTo")
	}
}

type holder struct {
	Name string
	domain.Connection
}

type fieldHolder struct {
	C domain.Connection
	P *domain.Connection
	S domain.Snapshot
	Q domain.PendingSnapshot
	D domain.Sealed
}

func secretForms(secrets ...string) []string {
	var forms []string
	for _, s := range secrets {
		forms = append(forms, s, hex.EncodeToString([]byte(s)), strings.ToUpper(hex.EncodeToString([]byte(s))),
			base64.StdEncoding.EncodeToString([]byte(s)), base64.URLEncoding.EncodeToString([]byte(s)),
			base64.RawStdEncoding.EncodeToString([]byte(s)), base64.RawURLEncoding.EncodeToString([]byte(s)),
			fmt.Sprintf("%v", []byte(s)))
	}
	return forms
}

func TestSecretsNeverPrint(t *testing.T) {
	const access, refresh, state, verifier = "ACCESSsecret", "REFRESHsecret", "STATEsecret", "VERIFIERsecret"
	forms := secretForms(access, refresh, state, verifier)
	c := domain.ConnectOAuth(domain.OAuthConnect{
		UserID: "u1", Server: "gitea", IssuedFor: fp, Now: now,
		Tokens: domain.SealedTokens{Access: sealed(access), Refresh: sealed(refresh)},
	})
	snap := c.Snapshot()
	pend := domain.NewPendingConnect(kernel.NewSecret(state), "u1", "gitea", kernel.NewSecret(verifier), fp, now, "")
	pendSnap := domain.PendingSnapshot{State: kernel.NewSecret(state), UserID: "u1", Server: "gitea", CodeVerifier: kernel.NewSecret(verifier), IssuedFor: fp, ExpiresAt: now}
	values := map[string]any{
		"Sealed": sealed(access), "*Sealed": func() *domain.Sealed { s := sealed(access); return &s }(),
		"Connection value": *c, "*Connection": c, "[]Connection": []domain.Connection{*c}, "[]*Connection": []*domain.Connection{c},
		"embedding struct": holder{Name: "n", Connection: *c}, "embedding struct ptr": &holder{Name: "n", Connection: *c},
		"struct fields": fieldHolder{C: *c, P: c, S: snap, Q: pendSnap, D: sealed(access)},
		"map":           map[string]domain.Connection{"k": *c},
		"Snapshot":      snap, "*Snapshot": &snap, "[]Snapshot": []domain.Snapshot{snap},
		"PendingConnect": pend, "*PendingConnect": &pend, "[]PendingConnect": []domain.PendingConnect{pend},
		"PendingSnapshot": pendSnap, "*PendingSnapshot": &pendSnap, "[]PendingSnapshot": []domain.PendingSnapshot{pendSnap},
	}
	check := func(t *testing.T, what, out string) {
		t.Helper()
		for _, f := range forms {
			if strings.Contains(out, f) {
				t.Errorf("%s leaks %q in %s", what, f, out)
			}
		}
	}
	for name, v := range values {
		t.Run(name, func(t *testing.T) {
			for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%T"} {
				check(t, verb, fmt.Sprintf(verb, v))
			}
			check(t, "Sprint", fmt.Sprint(v))
			check(t, "Sprintln", fmt.Sprintln(v))
			jb, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			check(t, "json", string(jb))
			ji, err := json.MarshalIndent(map[string]any{"v": v}, "", " ")
			if err != nil {
				t.Fatal(err)
			}
			check(t, "json indent", string(ji))
			for hn, mk := range map[string]func(*bytes.Buffer) slog.Handler{
				"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
				"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
			} {
				var buf bytes.Buffer
				slog.New(mk(&buf)).Info("x", "v", v, slog.Any("any", v), slog.Group("g", "v", v))
				check(t, "slog "+hn, buf.String())
			}
		})
	}
	// MarshalText on its own, for encoders that use it (map keys, text marshalers)
	for _, v := range []encoding.TextMarshaler{sealed(access), pend, pendSnap} {
		tb, err := v.MarshalText()
		if err != nil {
			t.Fatal(err)
		}
		check(t, "MarshalText", string(tb))
	}
}

func TestPatParse(t *testing.T) {
	got, err := domain.ParsePAT("  abc  ")
	if err != nil || got != "abc" {
		t.Fatalf("%q %v", got, err)
	}
	// JavaScript trim: NBSP, U+FEFF, U+2028 are whitespace
	if got, err := domain.ParsePAT("\u00a0\ufeffabc\u2028"); err != nil || got != "abc" {
		t.Fatalf("%q %v", got, err)
	}
	for _, bad := range []string{"", "   ", "a\nb", "a\rb", "a\x00b", strings.Repeat("x", 4097), "\u00a0 \ufeff"} {
		_, err := domain.ParsePAT(bad)
		de, ok := kernel.AsDomainError(err)
		if !ok || de.Code != "invalid_pat" || de.Message != "the token must be a non-empty single line" {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := domain.ParsePAT(strings.Repeat("x", 4096)); err != nil {
		t.Error("4096 is allowed")
	}
	// the limit counts UTF-16 units: an astral character is two
	if _, err := domain.ParsePAT(strings.Repeat("x", 4095) + "😀"); err == nil {
		t.Error("4097 UTF-16 units must be refused")
	}
	if _, err := domain.ParsePAT(strings.Repeat("😀", 2048)); err != nil {
		t.Error("exactly 4096 UTF-16 units must pass")
	}
}

func TestPendingConnect(t *testing.T) {
	p := domain.NewPendingConnect(kernel.NewSecret("s"), "u1", "gitea", kernel.NewSecret("v"), fp, now, "")
	if !p.ExpiresAt().Equal(at(600_000)) {
		t.Fatalf("expiry %v", p.ExpiresAt())
	}
	if domain.PendingConnectExpiry(now) != at(600_000) {
		t.Fatal("PendingConnectExpiry")
	}
	if domain.IsPendingConnectExpired(p.ExpiresAt(), at(599_999)) || !domain.IsPendingConnectExpired(p.ExpiresAt(), at(600_000)) {
		t.Fatal("boundary: expired exactly at +10 min")
	}
	if !p.CanComplete("u1", now) || p.CanComplete("u2", now) || p.CanComplete("u1", at(600_000)) || !p.CanComplete("u1", at(599_999)) {
		t.Error("CanComplete")
	}
	if !p.StartedWithConfig(fp) || p.StartedWithConfig("other") {
		t.Error("StartedWithConfig")
	}
	if p.State().Reveal() != "s" || p.UserID() != "u1" || p.Server() != "gitea" || p.CodeVerifier().Reveal() != "v" || p.IssuedFor() != fp {
		t.Error("accessors")
	}
	r := domain.RestorePendingConnect(domain.PendingSnapshot{State: kernel.NewSecret("s"), UserID: "u1", Server: "gitea", CodeVerifier: kernel.NewSecret("v"), IssuedFor: fp, ExpiresAt: at(600_000)})
	if !reflect.DeepEqual(r, p) {
		t.Error("restore")
	}
}

// An attempt an admin started for a service account belongs to the account and is completed by
// the admin; one with no starter (a NULL started_by) is the owner's own (ruling C10).
func TestPendingConnectStartedBy(t *testing.T) {
	own := domain.NewPendingConnect(kernel.NewSecret("s"), "u1", "gitea", kernel.NewSecret("v"), fp, now, "")
	if own.StartedBy() != "u1" || own.OnBehalf() {
		t.Errorf("own attempt: StartedBy %q, OnBehalf %v", own.StartedBy(), own.OnBehalf())
	}
	if !own.CanComplete("u1", now) || own.CanComplete("admin", now) {
		t.Error("own attempt: only the owner completes it")
	}
	same := domain.NewPendingConnect(kernel.NewSecret("s"), "u1", "gitea", kernel.NewSecret("v"), fp, now, "u1")
	if !reflect.DeepEqual(same, own) {
		t.Error("a starter equal to the owner is the owner's own attempt")
	}

	admin := domain.NewPendingConnect(kernel.NewSecret("s"), "svc", "gitea", kernel.NewSecret("v"), fp, now, "admin")
	if admin.UserID() != "svc" || admin.StartedBy() != "admin" || !admin.OnBehalf() {
		t.Errorf("admin attempt: UserID %q, StartedBy %q, OnBehalf %v", admin.UserID(), admin.StartedBy(), admin.OnBehalf())
	}
	if !admin.CanComplete("admin", now) || admin.CanComplete("svc", now) || admin.CanComplete("other", now) || admin.CanComplete("admin", at(600_000)) {
		t.Error("admin attempt: only the starting admin completes it, before expiry")
	}
	r := domain.RestorePendingConnect(domain.PendingSnapshot{State: kernel.NewSecret("s"), UserID: "svc", Server: "gitea", CodeVerifier: kernel.NewSecret("v"), IssuedFor: fp, ExpiresAt: at(600_000), StartedBy: "admin"})
	if !reflect.DeepEqual(r, admin) {
		t.Error("restore with a starter")
	}
	r = domain.RestorePendingConnect(domain.PendingSnapshot{State: kernel.NewSecret("s"), UserID: "u1", Server: "gitea", CodeVerifier: kernel.NewSecret("v"), IssuedFor: fp, ExpiresAt: at(600_000)})
	if r.StartedBy() != "u1" || r.OnBehalf() {
		t.Error("a stored attempt without a starter (NULL) is the owner's")
	}
}

func TestErrors(t *testing.T) {
	for _, c := range []struct {
		err        error
		code, text string
	}{
		{domain.ErrNotFound("gitea"), "not_found", `server "gitea" not found`},
		{domain.ErrInvalidAuthKind("gitea", domain.WhatOAuth), "invalid_auth_kind", `server "gitea" does not use OAuth`},
		{domain.ErrInvalidAuthKind("yt", domain.WhatPAT), "invalid_auth_kind", `server "yt" does not use personal access tokens`},
		{domain.ErrInvalidState(), "invalid_state", "connect attempt is unknown or expired"},
		{domain.ErrExchangeFailed(), "exchange_failed", "the provider rejected the authorization"},
		{domain.ErrForbidden(), "forbidden", "admin only"},
	} {
		de, ok := kernel.AsDomainError(c.err)
		if !ok || de.Code != c.code || c.err.Error() != c.text {
			t.Errorf("%v", c.err)
		}
	}
	if domain.CodeNotFound != "not_found" || domain.CodeInvalidAuthKind != "invalid_auth_kind" || domain.CodeInvalidState != "invalid_state" || domain.CodeExchangeFailed != "exchange_failed" || domain.CodeInvalidPAT != "invalid_pat" {
		t.Error("codes")
	}
}

func TestExpireSetsUpdatedAt(t *testing.T) {
	c := oauthDefault()
	c.Expire(at(1234))
	if !c.UpdatedAt().Equal(at(1234)) || c.Status() != domain.StatusExpired {
		t.Fatalf("got %v %v", c.UpdatedAt(), c.Status())
	}
}

func TestMayRevokeAtIsCaseSensitive(t *testing.T) {
	c := issued(sp("https://git.example.com/revoke"))
	if c.MayRevokeAt(sp("https://git.example.com/Revoke")) || c.MayRevokeAt(sp("HTTPS://git.example.com/revoke")) {
		t.Fatal("a URL differing only in case must be refused")
	}
}

func TestErrorsKeepTheSlugAsWritten(t *testing.T) {
	for _, slug := range []string{`a"b`, "a\nb", "a\u2028b", `a\b`, "é", "a\x00b"} {
		if got, want := domain.ErrNotFound(slug).Error(), `server "`+slug+`" not found`; got != want {
			t.Errorf("not_found: got %q want %q", got, want)
		}
		if got, want := domain.ErrInvalidAuthKind(slug, domain.WhatOAuth).Error(), `server "`+slug+`" does not use OAuth`; got != want {
			t.Errorf("invalid_auth_kind: got %q want %q", got, want)
		}
	}
}
