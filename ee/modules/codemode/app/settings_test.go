// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// fakeSettingsStore keeps the stored limits in memory; nil is no row.
type fakeSettingsStore struct {
	mu      sync.Mutex
	stored  *domain.Limits
	loads   int
	errLoad error
	errSave error
	by      []string
	audit   []kernel.AuditEntry
	// gate, when set, stalls each Load after it signals entered, until gate closes or the read's
	// context ends.
	gate, entered chan struct{}
}

func (s *fakeSettingsStore) Load(ctx context.Context) (domain.Limits, bool, error) {
	s.mu.Lock()
	gate, entered := s.gate, s.entered
	s.mu.Unlock()
	if gate != nil {
		entered <- struct{}{}
		select {
		case <-gate:
		case <-ctx.Done():
			return domain.Limits{}, false, ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads++
	if s.errLoad != nil {
		return domain.Limits{}, false, s.errLoad
	}
	if s.stored == nil {
		return domain.Limits{}, false, nil
	}
	return *s.stored, true, nil
}

func (s *fakeSettingsStore) Save(_ context.Context, l domain.Limits, by string, audit func(old domain.Limits) kernel.Effects) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.errSave != nil {
		return s.errSave
	}
	old := domain.DefaultLimits()
	if s.stored != nil {
		old = *s.stored
	}
	fx := audit(old)
	s.stored = &l
	s.by = append(s.by, by)
	s.audit = append(s.audit, fx.Audit...)
	return nil
}

func (s *fakeSettingsStore) put(l domain.Limits) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stored = &l
}

func (s *fakeSettingsStore) loaded() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads
}

func (s *fakeSettingsStore) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errLoad = err
}

// stepClock is a clock the test moves.
type stepClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *stepClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func limitsWith(f func(*domain.Limits)) domain.Limits {
	l := domain.DefaultLimits()
	f(&l)
	return l
}

func intPtr(n int) *int { return &n }

func TestSettingsWithoutARowAreTheDefaults(t *testing.T) {
	s := NewSettings(&fakeSettingsStore{}, kernel.FixedClock{T: now}, slog.New(slog.DiscardHandler))
	if got := s.Limits(context.Background()); !reflect.DeepEqual(got, domain.DefaultLimits()) {
		t.Fatalf("limits = %+v", got)
	}
}

// No Settings is a wiring error, never "no limits": Limits panics, and the use cases refuse.
func TestNilSettingsIsAWiringError(t *testing.T) {
	func() {
		defer func() {
			if r := recover(); r != ErrSettingsNotWired {
				t.Errorf("recovered %v, want ErrSettingsNotWired", r)
			}
		}()
		var none *Settings
		none.Limits(context.Background())
	}()
	f := newFixture()
	f.d.Settings = nil
	if _, err := GetSettings(context.Background(), f.d, admin); !errors.Is(err, ErrSettingsNotWired) {
		t.Errorf("get: %v", err)
	}
	if _, err := UpdateSettings(context.Background(), f.d, admin, domain.DefaultLimits()); !errors.Is(err, ErrSettingsNotWired) {
		t.Errorf("update: %v", err)
	}
	if _, err := PruneRuns(context.Background(), f.d, 30); !errors.Is(err, ErrSettingsNotWired) {
		t.Errorf("prune: %v", err)
	}
}

func TestSettingsAreCachedForTheTTL(t *testing.T) {
	store := &fakeSettingsStore{}
	clock := &stepClock{t: now}
	s := NewSettings(store, clock, slog.New(slog.DiscardHandler))
	ctx := context.Background()
	s.Limits(ctx)
	store.put(limitsWith(func(l *domain.Limits) { l.MaxCalls = 7 }))
	clock.add(SettingsTTL - time.Millisecond)
	if got := s.Limits(ctx); got.MaxCalls != 1000 || store.loaded() != 1 {
		t.Fatalf("within the TTL: maxCalls %d after %d loads", got.MaxCalls, store.loaded())
	}
	clock.add(time.Millisecond)
	if got := s.Limits(ctx); got.MaxCalls != 7 || store.loaded() != 2 {
		t.Fatalf("at the TTL: maxCalls %d after %d loads", got.MaxCalls, store.loaded())
	}
}

func TestSettingsReadFailureKeepsTheLastGoodValue(t *testing.T) {
	store := &fakeSettingsStore{}
	store.put(limitsWith(func(l *domain.Limits) { l.MaxCalls = 7 }))
	clock := &stepClock{t: now}
	logs := &logSink{}
	s := NewSettings(store, clock, slog.New(slog.NewTextHandler(logs, nil)))
	ctx := context.Background()
	s.Limits(ctx)
	store.fail(errStore)
	clock.add(SettingsTTL)
	if got := s.Limits(ctx); got.MaxCalls != 7 {
		t.Fatalf("after a failed read: maxCalls %d, want the last good 7", got.MaxCalls)
	}
	if !strings.Contains(logs.String(), "codemode: settings not read") {
		t.Fatalf("not logged: %q", logs.String())
	}
}

// A failed read before any good one is the defaults, never a zero Limits (maxCalls 0, no run
// timeout): on the first read, within the TTL after it, and after the TTL.
func TestSettingsReadFailureWithNoGoodValueIsTheDefaults(t *testing.T) {
	store := &fakeSettingsStore{errLoad: errStore}
	clock := &stepClock{t: now}
	logs := &logSink{}
	s := NewSettings(store, clock, slog.New(slog.NewTextHandler(logs, nil)))
	for _, step := range []time.Duration{0, time.Second, SettingsTTL} {
		clock.add(step)
		if got := s.Limits(context.Background()); !reflect.DeepEqual(got, domain.DefaultLimits()) {
			t.Fatalf("after %v: limits = %+v", step, got)
		}
	}
	if got := logs.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, "codemode: settings not read") {
		t.Fatalf("not logged at warn: %q", got)
	}
	// A Settings built without NewSettings (a zero cache) is the defaults too.
	zero := &Settings{store: store, clock: clock, logger: slog.New(slog.DiscardHandler)}
	if got := zero.Limits(context.Background()); !reflect.DeepEqual(got, domain.DefaultLimits()) {
		t.Fatalf("zero cache: limits = %+v", got)
	}
}

// stall makes the next Loads wait for the returned release.
func (s *fakeSettingsStore) stall() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gate, s.entered = make(chan struct{}), make(chan struct{}, 8)
	gate := s.gate
	return func() { close(gate) }
}

// within runs f and fails the test when it takes longer than d.
func within(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s took longer than %v", what, d)
	}
}

// One caller refreshes; a stalled store does not hold up a second caller, who gets the last good
// value at once.
func TestAStalledReadDoesNotBlockOtherCallers(t *testing.T) {
	store := &fakeSettingsStore{}
	store.put(limitsWith(func(l *domain.Limits) { l.MaxCalls = 7 }))
	clock := &stepClock{t: now}
	s := NewSettings(store, clock, slog.New(slog.DiscardHandler))
	s.Limits(context.Background())
	clock.add(SettingsTTL)
	release := store.stall()
	first := make(chan domain.Limits, 1)
	go func() { first <- s.Limits(context.Background()) }()
	<-store.entered
	within(t, time.Second, "a second caller during a stalled read", func() {
		if got := s.Limits(context.Background()); got.MaxCalls != 7 {
			t.Errorf("second caller: maxCalls %d, want the last good 7", got.MaxCalls)
		}
	})
	release()
	if got := <-first; got.MaxCalls != 7 {
		t.Fatalf("refreshing caller: maxCalls %d", got.MaxCalls)
	}
}

// On a cold cache the callers who come during the first read wait for it and get the stored
// limits, never the defaults (the most permissive values: the cap off, 1000 calls).
func TestConcurrentColdCallersAllGetTheStoredValue(t *testing.T) {
	store := &fakeSettingsStore{}
	stored := limitsWith(func(l *domain.Limits) { l.MaxCalls, l.RunsPerPerson = 3, intPtr(1) })
	store.put(stored)
	s := NewSettings(store, &stepClock{t: now}, slog.New(slog.DiscardHandler))
	release := store.stall()
	const callers = 8
	got := make(chan domain.Limits, callers)
	for range callers {
		go func() { got <- s.Limits(context.Background()) }()
	}
	<-store.entered
	time.Sleep(20 * time.Millisecond) // the others reach the wait
	release()
	for range callers {
		if l := <-got; !reflect.DeepEqual(l, stored) {
			t.Fatalf("a cold caller got %+v, want the stored limits", l)
		}
	}
	if n := store.loaded(); n != 1 {
		t.Fatalf("loads = %d, want one for all callers", n)
	}
}

// A waiter on a stalled first read is released when its own context ends, with the defaults (a
// settings outage never fails a run).
func TestAStalledFirstReadReleasesWaitersWhenTheirContextEnds(t *testing.T) {
	store := &fakeSettingsStore{}
	s := NewSettings(store, &stepClock{t: now}, slog.New(slog.DiscardHandler))
	release := store.stall()
	defer release()
	go s.Limits(context.Background())
	<-store.entered
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	within(t, time.Second, "a waiter whose context ended", func() {
		if got := s.Limits(ctx); !reflect.DeepEqual(got, domain.DefaultLimits()) {
			t.Errorf("waiter: %+v, want the defaults", got)
		}
	})
}

// The read is bounded by the caller's context: a caller that leaves does not wait out the store,
// and its cancelled read is not counted as a read (the next caller reads again).
func TestTheReadEndsWithTheCallersContext(t *testing.T) {
	store := &fakeSettingsStore{}
	store.put(limitsWith(func(l *domain.Limits) { l.MaxCalls = 7 }))
	clock := &stepClock{t: now}
	s := NewSettings(store, clock, slog.New(slog.DiscardHandler))
	s.Limits(context.Background())
	clock.add(SettingsTTL)
	release := store.stall()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-store.entered; cancel() }()
	within(t, time.Second, "a read whose caller left", func() {
		if got := s.Limits(ctx); got.MaxCalls != 7 {
			t.Errorf("maxCalls %d, want the last good 7", got.MaxCalls)
		}
	})
	release()
	store.put(limitsWith(func(l *domain.Limits) { l.MaxCalls = 9 }))
	if got := s.Limits(context.Background()); got.MaxCalls != 9 {
		t.Fatalf("the next caller: maxCalls %d, want a fresh read (9)", got.MaxCalls)
	}
}

// An update made while a read is in flight is not overwritten by that read's older value.
func TestAnUpdateDuringAReadWins(t *testing.T) {
	f, store := settingsFixture()
	clock := &stepClock{t: now}
	f.d.Settings = NewSettings(store, clock, slog.New(slog.DiscardHandler))
	f.d.Settings.Limits(context.Background())
	clock.add(SettingsTTL)
	release := store.stall()
	done := make(chan struct{})
	go func() { f.d.Settings.Limits(context.Background()); close(done) }()
	<-store.entered
	f.d.Settings.set(limitsWith(func(l *domain.Limits) { l.MaxCalls = 5 }))
	release()
	<-done
	if got := f.d.Settings.Limits(context.Background()); got.MaxCalls != 5 {
		t.Fatalf("maxCalls %d, want the update's 5", got.MaxCalls)
	}
}

// A failed read with no good value yet is not cached for the TTL: the read is tried again after
// coldRetry, so the stored limits apply as soon as the database answers.
func TestAColdFailedReadIsRetriedAfterASecond(t *testing.T) {
	store := &fakeSettingsStore{errLoad: errStore}
	store.put(limitsWith(func(l *domain.Limits) { l.MaxCalls = 3 }))
	clock := &stepClock{t: now}
	s := NewSettings(store, clock, slog.New(slog.DiscardHandler))
	if got := s.Limits(context.Background()); !reflect.DeepEqual(got, domain.DefaultLimits()) {
		t.Fatalf("failed first read: %+v", got)
	}
	store.fail(nil)
	clock.add(time.Second - time.Millisecond)
	if got := s.Limits(context.Background()); got.MaxCalls != 1000 || store.loaded() != 1 {
		t.Fatalf("within the backoff: maxCalls %d after %d loads, want the defaults and no new read", got.MaxCalls, store.loaded())
	}
	clock.add(time.Millisecond)
	if got := s.Limits(context.Background()); got.MaxCalls != 3 {
		t.Fatalf("1 s after the failed read: maxCalls %d, want the stored 3", got.MaxCalls)
	}
}

// Warm tries a few times before it gives up, and stops at the first good read.
func TestWarmRetriesAFailedColdRead(t *testing.T) {
	store := &fakeSettingsStore{errLoad: errStore}
	clock := &stepClock{t: now}
	s := NewSettings(store, clock, slog.New(slog.DiscardHandler))
	s.warmGap = func() { clock.add(coldRetry) }
	s.Warm(context.Background())
	if n := store.loaded(); n != warmTries {
		t.Fatalf("loads = %d, want %d", n, warmTries)
	}
	store.fail(nil)
	store.put(limitsWith(func(l *domain.Limits) { l.MaxCalls = 3 }))
	cold := NewSettings(store, clock, slog.New(slog.DiscardHandler))
	cold.warmGap = func() { t.Fatal("waited after a good read") }
	cold.Warm(context.Background())
	if got := cold.Limits(context.Background()); got.MaxCalls != 3 {
		t.Fatalf("maxCalls %d", got.MaxCalls)
	}
}

func settingsFixture() (*fixture, *fakeSettingsStore) {
	f := newFixture()
	store := &fakeSettingsStore{}
	f.d.Settings = NewSettings(store, f.d.Clock, f.d.Logger)
	return f, store
}

func TestGetSettingsShowsLimitsDefaultsAndBounds(t *testing.T) {
	f, store := settingsFixture()
	store.put(limitsWith(func(l *domain.Limits) { l.RunsPerPerson = intPtr(3) }))
	got, err := GetSettings(context.Background(), f.d, admin)
	if err != nil {
		t.Fatal(err)
	}
	if n, on := got.Limits.RunCap(); !on || n != 3 || !reflect.DeepEqual(got.Defaults, domain.DefaultLimits()) || !reflect.DeepEqual(got.Bounds, domain.Bounds()) {
		t.Fatalf("settings = %+v", got)
	}
	if _, err := GetSettings(context.Background(), f.d, member); codeOf(err) != CodeForbidden {
		t.Fatalf("a member: %v", err)
	}
	// The admin page reads the store: a failure is an error, not the cache's fallback.
	store.fail(errStore)
	if _, err := GetSettings(context.Background(), f.d, admin); !errors.Is(err, errStore) {
		t.Fatalf("a failed read: %v", err)
	}
}

func TestUpdateSettingsStoresAuditsAndRefreshesTheCache(t *testing.T) {
	f, store := settingsFixture()
	ctx := context.Background()
	f.d.Settings.Limits(ctx) // cached: the defaults
	next := limitsWith(func(l *domain.Limits) { l.MaxCalls = 50; l.RunsPerPerson = intPtr(4) })
	got, err := UpdateSettings(ctx, f.d, admin, next)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Limits, next) || !reflect.DeepEqual(*store.stored, next) || store.by[0] != admin.UserID {
		t.Fatalf("answered %+v, stored %+v by %v", got.Limits, store.stored, store.by)
	}
	// The cache of this replica is the new value at once, within its TTL.
	if l := f.d.Settings.Limits(ctx); l.MaxCalls != 50 {
		t.Fatalf("cache after the update: maxCalls %d", l.MaxCalls)
	}
	if len(store.audit) != 1 {
		t.Fatalf("audit = %+v", store.audit)
	}
	a := store.audit[0]
	if a.Action != "codemode.limits_update" || *a.ActorID != admin.UserID {
		t.Fatalf("audit = %+v", a)
	}
	old, _ := a.Meta["old"].(map[string]any)
	updated, _ := a.Meta["new"].(map[string]any)
	if old["maxCalls"] != 1000 || old["runsPerPerson"] != nil || updated["maxCalls"] != 50 || updated["runsPerPerson"] != 4 {
		t.Fatalf("audit meta = %v", a.Meta)
	}
}

func TestUpdateSettingsRefusesEveryBadField(t *testing.T) {
	f, store := settingsFixture()
	bad := limitsWith(func(l *domain.Limits) { l.MaxCalls = 0; l.AnswerBytes = 3 << 20; l.RunsPerPerson = intPtr(101) })
	_, err := UpdateSettings(context.Background(), f.d, admin, bad)
	var invalid *LimitsInvalid
	if !errors.As(err, &invalid) || len(invalid.Issues) != 3 {
		t.Fatalf("err = %v", err)
	}
	if invalid.Issues[0].Field != "maxCalls" || invalid.Issues[1].Field != "answerBytes" || invalid.Issues[2].Field != "runsPerPerson" {
		t.Fatalf("issues = %+v", invalid.Issues)
	}
	if store.stored != nil || len(store.audit) != 0 {
		t.Fatal("refused limits were stored")
	}
	if _, err := UpdateSettings(context.Background(), f.d, member, domain.DefaultLimits()); codeOf(err) != CodeForbidden {
		t.Fatalf("a member: %v", err)
	}
	store.errSave = errStore
	if _, err := UpdateSettings(context.Background(), f.d, admin, domain.DefaultLimits()); !errors.Is(err, errStore) {
		t.Fatalf("a failed save: %v", err)
	}
}
