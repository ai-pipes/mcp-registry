//go:build compat

package compat_test

// The link to an agents registry made with one link string, its events feed and the kill switch
// (deviation ecosystem-link). The reference has no /api/ecosystem.

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// elStatus is GET /api/ecosystem, and what link and unlink answer; null is "" here.
type elStatus struct {
	Source       string `json:"source"`
	State        string `json:"state"`
	Issuer       string `json:"issuer"`
	ResourceID   string `json:"resourceId"`
	ResourceName string `json:"resourceName"`
	Feed         struct {
		Enabled       bool   `json:"enabled"`
		LastSuccessAt string `json:"lastSuccessAt"`
	} `json:"feed"`
}

// elStatusOf decodes a status answer.
func elStatusOf(t *testing.T, r harness.Response) elStatus {
	t.Helper()
	var status elStatus
	if r.Status != 200 || json.Unmarshal(r.Body, &status) != nil {
		t.Fatalf("ecosystem status: %d %.300s", r.Status, r.Body)
	}
	return status
}

// elWait is the longest a change at the registry may take to show at /mcp: the poll (5 s) and the
// trust cache (2 s), with room for a loaded host, well inside the target of 30 s.
const elWait = 15 * time.Second

// TestEcosystemLink: the subtests are steps of one scenario; run the test as a whole.
func TestEcosystemLink(t *testing.T) {
	const (
		resourceID = "9d2e6b14-5a73-4c08-8f1d-b46a0c9e2735"
		audience   = "urn:uuid:" + resourceID
		agentID    = "3a91c7e5-0d28-4b6f-9c14-7e5a2f8b60d3"
		otherID    = "e6f04b8a-2c59-4d17-a3e8-19b7d5c0f462" // no event ever names it alone
		caFile     = "/tmp/compat-agents-registry-ca.pem"
	)
	iss := fakes.StartCallTokenIssuer(t, resourceID)
	// No CALL_TOKEN_* variables: only the authority of the registry's certificate.
	s := harness.Start(t, harness.Options{
		Env:   map[string]string{"SSL_CERT_FILE": caFile},
		Files: map[string][]byte{caFile: iss.CAPEM()},
	})
	admin, anon := s.Admin(t), s.Anonymous()

	if !s.Fixed(harness.DevEcosystemLink) {
		link := iss.LinkString()
		for _, r := range []harness.Response{
			admin.Do(t, "GET", "/api/ecosystem", nil),
			admin.Do(t, "POST", "/api/ecosystem/link", map[string]string{"link": link}),
			admin.Do(t, "POST", "/api/ecosystem/unlink", nil),
		} {
			if r.Status != 404 {
				t.Fatalf("reference: /api/ecosystem: %d %.300s, want 404", r.Status, r.Body)
			}
		}
		if iss.LinkedJWK() != nil {
			t.Fatal("reference: a link code was exchanged")
		}
		return
	}

	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("alpha")})
	slug := harness.Unique("el")
	catalogRegister(t, admin, fakes.ServerInput(up, slug, "none"))
	opened := catalogPutBody(catalogGet(t, admin, slug), func(b map[string]any) { b["openToEcosystem"] = true })
	if r := admin.Do(t, "PUT", "/api/servers/"+slug, opened); r.Status != 200 {
		t.Fatalf("PUT openToEcosystem: %d %.300s", r.Status, r.Body)
	}
	catalogWaitDocs(t, s, slug, 1)

	// sign is a call token of the agent for the section; a zero issuedAt is now.
	sign := func(t *testing.T, sub string, issuedAt time.Time) string {
		t.Helper()
		return iss.Token(t, fakes.CallTokenClaimsInput{
			Sub: sub, Aud: audience, TTL: 5 * time.Minute, Scope: "mcp:" + slug, NoCnf: true, IssuedAt: issuedAt,
		})
	}
	fresh := func(t *testing.T, sub string) string {
		t.Helper()
		return sign(t, sub, time.Time{})
	}
	call := func(t *testing.T, bearer string) {
		t.Helper()
		res := catalogCallMCP(t, s.MCP(t, bearer), "call_tool", map[string]any{"tool": slug + ".alpha", "arguments": map[string]any{}})
		if res.IsError {
			t.Fatalf("call_tool: %s", catalogText(res))
		}
	}
	// answer is what /mcp says to an initialize with the token: "200", or the status with the code
	// and text of the body.
	const (
		accepted = "200"
		generic  = "401 invalid_token|invalid token"
		expired  = "401 invalid_token|token expired"
	)
	answer := func(t *testing.T, bearer string) string {
		t.Helper()
		r := identityMCPInitialize(t, anon, bearer)
		if r.Status == 200 {
			return accepted
		}
		return strconv.Itoa(r.Status) + " " + errorCode(t, r)
	}
	// check asserts the answer and, for a refusal, the whole challenge.
	check := func(t *testing.T, what, bearer, want string) {
		t.Helper()
		r := identityMCPInitialize(t, anon, bearer)
		if want == accepted {
			if r.Status != 200 {
				t.Fatalf("%s: %d %.300s, want 200", what, r.Status, r.Body)
			}
			return
		}
		description := ""
		if want == expired {
			description = "token expired"
		}
		if got := strconv.Itoa(r.Status) + " " + errorCode(t, r); got != want {
			t.Fatalf("%s: %s, want %s", what, got, want)
		}
		if got, challenge := r.Header.Get("WWW-Authenticate"), mcpChallenge(s, "invalid_token", description); got != challenge {
			t.Fatalf("%s: WWW-Authenticate %q, want %q", what, got, challenge)
		}
	}
	// await waits until /mcp answers the token as wanted, then checks the whole answer.
	await := func(t *testing.T, what, bearer, want string) {
		t.Helper()
		start := time.Now()
		harness.EventuallyWithin(t, what, elWait, func() bool { return answer(t, bearer) == want })
		t.Logf("%s after %s", what, time.Since(start).Round(100*time.Millisecond))
		check(t, what, bearer, want)
	}
	status := func(t *testing.T) elStatus {
		t.Helper()
		return elStatusOf(t, admin.Do(t, "GET", "/api/ecosystem", nil))
	}
	// threshold is a not_before as the registry makes one, floor(now) + 2.
	threshold := func() time.Time { return time.Unix(time.Now().Unix()+2, 0) }

	var link, code string
	linked := t.Run("a link string links the gateway and publishes its sections", func(t *testing.T) {
		if got := status(t); got.State != "" || got.Source != "" {
			t.Fatalf("status before the link: %+v", got)
		}
		check(t, "a call token before the link", fresh(t, agentID), generic)
		link = iss.LinkString()
		_, code, _ = strings.Cut(link, "#")
		r := admin.Do(t, "POST", "/api/ecosystem/link", map[string]string{"link": link})
		got := elStatusOf(t, r)
		if got.Source != "link" || got.State != "linked" || got.Issuer != iss.URL() ||
			got.ResourceID != resourceID || got.ResourceName != "mcp" || !got.Feed.Enabled {
			t.Fatalf("link: %+v", got)
		}
		if strings.Contains(string(r.Body), code) {
			t.Fatal("the answer to the link holds the code")
		}
		jwk := iss.LinkedJWK()
		x, _ := jwk["x"].(string)
		public, err := base64.RawURLEncoding.DecodeString(x)
		if keys := slices.Sorted(maps.Keys(jwk)); err != nil || len(public) != 32 || jwk["kty"] != "OKP" || jwk["crv"] != "Ed25519" || slices.Contains(keys, "d") {
			t.Fatalf("the registry got the key %v", keys)
		}
		want := []map[string]string{{"name": slug, "title": catalogGet(t, admin, slug).Name}}
		harness.EventuallyWithin(t, "the publication of the sections", time.Minute, func() bool {
			got := iss.PublishedSections()
			return len(got) > 0 && slices.EqualFunc(got[len(got)-1], want, maps.Equal[map[string]string, map[string]string])
		})
		if ids := iss.Publishers(); ids[len(ids)-1] != resourceID {
			t.Fatalf("published by the client %s, want the resource %s", ids[len(ids)-1], resourceID)
		}
		// The first poll takes the head of the feed and refuses the tokens issued before it.
		harness.EventuallyWithin(t, "the first poll of the feed", elWait, func() bool { return status(t).Feed.LastSuccessAt != "" })
		// The CLI shows the same link.
		cli := cliOK(t, s, "", "ecosystem", "status")
		var shown elStatus
		if err := json.Unmarshal([]byte(cli.Stdout), &shown); err != nil {
			t.Fatalf("ecosystem status: %v: %v", err, cli)
		}
		if want := status(t); shown.Source != want.Source || shown.State != want.State || shown.Issuer != want.Issuer ||
			shown.ResourceID != want.ResourceID || shown.ResourceName != want.ResourceName || shown.Feed.LastSuccessAt == "" {
			t.Fatalf("ecosystem status: %v, GET /api/ecosystem: %+v", cli, want)
		}
	})
	if !linked {
		t.FailNow()
	}

	// token and other are accepted from the second step on; later steps go on with newer ones.
	var token, other string
	calls := t.Run("an agent's call token calls a tool", func(t *testing.T) {
		harness.EventuallyWithin(t, "a token issued after the first poll", elWait, func() bool {
			token = fresh(t, agentID)
			return answer(t, token) == accepted
		})
		call(t, token)
		other = fresh(t, otherID)
		call(t, other)
	})
	if !calls {
		t.FailNow()
	}

	var suspendedAt time.Time // the not_before of the suspension
	step := t.Run("a suspended agent is refused, and only it", func(t *testing.T) {
		suspendedAt = threshold()
		iss.PushEvent("agent.suspended", agentID, suspendedAt.Unix())
		await(t, "the suspended agent's token is refused", token, generic)
		check(t, "a new token of a suspended agent", sign(t, agentID, suspendedAt), generic)
		check(t, "another agent's token", other, accepted)
	})
	if !step {
		t.FailNow()
	}

	step = t.Run("a resumed agent works with a token issued from the suspension's not_before on", func(t *testing.T) {
		iss.PushEvent("agent.resumed", agentID, 0)
		// The threshold remains: the old token now counts as expired.
		await(t, "the old token of a resumed agent is expired", token, expired)
		check(t, "a token issued a second before not_before", sign(t, agentID, suspendedAt.Add(-time.Second)), expired)
		token = sign(t, agentID, suspendedAt)
		check(t, "a token issued at not_before", token, accepted)
		call(t, token)
	})
	if !step {
		t.FailNow()
	}

	step = t.Run("a change of the resource's access expires every token issued before", func(t *testing.T) {
		notBefore := threshold()
		old := sign(t, agentID, notBefore.Add(-time.Second))
		check(t, "before the event", old, accepted)
		iss.PushEvent("resource.access_changed", "", notBefore.Unix())
		await(t, "a token issued before not_before is expired", old, expired)
		check(t, "another agent's older token", sign(t, otherID, notBefore.Add(-time.Second)), expired)
		token, other = sign(t, agentID, notBefore), sign(t, otherID, notBefore)
		check(t, "a new token", token, accepted)
		check(t, "another agent's new token", other, accepted)
		call(t, token)
	})
	if !step {
		t.FailNow()
	}

	step = t.Run("a registry that refuses the resource shuts out every agent until it takes it again", func(t *testing.T) {
		iss.RefuseResource(true)
		defer iss.RefuseResource(false)
		await(t, "a token is refused while the resource is", token, generic)
		check(t, "another agent's token", other, generic)
		check(t, "a new token", fresh(t, agentID), generic)
		if got := status(t); got.State != "refused" {
			t.Fatalf("status of a refused resource: %+v", got)
		}
		iss.RefuseResource(false)
		await(t, "the token works again", token, accepted)
		check(t, "another agent's token", other, accepted)
		if got := status(t); got.State != "linked" {
			t.Fatalf("status of a restored resource: %+v", got)
		}
	})
	if !step {
		t.FailNow()
	}

	step = t.Run("CALL_TOKEN_* beside the link stop the start", func(t *testing.T) {
		// The swap removes the container, and its log with it.
		if strings.Contains(s.Logs(t), code) {
			t.Fatal("the log holds the link code")
		}
		exit, logs := s.SwapImageExpectingExit(t, harness.DefaultImage(), "", map[string]string{
			"CALL_TOKEN_ISSUER": iss.URL(), "CALL_TOKEN_AUDIENCE": audience,
		})
		const conflict = "CALL_TOKEN_ISSUER is set but the gateway is linked to an agents registry: unset CALL_TOKEN_* or run mcp-registry ecosystem unlink"
		if exit == 0 || !strings.Contains(logs, conflict) {
			t.Fatalf("exit %d, want the refusal to start:\n%s", exit, s.Scrub(logs))
		}
		s.SwapImage(t, harness.DefaultImage(), "")
		// The refused start left the link and the feed's state as they were.
		if got := status(t); got.Source != "link" || got.State != "linked" || got.ResourceID != resourceID {
			t.Fatalf("status after the restart: %+v", got)
		}
		check(t, "a token after the restart", token, accepted)
		check(t, "a token from before the last threshold", sign(t, agentID, suspendedAt), expired)
	})
	if !step {
		t.FailNow()
	}

	t.Run("unlinking tells the registry and refuses every token", func(t *testing.T) {
		if iss.Unlinked() {
			t.Fatal("the registry was told of an unlink before one")
		}
		if got := elStatusOf(t, admin.Do(t, "POST", "/api/ecosystem/unlink", nil)); got.State != "unlinked" {
			t.Fatalf("unlink: %+v", got)
		}
		if !iss.Unlinked() {
			t.Fatal("the registry did not get the DELETE")
		}
		await(t, "a token is refused after the unlink", token, generic)
		check(t, "another agent's token", other, generic)
		check(t, "a new token", fresh(t, agentID), generic)
		if got := status(t); got.State != "unlinked" {
			t.Fatalf("status after the unlink: %+v", got)
		}
		if strings.Contains(s.Logs(t), code) {
			t.Fatal("the log holds the link code")
		}
	})
}
