// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// SettingsTTL is how long a replica keeps the limits it read before it reads them again. A change
// made on another replica takes effect here within it.
const SettingsTTL = 30 * time.Second

// readBound bounds one read of the limits, so a stalled database delays the caller that reads by
// at most this (the others get the last good value meanwhile).
const readBound = 5 * time.Second

// SettingsStore keeps the administrator's limits (ee_codemode.settings, one row).
type SettingsStore interface {
	// Load is the stored limits; ok false when none are stored (the defaults then apply).
	Load(ctx context.Context) (l domain.Limits, ok bool, err error)
	// Save replaces the stored limits, set by the person by, and stores the audit records that
	// audit makes of the limits it replaces (the defaults when none are stored), in one
	// transaction that no other Save interleaves with: the old values are exact. The row's time
	// is the store's clock.
	Save(ctx context.Context, l domain.Limits, by string, audit func(old domain.Limits) kernel.Effects) error
}

// ErrSettingsNotWired is a Deps without Settings: a wiring error. A run is refused rather than run
// without limits.
var ErrSettingsNotWired = errors.New("codemode: the settings are not wired")

// Settings are the limits as this replica sees them: read through a cache of SettingsTTL. A read
// that fails keeps the last good value and is logged: it never fails a run. Before any good read,
// a failure is domain.DefaultLimits(), never a zero Limits (which would mean maxCalls 0 and no run
// timeout). A nil *Settings is a wiring error: Limits panics.
//
// One caller at a time reads the store, outside the lock; the others meanwhile get the last good
// value (the defaults before any), so a stalled database holds up only the caller that reads.
type Settings struct {
	store  SettingsStore
	clock  kernel.Clock
	logger *slog.Logger

	mu         sync.Mutex
	cur        domain.Limits
	good       bool // cur was read from the store (or set by an update)
	readAt     time.Time
	read       bool
	refreshing bool   // a caller is reading the store
	gen        uint64 // counts set: a read that started before an update does not replace it
}

// NewSettings is the cache over store.
func NewSettings(store SettingsStore, clock kernel.Clock, logger *slog.Logger) *Settings {
	return &Settings{store: store, clock: clock, logger: logger}
}

// Limits is the current limits: the cached value while it is younger than SettingsTTL, else read
// again, within readBound and the caller's ctx. A run takes it once, at its start.
func (s *Settings) Limits(ctx context.Context) domain.Limits {
	if s == nil {
		panic(ErrSettingsNotWired)
	}
	s.mu.Lock()
	now := s.clock.Now()
	if s.refreshing || (s.read && now.Sub(s.readAt) < SettingsTTL) {
		l := s.lastGood()
		s.mu.Unlock()
		return l
	}
	s.refreshing = true
	gen := s.gen
	s.mu.Unlock()

	rctx, cancel := context.WithTimeout(ctx, readBound)
	l, ok, err := s.store.Load(rctx)
	cancel()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshing = false
	if err != nil {
		if ctx.Err() != nil {
			// The caller left: not a failed read; the next caller reads again.
			return s.lastGood()
		}
		// A failed read is tried again after the TTL too: a database that is down is not asked
		// once per run.
		s.read, s.readAt = true, now
		s.logger.Error("codemode: settings not read; the last good limits apply", "err", kernel.ErrorLabel(err))
		return s.lastGood()
	}
	if gen != s.gen {
		// An update on this replica came while the store was read: it is newer.
		return s.cur
	}
	if !ok {
		l = domain.DefaultLimits()
	}
	s.cur, s.good, s.read, s.readAt = l, true, true, now
	return s.cur
}

// lastGood is the last value read or set, the defaults before any. s.mu is held.
func (s *Settings) lastGood() domain.Limits {
	if !s.good {
		return domain.DefaultLimits()
	}
	return s.cur
}

// reload reads the stored limits now, for the admin page: a failure is the caller's error. It
// refreshes the cache.
func (s *Settings) reload(ctx context.Context) (domain.Limits, error) {
	l, ok, err := s.store.Load(ctx)
	if err != nil {
		return domain.Limits{}, err
	}
	if !ok {
		l = domain.DefaultLimits()
	}
	s.set(l)
	return l, nil
}

// set makes l the cached value from now: a change on this replica applies to its next run.
func (s *Settings) set(l domain.Limits) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cur, s.good, s.readAt, s.read = l, true, s.clock.Now(), true
	s.gen++
}

// SettingsView is the settings as the admin page shows them: the limits, their defaults and the
// bounds of each.
type SettingsView struct {
	Limits, Defaults domain.Limits
	Bounds           map[string]domain.Bound
}

func viewOf(l domain.Limits) SettingsView {
	return SettingsView{Limits: l, Defaults: domain.DefaultLimits(), Bounds: domain.Bounds()}
}

// LimitsInvalid refuses limits outside their bounds, with every field's issue (answered 422).
type LimitsInvalid struct{ Issues []domain.LimitIssue }

func (e *LimitsInvalid) Error() string {
	parts := make([]string, 0, len(e.Issues))
	for _, is := range e.Issues {
		parts = append(parts, is.Field+": "+is.Reason)
	}
	return strconv.Itoa(len(e.Issues)) + " limits are out of bounds: " + strings.Join(parts, "; ")
}

// GetSettings is the current limits (administrators only), read from the store.
func GetSettings(ctx context.Context, d Deps, p Principal) (SettingsView, error) {
	if err := requireAdmin(p); err != nil {
		return SettingsView{}, err
	}
	if d.Settings == nil {
		return SettingsView{}, ErrSettingsNotWired
	}
	l, err := d.Settings.reload(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	return viewOf(l), nil
}

// UpdateSettings replaces the limits (administrators only). Limits out of bounds are refused whole
// (LimitsInvalid, every field) and nothing is written. The change is audited as
// codemode.limits_update with the old and the new values; this replica's cache takes the new
// value at once, the others within SettingsTTL. A run already going keeps its snapshot.
func UpdateSettings(ctx context.Context, d Deps, p Principal, l domain.Limits) (SettingsView, error) {
	if err := requireAdmin(p); err != nil {
		return SettingsView{}, err
	}
	if issues := l.Check(); len(issues) > 0 {
		return SettingsView{}, &LimitsInvalid{Issues: issues}
	}
	if d.Settings == nil {
		return SettingsView{}, ErrSettingsNotWired
	}
	audit := func(old domain.Limits) kernel.Effects {
		return kernel.Effects{Audit: []kernel.AuditEntry{auditOf(p, "codemode.limits_update", "limits", map[string]any{
			"old": limitsMeta(old), "new": limitsMeta(l),
		})}}
	}
	if err := d.Settings.store.Save(ctx, l, p.UserID, audit); err != nil {
		return SettingsView{}, err
	}
	d.Settings.set(l)
	return viewOf(l), nil
}

// limitsMeta is l as an audit record's meta holds it, by the limits' names; runsPerPerson nil when
// off.
func limitsMeta(l domain.Limits) map[string]any {
	var runCap any
	if l.RunsPerPerson != nil {
		runCap = *l.RunsPerPerson
	}
	return map[string]any{
		domain.FieldScriptBytes: l.ScriptBytes, domain.FieldRunTimeoutMs: l.RunTimeoutMs, domain.FieldCPUMs: l.CPUMs,
		domain.FieldMemoryBytes: l.MemoryBytes, domain.FieldMaxCalls: l.MaxCalls, domain.FieldResultBytes: l.ResultBytes,
		domain.FieldAnswerBytes: l.AnswerBytes, domain.FieldRunsPerPerson: runCap,
	}
}
