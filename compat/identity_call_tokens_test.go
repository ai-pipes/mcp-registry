//go:build compat

package compat_test

// Call tokens of an agents registry at /mcp (deviation call-tokens). The reference ignores the
// CALL_TOKEN_* variables: such a token is to it any unknown bearer value.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// ctUser is what GET /api/users says of an account; the reference has no ecosystem fields.
type ctUser struct {
	ID               string   `json:"id"`
	Sub              string   `json:"sub"`
	Groups           []string `json:"groups"`
	Disabled         bool     `json:"disabled"`
	EcosystemManaged bool     `json:"ecosystemManaged"`
	EcosystemGroups  []string `json:"ecosystemGroups"`
}

// ctAccount is the account with that sub, if there is one.
func ctAccount(t *testing.T, admin *harness.Client, sub string) (ctUser, bool) {
	t.Helper()
	r := admin.Do(t, "GET", "/api/users", nil)
	var users []ctUser
	if r.Status != 200 || json.Unmarshal(r.Body, &users) != nil {
		t.Fatalf("GET /api/users: %d %.300s", r.Status, r.Body)
	}
	i := slices.IndexFunc(users, func(u ctUser) bool { return u.Sub == sub })
	if i < 0 {
		return ctUser{}, false
	}
	return users[i], true
}

// ctAPIUsers is the raw body of GET /api/users.
func ctAPIUsers(t *testing.T, admin *harness.Client) []byte {
	t.Helper()
	r := admin.Do(t, "GET", "/api/users", nil)
	if r.Status != 200 {
		t.Fatalf("GET /api/users: %d %.300s", r.Status, r.Body)
	}
	return r.Body
}

// ctStoredGroups are the groups the database holds for the account with that sub.
func ctStoredGroups(t *testing.T, s *harness.Stack, sub string) []string {
	t.Helper()
	var groups []string
	if err := s.DB.QueryRow(t.Context(), `select groups from identity.users where oidc_sub = $1`, sub).Scan(&groups); err != nil {
		t.Fatal(err)
	}
	return groups
}

// TestIdentityCallTokens: the subtests are steps of one scenario; run the test as a whole.
func TestIdentityCallTokens(t *testing.T) {
	const (
		resourceID = "6f1c2a9e-3b7d-4c51-9a0e-2d8f4b6c1e73"
		audience   = "urn:uuid:" + resourceID
		agentID    = "0b8e5d2a-7c14-4f6b-a3d9-51e8c2f07a94"
		handMade   = "c4a91f37-2e68-4d0b-8b15-9f3a6e2d7c40" // an agent whose account an admin made
		stranger   = "7d1f4b86-9a32-4e05-b7c8-2a6e0f93d154" // only ever shows bad tokens
		caFile     = "/tmp/compat-agents-registry-ca.pem"
		keyFile    = "/tmp/compat-agents-registry-resource.pem"
	)
	iss := fakes.StartCallTokenIssuer(t, resourceID)
	// options is a gateway that trusts the issuer's authority, takes its keys from jwks and
	// publishes its sections with the resource's key.
	options := func(jwks string) harness.Options {
		return harness.Options{
			Env: map[string]string{
				"CALL_TOKEN_ISSUER": iss.URL(), "CALL_TOKEN_AUDIENCE": audience,
				"CALL_TOKEN_JWKS_URL": jwks, "SSL_CERT_FILE": caFile,
				"CALL_TOKEN_RESOURCE_KEY_FILE": keyFile,
			},
			Files: map[string][]byte{caFile: iss.CAPEM(), keyFile: iss.ResourceKeyPEM()},
		}
	}
	s := harness.Start(t, options(iss.URL()+"/.well-known/jwks.json"))
	admin, anon := s.Admin(t), s.Anonymous()

	// An ar: group comes only from a call token: an administrator cannot give one.
	t.Run("an administrator cannot give a service account an ar: group", func(t *testing.T) {
		create := func(name string, groups ...string) harness.Response {
			t.Helper()
			return admin.Do(t, "POST", "/api/users/service-accounts", map[string]any{"name": name, "groups": groups})
		}
		name := harness.Unique("ct-hand")
		r := create(name, "ar:ops")
		if !s.Fixed(harness.DevCallTokens) {
			if r.Status != 201 {
				t.Fatalf("reference: create with an ar: group: %d %.300s", r.Status, r.Body)
			}
			u, ok := ctAccount(t, admin, "svc-"+name)
			if !ok || !slices.Equal(u.Groups, []string{"ar:ops"}) {
				t.Fatalf("reference: the account: %v %+v", ok, u)
			}
			for _, member := range []string{"ecosystemManaged", "ecosystemGroups"} {
				if body := ctAPIUsers(t, admin); bytes.Contains(body, []byte(member)) {
					t.Fatalf("reference: GET /api/users has %s: %.300s", member, body)
				}
			}
			if r := admin.Do(t, "PUT", "/api/users/"+u.ID+"/groups", map[string]any{"groups": []string{"ar:dev"}}); r.Status != 204 {
				t.Fatalf("reference: set an ar: group: %d %.300s", r.Status, r.Body)
			}
			return
		}
		refusal := func(what string, r harness.Response) {
			t.Helper()
			if r.Status != 422 || !strings.Contains(string(r.Body), "groups: ar: groups come from the agents registry") {
				t.Fatalf("%s: %d %.300s", what, r.Status, r.Body)
			}
		}
		refusal("create with an ar: group", r)
		if r := create(name, "ct-ops"); r.Status != 201 {
			t.Fatalf("create: %d %.300s", r.Status, r.Body)
		}
		u, ok := ctAccount(t, admin, "svc-"+name)
		if !ok {
			t.Fatalf("no account svc-%s", name)
		}
		// Every account has the two members, an unmanaged one empty.
		var raw []map[string]json.RawMessage
		if err := json.Unmarshal(ctAPIUsers(t, admin), &raw); err != nil {
			t.Fatal(err)
		}
		for _, account := range raw {
			if string(account["sub"]) != `"svc-`+name+`"` {
				continue
			}
			if string(account["ecosystemManaged"]) != "false" || string(account["ecosystemGroups"]) != "[]" {
				t.Fatalf("an unmanaged account: ecosystemManaged %s, ecosystemGroups %s", account["ecosystemManaged"], account["ecosystemGroups"])
			}
		}
		refusal("set an ar: group", admin.Do(t, "PUT", "/api/users/"+u.ID+"/groups", map[string]any{"groups": []string{"ar:dev"}}))
	})

	t.Run("the CLI gives a service account no ar: group", func(t *testing.T) {
		name := harness.Unique("ct-cli")
		cliOK(t, s, "", "create-service-account", "--name", name, "--group", "ar:ops", "--group", "ct-ops")
		want := []string{"ar:ops", "ct-ops"}
		if s.Fixed(harness.DevCallTokens) {
			want = []string{"ct-ops"} // dropped, as a local: name is
		}
		if got := ctStoredGroups(t, s, "svc-"+name); !slices.Equal(got, want) {
			t.Fatalf("create-service-account stored %v, want %v", got, want)
		}
	})

	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("alpha", "beta")})
	slug, openSlug := harness.Unique("ct"), harness.Unique("ct-open")
	catalogRegister(t, admin, fakes.ServerInput(up, slug, "none"))
	granted := catalogPutBody(catalogGet(t, admin, slug), func(b map[string]any) {
		b["access"] = map[string]any{"kind": "groups", "groups": []string{"ct-ops"}}
	})
	if r := admin.Do(t, "PUT", "/api/servers/"+slug, granted); r.Status != 200 {
		t.Fatalf("PUT: %d %s", r.Status, r.Body)
	}
	catalogRegister(t, admin, fakes.ServerInput(up, openSlug, "none")) // open to all
	catalogWaitDocs(t, s, slug, 2)

	// valid is a token of an agent without a key pair, of the group ops, for the section slug.
	valid := func(t *testing.T, sub string) string {
		t.Helper()
		return iss.Token(t, fakes.CallTokenClaimsInput{
			Sub: sub, Aud: audience, TTL: 5 * time.Minute, Scope: "mcp:" + slug, Groups: []string{"ops"}, NoCnf: true,
		})
	}

	if !s.Fixed(harness.DevCallTokens) {
		// The agent's account exists, made by hand: the reference refuses its token all the same.
		cliOK(t, s, "", "create-service-account", "--name", "agent-"+agentID)
		got := identityMCPInitialize(t, anon, valid(t, agentID))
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

	// The first poll of the events feed is a resync: it refuses the tokens issued before it, up to
	// floor(now)+2. No token is issued until it is over.
	harness.EventuallyWithin(t, "the first poll of the events feed", elWait, func() bool {
		return elStatusOf(t, admin.Do(t, "GET", "/api/ecosystem", nil)).Feed.LastSuccessAt != ""
	})
	time.Sleep(time.Until(time.Unix(time.Now().Unix()+2, 0)))

	// Neither a call token nor the resource's key may reach an answer of /mcp or the log.
	led := newMCPLedger(t, s)
	led.note(strings.Split(string(iss.ResourceKeyPEM()), "\n")[1])
	// sign is a token the ledger watches for.
	sign := func(t *testing.T, c fakes.CallTokenClaimsInput) string {
		t.Helper()
		bearer := iss.Token(t, c)
		led.note(bearer)
		return bearer
	}
	// fresh is a new valid token: the steps wait and restart, so none lives on an older step's.
	fresh := func(t *testing.T, sub string) string {
		t.Helper()
		bearer := valid(t, sub)
		led.note(bearer)
		return bearer
	}
	// session and initialize are s.MCP and identityMCPInitialize with their answers in the ledger.
	session := func(t *testing.T, bearer string) *mcp.ClientSession {
		t.Helper()
		return s.MCPRecording(t, bearer, led.record)
	}
	initialize := func(t *testing.T, c *harness.Client, bearer string) harness.Response {
		t.Helper()
		r := identityMCPInitialize(t, c, bearer)
		led.record(r.Body)
		return r
	}

	call := func(t *testing.T, bearer, server string) *mcp.CallToolResult {
		t.Helper()
		return catalogCallMCP(t, session(t, bearer), "call_tool", map[string]any{"tool": server + ".alpha", "arguments": map[string]any{}})
	}
	// hidden asserts that the agent is told what it is told of any tool it may not use.
	hidden := func(t *testing.T, bearer, server string) {
		t.Helper()
		if res := call(t, bearer, server); !res.IsError || catalogText(res) != catalogNotAvailable(server+".alpha") {
			t.Fatalf("call_tool %s.alpha: error %v, %s", server, res.IsError, catalogText(res))
		}
	}
	setOpen := func(t *testing.T, open bool) {
		t.Helper()
		body := catalogPutBody(catalogGet(t, admin, slug), func(b map[string]any) { b["openToEcosystem"] = open })
		if r := admin.Do(t, "PUT", "/api/servers/"+slug, body); r.Status != 200 {
			t.Fatalf("PUT openToEcosystem %v: %d %.300s", open, r.Status, r.Body)
		}
	}
	// awaitPublished waits until the latest publication the registry took is exactly want.
	awaitPublished := func(t *testing.T, want []map[string]string) {
		t.Helper()
		harness.EventuallyWithin(t, fmt.Sprintf("the publication %v", want), time.Minute, func() bool {
			got := iss.PublishedSections()
			return len(got) > 0 && slices.EqualFunc(got[len(got)-1], want, maps.Equal[map[string]string, map[string]string])
		})
		if ids := iss.Publishers(); ids[len(ids)-1] != resourceID {
			t.Fatalf("published by the client %s, want the resource %s", ids[len(ids)-1], resourceID)
		}
	}
	var account string

	// The later steps need the account.
	first := t.Run("the first token creates a managed account that sees nothing yet", func(t *testing.T) {
		if _, ok := ctAccount(t, admin, "svc-agent-"+agentID); ok {
			t.Fatal("the account exists before the first token")
		}
		token := fresh(t, agentID)
		if r := initialize(t, anon, token); r.Status != 200 {
			t.Fatalf("initialize with a call token: %d, want 200: %s", r.Status, r.Body)
		}
		u, ok := ctAccount(t, admin, "svc-agent-"+agentID)
		if !ok || !u.EcosystemManaged || !slices.Equal(u.EcosystemGroups, []string{"ar:ops"}) {
			t.Fatalf("the account: %v %+v", ok, u)
		}
		account = u.ID
		if list := catalogListServers(t, session(t, token)); len(list) != 0 {
			t.Fatalf("list_servers with no server open to the ecosystem: %+v", list)
		}
		hidden(t, token, slug)
	})
	if !first {
		t.FailNow()
	}

	t.Run("an opened server in the scope works, and is published once the registry takes it", func(t *testing.T) {
		iss.FailPublications(true)
		defer iss.FailPublications(false)
		token := fresh(t, agentID)
		setOpen(t, true)
		// The registry refuses the publication; the agent works meanwhile.
		harness.EventuallyWithin(t, "a refused publication", time.Minute, func() bool { return iss.FailedPublications() > 0 })
		if res := call(t, token, slug); res.IsError {
			t.Fatalf("call_tool while publication fails: %s", catalogText(res))
		}
		iss.FailPublications(false)
		awaitPublished(t, []map[string]string{{"name": slug, "title": catalogGet(t, admin, slug).Name}})
		list := catalogListServers(t, session(t, token))
		if !catalogListedHas(list, slug) || catalogListedHas(list, openSlug) {
			t.Fatalf("list_servers %+v, want %s without %s", list, slug, openSlug)
		}
		hidden(t, token, openSlug)
		noScope := sign(t, fakes.CallTokenClaimsInput{Sub: agentID, Aud: audience, TTL: 5 * time.Minute, Groups: []string{"ops"}, NoCnf: true})
		if list := catalogListServers(t, session(t, noScope)); len(list) != 0 {
			t.Fatalf("list_servers with a token without scope: %+v", list)
		}
		// The call before the server was opened is in the log too, as denied.
		calls := slices.DeleteFunc(gwCalls(t, admin, "?server="+slug), func(c gwCallEntry) bool { return c.Outcome != "ok" })
		if len(calls) != 1 || calls[0].UserID != account || calls[0].TokenID != nil ||
			calls[0].Server != slug || calls[0].Tool != "alpha" {
			t.Fatalf("call log %+v, want one call of %s.alpha by %s without a token id", calls, slug, account)
		}
	})

	t.Run("the rule of a single tool applies to the agent through its ar: group", func(t *testing.T) {
		for _, c := range []struct {
			group string
			want  []string
		}{
			{"ar:dev", []string{slug + ".alpha"}},
			{"ar:ops", []string{slug + ".alpha", slug + ".beta"}},
		} {
			token := fresh(t, agentID)
			rule := map[string]any{"kind": "groups", "groups": []string{c.group}, "users": []string{}}
			if r := admin.Do(t, "PUT", "/api/servers/"+slug+"/tools/access", map[string]any{"tools": []string{"beta"}, "access": rule}); r.Status != 204 {
				t.Fatalf("PUT access: %d %s", r.Status, r.Body)
			}
			hits := catalogHitRefs(catalogSearch(t, session(t, token), "test tool", 10, []string{slug}))
			slices.Sort(hits)
			if !slices.Equal(hits, c.want) {
				t.Fatalf("rule %s: search_tools %v, want %v", c.group, hits, c.want)
			}
		}
	})

	t.Run("an account made by hand is taken over and keeps its groups", func(t *testing.T) {
		cliOK(t, s, "", "create-service-account", "--name", "agent-"+handMade, "--group", "ct-ops")
		if u, ok := ctAccount(t, admin, "svc-agent-"+handMade); !ok || u.EcosystemManaged {
			t.Fatalf("before the first token: %v %+v", ok, u)
		}
		if r := initialize(t, anon, fresh(t, handMade)); r.Status != 200 {
			t.Fatalf("initialize: %d %s", r.Status, r.Body)
		}
		u, ok := ctAccount(t, admin, "svc-agent-"+handMade)
		if !ok || !u.EcosystemManaged || !slices.Equal(u.Groups, []string{"ct-ops"}) || !slices.Equal(u.EcosystemGroups, []string{"ar:ops"}) {
			t.Fatalf("after the first token: %v %+v", ok, u)
		}
	})

	t.Run("a token without cnf is logged by its jti, with the trace of the request", func(t *testing.T) {
		jti := harness.Unique("ct-jti")
		bearer := sign(t, fakes.CallTokenClaimsInput{
			Sub: agentID, Aud: audience, TTL: 5 * time.Minute, Scope: "mcp:" + slug, Groups: []string{"ops"}, NoCnf: true, JTI: jti,
		})
		up.Reset()
		params := map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": slug + ".alpha", "arguments": map[string]any{}}}
		r := mcpPost(t, led, anon, bearer, mcpClassicBody(1, "tools/call", params), "traceparent: "+traceParent)
		if r.Status != 200 || !r.HasMsg || r.Msg.Error != nil || r.Msg.Result["isError"] == true {
			t.Fatalf("tools/call: %d %.300s", r.Status, r.Body)
		}
		if calls := up.Calls(); len(calls) != 1 || calls[0].Header.Get("traceparent") != traceParent {
			t.Fatalf("the upstream did not get the agent's traceparent: %+v", calls)
		}
		rec := traceAccessRecord(t, s, r.Header.Get("X-Request-Id"))
		if rec["tokenId"] != jti || rec["traceId"] != traceID {
			t.Fatalf("access record tokenId %v traceId %v, want %s and %s", rec["tokenId"], rec["traceId"], jti, traceID)
		}
	})

	t.Run("closing the server takes it away at once and from the registry", func(t *testing.T) {
		token := fresh(t, agentID)
		setOpen(t, false)
		hidden(t, token, slug)
		awaitPublished(t, []map[string]string{})
	})

	// refused asserts the answer to a token that is not good.
	refused := func(t *testing.T, what, bearer, text, description string) {
		t.Helper()
		r := initialize(t, anon, bearer)
		if r.Status != 401 || errorCode(t, r) != "invalid_token|"+text {
			t.Fatalf("%s: %d %s", what, r.Status, r.Body)
		}
		if got, want := r.Header.Get("WWW-Authenticate"), mcpChallenge(s, "invalid_token", description); got != want {
			t.Fatalf("%s: WWW-Authenticate %q, want %q", what, got, want)
		}
	}

	t.Run("another audience, another typ and an expired token are refused and create nothing", func(t *testing.T) {
		wrongAud := sign(t, fakes.CallTokenClaimsInput{Sub: stranger, Aud: iss.URL(), TTL: 5 * time.Minute})
		refused(t, "aud of the registry's own API", wrongAud, "invalid token", "")
		jwt := sign(t, fakes.CallTokenClaimsInput{Sub: stranger, Aud: audience, TTL: 5 * time.Minute, Typ: "JWT"})
		refused(t, "typ JWT", jwt, "invalid token", "")
		expired := sign(t, fakes.CallTokenClaimsInput{Sub: stranger, Aud: audience, TTL: -2 * time.Minute})
		refused(t, "expired", expired, "token expired", "token expired")
		if u, ok := ctAccount(t, admin, "svc-agent-"+stranger); ok {
			t.Fatalf("a refused token made an account: %+v", u)
		}
	})

	t.Run("a call token works only at /mcp", func(t *testing.T) {
		r := anon.Do(t, "GET", "/api/artifacts", nil, "Authorization: Bearer "+fresh(t, agentID))
		if r.Status != 401 || errorCode(t, r) != "invalid_token|call tokens work only at /mcp" {
			t.Fatalf("GET /api/artifacts: %d %s", r.Status, r.Body)
		}
	})

	t.Run("a disabled account refuses the agent, and its next token does not enable it", func(t *testing.T) {
		token := fresh(t, agentID)
		if r := initialize(t, anon, token); r.Status != 200 {
			t.Fatalf("initialize before disabling: %d %s", r.Status, r.Body)
		}
		if r := admin.Do(t, "POST", "/api/users/"+account+"/disabled", map[string]bool{"disabled": true}); r.Status != 204 {
			t.Fatalf("disable: %d %s", r.Status, r.Body)
		}
		refused(t, "disabled account", token, "invalid token", "")
		refused(t, "a new token of a disabled account", fresh(t, agentID), "invalid token", "")
		if u, ok := ctAccount(t, admin, "svc-agent-"+agentID); !ok || !u.Disabled {
			t.Fatalf("the account: %v %+v", ok, u)
		}
	})

	t.Run("a registry that cannot be reached is 503, and the gateway starts without it", func(t *testing.T) {
		// Nothing listens on the discard port of the container's loopback.
		down := harness.Start(t, options("http://127.0.0.1:9/.well-known/jwks.json"))
		down.Answers(t)
		r := identityMCPInitialize(t, down.Anonymous(), fresh(t, agentID))
		led.record(r.Body)
		if r.Status != 503 || errorCode(t, r) != "call_token_issuer_unavailable|the agents registry cannot be reached" {
			t.Fatalf("with the registry down: %d %s", r.Status, r.Body)
		}
	})
}
