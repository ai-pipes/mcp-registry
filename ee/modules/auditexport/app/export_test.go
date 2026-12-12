// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
)

// fakeSender records the batches it was given; err fails every send.
type fakeSender struct {
	name    string
	batches [][][]byte
	err     error
}

func (s *fakeSender) Name() string { return s.name }

func (s *fakeSender) Send(_ context.Context, batch [][]byte) error {
	if s.err != nil {
		return s.err
	}
	s.batches = append(s.batches, batch)
	return nil
}

func (s *fakeSender) seqs() []string {
	var out []string
	for _, b := range s.batches {
		for _, r := range b {
			_, rest, _ := strings.Cut(string(r), `"seq":`)
			n, _, _ := strings.Cut(rest, ",")
			out = append(out, n)
		}
	}
	return out
}

// exportDeps are deps over f with a moving clock, a log and an audit log of their own.
func exportDeps(f *fakeLog, clock *movingClock, logs *bytes.Buffer) (Deps, *fakeAudit) {
	d := depsOver(f, true, "fp")
	a := &fakeAudit{}
	d.Clock, d.Sinks, d.Audit, d.Streaks = clock, f, a, NewSinkStreaks()
	d.Logger = slog.New(slog.NewTextHandler(logs, nil))
	return d, a
}

type movingClock struct{ t time.Time }

func (c *movingClock) Now() time.Time { return c.t }

func sealed(t *testing.T, d Deps, f *fakeLog, ids ...int64) {
	t.Helper()
	f.add(ids...)
	if _, err := SealPass(context.Background(), d); err != nil {
		t.Fatal(err)
	}
}

func TestDeliverStartsAtTheHeadAndAdvancesOnSuccess(t *testing.T) {
	ctx := context.Background()
	f := &fakeLog{}
	clock := &movingClock{t: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}
	d, _ := exportDeps(f, clock, &bytes.Buffer{})
	sealed(t, d, f, 1, 2)
	s := &fakeSender{name: "stdout"}
	// Configured now: it starts at the head (seq 2), so only new records go.
	if n, err := DeliverPass(ctx, d, s); err != nil || n != 0 || f.sinks["stdout"].position != 2 {
		t.Fatalf("%d %v %+v", n, err, f.sinks["stdout"])
	}
	sealed(t, d, f, 3, 4)
	f.remove(3)
	if n, err := DeliverPass(ctx, d, s); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	if got := s.seqs(); !slices.Equal(got, []string{"3", "4"}) {
		t.Fatalf("%v", got)
	}
	if !strings.Contains(string(s.batches[0][0]), `"pruned":true`) || !strings.Contains(string(s.batches[0][1]), `"action":"x"`) {
		t.Fatalf("%s", s.batches[0])
	}
	st := f.sinks["stdout"]
	if st.position != 4 || !st.lastSuccess.Equal(clock.t) {
		t.Fatalf("%+v", st)
	}
	// Nothing new: nothing sent.
	if n, err := DeliverPass(ctx, d, s); err != nil || n != 0 || len(s.batches) != 1 {
		t.Fatalf("%d %v", n, err)
	}
}

func TestDeliverFromStartSendsFromTheAnchor(t *testing.T) {
	ctx := context.Background()
	f := &fakeLog{}
	d, _ := exportDeps(f, &movingClock{t: time.Now()}, &bytes.Buffer{})
	d.ExportFromStart = true
	ids := make([]int64, 0, 250)
	for i := int64(1); i <= 250; i++ {
		ids = append(ids, i)
	}
	sealed(t, d, f, ids...)
	f.anchor = &domain.Sealed{Seq: 20}
	s := &fakeSender{name: "stdout"}
	total := 0
	for {
		n, err := DeliverPass(ctx, d, s)
		if err != nil {
			t.Fatal(err)
		}
		if n > ExportBatch {
			t.Fatalf("a batch of %d", n)
		}
		if n == 0 {
			break
		}
		total += n
	}
	if got := s.seqs(); total != 230 || got[0] != "21" || got[len(got)-1] != "250" || len(s.batches) != 3 {
		t.Fatalf("%d %d %v", total, len(s.batches), got[:1])
	}
	// Deliver runs the passes of one job run.
	f2 := &fakeLog{}
	d2, _ := exportDeps(f2, &movingClock{t: time.Now()}, &bytes.Buffer{})
	d2.ExportFromStart = true
	sealed(t, d2, f2, ids...)
	s2 := &fakeSender{name: "stdout"}
	if n, err := Deliver(ctx, d2, s2); err != nil || n != 250 {
		t.Fatalf("%d %v", n, err)
	}
}

// steppingClock moves by step on every reading.
type steppingClock struct {
	t    time.Time
	step time.Duration
}

func (c *steppingClock) Now() time.Time {
	c.t = c.t.Add(c.step)
	return c.t
}

func TestDeliverRunsUntilLevelWithinItsBudget(t *testing.T) {
	ctx := context.Background()
	ids := make([]int64, 0, 3000)
	for i := int64(1); i <= 3000; i++ {
		ids = append(ids, i)
	}
	sealAll := func(d Deps, f *fakeLog, ids []int64) { // a pass seals at most SealBatch
		for i := 0; i < len(ids); i += SealBatch {
			sealed(t, d, f, ids[i:i+SealBatch]...)
		}
	}
	// A clock that does not move: past the 20 passes of earlier releases, until level.
	f := &fakeLog{}
	d, _ := exportDeps(f, &movingClock{t: time.Now()}, &bytes.Buffer{})
	d.ExportFromStart = true
	sealAll(d, f, ids)
	if n, err := Deliver(ctx, d, &fakeSender{name: "stdout"}); err != nil || n != 3000 {
		t.Fatalf("%d %v", n, err)
	}
	// A clock that moves 200 ms a reading: the run ends once ExportRunBudget has passed.
	f2 := &fakeLog{}
	d2, _ := exportDeps(f2, &movingClock{t: time.Now()}, &bytes.Buffer{})
	d2.ExportFromStart = true
	sealAll(d2, f2, ids[:SealBatch])
	d2.Clock = &steppingClock{t: time.Now(), step: 200 * time.Millisecond}
	s := &fakeSender{name: "stdout"}
	n, err := Deliver(ctx, d2, s)
	if err != nil || n == 0 || n >= SealBatch || n%ExportBatch != 0 {
		t.Fatalf("%d %v", n, err)
	}
	// One pass reads the clock twice (DeliverPass, then Deliver): 200 ms x 2 per pass, so the
	// 1.5 s budget allows 4 passes.
	if len(s.batches) != 4 {
		t.Fatalf("%d batches", len(s.batches))
	}
}

func TestDeliverNeverPassesTheHead(t *testing.T) {
	ctx := context.Background()
	f := &fakeLog{}
	d, _ := exportDeps(f, &movingClock{t: time.Now()}, &bytes.Buffer{})
	d.ExportFromStart = true
	sealed(t, d, f, 1, 2, 3)
	f.head.Seq = 2 // a chain row above the state's head (written, not committed as the head)
	s := &fakeSender{name: "stdout"}
	if n, err := DeliverPass(ctx, d, s); err != nil || n != 2 || f.sinks["stdout"].position != 2 {
		t.Fatalf("%d %v", n, err)
	}
}

func TestAFailingStreakIsRecordedOnce(t *testing.T) {
	ctx := context.Background()
	f := &fakeLog{}
	clock := &movingClock{t: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}
	var logs bytes.Buffer
	d, a := exportDeps(f, clock, &logs)
	d.ExportFromStart = true
	sealed(t, d, f, 1, 2)
	s := &fakeSender{name: "webhook", err: SendError{Reason: "http_500"}}
	for i := range 5 {
		if n, err := DeliverPass(ctx, d, s); err != nil || n != 0 {
			t.Fatalf("pass %d: %d %v", i, n, err)
		}
		clock.t = clock.t.Add(10 * time.Minute) // past any back-off
	}
	st := f.sinks["webhook"]
	if st.position != 0 || st.lastError != "http_500" || st.failingSince == nil || !st.failingSince.Equal(time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v", st)
	}
	if len(a.entries) != 1 || a.entries[0].Action != ActionSinkFailing ||
		a.entries[0].Meta["sink"] != "webhook" || a.entries[0].Meta["reason"] != "http_500" {
		t.Fatalf("%+v", a.entries)
	}
	if strings.Count(logs.String(), "level=WARN") != 1 || !strings.Contains(logs.String(), `msg="audit export: webhook failing" reason=http_500`) {
		t.Fatalf("%s", logs.String())
	}
	// Recovery: one record, one info, the position advances, the failure is cleared.
	logs.Reset()
	s.err = nil
	if n, err := DeliverPass(ctx, d, s); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	st = f.sinks["webhook"]
	if st.position != 2 || st.failingSince != nil || st.lastError != "" {
		t.Fatalf("%+v", st)
	}
	if len(a.entries) != 2 || a.entries[1].Action != ActionSinkRecovered || a.entries[1].Meta["sink"] != "webhook" {
		t.Fatalf("%+v", a.entries)
	}
	if !strings.Contains(logs.String(), `level=INFO msg="audit export: webhook recovered"`) || strings.Count(logs.String(), "\n") != 1 {
		t.Fatalf("%s", logs.String())
	}
	// A new streak is a new record; an error that is not a SendError is labelled "error".
	logs.Reset()
	sealed(t, d, f, 3)
	s.err = errors.New("body: secret details")
	if _, err := DeliverPass(ctx, d, s); err != nil {
		t.Fatal(err)
	}
	if len(a.entries) != 3 || a.entries[2].Meta["reason"] != "error" || strings.Contains(logs.String(), "secret") {
		t.Fatalf("%+v %s", a.entries, logs.String())
	}
}

func TestBackoffWaitsBetweenAttempts(t *testing.T) {
	ctx := context.Background()
	f := &fakeLog{}
	clock := &movingClock{t: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}
	d, _ := exportDeps(f, clock, &bytes.Buffer{})
	d.ExportFromStart = true
	sealed(t, d, f, 1)
	calls := 0
	s := &countingSender{fakeSender: fakeSender{name: "syslog", err: SendError{Reason: "dial"}}, calls: &calls}
	attempt := func(after time.Duration) {
		clock.t = clock.t.Add(after)
		if _, err := DeliverPass(ctx, d, s); err != nil {
			t.Fatal(err)
		}
	}
	attempt(0) // 1st failure: wait 2 s
	attempt(time.Second)
	if calls != 1 {
		t.Fatalf("sent during the back-off: %d", calls)
	}
	attempt(time.Second) // 2 s after: 2nd failure, wait 4 s
	attempt(3 * time.Second)
	if calls != 2 {
		t.Fatalf("%d", calls)
	}
	attempt(time.Second)
	if calls != 3 {
		t.Fatalf("%d", calls)
	}
	// Another sink is not held back by this one's back-off.
	other := &fakeSender{name: "stdout"}
	if n, err := DeliverPass(ctx, d, other); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
}

type countingSender struct {
	fakeSender
	calls *int
}

func (s *countingSender) Send(ctx context.Context, b [][]byte) error {
	*s.calls++
	return s.fakeSender.Send(ctx, b)
}

func TestDeliverStoreErrors(t *testing.T) {
	ctx := context.Background()
	for _, failOn := range []string{"ensure", "pending", "advance", "failing", "audit"} {
		f := &fakeLog{}
		d, a := exportDeps(f, &movingClock{t: time.Now()}, &bytes.Buffer{})
		d.ExportFromStart = true
		sealed(t, d, f, 1)
		s := &fakeSender{name: "stdout"}
		switch failOn {
		case "failing", "audit":
			s.err = SendError{Reason: "x"}
		}
		if failOn == "audit" {
			a.err = errStore
		} else {
			f.sinkFail = failOn
		}
		if _, err := DeliverPass(ctx, d, s); !errors.Is(err, errStore) {
			t.Errorf("%s: %v", failOn, err)
		}
	}
	// A cancelled send is no failure of the sink.
	f := &fakeLog{}
	d, a := exportDeps(f, &movingClock{t: time.Now()}, &bytes.Buffer{})
	d.ExportFromStart = true
	sealed(t, d, f, 1)
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := DeliverPass(cctx, d, &fakeSender{name: "stdout", err: context.Canceled}); !errors.Is(err, context.Canceled) || len(a.entries) != 0 {
		t.Fatalf("%v %+v", err, a.entries)
	}
	// Deliver passes a failing pass's error on.
	f.sinkFail = "pending"
	if _, err := Deliver(ctx, d, &fakeSender{name: "stdout"}); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
	if (SendError{Reason: "r"}).Error() != "audit export: send failed: r" {
		t.Fatal("text")
	}
}

func TestHoldWaitsForTheSlowestConfiguredSink(t *testing.T) {
	ctx := context.Background()
	f := &fakeLog{}
	d, _ := exportDeps(f, &movingClock{t: time.Now()}, &bytes.Buffer{})
	sealed(t, d, f, 1, 2, 3, 4, 5)
	if b, err := HoldBound(ctx, d); err != nil || b != 6 {
		t.Fatalf("no sink: %d %v", b, err)
	}
	d.Configured = []string{"stdout", "webhook"}
	d.ExportFromStart = true
	// Both rows are created from the anchor (seq 0): every record is held.
	if b, err := HoldBound(ctx, d); err != nil || b != 1 {
		t.Fatalf("from start: %d %v", b, err)
	}
	f.sinks["stdout"].position = 5
	f.sinks["webhook"].position = 2
	if b, err := HoldBound(ctx, d); err != nil || b != 3 {
		t.Fatalf("webhook at 2: %d %v", b, err)
	}
	// A sink no longer configured holds nothing (its row stays).
	d.Configured = []string{"stdout"}
	if b, err := HoldBound(ctx, d); err != nil || b != 6 || f.sinks["webhook"] == nil {
		t.Fatalf("webhook not configured: %d %v", b, err)
	}
	// The seal's bound still applies below the sinks'.
	f.add(9)
	if b, err := HoldBound(ctx, d); err != nil || b != 9 {
		t.Fatalf("unsealed 9: %d %v", b, err)
	}
	d.Configured = []string{"webhook"}
	if b, err := HoldBound(ctx, d); err != nil || b != 3 {
		t.Fatalf("webhook at 2, 9 unsealed: %d %v", b, err)
	}
	for _, failOn := range []string{"ensure", "lowest"} {
		f.sinkFail = failOn
		if _, err := HoldBound(ctx, d); !errors.Is(err, errStore) {
			t.Errorf("%s: %v", failOn, err)
		}
	}
}
