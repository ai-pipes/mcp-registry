//go:build compat

package compat_test

// Call tokens of an agents registry at /mcp (deviation call-tokens). The reference ignores the
// CALL_TOKEN_* variables: such a token is to it any unknown bearer value.

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// TestIdentityCallTokens: the subtests are steps of one scenario; run the test as a whole.
func TestIdentityCallTokens(t *testing.T) {
	const (
		audience = "urn:uuid:6f1c2a9e-3b7d-4c51-9a0e-2d8f4b6c1e73"
		agentID  = "0b8e5d2a-7c14-4f6b-a3d9-51e8c2f07a94"
		unknown  = "c4a91f37-2e68-4d0b-8b15-9f3a6e2d7c40" // an agent without a service account
		caFile   = "/tmp/compat-agents-registry-ca.pem"
	)
	iss := fakes.StartCallTokenIssuer(t)
	// options is a gateway that trusts the issuer's authority and takes its keys from jwks.
	options := func(jwks string) harness.Options {
		return harness.Options{
			Env: map[string]string{
				"CALL_TOKEN_ISSUER": iss.URL(), "CALL_TOKEN_AUDIENCE": audience,
				"CALL_TOKEN_JWKS_URL": jwks, "SSL_CERT_FILE": caFile,
			},
			Files: map[string][]byte{caFile: iss.CAPEM()},
		}
	}
	s := harness.Start(t, options(iss.URL()+"/.well-known/jwks.json"))
	admin, anon := s.Admin(t), s.Anonymous()

	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("alpha", "beta")})
	slug := harness.Unique("ct")
	catalogRegister(t, admin, fakes.ServerInput(up, slug, "none"))
	granted := catalogPutBody(catalogGet(t, admin, slug), func(b map[string]any) {
		b["access"] = map[string]any{"kind": "groups", "groups": []string{"ct-ops"}}
	})
	if r := admin.Do(t, "PUT", "/api/servers/"+slug, granted); r.Status != 200 {
		t.Fatalf("PUT: %d %s", r.Status, r.Body)
	}
	catalogWaitDocs(t, s, slug, 2)
	cliOK(t, s, "", "create-service-account", "--name", "agent-"+agentID, "--group", "ct-ops")

	valid := func(t *testing.T, sub string) string {
		t.Helper()
		return iss.Token(t, fakes.CallTokenClaimsInput{Sub: sub, Aud: audience, TTL: 5 * time.Minute})
	}
	token := valid(t, agentID)

	if !s.Fixed(harness.DevCallTokens) {
		got := identityMCPInitialize(t, anon, token)
		apiKey := identityMCPInitialize(t, anon, "sk_"+harness.Unique("nobody"))
		if got.Status != 401 || errorCode(t, got) != "invalid_token|invalid token" {
			t.Fatalf("reference: a call token: %d %s", got.Status, got.Body)
		}
		if apiKey.Status != got.Status || !bytes.Equal(apiKey.Body, got.Body) ||
			apiKey.Header.Get("WWW-Authenticate") != got.Header.Get("WWW-Authenticate") {
			t.Fatalf("reference: an unknown sk_ value: %d %s, a call token: %d %s", apiKey.Status, apiKey.Body, got.Status, got.Body)
		}
		return
	}

	if r := identityMCPInitialize(t, anon, token); r.Status != 200 {
		t.Fatalf("initialize with a call token: %d, want 200: %s", r.Status, r.Body)
	}
	account := identityUserID(t, s, "svc-agent-"+agentID)
	sess := s.MCP(t, token)
	res := catalogCallMCP(t, sess, "call_tool", map[string]any{"tool": slug + ".alpha", "arguments": map[string]any{}})
	if res.IsError {
		t.Fatalf("call_tool with a call token: %s", catalogText(res))
	}
	calls := gwCalls(t, admin, "?server="+slug)
	if len(calls) != 1 || calls[0].UserID != account || calls[0].TokenID != nil ||
		calls[0].Server != slug || calls[0].Tool != "alpha" || calls[0].Outcome != "ok" {
		t.Fatalf("call log %+v, want one call of %s.alpha by %s without a token id", calls, slug, account)
	}

	// refused asserts the answer to a token that is not good, and returns it.
	refused := func(t *testing.T, what, bearer, text, description string) harness.Response {
		t.Helper()
		r := identityMCPInitialize(t, anon, bearer)
		if r.Status != 401 || errorCode(t, r) != "invalid_token|"+text {
			t.Fatalf("%s: %d %s", what, r.Status, r.Body)
		}
		if got, want := r.Header.Get("WWW-Authenticate"), mcpChallenge(s, "invalid_token", description); got != want {
			t.Fatalf("%s: WWW-Authenticate %q, want %q", what, got, want)
		}
		return r
	}

	t.Run("the rule of a single tool applies to the agent", func(t *testing.T) {
		rule := map[string]any{"kind": "groups", "groups": []string{"ct-other"}, "users": []string{}}
		if r := admin.Do(t, "PUT", "/api/servers/"+slug+"/tools/access", map[string]any{"tools": []string{"beta"}, "access": rule}); r.Status != 204 {
			t.Fatalf("PUT access: %d %s", r.Status, r.Body)
		}
		hits := catalogHitRefs(catalogSearch(t, s.MCP(t, token), "test tool", 10, []string{slug}))
		if !slices.Equal(hits, []string{slug + ".alpha"}) {
			t.Fatalf("search_tools %v, want only %s.alpha", hits, slug)
		}
	})

	t.Run("another audience, an unknown agent and another typ are one refusal", func(t *testing.T) {
		wrongAud := iss.Token(t, fakes.CallTokenClaimsInput{Sub: agentID, Aud: iss.URL(), TTL: 5 * time.Minute})
		first := refused(t, "aud of the registry's own API", wrongAud, "invalid token", "")
		noAccount := refused(t, "an agent without a service account", valid(t, unknown), "invalid token", "")
		if !bytes.Equal(noAccount.Body, first.Body) {
			t.Fatalf("the refusals differ: %s and %s", noAccount.Body, first.Body)
		}
		jwt := iss.Token(t, fakes.CallTokenClaimsInput{Sub: agentID, Aud: audience, TTL: 5 * time.Minute, Typ: "JWT"})
		refused(t, "typ JWT", jwt, "invalid token", "")
	})

	t.Run("an expired token says so", func(t *testing.T) {
		expired := iss.Token(t, fakes.CallTokenClaimsInput{Sub: agentID, Aud: audience, TTL: -2 * time.Minute})
		refused(t, "expired", expired, "token expired", "token expired")
	})

	t.Run("a call token works only at /mcp", func(t *testing.T) {
		r := anon.Do(t, "GET", "/api/artifacts", nil, "Authorization: Bearer "+token)
		if r.Status != 401 || errorCode(t, r) != "invalid_token|call tokens work only at /mcp" {
			t.Fatalf("GET /api/artifacts: %d %s", r.Status, r.Body)
		}
	})

	t.Run("a disabled service account refuses the token", func(t *testing.T) {
		if r := admin.Do(t, "POST", "/api/users/"+account+"/disabled", map[string]bool{"disabled": true}); r.Status != 204 {
			t.Fatalf("disable: %d %s", r.Status, r.Body)
		}
		refused(t, "disabled account", token, "invalid token", "")
	})

	t.Run("a registry that cannot be reached is 503, and the gateway starts without it", func(t *testing.T) {
		// Nothing listens on the discard port of the container's loopback.
		down := harness.Start(t, options("http://127.0.0.1:9/.well-known/jwks.json"))
		down.Answers(t)
		r := identityMCPInitialize(t, down.Anonymous(), token)
		if r.Status != 503 || errorCode(t, r) != "call_token_issuer_unavailable|the agents registry cannot be reached" {
			t.Fatalf("with the registry down: %d %s", r.Status, r.Body)
		}
	})
}
