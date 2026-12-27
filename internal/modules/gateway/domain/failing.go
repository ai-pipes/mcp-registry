package domain

import "time"

// FailingWindow is how far back the calls of a server are judged.
const FailingWindow = 24 * time.Hour

// minJudgedCalls is how many calls must have reached a server before their failures say anything.
const minJudgedCalls = 10

// ServerDay is what reached one server in the last FailingWindow: every call that ended there
// (ReachedOutcomes), and those of them that failed, by outcome.
type ServerDay struct {
	Server                              string
	Calls, Timeout, Transport, Upstream int
}

// Failed is the calls that did not work.
func (d ServerDay) Failed() int { return d.Timeout + d.Transport + d.Upstream }

// Failing reports whether an administrator should look at the server: a fifth of the calls got no
// answer, or half of them failed in any way. The limits differ because an error the server answered
// may be an ordinary "no such issue".
func (d ServerDay) Failing() bool {
	return d.Calls >= minJudgedCalls && ((d.Timeout+d.Transport)*5 >= d.Calls || d.Failed()*2 >= d.Calls)
}

// Reason is the most frequent failure; of equal ones the one that says most about the server.
func (d ServerDay) Reason() CallOutcome {
	switch {
	case d.Transport >= d.Timeout && d.Transport >= d.Upstream:
		return OutcomeTransportError
	case d.Timeout >= d.Upstream:
		return OutcomeTimeout
	default:
		return OutcomeUpstreamError
	}
}

// ReachedOutcomes are the outcomes of a call that got to the server and ended there. A refusal of
// the gateway (no sign-in, the daily limit, wrong arguments, no such tool) says nothing about the
// server, and an interim record is no call. transport_error alone is not proof: the log also has it
// when the shared secret is not set, the credential is unavailable or the gateway itself failed.
func ReachedOutcomes() []CallOutcome {
	return []CallOutcome{OutcomeOK, OutcomeCancelled, OutcomeTimeout, OutcomeTransportError, OutcomeUpstreamError}
}
