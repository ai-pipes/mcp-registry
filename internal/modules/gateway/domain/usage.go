package domain

import (
	"sort"
	"time"
)

// OutcomeKind is what an outcome counts as in the summaries: of a person's own calls and of
// everyone's.
type OutcomeKind string

// The kinds. A call failed unless it is interim or worked: KindSignIn and KindTimeout are failures
// whose reason the summary names.
const (
	// KindUndecided is an outcome Kind does not know; a test keeps it from happening.
	KindUndecided OutcomeKind = ""
	// KindInterim is a record of a call that has not ended yet. It does not count as a call.
	KindInterim OutcomeKind = "interim"
	KindWorked  OutcomeKind = "worked"
	KindFailed  OutcomeKind = "failed"
	KindSignIn  OutcomeKind = "sign_in"
	KindTimeout OutcomeKind = "timeout"
)

// Kind is what the outcome means to the person whose agent called.
func (o CallOutcome) Kind() OutcomeKind {
	switch o {
	case OutcomeOK, OutcomeCancelled:
		return KindWorked
	case OutcomeInputRequired, OutcomeTask:
		return KindInterim
	case OutcomeDeniedNeedsConnection, OutcomeDeniedExpired:
		return KindSignIn
	case OutcomeTimeout:
		return KindTimeout
	case OutcomeUpstreamError, OutcomeTransportError, OutcomeDeniedNotFound, OutcomeDeniedInvalidArgs, OutcomeDeniedQuota:
		return KindFailed
	default:
		return KindUndecided
	}
}

// OutcomesOfKind lists the outcomes of the given kinds, in the order of AllOutcomes.
func OutcomesOfKind(kinds ...OutcomeKind) []CallOutcome {
	var out []CallOutcome
	for _, o := range outcomes {
		for _, k := range kinds {
			if o.Kind() == k {
				out = append(out, o)
			}
		}
	}
	return out
}

// CountedOutcomes are the outcomes that count as a call.
func CountedOutcomes() []CallOutcome {
	return OutcomesOfKind(KindWorked, KindFailed, KindSignIn, KindTimeout)
}

// FailedOutcomes are the outcomes of a call that did not work, whatever the reason.
func FailedOutcomes() []CallOutcome {
	return OutcomesOfKind(KindFailed, KindSignIn, KindTimeout)
}

// UsageDays is how many calendar days the summary covers, today included.
const UsageDays = 7

// UsageWeek is the days of the summary, oldest first.
type UsageWeek struct {
	// Days are the calendar days, YYYY-MM-DD.
	Days [UsageDays]string
	// Bounds are the instants the days start at, and last the end of today: day i holds the
	// instants from Bounds[i] up to but not including Bounds[i+1].
	Bounds [UsageDays + 1]time.Time
}

// UsageWeekOf is the last UsageDays calendar days of zone, the last one holding now.
func UsageWeekOf(now time.Time, zone *time.Location) UsageWeek {
	var w UsageWeek
	first := civilDay(now, zone).AddDate(0, 0, 1-UsageDays)
	for i := range w.Bounds {
		day := first.AddDate(0, 0, i)
		w.Bounds[i] = startOfDay(day, zone)
		if i < UsageDays {
			w.Days[i] = day.Format(time.DateOnly)
		}
	}
	return w
}

// civilDay is the calendar day of t in zone, written as that day's midnight in UTC.
func civilDay(t time.Time, zone *time.Location) time.Time {
	y, m, d := t.In(zone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// startOfDay is the first instant of a civilDay in zone. time.Date does not give it when the clocks
// change at midnight: that midnight may not exist, or come twice. No zone is a whole day away from
// UTC, so the instant is searched for within a day of the UTC midnight; zones change on whole
// seconds.
func startOfDay(day time.Time, zone *time.Location) time.Time {
	const aDay = 24 * 60 * 60
	from := day.Add(-aDay * time.Second)
	n := sort.Search(2*aDay, func(s int) bool {
		return !civilDay(from.Add(time.Duration(s)*time.Second), zone).Before(day)
	})
	return from.Add(time.Duration(n) * time.Second)
}
