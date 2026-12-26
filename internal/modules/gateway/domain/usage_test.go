package domain_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

// outcomeKinds decides every outcome. A new outcome fails the test until it is decided here too.
var outcomeKinds = map[domain.CallOutcome]domain.OutcomeKind{
	domain.OutcomeOK:                    domain.KindWorked,
	domain.OutcomeCancelled:             domain.KindWorked,
	domain.OutcomeInputRequired:         domain.KindInterim,
	domain.OutcomeTask:                  domain.KindInterim,
	domain.OutcomeUpstreamError:         domain.KindFailed,
	domain.OutcomeTransportError:        domain.KindFailed,
	domain.OutcomeDeniedNotFound:        domain.KindFailed,
	domain.OutcomeDeniedInvalidArgs:     domain.KindFailed,
	domain.OutcomeDeniedQuota:           domain.KindFailed,
	domain.OutcomeTimeout:               domain.KindTimeout,
	domain.OutcomeDeniedNeedsConnection: domain.KindSignIn,
	domain.OutcomeDeniedExpired:         domain.KindSignIn,
}

func TestEveryOutcomeHasADecidedKind(t *testing.T) {
	for _, o := range domain.AllOutcomes() {
		want, decided := outcomeKinds[o]
		if !decided {
			t.Errorf("%s: not decided whether it is a call and whether it worked", o)
			continue
		}
		if got := o.Kind(); got != want {
			t.Errorf("%s: got %q want %q", o, got, want)
		}
	}
	if got := domain.CallOutcome("new").Kind(); got != domain.KindUndecided {
		t.Errorf("an outcome nobody decided: %q", got)
	}
}

func TestOutcomeSetsOfTheSummary(t *testing.T) {
	var counted, failed, signIn []domain.CallOutcome
	for _, o := range domain.AllOutcomes() {
		k := outcomeKinds[o]
		if k != domain.KindInterim {
			counted = append(counted, o)
		}
		if k != domain.KindInterim && k != domain.KindWorked {
			failed = append(failed, o)
		}
		if k == domain.KindSignIn {
			signIn = append(signIn, o)
		}
	}
	for _, c := range []struct {
		name      string
		got, want []domain.CallOutcome
	}{
		{"counted", domain.CountedOutcomes(), counted},
		{"failed", domain.FailedOutcomes(), failed},
		{"sign in", domain.OutcomesOfKind(domain.KindSignIn), signIn},
		{"timeout", domain.OutcomesOfKind(domain.KindTimeout), []domain.CallOutcome{domain.OutcomeTimeout}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, c.got, c.want)
		}
	}
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestUsageWeekIsSevenDaysOfTheZoneEndingToday(t *testing.T) {
	// 23:30 UTC on 25 December is already the 26th in Belgrade and still the 25th in New York.
	now := time.Date(2026, 12, 25, 23, 30, 0, 0, time.UTC)
	for _, c := range []struct {
		zone, first, last string
		from, to          time.Time
	}{
		{"UTC", "2026-12-19", "2026-12-25", time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)},
		{"Europe/Belgrade", "2026-12-20", "2026-12-26", time.Date(2026, 12, 19, 23, 0, 0, 0, time.UTC), time.Date(2026, 12, 26, 23, 0, 0, 0, time.UTC)},
		{"America/New_York", "2026-12-19", "2026-12-25", time.Date(2026, 12, 19, 5, 0, 0, 0, time.UTC), time.Date(2026, 12, 26, 5, 0, 0, 0, time.UTC)},
		{"Pacific/Kiritimati", "2026-12-20", "2026-12-26", time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC), time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)},
	} {
		w := domain.UsageWeekOf(now, zone(t, c.zone))
		if w.Days[0] != c.first || w.Days[domain.UsageDays-1] != c.last || len(w.Days) != 7 {
			t.Errorf("%s: days %v", c.zone, w.Days)
		}
		if !w.Bounds[0].Equal(c.from) || !w.Bounds[domain.UsageDays].Equal(c.to) {
			t.Errorf("%s: from %s to %s", c.zone, w.Bounds[0], w.Bounds[domain.UsageDays])
		}
	}
}

// A day starts at its first instant, also when the clocks change on it, at midnight included.
func TestUsageWeekOverAClockChange(t *testing.T) {
	for _, c := range []struct {
		name, zone, day string
		start           time.Time
		length          time.Duration
	}{
		{"spring, a day of 23 hours", "Europe/Belgrade", "2026-03-29", time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC), 23 * time.Hour},
		{"autumn, a day of 25 hours", "Europe/Belgrade", "2026-10-25", time.Date(2026, 10, 24, 22, 0, 0, 0, time.UTC), 25 * time.Hour},
		{"midnight does not exist, the day starts at 01:00", "America/Santiago", "2026-09-06", time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC), 23 * time.Hour},
		{"midnight comes twice, the first one starts the day", "Asia/Amman", "2021-10-29", time.Date(2021, 10, 28, 21, 0, 0, 0, time.UTC), 25 * time.Hour},
		{"23:00 comes twice, the day before is longer", "America/Santiago", "2026-04-04", time.Date(2026, 4, 4, 3, 0, 0, 0, time.UTC), 25 * time.Hour},
	} {
		noon, err := time.ParseInLocation("2006-01-02 15:04", c.day+" 12:00", zone(t, c.zone))
		if err != nil {
			t.Fatal(err)
		}
		// Three days later the day is inside the week, not at its edge.
		w := domain.UsageWeekOf(noon.AddDate(0, 0, 3), noon.Location())
		i := slices.Index(w.Days[:], c.day)
		if i != 3 {
			t.Errorf("%s: %s is not the fourth of %v", c.name, c.day, w.Days)
			continue
		}
		if !w.Bounds[i].Equal(c.start) || w.Bounds[i+1].Sub(w.Bounds[i]) != c.length {
			t.Errorf("%s: starts %s and lasts %s, want %s and %s", c.name, w.Bounds[i].UTC(), w.Bounds[i+1].Sub(w.Bounds[i]), c.start, c.length)
		}
	}
}
