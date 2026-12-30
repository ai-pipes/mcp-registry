//go:build compat

package compat_test

// Call tokens of contract v2 at /mcp, among them calls an agent makes on behalf of a person
// (deviation call-tokens-on-behalf). The reference ignores the CALL_TOKEN_* variables.

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// oboCall is a row of GET /api/calls with the members of a call made for a person.
type oboCall struct {
	UserID       string  `json:"userId"`
	Server       string  `json:"server"`
	Outcome      string  `json:"outcome"`
	ActorID      *string `json:"actorId"`
	DelegationID *string `json:"delegationId"`
	Txn          *string `json:"txn"`
}

// TestIdentityOnBehalf: the subtests are steps of one scenario; run the test as a whole.
func TestIdentityOnBehalf(t *testing.T) {
	const (
		resourceID = "2b7e4c10-9d35-4a68-8f21-6c0a5b3e9d47"
		audience   = "urn:uuid:" + resourceID
		agentID    = "5a1c9e73-0b46-4d2f-9c85-3e7a1f6b204d"
		personID   = "e3d80b2a-61f4-4c97-a5e0-9b14c7d2f836" // the person in the registry, not here
		delegation = "9f4a2c6e-8b13-4e70-b2d9-5a6c0e1f7384"
		txn        = "4bf92f3577b34da6a3ce929d0e0e4736"
		unknown    = "the person this token acts for has not signed in to this gateway yet: they sign in to the web UI once"
		caFile     = "/tmp/compat-agents-registry-ca.pem"
		keyFile    = "/tmp/compat-agents-registry-resource.pem"
	)
	idp := fakes.StartIdP(t)
	// boot is a gateway with sign-in through idp that trusts iss; onBehalf sets the switch.
	boot := func(t *testing.T, iss *fakes.CallTokenIssuer, onBehalf bool) *harness.Stack {
		t.Helper()
		env := map[string]string{
			"CALL_TOKEN_ISSUER": iss.URL(), "CALL_TOKEN_AUDIENCE": audience,
			"CALL_TOKEN_JWKS_URL": iss.URL() + "/.well-known/jwks.json", "SSL_CERT_FILE": caFile,
			"CALL_TOKEN_RESOURCE_KEY_FILE": keyFile,
		}
		if onBehalf {
			env["CALL_TOKEN_ON_BEHALF"] = "on"
		}
		return harness.Start(t, harness.Options{
			OIDC: idp, Env: env,
			Files: map[string][]byte{caFile: iss.CAPEM(), keyFile: iss.ResourceKeyPEM()},
		})
	}
	// awaitFeed waits for the first poll of the events feed, which refuses the tokens issued before
	// it up to floor(now)+2.
	awaitFeed := func(t *testing.T, admin *harness.Client) {
		t.Helper()
		harness.EventuallyWithin(t, "the first poll of the events feed", elWait, func() bool {
			return elStatusOf(t, admin.Do(t, "GET", "/api/ecosystem", nil)).Feed.LastSuccessAt != ""
		})
		time.Sleep(time.Until(time.Unix(time.Now().Unix()+2, 0)))
	}

	iss := fakes.StartCallTokenIssuer(t, resourceID)
	s := boot(t, iss, true)
	admin, anon := s.Admin(t), s.Anonymous()

	// behalf is a token of the agent acting for the person whose sub at the provider is sub.
	behalf := func(t *testing.T, iss *fakes.CallTokenIssuer, sub, scope string) string {
		t.Helper()
		return iss.Token(t, fakes.CallTokenClaimsInput{
			Sub: personID, ClientID: agentID, SubProfile: "user", Act: []string{agentID},
			IDP: &[2]string{idp.Issuer, sub}, Delegation: delegation, Txn: txn,
			Aud: audience, TTL: 5 * time.Minute, Scope: scope, Groups: []string{"ops"},
		})
	}
	// own is a token of the agent acting on its own, of contract v1 (profile "") or v2.
	own := func(t *testing.T, iss *fakes.CallTokenIssuer, profile, scope string) string {
		t.Helper()
		return iss.Token(t, fakes.CallTokenClaimsInput{
			Sub: agentID, SubProfile: profile, Aud: audience, TTL: 5 * time.Minute, Scope: scope, Groups: []string{"ops"},
		})
	}
	// refused asserts the answer to a token that is not good.
	refused := func(t *testing.T, s *harness.Stack, what, bearer, text, description string) {
		t.Helper()
		r := identityMCPInitialize(t, s.Anonymous(), bearer)
		if r.Status != 401 || errorCode(t, r) != "invalid_token|"+text {
			t.Fatalf("%s: %d %s", what, r.Status, r.Body)
		}
		if got, want := r.Header.Get("WWW-Authenticate"), mcpChallenge(s, "invalid_token", description); got != want {
			t.Fatalf("%s: WWW-Authenticate %q, want %q", what, got, want)
		}
	}

	if !s.Fixed(harness.DevCallTokensOnBehalf) {
		// The person signed in here: the reference refuses the token all the same.
		sub := harness.Unique("obo-ref")
		loginViaIDP(t, s, idp, identityLoginPerson(sub, "Olga", "mcp-users", "eng"))
		refused(t, s, "reference: a token on behalf of a person", behalf(t, iss, sub, "mcp:any"), "invalid token", "")
		return
	}
	awaitFeed(t, admin)

	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("alpha")})
	// Three servers of the scope: the person's and open, another group's, the person's and closed to
	// the ecosystem.
	mine, theirs, closed := harness.Unique("obo-mine"), harness.Unique("obo-theirs"), harness.Unique("obo-closed")
	for _, c := range []struct {
		slug, group string
		open        bool
	}{{mine, "eng", true}, {theirs, "ops", true}, {closed, "eng", false}} {
		catalogRegister(t, admin, fakes.ServerInput(up, c.slug, "none"))
		body := catalogPutBody(catalogGet(t, admin, c.slug), func(b map[string]any) {
			b["access"] = map[string]any{"kind": "groups", "groups": []string{c.group}}
			b["openToEcosystem"] = c.open
		})
		if r := admin.Do(t, "PUT", "/api/servers/"+c.slug, body); r.Status != 200 {
			t.Fatalf("PUT %s: %d %.300s", c.slug, r.Status, r.Body)
		}
		catalogWaitDocs(t, s, c.slug, 1)
	}
	scope := "mcp:" + mine + " mcp:" + theirs + " mcp:" + closed

	var agentAccount string
	first := t.Run("a v2 autonomous token is the same account as v1", func(t *testing.T) {
		slugs := func(profile string) []string {
			t.Helper()
			var out []string
			for _, l := range catalogListServers(t, s.MCP(t, own(t, iss, profile, scope))) {
				out = append(out, l.Slug)
			}
			slices.Sort(out)
			return out
		}
		v1 := slugs("")
		u, ok := ctAccount(t, admin, "svc-agent-"+agentID)
		if !ok {
			t.Fatal("no account of the agent")
		}
		v2 := slugs("ai_agent")
		// An autonomous agent is judged by scope and the ecosystem flag, not by the server's access.
		want := []string{mine, theirs}
		slices.Sort(want)
		if !slices.Equal(v1, want) || !slices.Equal(v2, want) {
			t.Fatalf("list_servers v1 %v, v2 %v, want %v", v1, v2, want)
		}
		if n := countSQL(t, s, `select count(*) from identity.users where oidc_sub like 'svc-agent-%'`); n != 1 {
			t.Fatalf("%d agent accounts, want 1", n)
		}
		agentAccount = u.ID
	})
	if !first {
		t.FailNow()
	}

	t.Run("an unknown sub_profile and an autonomous chain are refused and create nothing", func(t *testing.T) {
		const stranger = "c0f5a8d1-2e67-4b39-90a4-7d1c3b8e6f52"
		before := countSQL(t, s, "select count(*) from identity.users")
		for what, c := range map[string]fakes.CallTokenClaimsInput{
			"an unknown sub_profile": {SubProfile: "robot"},
			"an autonomous chain":    {SubProfile: "ai_agent", Act: []string{stranger}},
		} {
			c.Sub, c.Aud, c.TTL = stranger, audience, 5*time.Minute
			refused(t, s, what, iss.Token(t, c), "invalid token", "")
		}
		if after := countSQL(t, s, "select count(*) from identity.users"); after != before {
			t.Fatalf("accounts %d -> %d", before, after)
		}
	})

	t.Run("the gateway declares contract 2 when it publishes", func(t *testing.T) {
		harness.EventuallyWithin(t, "a publication of the two open servers", time.Minute, func() bool {
			got := iss.PublishedSections()
			return len(got) > 0 && slices.Equal(sectionNames(got[len(got)-1]), sorted(mine, theirs))
		})
		if got := iss.PublishedContracts(); len(got) == 0 || got[len(got)-1] != 2 {
			t.Fatalf("published contracts %v, want the last one 2", got)
		}
	})

	sub := harness.Unique("obo-person")

	t.Run("a person who never signed in: the agent is told so", func(t *testing.T) {
		refused(t, s, "an unknown person", behalf(t, iss, sub, scope), unknown, unknown)
		if _, ok := ctAccount(t, admin, sub); ok {
			t.Fatal("the token created the person")
		}
	})

	var person string
	signedIn := t.Run("on behalf of a person the agent sees only the person's servers", func(t *testing.T) {
		person = whoami(t, loginViaIDP(t, s, idp, identityLoginPerson(sub, "Olga", "mcp-users", "eng"))).UserID
		token := behalf(t, iss, sub, scope)
		list := catalogListServers(t, s.MCP(t, token))
		if len(list) != 1 || list[0].Slug != mine {
			t.Fatalf("list_servers %+v, want %s only", list, mine)
		}
		for _, c := range []struct {
			slug string
			may  bool
		}{{theirs, false}, {closed, false}, {mine, true}} {
			ref := c.slug + ".alpha"
			res := catalogCallMCP(t, s.MCP(t, token), "call_tool", map[string]any{"tool": ref, "arguments": map[string]any{}})
			if res.IsError == c.may || (!c.may && catalogText(res) != catalogNotAvailable(ref)) {
				t.Fatalf("call_tool %s: error %v, %s", ref, res.IsError, catalogText(res))
			}
		}
	})
	if !signedIn {
		t.FailNow()
	}

	t.Run("the call log names the person, the agent and the delegation", func(t *testing.T) {
		r := admin.Do(t, "GET", "/api/calls?server="+mine, nil)
		var calls []oboCall
		if r.Status != 200 {
			t.Fatalf("GET /api/calls: %d %.300s", r.Status, r.Body)
		}
		r.JSON(t, "CallList", &calls)
		calls = slices.DeleteFunc(calls, func(c oboCall) bool { return c.Outcome != "ok" })
		if len(calls) != 1 {
			t.Fatalf("calls of %s: %s", mine, r.Body)
		}
		got, err := json.Marshal(calls[0])
		if err != nil {
			t.Fatal(err)
		}
		want, err := json.Marshal(oboCall{
			UserID: person, Server: mine, Outcome: "ok",
			ActorID: &agentAccount, DelegationID: ptrOf(delegation), Txn: ptrOf(txn),
		})
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("call log %s, want %s", got, want)
		}
	})

	disable := func(t *testing.T, id string, disabled bool) {
		t.Helper()
		if r := admin.Do(t, "POST", "/api/users/"+id+"/disabled", map[string]bool{"disabled": disabled}); r.Status != 204 {
			t.Fatalf("disabled=%v: %d %s", disabled, r.Status, r.Body)
		}
	}
	usable := func(t *testing.T) {
		t.Helper()
		if r := identityMCPInitialize(t, anon, behalf(t, iss, sub, scope)); r.Status != 200 {
			t.Fatalf("initialize on behalf: %d %s", r.Status, r.Body)
		}
	}

	t.Run("a disabled agent account refuses on-behalf calls too", func(t *testing.T) {
		usable(t)
		disable(t, agentAccount, true)
		refused(t, s, "a disabled agent", behalf(t, iss, sub, scope), "invalid token", "")
		disable(t, agentAccount, false)
	})

	t.Run("a disabled person refuses them", func(t *testing.T) {
		usable(t)
		disable(t, person, true)
		refused(t, s, "a disabled person", behalf(t, iss, sub, scope), "invalid token", "")
	})

	t.Run("with the switch off an on-behalf token is refused", func(t *testing.T) {
		offIss := fakes.StartCallTokenIssuer(t, resourceID)
		off := boot(t, offIss, false)
		offAdmin := off.Admin(t)
		awaitFeed(t, offAdmin)
		offSub := harness.Unique("obo-off")
		loginViaIDP(t, off, idp, identityLoginPerson(offSub, "Olga", "mcp-users", "eng"))
		slug := harness.Unique("obo-off")
		catalogRegister(t, offAdmin, fakes.ServerInput(up, slug, "none"))
		body := catalogPutBody(catalogGet(t, offAdmin, slug), func(b map[string]any) { b["openToEcosystem"] = true })
		if r := offAdmin.Do(t, "PUT", "/api/servers/"+slug, body); r.Status != 200 {
			t.Fatalf("PUT: %d %.300s", r.Status, r.Body)
		}
		refused(t, off, "on behalf with the switch off", behalf(t, offIss, offSub, "mcp:"+slug), "invalid token", "")
		if r := identityMCPInitialize(t, off.Anonymous(), own(t, offIss, "ai_agent", "mcp:"+slug)); r.Status != 200 {
			t.Fatalf("an autonomous v2 token with the switch off: %d %s", r.Status, r.Body)
		}
		harness.EventuallyWithin(t, "a publication of the open server", time.Minute, func() bool {
			got := offIss.PublishedSections()
			return len(got) > 0 && len(got[len(got)-1]) == 1 && maps.Equal(got[len(got)-1][0], map[string]string{"name": slug, "title": catalogGet(t, offAdmin, slug).Name})
		})
		if got := offIss.PublishedContracts(); slices.ContainsFunc(got, func(c int) bool { return c != 0 }) {
			t.Fatalf("published contracts %v, want none", got)
		}
	})
}

// sectionNames are the sorted names of a publication.
func sectionNames(sections []map[string]string) []string {
	var names []string
	for _, s := range sections {
		names = append(names, s["name"])
	}
	slices.Sort(names)
	return names
}

func sorted(names ...string) []string {
	slices.Sort(names)
	return names
}

func ptrOf(s string) *string { return &s }
