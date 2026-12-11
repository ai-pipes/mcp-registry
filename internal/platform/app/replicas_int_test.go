//go:build integration

package app

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
)

// The lease timings every replica of this file runs with (the leader package's are 15 s / 5 s /
// 10 s): short, so a hand-over is quick.
const (
	replicaTTL   = 2 * time.Second
	replicaRenew = 500 * time.Millisecond
	replicaTrust = 1500 * time.Millisecond
)

func shortLease(o *Options) { leaseOf(replicaTTL, replicaRenew, replicaTrust)(o) }

// The longer lease of the tests that wait 5 s for nothing to happen: a leader stalled for a
// moment (a loaded runner, -race) must not lose the lease within the window.
const (
	steadyTTL   = 6 * time.Second
	steadyRenew = time.Second
	steadyTrust = 4500 * time.Millisecond
)

// leaseOf sets the lease timings.
func leaseOf(ttl, renew, trust time.Duration) func(*Options) {
	return func(o *Options) { o.leaseTTL, o.leaseRenew, o.leaseTrust = ttl, renew, trust }
}

// steadyLease is the longer lease, applied after the short one.
func steadyLease(edit func(*Options)) func(*Options) {
	return func(o *Options) {
		edit(o)
		leaseOf(steadyTTL, steadyRenew, steadyTrust)(o)
	}
}

// replicaConfig is the configuration of a replica with the real modules (no OIDC: sign-in links).
func replicaConfig(url string, key []byte) config.Config {
	cfg := baseConfig(url, key)
	cfg.OIDCLoginGroup, cfg.OIDCAdminGroup = "mcp-users", "mcp-admins" // the defaults of config.Load
	return cfg
}

// realModules runs a replica with the real module list.
func realModules(o *Options) { o.modules = func(rt Runtime) []Module { return modules(rt) } }

// startReplicas launches len(edits) servers on cfg's database at once (each on its own listener,
// with the short lease and its edit) and waits until every one listens.
func startReplicas(t *testing.T, cfg config.Config, edits ...func(*Options)) []*instance {
	t.Helper()
	ins := make([]*instance, len(edits))
	errs := make(chan error, len(edits))
	for i, edit := range edits {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		ins[i] = launch(t, cfg, func(o *Options) {
			o.listener = ln
			shortLease(o)
			if edit != nil {
				edit(o)
			}
		})
		ins[i].base = "http://" + ln.Addr().String()
	}
	for _, in := range ins {
		go func() { errs <- in.waitErr("listening") }()
	}
	for range ins {
		if err := await(t, errs, "a replica to listen"); err != nil {
			t.Fatal(err)
		}
	}
	return ins
}

// startReplica starts one more server on cfg's database with the short lease and waits until it
// listens.
func startReplica(t *testing.T, cfg config.Config, edit func(*Options)) *instance {
	t.Helper()
	return startInstance(t, cfg, func(o *Options) {
		shortLease(o)
		if edit != nil {
			edit(o)
		}
	})
}

// counters counts what one replica's stub module ran.
type counters struct{ jobs, sweeps, firstStarts atomic.Int32 }

// stubModule is a module whose job (every `every`), sweep (every millisecond, with a handler so
// the worker runs) and FirstStart count into c.
func stubModule(c *counters, every time.Duration) func(*Options) {
	return func(o *Options) {
		o.modules = func(Runtime) []Module {
			return []Module{{
				FirstStart: func(context.Context) { c.firstStarts.Add(1) },
				Handlers:   map[string]outbox.Handler{"stub.x": func(context.Context, map[string]any) error { return nil }},
				Sweeps:     []outbox.Sweep{{Every: time.Millisecond, Run: func(context.Context) error { c.sweeps.Add(1); return nil }}},
				Jobs:       []scheduler.Job{{Name: "stub", Every: every, Run: func(context.Context) error { c.jobs.Add(1); return nil }}},
			}}
		}
	}
}

// eventually polls cond every 20 ms until it holds or limit has passed (then it fails with what).
func eventually(t *testing.T, limit time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %v: %s", limit, what)
		}
		time.Sleep(20 * time.Millisecond) //nolint:forbidigo // polling with a deadline
	}
}

// leads reports whether in's last lease record says it leads.
func leads(t *testing.T, in *instance) bool {
	t.Helper()
	lead := false
	for _, m := range in.logs.messages(t) {
		switch m {
		case msgLeaseAcquired:
			lead = true
		case "leader: lease lost", "leader: lease released":
			lead = false
		}
	}
	return lead
}

// mcpPost sends one JSON-RPC body to base's /mcp with the bearer token and the extra headers.
func mcpPost(t *testing.T, base, token, body string, header ...string) (int, []byte, http.Header) {
	t.Helper()
	return call(t, "POST", base+"/mcp", "", body, append([]string{
		"Authorization", "Bearer " + token, "Content-Type", "application/json", "Accept", "application/json, text/event-stream",
	}, header...)...)
}

// createToken provisions a member through the CLI and returns the sk_ token create-token prints
// on its first line.
func createToken(t *testing.T, cfg config.Config) string {
	t.Helper()
	cli(t, cfg, "create-user", "--sub", "agent-owner", "--name", "Agent Owner", "--member")
	token, _, _ := strings.Cut(cli(t, cfg, "create-token", "agent-owner", "--name", "replicas").stdout, "\n")
	if !strings.HasPrefix(token, "sk_") {
		t.Fatal("create-token printed no sk_ token first")
	}
	return token
}

const toolsList = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

// cli runs the real CLI on cfg's database.
func cli(t *testing.T, cfg config.Config, args ...string) cliRun {
	t.Helper()
	var out, errOut bytes.Buffer
	code := RunCLI(context.Background(), CLIOptions{
		Config: cfg, Version: "9.9.9-test", Args: args, Stdin: strings.NewReader(""),
		Stdout: &out, Stderr: &errOut, Env: map[string]string{},
	})
	r := cliRun{code, out.String(), errOut.String()}
	if code != 0 {
		t.Fatalf("%v: %+v", args, r)
	}
	return r
}

// A scheduled job registered in both replicas runs once: only the leader runs its at-start run.
func TestTwoReplicasRunAJobOnce(t *testing.T) {
	cfg := baseConfig(pgtest.StartURL(t), newKey(t))
	var c counters // shared: the job counts in either replica
	started := time.Now()
	startReplicas(t, cfg, steadyLease(stubModule(&c, time.Hour)), steadyLease(stubModule(&c, time.Hour)))
	eventually(t, waitLimit, "the job's at-start run", func() bool { return c.jobs.Load() > 0 })
	time.Sleep(time.Until(started.Add(5 * time.Second))) //nolint:forbidigo // nothing must happen for 5 s
	if n := c.jobs.Load(); n != 1 {
		t.Fatalf("the job ran %d times across two replicas in 5 s, want 1", n)
	}
}

// Two replicas started at once on an empty database without OIDC: one of them leads and its first
// start issues the one sign-in link for local-admin; the other serves without one.
func TestTwoReplicasOnAnEmptyDatabaseIssueOneLink(t *testing.T) {
	url := pgtest.StartURL(t)
	ins := startReplicas(t, replicaConfig(url, newKey(t)), realModules, realModules)
	links := func() int { return len(ins[0].logs.find(t, firstStartMsg)) + len(ins[1].logs.find(t, firstStartMsg)) }
	eventually(t, waitLimit, "the first-start link", func() bool { return links() > 0 })
	for _, in := range ins {
		eventually(t, waitLimit, "/readyz 200 on "+in.base, func() bool {
			code, _, _ := get(t, in.base+"/readyz")
			return code == http.StatusOK
		})
	}
	var leaders, linkers []int
	for i, in := range ins {
		if leads(t, in) {
			leaders = append(leaders, i)
		}
		for _, r := range in.logs.find(t, firstStartMsg) {
			if levelOf(r) != levelWarn || !strings.Contains(r["url"].(string), "#link=") {
				t.Fatalf("link record: %v", r)
			}
			linkers = append(linkers, i)
		}
	}
	if len(linkers) != 1 || len(leaders) != 1 || leaders[0] != linkers[0] {
		t.Fatalf("link records from replicas %v, leaders %v; want one link from the one leader\nA:\n%s\nB:\n%s",
			linkers, leaders, ins[0].logs.String(), ins[1].logs.String())
	}
	if n := queryInt(t, url, `select count(*) from identity.login_links`); n != 1 {
		t.Fatalf("%d live sign-in links, want 1", n)
	}
}

// The failed-token limit is the database's: 15 failures on A and 15 on B from one address lock it,
// the 31st (on either) is 429 with Retry-After: 60, and the lock is audited once.
func TestTwoReplicasShareTheTokenLock(t *testing.T) {
	url := pgtest.StartURL(t)
	cfg := replicaConfig(url, newKey(t))
	cfg.TrustProxy = true // TrustProxyHops 1: the client address is X-Forwarded-For's last entry
	ins := startReplicas(t, cfg, realModules, realModules)
	const ip = "203.0.113.7"
	bad := "sk_" + strings.Repeat("x", 43)
	for _, in := range ins {
		for i := range 15 {
			if code, body, _ := mcpPost(t, in.base, bad, toolsList, "X-Forwarded-For", ip); code != http.StatusUnauthorized {
				t.Fatalf("failure %d on %s: %d %s", i+1, in.base, code, body)
			}
		}
	}
	for _, in := range []*instance{ins[0], ins[1]} {
		code, body, h := mcpPost(t, in.base, bad, toolsList, "X-Forwarded-For", ip)
		if code != http.StatusTooManyRequests || h.Get("Retry-After") != "60" {
			t.Fatalf("past 30 failures, on %s: %d Retry-After %q %s", in.base, code, h.Get("Retry-After"), body)
		}
	}
	if n := queryInt(t, url, `select count(*) from platform.audit_log where action = 'auth.token_ip_locked' and ip = $1::inet`, ip); n != 1 {
		t.Fatalf("%d auth.token_ip_locked records, want 1", n)
	}
	if n := queryInt(t, url, `select count(*) from platform.audit_log where action = 'auth.token_ip_locked'`); n != 1 {
		t.Fatalf("%d auth.token_ip_locked records in all, want 1", n)
	}
}

// The sign-in link and OAuth token-endpoint limits are the database's too: half the failures on A
// and half on B from one address lock it, and the next one is 429 on either replica.
func TestTwoReplicasShareTheLinkAndOAuthTokenLocks(t *testing.T) {
	url := pgtest.StartURL(t)
	cfg := replicaConfig(url, newKey(t))
	cfg.TrustProxy = true // TrustProxyHops 1: the client address is X-Forwarded-For's last entry
	cfg.MCPOAuth = "auto"
	ins := startReplicas(t, cfg, realModules, realModules)
	for _, tc := range []struct {
		name, ip string
		budget   int // failures allowed per window
		fail     func(base, ip string) (int, []byte, http.Header)
	}{
		{"link_login", "203.0.113.21", 10, func(base, ip string) (int, []byte, http.Header) {
			return call(t, "POST", base+"/api/auth/link", "", map[string]string{"code": "ll_bogus"}, "X-Forwarded-For", ip)
		}},
		{"oauth_token", "203.0.113.22", 30, func(base, ip string) (int, []byte, http.Header) {
			return call(t, "POST", base+"/oauth/token", "", "grant_type=authorization_code&client_id=nope&code=oac_bogus",
				"Content-Type", "application/x-www-form-urlencoded", "X-Forwarded-For", ip)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, in := range ins {
				for i := range tc.budget / 2 {
					if code, body, _ := tc.fail(in.base, tc.ip); code == http.StatusTooManyRequests || code < 400 {
						t.Fatalf("failure %d on %s: %d %s", i+1, in.base, code, body)
					}
				}
			}
			for _, in := range ins {
				if code, body, h := tc.fail(in.base, tc.ip); code != http.StatusTooManyRequests || h.Get("Retry-After") == "" {
					t.Fatalf("past %d failures, on %s: %d Retry-After %q %s", tc.budget, in.base, code, h.Get("Retry-After"), body)
				}
			}
		})
	}
}

// A token the CLI created works on either replica.
func TestATokenFromOneReplicaWorksOnTheOther(t *testing.T) {
	cfg := replicaConfig(pgtest.StartURL(t), newKey(t))
	ins := startReplicas(t, cfg, realModules, realModules)
	token := createToken(t, cfg)
	for _, in := range []*instance{ins[1], ins[0]} {
		if code, body, _ := mcpPost(t, in.base, token, toolsList); code != http.StatusOK || !strings.Contains(string(body), `"search_tools"`) {
			t.Fatalf("tools/list on %s: %d %s", in.base, code, body)
		}
	}
}

// When one replica stops, the other keeps serving: /readyz and /mcp.
func TestAReplicaStoppingLeavesTheOtherServing(t *testing.T) {
	cfg := replicaConfig(pgtest.StartURL(t), newKey(t))
	ins := startReplicas(t, cfg, realModules, realModules)
	token := createToken(t, cfg)
	if code := ins[0].stop("SIGTERM"); code != 0 {
		t.Fatalf("A exited %d; log:\n%s", code, ins[0].logs.String())
	}
	if code, body, _ := get(t, ins[1].base+"/readyz"); code != http.StatusOK {
		t.Fatalf("B /readyz: %d %s", code, body)
	}
	if code, body, _ := mcpPost(t, ins[1].base, token, toolsList); code != http.StatusOK || !strings.Contains(string(body), `"search_tools"`) {
		t.Fatalf("B tools/list: %d %s", code, body)
	}
}

// A replica that joins while another leads runs no job, no sweep and no first start.
func TestAJoiningReplicaRunsNothing(t *testing.T) {
	cfg := baseConfig(pgtest.StartURL(t), newKey(t))
	var a, b counters
	ina := startReplica(t, cfg, steadyLease(stubModule(&a, time.Millisecond)))
	ina.waitFor(msgLeaseAcquired)
	inb := startReplica(t, cfg, steadyLease(stubModule(&b, time.Millisecond)))
	time.Sleep(5 * time.Second) //nolint:forbidigo // nothing must happen on B for 5 s
	if j, s, f := b.jobs.Load(), b.sweeps.Load(), b.firstStarts.Load(); j != 0 || s != 0 || f != 0 {
		t.Fatalf("the joining replica ran %d jobs, %d sweeps, %d first starts; log:\n%s", j, s, f, inb.logs.String())
	}
	if j, s, f := a.jobs.Load(), a.sweeps.Load(), a.firstStarts.Load(); j == 0 || s == 0 || f != 1 {
		t.Fatalf("the leader ran %d jobs, %d sweeps, %d first starts", j, s, f)
	}
	if leads(t, inb) {
		t.Fatalf("the joining replica leads; log:\n%s", inb.logs.String())
	}
}

// A leader that stops gives the lease up: the other replica leads within its renewal period
// (plus 1 s) and runs the jobs' at-start runs.
func TestReplicaStoppingLeaderHandsOver(t *testing.T) {
	cfg := baseConfig(pgtest.StartURL(t), newKey(t))
	var a, b counters
	ina := startReplica(t, cfg, stubModule(&a, time.Hour))
	ina.waitFor(msgLeaseAcquired)
	inb := startReplica(t, cfg, stubModule(&b, time.Hour))
	if code := ina.stop("SIGTERM"); code != 0 {
		t.Fatalf("A exited %d; log:\n%s", code, ina.logs.String())
	}
	if len(ina.logs.find(t, "leader: lease released")) != 1 {
		t.Fatalf("A did not release the lease; log:\n%s", ina.logs.String())
	}
	stopped := time.Now()
	eventually(t, replicaRenew+time.Second, "B leads and runs the job's at-start run", func() bool {
		return leads(t, inb) && b.jobs.Load() == 1
	})
	t.Logf("B ran the at-start job %v after A stopped", time.Since(stopped))
	if f := b.firstStarts.Load(); f != 1 {
		t.Fatalf("B's first lead ran FirstStart %d times", f)
	}
}

// A leader that dies (it stops renewing and never releases) is replaced only after its lease's
// expires_at, and then within a renewal period.
func TestReplicaKilledLeaderIsReplacedAfterTheTTL(t *testing.T) {
	url := pgtest.StartURL(t)
	pool := poolOf(t, url)
	cfg := baseConfig(url, newKey(t))
	var a, b counters
	ina := startReplica(t, cfg, func(o *Options) {
		stubModule(&a, time.Hour)(o)
		o.keepLease = true
	})
	ina.waitFor(msgLeaseAcquired)
	inb := startReplica(t, cfg, stubModule(&b, time.Hour))
	if code := ina.stop("SIGTERM"); code != 0 {
		t.Fatalf("A exited %d; log:\n%s", code, ina.logs.String())
	}
	stopped := time.Now()
	starting := ina.logs.find(t, "starting")
	if len(starting) != 1 {
		t.Fatalf("%d starting records of A", len(starting))
	}
	instanceA, _ := starting[0]["instance"].(string)
	var holder string
	var expires time.Time
	var standing bool
	if err := pool.QueryRow(context.Background(), `select holder, expires_at, expires_at > now() from platform.leases where name = 'leader'`).
		Scan(&holder, &expires, &standing); err != nil {
		t.Fatal(err)
	}
	// A killed process never gives the lease up.
	if n := len(ina.logs.find(t, "leader: lease released")); n != 0 {
		t.Fatalf("A released the lease; log:\n%s", ina.logs.String())
	}
	// A's last renewal left the lease about TTL - Renew; a slow shutdown (a loaded runner) may
	// outlast it, and then B may already hold it.
	switch {
	case holder == instanceA && !standing:
		t.Logf("A's lease lapsed during its shutdown; nothing to check before expires_at")
	case holder == instanceA:
	case leads(t, inb):
		t.Logf("B took the lease that lapsed during A's shutdown")
	default:
		t.Fatalf("after A died the lease is held by %q (A is %q), standing %v", holder, instanceA, standing)
	}
	// Until expires_at (on the database's clock) B must not lead: the job counter is read before
	// the clock, so a run seen while the lease still stood was a run before it lapsed.
	for holder == instanceA {
		ran := b.jobs.Load() > 0 || leads(t, inb)
		var before bool
		if err := pool.QueryRow(context.Background(), `select now() < $1`, expires).Scan(&before); err != nil {
			t.Fatal(err)
		}
		if !before {
			break
		}
		if ran {
			t.Fatalf("B led before A's lease expired; log:\n%s", inb.logs.String())
		}
		time.Sleep(20 * time.Millisecond) //nolint:forbidigo // polling the database's clock
	}
	eventually(t, time.Until(stopped.Add(replicaTTL+replicaRenew+time.Second)), "B leads after the lease lapsed", func() bool {
		return leads(t, inb) && b.jobs.Load() == 1
	})
	t.Logf("B ran the at-start job %v after A died", time.Since(stopped))
}

// slowBeforeServing adds a module whose BeforeServing takes d (the embedding model loading) and
// whose job counts into jobs and keeps the time of its first run in firstJob.
func slowBeforeServing(d time.Duration, jobs *atomic.Int32, firstJob *atomic.Int64) Module {
	return Module{
		BeforeServing: func(ctx context.Context) {
			select {
			case <-time.After(d):
			case <-ctx.Done():
			}
		},
		Jobs: []scheduler.Job{{Name: "slow-start", Every: time.Hour, Run: func(context.Context) error {
			if jobs.Add(1) == 1 {
				firstJob.Store(time.Now().UnixMilli())
			}
			return nil
		}}},
	}
}

// assertJobsAfterListening fails when in's first job ran before its `listening` record.
func assertJobsAfterListening(t *testing.T, in *instance, firstJob *atomic.Int64) {
	t.Helper()
	recs := in.logs.find(t, "listening")
	if len(recs) != 1 {
		t.Fatalf("%d listening records", len(recs))
	}
	if at, _ := recs[0]["time"].(float64); float64(firstJob.Load()) < at {
		t.Fatalf("the first job ran at %d, before the listener opened at %.0f", firstJob.Load(), at)
	}
}

// A replica whose preparation before serving outlasts the lease's TTL keeps renewing meanwhile:
// it never logs a lost lead, still holds the lease once it listens, and starts its jobs only then.
func TestASlowPreparationKeepsTheLease(t *testing.T) {
	url := pgtest.StartURL(t)
	pool := poolOf(t, url)
	cfg := baseConfig(url, newKey(t))
	var jobs atomic.Int32
	var firstJob atomic.Int64
	in := startReplica(t, cfg, func(o *Options) {
		o.modules = func(Runtime) []Module {
			return []Module{slowBeforeServing(replicaTTL+time.Second, &jobs, &firstJob)}
		}
	})
	eventually(t, waitLimit, "the job's at-start run", func() bool { return jobs.Load() > 0 })
	assertJobsAfterListening(t, in, &firstJob)
	if recs := in.logs.find(t, "leader: lease lost"); len(recs) != 0 {
		t.Fatalf("the lease was lost while the replica prepared: %v; log:\n%s", recs, in.logs.String())
	}
	instance, _ := in.logs.find(t, "starting")[0]["instance"].(string)
	var holder string
	if err := pool.QueryRow(context.Background(), `select holder from platform.leases where name = 'leader' and expires_at > now()`).Scan(&holder); err != nil || holder != instance {
		t.Fatalf("lease holder %q (err %v), this replica %q", holder, err, instance)
	}
	if !leads(t, in) || len(in.logs.find(t, msgLeaseAcquired)) != 1 {
		t.Fatalf("want one lead taken and kept; log:\n%s", in.logs.String())
	}
}

// Two replicas on an empty database: A takes the lease and logs the link, then prepares for longer
// than the TTL; B starts meanwhile. A keeps the lease, so B runs no first start and the one link
// stays the only one.
func TestASlowLeaderKeepsTheOneLink(t *testing.T) {
	url := pgtest.StartURL(t)
	cfg := replicaConfig(url, newKey(t))
	slow := 2*replicaTTL + time.Second
	var aJobs, bJobs atomic.Int32
	var aFirst, bFirst atomic.Int64
	withSlow := func(jobs *atomic.Int32, first *atomic.Int64) func(*Options) {
		return func(o *Options) {
			o.modules = func(rt Runtime) []Module {
				return append(modules(rt), slowBeforeServing(slow, jobs, first))
			}
		}
	}
	lnA, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lnA.Close() })
	ina := launch(t, cfg, func(o *Options) {
		o.listener = lnA
		shortLease(o)
		withSlow(&aJobs, &aFirst)(o)
	})
	ina.waitFor(firstStartMsg)
	time.Sleep(replicaTTL + replicaRenew) //nolint:forbidigo // A is still preparing, past its TTL
	inb := startReplica(t, cfg, withSlow(&bJobs, &bFirst))
	ina.waitFor("listening")
	eventually(t, waitLimit, "A's at-start job", func() bool { return aJobs.Load() > 0 })
	links := len(ina.logs.find(t, firstStartMsg)) + len(inb.logs.find(t, firstStartMsg))
	if links != 1 || bJobs.Load() != 0 || leads(t, inb) {
		t.Fatalf("%d link records, B ran %d jobs, B leads %v; want one link, from A, which kept the lease\nA:\n%s\nB:\n%s",
			links, bJobs.Load(), leads(t, inb), ina.logs.String(), inb.logs.String())
	}
	if n := queryInt(t, url, `select count(*) from identity.login_links`); n != 1 {
		t.Fatalf("%d live sign-in links, want 1", n)
	}
	assertJobsAfterListening(t, ina, &aFirst)
}
