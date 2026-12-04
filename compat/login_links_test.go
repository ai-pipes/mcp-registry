//go:build compat

package compat_test

// LOGIN_LINKS (decided deviation login-links-setting): `auto` (default) keeps one-time sign-in
// links, `off` refuses them (needs OIDC). GET /api/auth/methods carries `links` in the decided
// behaviour; the reference answers {oidc} only and does not read the variable.

import (
	"os"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// authMethodsBody is the exact body of GET /api/auth/methods with links on (keys sorted).
func authMethodsBody(s *harness.Stack, oidc bool) string {
	v := "false"
	if oidc {
		v = "true"
	}
	if s.Fixed(harness.DevLoginLinksSetting) {
		return `{"links":true,"oidc":` + v + `}`
	}
	return `{"oidc":` + v + `}`
}

// loginLinksFixed is Stack.Fixed(DevLoginLinksSetting) for a scenario that must decide before any
// stack exists (COMPAT_FIXED unset means all).
func loginLinksFixed(t *testing.T) bool {
	t.Helper()
	value, set := os.LookupEnv(harness.FixedEnv)
	if !set {
		value = "all"
	}
	fixed, err := harness.ParseFixed(value)
	if err != nil {
		t.Fatal(err)
	}
	return fixed[harness.DevLoginLinksSetting]
}

func TestLoginLinksOff(t *testing.T) {
	idp := fakes.StartIdP(t)
	s := harness.Start(t, harness.Options{OIDC: idp, Env: map[string]string{"LOGIN_LINKS": "off"}})
	sub := harness.Unique("ll-off")
	cliOK(t, s, "", "create-user", "--sub", sub, "--name", "Link Off")
	anon := s.Anonymous()

	var m struct {
		OIDC  bool  `json:"oidc"`
		Links *bool `json:"links"`
	}
	anon.Do(t, "GET", "/api/auth/methods", nil).JSON(t, "AuthMethods", &m)
	if !m.OIDC {
		t.Fatal("the stack has no OIDC: the scenario proves nothing")
	}

	if s.Fixed(harness.DevLoginLinksSetting) {
		if m.Links == nil || *m.Links {
			t.Fatalf("methods.links with LOGIN_LINKS=off: %v", m.Links)
		}
		r := s.CLI(t, "", "login-link", sub)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "error: login links are disabled (LOGIN_LINKS=off)") {
			t.Fatalf("login-link: %v", r)
		}
		// Even an unknown person gets the answer about the setting.
		if r := s.CLI(t, "", "login-link", "nobody-"+sub); r.Code != 1 || !strings.Contains(r.Stderr, "login links are disabled") {
			t.Fatalf("login-link for an unknown sub: %v", r)
		}
		l := identityPostLink(t, anon, identityRandomLinkCode())
		if l.Status != 404 {
			t.Fatalf("POST /api/auth/link: %d %.200s", l.Status, l.Body)
		}
		var e struct {
			Error struct{ Code string } `json:"error"`
		}
		l.JSON(t, "ErrorBody", &e)
		if e.Error.Code != "not_found" || len(l.Header.Values("Set-Cookie")) != 0 {
			t.Fatalf("POST /api/auth/link: %s, %d Set-Cookie", l.Body, len(l.Header.Values("Set-Cookie")))
		}
		return
	}

	// The reference does not read the variable: links work.
	r := cliOK(t, s, "", "login-link", sub)
	mm := cliLinkRe.FindStringSubmatch(r.Stdout)
	if mm == nil {
		t.Fatalf("output %q", harness.Redact(r.Stdout))
	}
	if lr := identityPostLink(t, anon, mm[2]); lr.Status != 204 {
		t.Fatalf("POST /api/auth/link: %d %.200s", lr.Status, lr.Body)
	}
}

func TestLoginLinksOffNeedsOIDC(t *testing.T) {
	if !loginLinksFixed(t) {
		// The reference does not read LOGIN_LINKS: without OIDC it starts and links work.
		s := harness.Start(t, harness.Options{Env: map[string]string{"LOGIN_LINKS": "off"}})
		var m struct {
			OIDC bool `json:"oidc"`
		}
		s.Anonymous().Do(t, "GET", "/api/auth/methods", nil).JSON(t, "AuthMethods", &m)
		if m.OIDC {
			t.Fatal("methods.oidc is true without OIDC")
		}
		return
	}
	code, logs := harness.StartExpectingExit(t, harness.Options{Env: map[string]string{"LOGIN_LINKS": "off"}})
	if code != 1 || !strings.Contains(logs, "Invalid configuration:\n") ||
		!strings.Contains(logs, "LOGIN_LINKS=off needs OIDC: nobody could sign in") {
		t.Fatalf("LOGIN_LINKS=off without OIDC: exit %d, output:\n%s", code, logs)
	}
	code, logs = harness.StartExpectingExit(t, harness.Options{Env: map[string]string{"LOGIN_LINKS": "on"}})
	if code != 1 || !strings.Contains(logs, "LOGIN_LINKS") || !strings.Contains(logs, "must be auto or off") {
		t.Fatalf("LOGIN_LINKS=on: exit %d, output:\n%s", code, logs)
	}
}
