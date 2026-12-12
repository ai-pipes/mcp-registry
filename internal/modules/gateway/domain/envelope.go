package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The gateway's envelopes (design Parts C and D): state the agent carries between requests,
// sealed with the process's SecretBox. On the wire an envelope is base64url (no padding) of the
// version byte, the purpose byte and the sealed payload; the payload repeats both (inside the
// seal), so an envelope of one purpose is never read as the other.

// EnvelopePurpose says what an envelope is for.
type EnvelopePurpose byte

const (
	// PurposeInput is the requestState of a call_tool waiting for the person's input (Part C).
	PurposeInput EnvelopePurpose = 1
	// PurposeTask is the taskId of an upstream task (Part D).
	PurposeTask EnvelopePurpose = 2

	// EnvelopeVersion is the version byte of every envelope written now.
	EnvelopeVersion byte = 1
	// MaxEnvelopeChars bounds an envelope the agent presents; a longer one is refused unread.
	MaxEnvelopeChars = 131072
)

const (
	// InputExchangeTTL is how long an input exchange lasts from its first round (builder-check
	// answer 1: fixed at the first round, never extended).
	InputExchangeTTL = 10 * time.Minute
	// MaxInputRounds is the most input_required answers relayed to the agent in one call_tool; an
	// upstream still asking in the round after the last is stopped.
	MaxInputRounds = 10
	// MaxUpstreamRequestState bounds the upstream's own requestState the gateway keeps, in bytes.
	MaxUpstreamRequestState = 64 * 1024
	// MaxInputResponses bounds the agent's inputResponses, in bytes of its JSON.
	MaxInputResponses = 256 * 1024
)

// ErrBadEnvelope covers: a payload that is not one this version wrote for this purpose.
var ErrBadEnvelope = errors.New("envelope payload is not valid")

// InputState is the payload of a requestState envelope: who may retry (the person and the exact
// token or OAuth chain), which call (the ref and the digest of its arguments), until when, which
// round, and the upstream's own requestState.
type InputState struct {
	UserID     string
	Via        string
	TokenID    string
	Ref        string
	ArgsDigest string
	StartedAt  time.Time
	ExpiresAt  time.Time
	// Round is the round whose answer the envelope was issued with: 1 after the first call.
	Round int
	// UpstreamState is the upstream's requestState; unset when it sent none.
	UpstreamState kernel.Secret
}

// inputPayload is the sealed JSON of an InputState.
type inputPayload struct {
	V             int     `json:"v"`
	P             int     `json:"p"`
	UserID        string  `json:"u"`
	Via           string  `json:"via"`
	TokenID       string  `json:"t"`
	Ref           string  `json:"ref"`
	ArgsDigest    string  `json:"d"`
	StartedAt     int64   `json:"s"`
	ExpiresAt     int64   `json:"e"`
	Round         int     `json:"r"`
	UpstreamState *string `json:"us,omitempty"`
}

// Encode is the payload to seal.
func (s InputState) Encode() []byte {
	p := inputPayload{
		V: int(EnvelopeVersion), P: int(PurposeInput), UserID: s.UserID, Via: s.Via, TokenID: s.TokenID, Ref: s.Ref,
		ArgsDigest: s.ArgsDigest, StartedAt: s.StartedAt.UnixMilli(), ExpiresAt: s.ExpiresAt.UnixMilli(), Round: s.Round,
	}
	if s.UpstreamState.IsSet() {
		v := s.UpstreamState.Reveal()
		p.UpstreamState = &v
	}
	return mustMarshal(p)
}

// DecodeInputState reads a payload Encode wrote.
func DecodeInputState(b []byte) (InputState, error) {
	var p inputPayload
	if err := strictUnmarshal(b, &p); err != nil || p.V != int(EnvelopeVersion) || p.P != int(PurposeInput) || p.Round < 1 {
		return InputState{}, ErrBadEnvelope
	}
	s := InputState{
		UserID: p.UserID, Via: p.Via, TokenID: p.TokenID, Ref: p.Ref, ArgsDigest: p.ArgsDigest,
		StartedAt: time.UnixMilli(p.StartedAt).UTC(), ExpiresAt: time.UnixMilli(p.ExpiresAt).UTC(), Round: p.Round,
	}
	if p.UpstreamState != nil {
		s.UpstreamState = kernel.NewSecret(*p.UpstreamState)
	}
	return s, nil
}

// Accepts covers: a retry is accepted only from the same person over the same token or chain, for
// the same tool and arguments, before the exchange expires, for a state the gateway can have issued
// (rounds 1 to MaxInputRounds; the retry of the last may still finish, never ask again).
func (s InputState) Accepts(now time.Time, userID, via, tokenID, ref, digest string) bool {
	return s.UserID == userID && s.Via == via && s.TokenID == tokenID && s.Ref == ref && s.ArgsDigest == digest &&
		now.Before(s.ExpiresAt) && s.Round >= 1 && s.Round <= MaxInputRounds
}

// NextInputState is the state issued after a round that asked for input: the first round starts
// the exchange (now, now + InputExchangeTTL); a later one keeps its start and expiry and counts
// one more round. The binding fields come from the caller.
func NextInputState(prev *InputState, now time.Time, bind InputState, upstream kernel.Secret) InputState {
	next := bind
	next.UpstreamState = upstream
	if prev == nil {
		next.StartedAt, next.ExpiresAt, next.Round = now.UTC(), now.UTC().Add(InputExchangeTTL), 1
		return next
	}
	next.StartedAt, next.ExpiresAt, next.Round = prev.StartedAt, prev.ExpiresAt, prev.Round+1
	return next
}

// RoundOf is the round a call is: 1 without a state, else the state's round plus one.
func RoundOf(prev *InputState) int {
	if prev == nil {
		return 1
	}
	return prev.Round + 1
}

func mustMarshal(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic("gateway domain: payload does not encode: " + err.Error()) // plain strings and numbers always encode
	}
	return bytes.TrimRight(b.Bytes(), "\n")
}

func strictUnmarshal(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}
