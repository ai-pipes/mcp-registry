package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// gatedBlobs counts the reads and, with a gate, holds each until the gate opens or its context ends.
type gatedBlobs struct {
	app.BlobStore
	gate            chan struct{}
	boom            bool
	reads, now, max atomic.Int32
	stopped         atomic.Int32 // reads that ended with their context
}

func (b *gatedBlobs) Get(ctx context.Context, hash string) ([]byte, error) {
	b.reads.Add(1)
	if n := b.now.Add(1); n > b.max.Load() {
		b.max.Store(n) // the readers start one by one under synctest.Wait, or the cap holds them
	}
	defer b.now.Add(-1)
	if b.boom {
		panic("boom")
	}
	if b.gate != nil {
		select {
		case <-b.gate:
		case <-ctx.Done():
			b.stopped.Add(1)
			return nil, ctx.Err()
		}
	}
	return b.BlobStore.Get(ctx, hash)
}

// checkedEnv has the published skill alpha with n versions, none of them checked yet, and its
// blobs counted.
func checkedEnv(t *testing.T, n int) (*env, *gatedBlobs) {
	t.Helper()
	e := newEnv()
	e.addSkill(t, "alpha", e.addFolder(t, "general", nil))
	for base := 1; base < n; base++ {
		if _, err := submit(e, author, "alpha", fmt.Sprintf("%s %d", bad, base), base); err != nil {
			t.Fatal(err)
		}
	}
	e.deps.Checks = app.NewCheckRuns()
	b := &gatedBlobs{BlobStore: e.deps.Blobs}
	e.deps.Blobs = b
	return e, b
}

func askVersion(ctx context.Context, e *env, version int) (domain.CheckReport, error) {
	return app.CheckVersion(ctx, e.deps, app.ChecksQuery{Principal: member, Kind: domain.KindSkill, Slug: "alpha", Version: version})
}

func TestAVersionIsCheckedOnce(t *testing.T) {
	ctx := context.Background()
	e, b := checkedEnv(t, 2)
	for range 3 {
		r, err := askVersion(ctx, e, 2)
		if err != nil || r.High != 1 || len(r.Findings) != 1 || r.Findings[0].Path != "SKILL.md" {
			t.Fatalf("%+v %v", r, err)
		}
		r.Findings[0].Path = "changed by the caller"
		r.Findings = r.Findings[:0]
	}
	if got := b.reads.Load(); got != 1 {
		t.Errorf("%d reads, want 1", got)
	}
	// a submission is remembered too, and the same content in another version is the same report
	if _, err := submit(e, author, "alpha", "other", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := app.RestoreVersion(ctx, e.deps, app.RestoreVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", Version: 2, BaseVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{3, 4} {
		if _, err := askVersion(ctx, e, version); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.reads.Load(); got != 1 {
		t.Errorf("%d reads after a submission and a restore, want 1", got)
	}
}

// TestARememberedReportIsNoWayAroundPermissions: the report of a hidden or pending version is
// remembered for those who may see it, and nobody else gets it.
func TestARememberedReportIsNoWayAroundPermissions(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	e.addSkill(t, "alpha", e.addFolder(t, "general", reviewPolicy()))
	e.addSkill(t, "secret", e.addFolder(t, "hidden", hiddenPolicy()))
	if _, err := submit(e, author, "alpha", bad, 1); err != nil {
		t.Fatal(err)
	}
	for _, q := range []app.ChecksQuery{{Slug: "alpha", Pending: true}, {Slug: "secret", Version: 1}, {Slug: "secret"}} {
		q.Kind = domain.KindSkill
		for range 2 {
			q.Principal = admin
			if _, err := app.CheckVersion(ctx, e.deps, q); err != nil {
				t.Fatalf("%+v: %v", q, err)
			}
			q.Principal = member
			if r, err := app.CheckVersion(ctx, e.deps, q); err == nil || code(t, err) != domain.CodeNotFound || len(r.Findings) != 0 {
				t.Errorf("%+v: %+v %v", q, r, err)
			}
		}
	}
}

type answer struct {
	report domain.CheckReport
	err    error
}

func TestConcurrentChecksOfOneVersionShareARun(t *testing.T) {
	e, b := checkedEnv(t, 2)
	synctest.Test(t, func(t *testing.T) {
		e.deps.Checks, b.gate = app.NewCheckRuns(), make(chan struct{}) // channels of this bubble
		first, leave := context.WithCancel(context.Background())
		gone := make(chan answer, 1)
		go func() { r, err := askVersion(first, e, 2); gone <- answer{r, err} }()
		synctest.Wait()
		answers := make(chan answer, 4)
		for range cap(answers) {
			go func() { r, err := askVersion(context.Background(), e, 2); answers <- answer{r, err} }()
		}
		synctest.Wait()
		leave() // the one who started the run goes; the others still get its report
		if a := <-gone; !errors.Is(a.err, context.Canceled) {
			t.Errorf("the caller who left: %+v", a)
		}
		close(b.gate)
		for range cap(answers) {
			if a := <-answers; a.err != nil || a.report.High != 1 {
				t.Errorf("%+v", a)
			}
		}
	})
	if b.reads.Load() != 1 || b.stopped.Load() != 0 {
		t.Errorf("%d reads, %d stopped; want 1 and 0", b.reads.Load(), b.stopped.Load())
	}
}

func TestFewVersionsAreCheckedAtATime(t *testing.T) {
	e, b := checkedEnv(t, 6)
	writer, _ := checkedEnv(t, 1) // a store of its own: the fakes are not for concurrent use
	synctest.Test(t, func(t *testing.T) {
		e.deps.Checks, b.gate = app.NewCheckRuns(), make(chan struct{}) // channels of this bubble
		writer.deps.Checks = e.deps.Checks
		answers := make(chan answer, 5)
		for i := range cap(answers) {
			go func() { r, err := askVersion(context.Background(), e, i+1); answers <- answer{r, err} }()
			synctest.Wait()
		}
		if got := b.now.Load(); got != 2 {
			t.Errorf("%d checks at a time, want 2", got)
		}
		// who waits for a slot can leave, and a write waits like a read
		ctx, leave := context.WithCancel(context.Background())
		waiting, written := make(chan answer, 1), make(chan error, 1)
		go func() { r, err := askVersion(ctx, e, 6); waiting <- answer{r, err} }()
		go func() { _, err := submit(writer, author, "alpha", "new", 1); written <- err }()
		synctest.Wait()
		leave()
		if a := <-waiting; !errors.Is(a.err, context.Canceled) {
			t.Errorf("the caller who left: %+v", a)
		}
		select {
		case err := <-written:
			t.Errorf("a submission did not wait for a slot: %v", err)
		default:
		}
		close(b.gate)
		for range cap(answers) {
			if a := <-answers; a.err != nil {
				t.Error(a.err)
			}
		}
		if err := <-written; err != nil {
			t.Error(err)
		}
	})
	if b.reads.Load() != 5 || b.max.Load() != 2 {
		t.Errorf("%d reads, at most %d at a time; want 5 and 2", b.reads.Load(), b.max.Load())
	}
}

func TestACheckNobodyWaitsForStops(t *testing.T) {
	e, b := checkedEnv(t, 2)
	synctest.Test(t, func(t *testing.T) {
		e.deps.Checks, b.gate = app.NewCheckRuns(), make(chan struct{}) // channels of this bubble
		ctx, leave := context.WithCancel(context.Background())
		gone := make(chan error, 1)
		go func() { _, err := askVersion(ctx, e, 2); gone <- err }()
		synctest.Wait()
		leave()
		if err := <-gone; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
		synctest.Wait()
		if b.stopped.Load() != 1 {
			t.Error("the check goes on")
		}
		if _, err := askVersion(ctx, e, 2); !errors.Is(err, context.Canceled) {
			t.Errorf("a caller who is already gone: %v", err)
		}
		close(b.gate)
		if r, err := askVersion(context.Background(), e, 2); err != nil || r.High != 1 {
			t.Errorf("asked again: %+v %v", r, err)
		}
	})
}

// TestAFailedCheckIsNotRemembered: a panic in the checks is an error of the request, and neither it
// nor its slot stays.
func TestAFailedCheckIsNotRemembered(t *testing.T) {
	e, b := checkedEnv(t, 2)
	b.boom = true
	for range 3 {
		if _, err := askVersion(context.Background(), e, 2); err == nil || !strings.Contains(err.Error(), "panicked") {
			t.Fatalf("got %v", err)
		}
	}
	b.boom = false
	if r, err := askVersion(context.Background(), e, 2); err != nil || r.High != 1 {
		t.Errorf("%+v %v", r, err)
	}
}

func TestTheLeastRecentlyUsedReportIsDropped(t *testing.T) {
	const limit = 256
	e, b := checkedEnv(t, limit+1)
	ask := func(version int, reads int32) {
		t.Helper()
		before := b.reads.Load()
		if _, err := askVersion(context.Background(), e, version); err != nil {
			t.Fatal(err)
		}
		if got := b.reads.Load() - before; got != reads {
			t.Errorf("version %d: %d reads, want %d", version, got, reads)
		}
	}
	for version := 1; version <= limit; version++ {
		ask(version, 1)
	}
	ask(1, 0) // used again, so version 2 is the oldest
	ask(limit+1, 1)
	ask(1, 0)
	ask(2, 1)
}
