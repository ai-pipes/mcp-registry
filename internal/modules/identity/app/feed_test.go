package app_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const feedAgent = "2b6f1c2a-4d5e-4f60-8a7b-9c0d1e2f3a4b"

type feedApply struct {
	generation int64
	old        string // "-": none
	new        string
	changes    domain.FeedChanges
}

// feedLinks is the one row of the link, moving as the repository moves it.
type feedLinks struct {
	app.EcosystemLinkRepository
	row     *app.EcosystemLink
	applied []feedApply
	audit   []kernel.AuditEntry
	lost    bool
	err     error
}

func (l *feedLinks) Get(context.Context) (*app.EcosystemLink, error) {
	if l.row == nil || l.err != nil {
		return nil, l.err
	}
	r := *l.row
	return &r, nil
}

func (l *feedLinks) ApplyFeed(_ context.Context, generation int64, old *string, head string, ch domain.FeedChanges, audit []kernel.AuditEntry) (bool, error) {
	o := "-"
	if old != nil {
		o = *old
	}
	l.applied = append(l.applied, feedApply{generation, o, head, ch})
	if l.lost {
		return false, nil
	}
	l.row.FeedCursor = &head
	l.audit = append(l.audit, audit...)
	return true, nil
}

func (l *feedLinks) SetState(_ context.Context, generation int64, s domain.LinkState, audit []kernel.AuditEntry) (bool, error) {
	if generation != l.row.Generation || l.row.State == s {
		return false, nil
	}
	l.row.State = s
	l.audit = append(l.audit, audit...)
	return true, nil
}

func (l *feedLinks) Resync(_ context.Context, generation int64, head string, audit []kernel.AuditEntry) (bool, error) {
	if generation != l.row.Generation {
		return false, nil
	}
	l.row.FeedCursor = &head
	l.audit = append(l.audit, audit...)
	return true, nil
}

func (l *feedLinks) actions() []string {
	var out []string
	for _, a := range l.audit {
		out = append(out, a.Action)
	}
	return out
}

type feedAnswer struct {
	page app.FeedPage
	err  error
}

type feedRegistry struct {
	app.Registry
	answers []feedAnswer
	asked   []string // the cursor of each call, "-": none
	as      []string // the key each call was made with, by the credentials' name
}

func (r *feedRegistry) Events(_ context.Context, c app.ResourceCredentials, after *string) (app.FeedPage, error) {
	a := "-"
	if after != nil {
		a = *after
	}
	r.asked, r.as = append(r.asked, a), append(r.as, c.Name)
	if len(r.answers) == 0 {
		return app.FeedPage{}, errors.New("unexpected call")
	}
	next := r.answers[0]
	r.answers = r.answers[1:]
	return next.page, next.err
}

type feedTrust struct {
	app.EcosystemTrust
	snap        app.EcosystemSnapshot
	invalidated int
}

func (t *feedTrust) Current(context.Context) (app.EcosystemSnapshot, error) { return t.snap, nil }
func (t *feedTrust) Invalidate()                                            { t.invalidated++ }
func (t *feedTrust) CredentialsOf(l app.EcosystemLink) (app.ResourceCredentials, bool) {
	return app.ResourceCredentials{ID: l.ResourceID, Name: "row", Issuer: l.Issuer, Endpoints: l.Endpoints}, true
}

type feedLogger struct{ lines []string }

func (l *feedLogger) add(level, msg string, args []any) {
	l.lines = append(l.lines, strings.TrimSpace(level+" "+msg+" "+fmt.Sprint(args...)))
}
func (l *feedLogger) Info(msg string, args ...any)  { l.add("info", msg, args) }
func (l *feedLogger) Warn(msg string, args ...any)  { l.add("warn", msg, args) }
func (l *feedLogger) Error(msg string, args ...any) { l.add("error", msg, args) }
func (l *feedLogger) count(prefix string) int {
	n := 0
	for _, s := range l.lines {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

type feedMetrics struct {
	polls     []string
	successes []time.Time
}

func (m *feedMetrics) Poll(o string)        { m.polls = append(m.polls, o) }
func (m *feedMetrics) Success(at time.Time) { m.successes = append(m.successes, at) }

type feedEnv struct {
	deps    app.Deps
	links   *feedLinks
	reg     *feedRegistry
	trust   *feedTrust
	log     *feedLogger
	metrics *feedMetrics
	clock   *fakeClock
}

func newFeedEnv(cursor string) *feedEnv {
	clock := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	row := &app.EcosystemLink{
		Source: app.EcosystemSourceLink, State: domain.LinkLinked, Generation: 7, Issuer: ecoIssuer, ResourceID: ecoRID,
		Endpoints: domain.RegistryEndpoints{Events: ecoIssuer + "/events"},
	}
	if cursor != "" {
		row.FeedCursor = &cursor
	}
	e := &feedEnv{
		links: &feedLinks{row: row}, reg: &feedRegistry{}, log: &feedLogger{}, metrics: &feedMetrics{}, clock: clock,
		trust: &feedTrust{snap: app.EcosystemSnapshot{Configured: true, Resource: &app.ResourceCredentials{
			ID: ecoRID, Name: "snapshot", Issuer: ecoIssuer, Endpoints: row.Endpoints,
		}}},
	}
	e.deps = app.Deps{
		Links: e.links, Registry: e.reg, Trust: e.trust, Clock: clock,
		FeedLogger: e.log, FeedMetrics: e.metrics, FeedWatch: app.NewFeedWatch(clock.Now()),
	}
	return e
}

func (e *feedEnv) poll(t *testing.T) {
	t.Helper()
	if err := app.PollEcosystemFeed(context.Background(), e.deps); err != nil {
		t.Fatal(err)
	}
}

func page(cursor string, more bool, events ...domain.FeedEvent) feedAnswer {
	return feedAnswer{page: app.FeedPage{Cursor: cursor, More: more, Events: events}}
}

func failed(sentinel error) feedAnswer {
	return feedAnswer{err: &app.RegistryError{Err: sentinel, Reason: "status"}}
}

// Without a cursor what lies before the head is unknown: the head is stored as a resync, which
// refuses the tokens issued before now.
func TestPollStartsAtHead(t *testing.T) {
	e := newFeedEnv("")
	// The polls before the first answer failed: a suspension may have happened meanwhile.
	e.reg.answers = []feedAnswer{failed(app.ErrRegistryUnreachable), failed(app.ErrRegistryUnreachable), page("v1.9.9", false)}
	e.poll(t)
	e.poll(t)
	e.poll(t)
	if !slices.Equal(e.reg.asked, []string{"-", "-", "-"}) || len(e.links.applied) != 0 || *e.links.row.FeedCursor != "v1.9.9" {
		t.Fatalf("asked %v, applied %+v", e.reg.asked, e.links.applied)
	}
	if !slices.Equal(e.links.actions(), []string{"ecosystem.feed_resynced"}) || e.trust.invalidated != 1 {
		t.Fatalf("audit %v, invalidated %d", e.links.actions(), e.trust.invalidated)
	}
	if !slices.Equal(e.metrics.polls, []string{"unavailable", "unavailable", "resynced"}) ||
		!slices.Equal(e.metrics.successes, []time.Time{e.clock.t}) {
		t.Fatalf("metrics %+v", e.metrics)
	}
}

func TestPollStartsAtHeadWhileRefused(t *testing.T) {
	e := newFeedEnv("")
	e.links.row.State = domain.LinkRefused
	e.reg.answers = []feedAnswer{page("v1.9.9", false)}
	e.poll(t)
	if e.links.row.State != domain.LinkRefused || !slices.Equal(e.links.actions(), []string{"ecosystem.feed_resynced"}) {
		t.Fatalf("state %s audit %v", e.links.row.State, e.links.actions())
	}
	e.reg.answers = []feedAnswer{page("v1.9.9", false)}
	e.poll(t)
	if e.links.row.State != domain.LinkLinked ||
		!slices.Equal(e.links.actions(), []string{"ecosystem.feed_resynced", "ecosystem.link_restored"}) {
		t.Fatalf("state %s audit %v", e.links.row.State, e.links.actions())
	}
}

func TestPollResyncWhileRefusedStaysRefused(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	e.links.row.State = domain.LinkRefused
	e.reg.answers = []feedAnswer{failed(app.ErrFeedCursor), page("v1.9.9", false)}
	e.poll(t)
	if e.links.row.State != domain.LinkRefused || !slices.Equal(e.links.actions(), []string{"ecosystem.feed_resynced"}) {
		t.Fatalf("state %s audit %v", e.links.row.State, e.links.actions())
	}
}

func TestPollRefusedAfterAppliedPages(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	e.reg.answers = []feedAnswer{page("v1.2.2", true), failed(app.ErrFeedRefused)}
	e.poll(t)
	if len(e.links.applied) != 1 || *e.links.row.FeedCursor != "v1.2.2" || e.links.row.State != domain.LinkRefused ||
		!slices.Equal(e.links.actions(), []string{"ecosystem.link_refused"}) {
		t.Fatalf("applied %+v state %s audit %v", e.links.applied, e.links.row.State, e.links.actions())
	}
	if !slices.Equal(e.metrics.polls, []string{"refused"}) || len(e.metrics.successes) != 1 {
		t.Fatalf("metrics %+v", e.metrics)
	}
}

// A skipped poll leaves revocations unread: it is counted, warned about and goes stale.
func TestPollReportsAConfigurationMismatch(t *testing.T) {
	for name, arrange := range map[string]func(*feedEnv){
		// The snapshot itself says so: it has no resource then.
		"snapshot": func(e *feedEnv) {
			e.trust.snap = app.EcosystemSnapshot{Configured: true, ConfigurationMismatch: true}
		},
		"row": func(e *feedEnv) { e.trust.snap.Resource.ID = "other" },
	} {
		e := newFeedEnv("v1.1.1")
		arrange(e)
		// The replicas of the other configuration keep the stored success fresh.
		for range 13 {
			ok := e.clock.t
			e.links.row.FeedOKAt = &ok
			e.poll(t)
			e.clock.Advance(5 * time.Second)
		}
		if len(e.reg.asked) != 0 || e.links.audit != nil || len(e.links.applied) != 0 {
			t.Errorf("%s: asked %v", name, e.reg.asked)
		}
		if len(e.metrics.polls) != 13 || e.metrics.polls[0] != "unavailable" || len(e.metrics.successes) != 0 {
			t.Errorf("%s: metrics %+v", name, e.metrics)
		}
		if e.log.count("warn ecosystem feed unavailable reasonconfiguration_mismatch") != 2 ||
			e.log.count("error ecosystem feed stale") != 1 {
			t.Errorf("%s: %v", name, e.log.lines)
		}
	}
}

// A replica whose configuration is not the stored link's must not write that link's feed state.
func TestPollSkipsARowOfAnotherConfiguration(t *testing.T) {
	for _, source := range []string{app.EcosystemSourceEnv, app.EcosystemSourceLink} {
		for name, change := range map[string]func(*app.ResourceCredentials){
			"issuer":   func(c *app.ResourceCredentials) { c.Issuer = "https://other.example" },
			"resource": func(c *app.ResourceCredentials) { c.ID = "other" },
			"feed":     func(c *app.ResourceCredentials) { c.Endpoints.Events = "https://other.example/events" },
		} {
			e := newFeedEnv("v1.1.1")
			e.links.row.Source = source
			change(e.trust.snap.Resource)
			e.poll(t)
			if len(e.reg.asked) != 0 || e.links.audit != nil || len(e.links.applied) != 0 {
				t.Errorf("%s %s: asked %v polls %v", source, name, e.reg.asked, e.metrics.polls)
			}
		}
	}
}

func TestPollAppliesPages(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	now := e.clock.t.Unix()
	first := []domain.FeedEvent{{Type: "agent.suspended", AgentID: feedAgent, NotBefore: now}}
	second := []domain.FeedEvent{{Type: "resource.access_changed", NotBefore: now + 1}}
	e.reg.answers = []feedAnswer{page("v1.2.2", true, first...), page("v1.3.3", false, second...)}
	e.poll(t)
	want := []feedApply{
		{7, "v1.1.1", "v1.2.2", domain.PlanFeedChanges(first, e.clock.t)},
		{7, "v1.2.2", "v1.3.3", domain.PlanFeedChanges(second, e.clock.t)},
	}
	if !reflect.DeepEqual(e.links.applied, want) || !slices.Equal(e.reg.asked, []string{"v1.1.1", "v1.2.2"}) {
		t.Fatalf("applied %+v asked %v", e.links.applied, e.reg.asked)
	}
	// A link threshold is read anew at once.
	if e.trust.invalidated == 0 {
		t.Fatal("the snapshot was not dropped")
	}
	if !slices.Equal(e.reg.as, []string{"row", "row"}) {
		t.Fatalf("a link is read with its own key: %v", e.reg.as)
	}
}

func TestPollStopsAtTheTenthPage(t *testing.T) {
	e := newFeedEnv("v1.0.0")
	for i := range app.FeedPagesPerRun + 1 {
		// An empty page with an advanced cursor is followed too.
		e.reg.answers = append(e.reg.answers, page(fmt.Sprintf("v1.%d.1", i+1), true))
	}
	e.poll(t)
	if len(e.reg.asked) != 10 || len(e.links.applied) != 10 || !slices.Equal(e.metrics.polls, []string{"ok"}) {
		t.Fatalf("asked %d applied %d %v", len(e.reg.asked), len(e.links.applied), e.metrics.polls)
	}
}

func TestPollReadsTheEnvLinkWithTheSnapshotsKey(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	e.links.row.Source = app.EcosystemSourceEnv
	e.reg.answers = []feedAnswer{page("v1.1.1", false)}
	e.poll(t)
	if !slices.Equal(e.reg.as, []string{"snapshot"}) {
		t.Fatalf("as %v", e.reg.as)
	}
}

func TestPollKeepsLastKnownStateWhenUnavailable(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	// 0 s, 5 s, ... 120 s: every poll fails.
	for range 25 {
		e.reg.answers = append(e.reg.answers, failed(app.ErrRegistryUnreachable))
		e.poll(t)
		e.clock.Advance(5 * time.Second)
	}
	if len(e.links.applied) != 0 || e.links.audit != nil || e.links.row.State != domain.LinkLinked || *e.links.row.FeedCursor != "v1.1.1" {
		t.Fatalf("changed: %+v", e.links)
	}
	if len(e.metrics.polls) != 25 || e.metrics.polls[0] != "unavailable" || len(e.metrics.successes) != 0 {
		t.Fatalf("metrics %+v", e.metrics)
	}
	if n := e.log.count("warn ecosystem feed unavailable"); n != 3 {
		t.Fatalf("%d warnings: %v", n, e.log.lines)
	}
	if n := e.log.count("error ecosystem feed stale"); n != 1 {
		t.Fatalf("%d stale records: %v", n, e.log.lines)
	}
	// A success ends the episode; the next one alarms again, FeedStaleAfter after it.
	e.reg.answers = []feedAnswer{page("v1.1.1", false)}
	e.poll(t)
	for range 12 {
		e.clock.Advance(5 * time.Second)
		e.reg.answers = append(e.reg.answers, failed(app.ErrRegistryUnreachable))
		e.poll(t)
	}
	if n := e.log.count("error ecosystem feed stale"); n != 2 {
		t.Fatalf("%d stale records: %v", n, e.log.lines)
	}
}

func TestPollStaleCountsFromTheStoredSuccess(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	ok := e.clock.t.Add(-app.FeedStaleAfter)
	e.links.row.FeedOKAt = &ok
	e.reg.answers = []feedAnswer{failed(app.ErrRegistryUnreachable)}
	e.poll(t)
	if e.log.count("error ecosystem feed stale") != 1 {
		t.Fatalf("%v", e.log.lines)
	}
}

func TestPollAlarmsWhenTheLinkCannotBeRead(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	e.links.err = errBoom
	e.clock.Advance(app.FeedStaleAfter)
	if err := app.PollEcosystemFeed(context.Background(), e.deps); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if e.log.count("error ecosystem feed stale") != 1 || !slices.Equal(e.metrics.polls, []string{"unavailable"}) {
		t.Fatalf("%v %v", e.log.lines, e.metrics.polls)
	}
}

func TestPollWithoutTheKeyAlarmsWhenTheLinkCannotBeRead(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	e.deps.EnvTrust = true
	e.trust.snap.Resource = nil
	e.links.err = errBoom
	e.clock.Advance(app.FeedStaleAfter)
	if err := app.PollEcosystemFeed(context.Background(), e.deps); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if e.log.count("error ecosystem feed stale") != 1 || !slices.Equal(e.metrics.polls, []string{"unavailable"}) {
		t.Fatalf("%v %v", e.log.lines, e.metrics.polls)
	}
}

func TestPollFailsClosedWhenRefused(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	e.reg.answers = []feedAnswer{failed(app.ErrFeedRefused), failed(app.ErrFeedRefused)}
	e.poll(t)
	e.poll(t)
	if e.links.row.State != domain.LinkRefused || !slices.Equal(e.links.actions(), []string{"ecosystem.link_refused"}) {
		t.Fatalf("state %s audit %v", e.links.row.State, e.links.actions())
	}
	if e.log.count("error ecosystem link refused by the registry") != 1 || e.trust.invalidated != 1 ||
		!slices.Equal(e.metrics.polls, []string{"refused", "refused"}) {
		t.Fatalf("%v %v", e.log.lines, e.metrics.polls)
	}
	meta := map[string]any{"issuer": ecoIssuer, "resourceId": ecoRID}
	if !reflect.DeepEqual(e.links.audit[0].Meta, meta) || e.links.audit[0].ActorID != nil {
		t.Fatalf("audit %+v", e.links.audit[0])
	}

	// The refusal is lifted only once the whole backlog, with its revocations, is applied.
	for range app.FeedPagesPerRun {
		e.reg.answers = append(e.reg.answers, page("v1.2.2", true))
	}
	e.poll(t)
	if e.links.row.State != domain.LinkRefused {
		t.Fatal("lifted with a backlog left")
	}
	e.reg.answers = []feedAnswer{page("v1.3.3", false)}
	e.poll(t)
	e.reg.answers = []feedAnswer{page("v1.3.3", false)}
	e.poll(t)
	if e.links.row.State != domain.LinkLinked ||
		!slices.Equal(e.links.actions(), []string{"ecosystem.link_refused", "ecosystem.link_restored"}) ||
		e.log.count("info ecosystem link restored") != 1 {
		t.Fatalf("state %s audit %v %v", e.links.row.State, e.links.actions(), e.log.lines)
	}
}

func TestPollResyncsOnInvalidCursor(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	e.reg.answers = []feedAnswer{failed(app.ErrFeedCursor), page("v1.9.9", false)}
	e.poll(t)
	if !slices.Equal(e.reg.asked, []string{"v1.1.1", "-"}) || *e.links.row.FeedCursor != "v1.9.9" ||
		!slices.Equal(e.links.actions(), []string{"ecosystem.feed_resynced"}) || len(e.links.applied) != 0 {
		t.Fatalf("asked %v audit %v", e.reg.asked, e.links.actions())
	}
	if !slices.Equal(e.metrics.polls, []string{"resynced"}) || e.trust.invalidated != 1 {
		t.Fatalf("%v %d", e.metrics.polls, e.trust.invalidated)
	}

	// The head refused too: nothing is written.
	e = newFeedEnv("v1.1.1")
	e.reg.answers = []feedAnswer{failed(app.ErrFeedCursor), failed(app.ErrFeedCursor)}
	e.poll(t)
	if e.links.audit != nil || !slices.Equal(e.metrics.polls, []string{"unavailable"}) {
		t.Fatalf("%v %v", e.links.actions(), e.metrics.polls)
	}
}

func TestPollLostRace(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	e.links.lost = true
	e.reg.answers = []feedAnswer{page("v1.2.2", true)}
	e.poll(t)
	if len(e.reg.asked) != 1 || len(e.links.applied) != 1 || len(e.metrics.successes) != 0 {
		t.Fatalf("%v %v", e.reg.asked, e.links.applied)
	}
}

func TestPollWithoutResourceKey(t *testing.T) {
	for name, arrange := range map[string]func(*feedEnv){
		"no resource key": func(e *feedEnv) { e.trust.snap.Resource = nil },
		"no link":         func(e *feedEnv) { e.links.row = nil },
		"unlinked":        func(e *feedEnv) { e.links.row.State = domain.LinkUnlinked },
		"linking":         func(e *feedEnv) { e.links.row.State = domain.LinkLinking },
		"call tokens off": func(e *feedEnv) { e.deps.Trust = nil },
	} {
		e := newFeedEnv("v1.1.1")
		arrange(e)
		e.clock.Advance(time.Hour)
		e.poll(t)
		if len(e.reg.asked) != 0 || e.metrics.polls != nil || e.log.lines != nil {
			t.Errorf("%s: %v %v %v", name, e.reg.asked, e.metrics.polls, e.log.lines)
		}
	}
}

// A replica with the variables and no key beside replicas that have one: while it leads, nobody
// reads the feed, and that must be heard.
func TestPollWithoutTheKeyOfAFeedThatWasRead(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	e.deps.EnvTrust = true
	e.trust.snap.Resource = nil
	e.links.row.Source = app.EcosystemSourceEnv
	ok := e.clock.t
	e.links.row.FeedOKAt = &ok
	e.poll(t)
	e.clock.Advance(app.FeedStaleAfter)
	e.poll(t)
	if len(e.reg.asked) != 0 || !slices.Equal(e.metrics.polls, []string{"unavailable", "unavailable"}) {
		t.Fatalf("asked %v polls %v", e.reg.asked, e.metrics.polls)
	}
	if e.log.count("warn ecosystem feed unavailable reasonno_resource_key") != 2 || e.log.count("error ecosystem feed stale") != 1 {
		t.Fatalf("%q", e.log.lines)
	}
}

// Only a replica with the key can lift a refusal, so a leader without it says so, read feed or not.
func TestPollWithoutTheKeyOfARefusedRow(t *testing.T) {
	for name, read := range map[string]bool{"read before": true, "never read": false} {
		e := newFeedEnv("")
		e.deps.EnvTrust = true
		e.trust.snap.Resource = nil
		e.links.row.Source, e.links.row.State = app.EcosystemSourceEnv, domain.LinkRefused
		if read {
			ok := e.clock.t
			e.links.row.FeedOKAt = &ok
		}
		e.clock.Advance(app.FeedStaleAfter)
		e.poll(t)
		if len(e.reg.asked) != 0 || !slices.Equal(e.metrics.polls, []string{"unavailable"}) ||
			e.log.count("warn ecosystem feed unavailable reasonno_resource_key") != 1 ||
			e.log.count("error ecosystem feed stale") != 1 || e.links.row.State != domain.LinkRefused {
			t.Errorf("%s: %v %v %q", name, e.reg.asked, e.metrics.polls, e.log.lines)
		}
	}
}

// Variables that never had a key have no feed to miss.
func TestPollWithVariablesThatNeverHadAFeed(t *testing.T) {
	e := newFeedEnv("")
	e.deps.EnvTrust = true
	e.trust.snap.Resource = nil
	e.links.row.Source = app.EcosystemSourceEnv
	e.clock.Advance(time.Hour)
	e.poll(t)
	if len(e.reg.asked) != 0 || e.metrics.polls != nil || e.log.lines != nil {
		t.Fatalf("%v %v %q", e.reg.asked, e.metrics.polls, e.log.lines)
	}
}

func TestPollWarnsWithCountsOnly(t *testing.T) {
	e := newFeedEnv("v1.1.1")
	e.reg.answers = []feedAnswer{page("v1.2.2", false,
		domain.FeedEvent{ID: "EVENT-ID", Type: "agent.retired", AgentID: "NOT-AN-AGENT", NotBefore: 1},
		domain.FeedEvent{Type: "agent.suspended", AgentID: feedAgent})}
	e.poll(t)
	if len(e.log.lines) != 1 || e.log.count("warn ecosystem feed events not fully usable") != 1 ||
		strings.Contains(e.log.lines[0], "NOT-AN-AGENT") || strings.Contains(e.log.lines[0], feedAgent) {
		t.Fatalf("%v", e.log.lines)
	}
	if len(e.links.applied[0].changes.Agents) != 1 {
		t.Fatalf("the anomaly is applied: %+v", e.links.applied[0])
	}
}
