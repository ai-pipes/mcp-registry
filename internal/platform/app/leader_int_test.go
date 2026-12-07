//go:build integration

package app

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
	"github.com/ai-pipes/mcp-registry/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

func poolOf(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// A single process on an empty database takes the lease before FirstStart runs (so its one-time
// provisioning is the leader's), holds it under the `instance` of its starting record and says so
// on /metrics.
func TestASingleProcessLeadsBeforeFirstStart(t *testing.T) {
	url := pgtest.StartURL(t)
	pool := poolOf(t, url)
	mln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mln.Close() })
	cfg := baseConfig(url, newKey(t))
	cfg.MetricsPort = mln.Addr().(*net.TCPAddr).Port
	holderAtFirstStart := make(chan string, 1)
	in := startInstance(t, cfg, func(o *Options) {
		o.metricsListener = mln
		o.modules = func(Runtime) []Module {
			return []Module{{FirstStart: func(ctx context.Context) {
				var holder string
				_ = pool.QueryRow(ctx, `select holder from platform.leases where name = 'leader' and expires_at > now()`).Scan(&holder)
				holderAtFirstStart <- holder
			}}}
		}
	})
	holder := await(t, holderAtFirstStart, "FirstStart")
	instance, _ := in.logs.find(t, "starting")[0]["instance"].(string)
	if holder == "" || holder != instance {
		t.Fatalf("lease holder at FirstStart %q, starting record's instance %q", holder, instance)
	}
	code, body, _ := get(t, "http://"+mln.Addr().String()+"/metrics")
	if code != http.StatusOK || !strings.Contains(body, `mcp_registry_lease_held{name="leader"} 1`) {
		t.Fatalf("/metrics: %d\n%s", code, body)
	}
	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	// The shutdown gives the lease up, so another replica can take it at once.
	var free bool
	if err := pool.QueryRow(context.Background(), `select expires_at <= now() from platform.leases where name = 'leader'`).Scan(&free); err != nil || !free {
		t.Fatalf("the lease is still held after the shutdown (err %v)", err)
	}
}

// While another replica holds the lease, this one serves (/readyz 200) and delivers the outbox,
// but runs no job, no sweep and no FirstStart; its first lead, when it comes, runs FirstStart once.
func TestANonLeaderRunsNoJobsAndNoSweeps(t *testing.T) {
	url := pgtest.StartURL(t)
	pool := poolOf(t, url)
	if _, err := migrate.Run(context.Background(), pool, migrate.Set{Name: migrate.CoreSet, Files: migrations.FS}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `insert into platform.leases (name, holder, holder_started_at, expires_at)
		values ('leader', 'another-replica', now(), now() + interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	var jobs, sweeps, firstStarts, jobsAtFirstStart atomic.Int32
	delivered := make(chan struct{}, 1)
	in := startInstance(t, baseConfig(url, newKey(t)), func(o *Options) {
		o.leaseTTL, o.leaseRenew, o.leaseTrust = 2*time.Second, 500*time.Millisecond, 1500*time.Millisecond
		o.modules = func(Runtime) []Module {
			return []Module{{
				FirstStart: func(context.Context) {
					jobsAtFirstStart.Store(jobs.Load())
					firstStarts.Add(1)
				},
				Handlers: map[string]outbox.Handler{"stub.x": func(context.Context, map[string]any) error {
					delivered <- struct{}{}
					return nil
				}},
				Sweeps: []outbox.Sweep{{Every: time.Millisecond, Run: func(context.Context) error { sweeps.Add(1); return nil }}},
				Jobs:   []scheduler.Job{{Name: "stub", Every: time.Millisecond, Run: func(context.Context) error { jobs.Add(1); return nil }}},
			}}
		}
	})
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := outbox.Append(context.Background(), tx, []kernel.Event{{Type: "stub.x", Payload: map[string]any{}}}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	await(t, delivered, "the follower's delivery")
	time.Sleep(3 * time.Second)
	if code, _, _ := get(t, in.base+"/readyz"); code != http.StatusOK {
		t.Fatalf("/readyz %d", code)
	}
	if j, s, f := jobs.Load(), sweeps.Load(), firstStarts.Load(); j != 0 || s != 0 || f != 0 {
		t.Fatalf("a follower ran %d jobs, %d sweeps, %d first starts", j, s, f)
	}
	// Once the other replica's lease ends, this one takes it: its first lead runs FirstStart (once
	// per process, before that lead's jobs), then the jobs' at-start runs and the sweeps.
	if _, err := pool.Exec(context.Background(), `update platform.leases set expires_at = now()`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for jobs.Load() == 0 || sweeps.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("after the lease came free: %d jobs, %d sweeps; log:\n%s", jobs.Load(), sweeps.Load(), in.logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if f, j := firstStarts.Load(), jobsAtFirstStart.Load(); f != 1 || j != 0 {
		t.Fatalf("the first lead ran FirstStart %d times (jobs run before it: %d)", f, j)
	}
	// Another replica takes the lease, then lets it lapse: this process leads a second time, and
	// that lead runs the jobs again but not FirstStart.
	if _, err := pool.Exec(context.Background(), `update platform.leases set holder = 'another-replica', expires_at = now() + interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	awaitLog(t, in, "leader: lease lost", 1)
	if _, err := pool.Exec(context.Background(), `update platform.leases set expires_at = now()`); err != nil {
		t.Fatal(err)
	}
	awaitLog(t, in, "leader: lease acquired", 2)
	before := jobs.Load()
	deadline = time.Now().Add(10 * time.Second)
	for jobs.Load() == before {
		if time.Now().After(deadline) {
			t.Fatalf("the second lead ran no job; log:\n%s", in.logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if f := firstStarts.Load(); f != 1 {
		t.Fatalf("FirstStart ran %d times over two leads", f)
	}
	in.stop("SIGTERM")
}

// awaitLog waits up to 10 s for the n-th record msg of in.
func awaitLog(t *testing.T, in *instance, msg string, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for len(in.logs.find(t, msg)) < n {
		if time.Now().After(deadline) {
			t.Fatalf("no %d %q records; log:\n%s", n, msg, in.logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}
