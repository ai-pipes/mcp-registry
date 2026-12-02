//go:build integration

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
)

// probe is one request made while the renewals hang, with how long it took (status 0: no answer
// within the client's timeout).
type probe struct {
	name    string
	status  int
	elapsed time.Duration
}

func probeOnce(name string, req *http.Request) probe {
	c := &http.Client{Timeout: 15 * time.Second}
	start := time.Now()
	res, err := c.Do(req)
	p := probe{name: name, elapsed: time.Since(start)}
	if err == nil {
		p.status = res.StatusCode
		_ = res.Body.Close()
	}
	return p
}

// More token renewals than the pool has connections, against a provider that never answers, leave
// the rest of the server usable: a renewal holds no pooled connection while it waits on the
// provider (it takes the row lock only to decide and, once answered, to write).
func TestRefreshUnderHungProviderKeepsThePoolUsable(t *testing.T) {
	const renewals = 20
	if db.PoolMaxConns >= renewals {
		t.Fatalf("the pool (%d) must be smaller than the renewals (%d) for this test to mean anything", db.PoolMaxConns, renewals)
	}
	g := newGwEnv(t)
	alice := g.admin("alice")
	prov, up := g.provider("hung"), newMCPFake(t, "echo")
	serve(up, "RESULT-MARKER-hung")
	prov.set(func(p *oauthProvider) { p.expiresIn = 3600 })
	g.oauthReady(alice, "hung", prov, up, 0)

	// Twenty people with tokens inside the 60 s refresh margin: each call wants a renewal of its
	// own (one per person, so the single flight joins none of them).
	prov.set(func(p *oauthProvider) { p.expiresIn = 30 })
	tokens := make([]string, renewals)
	for i := range tokens {
		sub := fmt.Sprintf("member-%02d", i)
		g.connect(g.member(sub), "hung", prov)
		tokens[i] = g.token(sub, domain.RoleMember)
	}
	// A sign-in link issued before the stall, redeemed as one of the probes.
	g.rs.person("prober", idapp.RoleMember)
	link, err := idapp.IssueLoginLink(context.Background(), g.rs.deps, idapp.IssueLoginLinkInput{Sub: "prober"})
	if err != nil {
		t.Fatal(err)
	}

	hold := make(chan struct{})
	prov.set(func(p *oauthProvider) { p.hold = hold; p.expiresIn = 3600 })
	released := false
	release := func() {
		if !released {
			released = true
			prov.set(func(p *oauthProvider) { p.hold = nil })
			close(hold)
		}
	}
	defer release()
	before := prov.count("/token", "refresh_token")

	// The calls run on their own goroutines: they record what they got and the test goroutine
	// judges it after the release (no t.Fatal off the test goroutine).
	type callResult struct {
		status int
		raw    []byte
		err    error
	}
	results := make([]callResult, renewals)
	var calls sync.WaitGroup
	for i, tok := range tokens {
		calls.Add(1)
		go func() {
			defer calls.Done()
			results[i].status, results[i].raw, results[i].err = rawCallTool(g.rs.base, tok, "hung.echo", `{}`)
		}()
	}
	// Every renewal reaches the provider: none of them waits for a pooled connection.
	// (Not fatal: the probes below still measure what the stall does.)
	for deadline := time.Now().Add(5 * time.Second); prov.count("/token", "refresh_token")-before < renewals; {
		if time.Now().After(deadline) {
			t.Errorf("only %d of %d renewals reached the provider", prov.count("/token", "refresh_token")-before, renewals)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// While all of them wait on the provider: twenty catalog reads and one link sign-in.
	probes := make([]probe, renewals+1)
	var wg sync.WaitGroup
	for i := range renewals {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest("GET", g.rs.base+"/api/catalog", nil)
			req.AddCookie(&http.Cookie{Name: "mcp_session", Value: alice.cookie}) //nolint:gosec // G124: a request cookie of a test client
			probes[i] = probeOnce("GET /api/catalog", req)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		body, _ := json.Marshal(map[string]string{"code": link.Code.Reveal()})
		req, _ := http.NewRequest("POST", g.rs.base+"/api/auth/link", bytes.NewReader(body))
		req.Header.Set("Origin", publicOrigin)
		req.Header.Set("Content-Type", "application/json")
		probes[renewals] = probeOnce("POST /api/auth/link", req)
	}()
	wg.Wait()
	still := prov.count("/token", "refresh_token") - before
	release()
	calls.Wait()

	var slowest time.Duration
	for _, p := range probes {
		slowest = max(slowest, p.elapsed)
		want := 200
		if p.name == "POST /api/auth/link" {
			want = 204
		}
		if p.status != want || p.elapsed >= time.Second {
			t.Errorf("%s: status %d after %v, want %d within 1 s", p.name, p.status, p.elapsed.Round(time.Millisecond), want)
		}
	}
	t.Logf("pool %d, %d renewals held at the provider (%d requests), %d probes, slowest %v", db.PoolMaxConns, renewals, still, len(probes), slowest.Round(time.Millisecond))

	// Released, every renewal is answered and every call reaches the upstream with its new token.
	for i, r := range results {
		if r.err != nil {
			t.Errorf("call %d: %v", i, r.err)
			continue
		}
		if got := parseAgentReply(t, r.status, r.raw); got.Status != 200 || got.IsError || got.Text != "RESULT-MARKER-hung" {
			t.Errorf("call %d: %+v", i, got)
		}
	}
}

// rawCallTool sends one `tools/call` of call_tool over /mcp and returns the status and the body; it
// never touches a *testing.T, so it can run off the test goroutine.
func rawCallTool(base, tok, ref, args string) (int, []byte, error) {
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"tool":%q,"arguments":%s}}}`, ref, args)
	req, err := http.NewRequest("POST", base+"/mcp", strings.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	return res.StatusCode, raw, err
}
