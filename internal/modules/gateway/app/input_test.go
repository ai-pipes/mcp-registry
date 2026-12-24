package app_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// fakeEnvelopes keeps what it sealed in memory: an envelope is "env-<n>"; anything else does not open.
type fakeEnvelopes struct {
	mu      sync.Mutex
	sealed  map[string]sealedEnvelope
	sealErr error
	// realSize pads an envelope to the length the real one has: base64url of the version and
	// purpose bytes and the AES-GCM seal (12-byte nonce, 16-byte tag) of the payload.
	realSize bool
	digests  int
}

type sealedEnvelope struct {
	p       domain.EnvelopePurpose
	payload []byte
}

func (f *fakeEnvelopes) Seal(p domain.EnvelopePurpose, payload []byte) (kernel.Secret, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sealErr != nil {
		return kernel.Secret{}, f.sealErr
	}
	if f.sealed == nil {
		f.sealed = map[string]sealedEnvelope{}
	}
	id := fmt.Sprintf("env-%d", len(f.sealed)+1)
	if f.realSize {
		id += strings.Repeat("~", max(0, base64.RawURLEncoding.EncodedLen(2+12+len(payload)+16)-len(id)))
	}
	f.sealed[id] = sealedEnvelope{p, append([]byte(nil), payload...)}
	return kernel.NewSecret(id), nil
}

func (f *fakeEnvelopes) Open(p domain.EnvelopePurpose, env kernel.Secret) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !env.IsSet() {
		return nil, false
	}
	e, ok := f.sealed[env.Reveal()]
	if !ok || e.p != p {
		return nil, false
	}
	return e.payload, true
}

// Digest is a stand-in (FNV-1a): the tests need only that equal input digests equal.
func (f *fakeEnvelopes) Digest(b []byte) string {
	f.mu.Lock()
	f.digests++
	f.mu.Unlock()
	h := fnv.New64a()
	_, _ = h.Write(b)
	return fmt.Sprintf("%016x", h.Sum64())
}

// state reads what an envelope sealed.
func (f *fakeEnvelopes) state(t *testing.T, env kernel.Secret) domain.InputState {
	t.Helper()
	payload, ok := f.Open(domain.PurposeInput, env)
	if !ok {
		t.Fatalf("envelope %v does not open", env)
	}
	s, err := domain.DecodeInputState(payload)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const elicit = `{"resultType":"input_required","inputRequests":{"q":{"method":"elicitation/create","params":{"message":"Which repo?","requestedSchema":{"type":"object"}}}},"requestState":"up-1"}`

func modernCaps() json.RawMessage {
	return json.RawMessage(`{"elicitation":{},"experimental":{"x":{}}}`)
}

func inputHarness() (*harness, *fakeEnvelopes) {
	h := newHarness()
	env := &fakeEnvelopes{}
	h.d.Envelopes = env
	h.cat.servers["gitea"].DailyLimit = ip(100)
	return h, env
}

func (h *harness) round(cmd app.CallToolCommand) (app.CallToolAnswer, error) {
	if cmd.Principal.UserID == "" {
		cmd.Principal = h.alice
	}
	if cmd.Ref == "" {
		cmd.Ref = "gitea.create_issue"
	}
	if cmd.ClientCapabilities == nil {
		cmd.ClientCapabilities = modernCaps()
	}
	return app.CallTool(context.Background(), h.d, cmd)
}

func modernStep(body string) upstreamStep {
	return upstreamStep{result: json.RawMessage(body), modern: true}
}

func TestInputRequiredIsRelayedWithASealedState(t *testing.T) {
	h, env := inputHarness()
	h.up.steps = []upstreamStep{modernStep(elicit)}
	a, err := h.round(app.CallToolCommand{Arguments: json.RawMessage(`{"b":1,"a":2}`)})
	if err != nil || a.InputRequired == nil {
		t.Fatalf("answer %+v %v", a, err)
	}
	if got := string(a.InputRequired.InputRequests); got != `{"q":{"method":"elicitation/create","params":{"message":"Which repo?","requestedSchema":{"type":"object"}}}}` {
		t.Fatalf("inputRequests %s", got)
	}
	s := env.state(t, a.InputRequired.RequestState)
	if s.Round != 1 || s.UpstreamState.Reveal() != "up-1" || s.UserID != "u-alice" || s.Via != string(identity.ViaToken) || s.TokenID != "t-1" ||
		s.Ref != "gitea.create_issue" || !s.ExpiresAt.Equal(epoch.Add(10*time.Minute)) {
		t.Fatalf("state %+v", s)
	}
	h.wantOneRow(t, domain.OutcomeInputRequired)
	if len(h.quota.requests) != 1 {
		t.Fatalf("quota %d", len(h.quota.requests))
	}
	// the upstream saw only the relayed capabilities, and no retry fields on a first round
	c := h.up.calls[0].call
	if string(c.ClientCapabilities) != `{"elicitation":{}}` || c.InputResponses != nil || c.RequestState.IsSet() {
		t.Fatalf("upstream call %+v", c)
	}
}

func TestRetryReachesTheUpstreamWithItsOwnState(t *testing.T) {
	h, _ := inputHarness()
	h.up.steps = []upstreamStep{modernStep(elicit), modernStep(`{"content":[{"type":"text","text":"done"}]}`)}
	first, err := h.round(app.CallToolCommand{Arguments: json.RawMessage(`{"a":1}`)})
	if err != nil || first.InputRequired == nil {
		t.Fatal(first, err)
	}
	responses := json.RawMessage(`{"q":{"action":"accept","content":{"repo":"x"}}}`)
	second, err := h.round(app.CallToolCommand{Arguments: json.RawMessage(`{"a":1.0}`), InputResponses: responses, RequestState: first.InputRequired.RequestState})
	if err != nil || second.InputRequired != nil || string(second.Result.JSON()) != `{"content":[{"type":"text","text":"done"}]}` {
		t.Fatalf("retry %+v %v", second, err)
	}
	c := h.up.calls[1].call
	if string(c.InputResponses) != string(responses) || c.RequestState.Reveal() != "up-1" {
		t.Fatalf("retry upstream call %+v", c)
	}
	if len(h.log.entries) != 2 || h.log.entries[1].Outcome != domain.OutcomeOK || len(h.quota.requests) != 2 {
		t.Fatalf("rows %+v quota %d", h.log.entries, len(h.quota.requests))
	}
}

func TestAnAbsentUpstreamStateStaysAbsent(t *testing.T) {
	h, _ := inputHarness()
	h.up.steps = []upstreamStep{modernStep(`{"resultType":"input_required","inputRequests":{}}`), modernStep(`{"content":[]}`)}
	first, _ := h.round(app.CallToolCommand{})
	if _, err := h.round(app.CallToolCommand{InputResponses: json.RawMessage(`{}`), RequestState: first.InputRequired.RequestState}); err != nil {
		t.Fatal(err)
	}
	if h.up.calls[1].call.RequestState.IsSet() {
		t.Fatal("a requestState was sent although the upstream gave none")
	}
}

func TestRetryRefusals(t *testing.T) {
	h, env := inputHarness()
	h.up.steps = []upstreamStep{modernStep(elicit)}
	first, err := h.round(app.CallToolCommand{Arguments: json.RawMessage(`{"a":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	good := first.InputRequired.RequestState
	s := env.state(t, good)
	reseal := func(f func(*domain.InputState)) kernel.Secret {
		c := s
		f(&c)
		e, _ := env.Seal(domain.PurposeInput, c.Encode())
		return e
	}
	task, _ := env.Seal(domain.PurposeTask, s.Encode())
	bob := identity.Principal{UserID: "u-bob", Role: identity.RoleMember, Via: identity.ViaToken, TokenID: "t-1"}
	session := identity.Principal{UserID: "u-alice", Role: identity.RoleMember, Via: identity.ViaSession}
	otherToken := identity.Principal{UserID: "u-alice", Role: identity.RoleMember, Via: identity.ViaToken, TokenID: "t-2"}
	h.addTool("gitea", "other")
	args := json.RawMessage(`{"a":1}`)
	cases := map[string]app.CallToolCommand{
		"other person":               {Principal: bob, Arguments: args, RequestState: good},
		"other via":                  {Principal: session, Arguments: args, RequestState: good},
		"other token":                {Principal: otherToken, Arguments: args, RequestState: good},
		"other ref":                  {Ref: "gitea.other", Arguments: args, RequestState: good},
		"other arguments":            {Arguments: json.RawMessage(`{"a":2}`), RequestState: good},
		"expired":                    {Arguments: args, RequestState: reseal(func(c *domain.InputState) { c.ExpiresAt = epoch })},
		"round 11":                   {Arguments: args, RequestState: reseal(func(c *domain.InputState) { c.Round = domain.MaxInputRounds + 1 })},
		"lone surrogate":             {Arguments: json.RawMessage(`{"a":"\ud800"}`), RequestState: good},
		"task purpose":               {Arguments: args, RequestState: task},
		"garbage":                    {Arguments: args, RequestState: kernel.NewSecret("nope")},
		"responses, no state":        {Arguments: args, InputResponses: json.RawMessage(`{}`)},
		"arguments not JSON numbers": {Arguments: json.RawMessage(`{"a":1e999}`), RequestState: good},
	}
	for name, cmd := range cases {
		calls, rows, quota := len(h.up.calls), len(h.log.entries), len(h.quota.requests)
		if _, err := h.round(cmd); !errors.Is(err, app.ErrInvalidRequestState) {
			t.Errorf("%s: err %v", name, err)
		}
		if len(h.up.calls) != calls || len(h.log.entries) != rows || len(h.quota.requests) != quota {
			t.Errorf("%s: something was done", name)
		}
	}
	h.d.Envelopes = nil
	if _, err := h.round(app.CallToolCommand{Arguments: args, RequestState: good}); !errors.Is(err, app.ErrInvalidRequestState) {
		t.Errorf("no envelopes: %v", err)
	}
}

// At most MaxInputRounds (10) input_required answers are relayed: the tenth is, the eleventh ask
// is stopped.
func TestEveryRoundSpendsQuotaTheTenthIsRelayedAndTheEleventhStops(t *testing.T) {
	h, env := inputHarness()
	h.up.steps = []upstreamStep{modernStep(elicit)}
	a, err := h.round(app.CallToolCommand{})
	for i := 2; i <= domain.MaxInputRounds+1; i++ {
		if err != nil || a.InputRequired == nil {
			t.Fatalf("round %d: %+v %v", i-1, a, err)
		}
		if got := env.state(t, a.InputRequired.RequestState); got.Round != i-1 || !got.ExpiresAt.Equal(epoch.Add(10*time.Minute)) {
			t.Fatalf("round %d state %+v", i-1, got)
		}
		a, err = h.round(app.CallToolCommand{InputResponses: json.RawMessage(`{}`), RequestState: a.InputRequired.RequestState})
	}
	if err != nil || a.InputRequired != nil {
		t.Fatalf("round 11: %+v %v", a, err)
	}
	wantText(t, a.Result, "Gitea kept asking for input; the call was stopped.")
	rounds := domain.MaxInputRounds + 1
	if len(h.quota.requests) != rounds || len(h.log.entries) != rounds || h.log.entries[9].Outcome != domain.OutcomeInputRequired || h.log.entries[10].Outcome != domain.OutcomeUpstreamError {
		t.Fatalf("quota %d rows %d", len(h.quota.requests), len(h.log.entries))
	}
}

func TestUndeclaredOrMalformedInputRequestIsRefused(t *testing.T) {
	cases := map[string]upstreamStep{
		"sampling undeclared": modernStep(`{"resultType":"input_required","inputRequests":{"s":{"method":"sampling/createMessage","params":{}}}}`),
		"neither field":       modernStep(`{"resultType":"input_required"}`),
	}
	for name, step := range cases {
		h, _ := inputHarness()
		h.up.steps = []upstreamStep{step}
		a, err := h.round(app.CallToolCommand{})
		if err != nil || a.InputRequired != nil {
			t.Fatalf("%s: %+v %v", name, a, err)
		}
		wantText(t, a.Result, "Gitea asked for input your client cannot provide.")
		h.wantOneRow(t, domain.OutcomeUpstreamError)
	}
	h, _ := inputHarness()
	h.d.Envelopes = nil
	h.up.steps = []upstreamStep{modernStep(elicit)}
	a, _ := h.round(app.CallToolCommand{})
	wantText(t, a.Result, "Gitea asked for input your client cannot provide.")
}

func TestASealFailureIsUnexpected(t *testing.T) {
	h, env := inputHarness()
	env.sealErr = errors.New("box down")
	h.up.steps = []upstreamStep{modernStep(elicit)}
	if _, err := h.round(app.CallToolCommand{}); err == nil {
		t.Fatal("no error")
	}
	h.wantOneRow(t, domain.OutcomeTransportError)
}

// The retry after a 401 carries the same capabilities and retry fields.
func TestTheRetryAfterA401CarriesTheSameOptions(t *testing.T) {
	h, _ := inputHarness()
	h.addServer("yt", "YouTrack", oauthAuth, nil)
	h.addTool("yt", "find")
	h.creds.results = append(h.creds.results, h.creds.results[0])
	h.creds.results[1].Secret = kernel.NewSecret("tok-2")
	h.up.steps = []upstreamStep{unauthorized(), modernStep(`{"content":[]}`)}
	if _, err := h.round(app.CallToolCommand{Ref: "yt.find"}); err != nil {
		t.Fatal(err)
	}
	if len(h.up.calls) != 2 || string(h.up.calls[1].call.ClientCapabilities) != `{"elicitation":{}}` {
		t.Fatalf("calls %+v", h.up.calls)
	}
}

// An upstream state that fits MaxUpstreamRequestState raw but whose sealed envelope would pass
// MaxEnvelopeChars (JSON escapes every quote) is answered as an oversized state: the agent never
// gets an envelope its retry would be refused with.
func TestAStateWhoseEnvelopeWouldBeTooLongIsRefused(t *testing.T) {
	h, env := inputHarness()
	env.realSize = true
	quotes, err := json.Marshal(strings.Repeat(`"`, 60*1024)) // 60 KiB raw, 120 KiB escaped
	if err != nil {
		t.Fatal(err)
	}
	h.up.steps = []upstreamStep{modernStep(`{"resultType":"input_required","inputRequests":{"q":{"method":"elicitation/create","params":{}}},"requestState":` + string(quotes) + `}`)}
	a, err := h.round(app.CallToolCommand{})
	if err != nil || a.InputRequired != nil {
		t.Fatalf("%+v %v", a, err)
	}
	wantText(t, a.Result, "Gitea asked for input your client cannot provide.")
	h.wantOneRow(t, domain.OutcomeUpstreamError)
	// the same length of plain letters fits
	h2, env2 := inputHarness()
	env2.realSize = true
	h2.up.steps = []upstreamStep{modernStep(`{"resultType":"input_required","inputRequests":{"q":{"method":"elicitation/create","params":{}}},"requestState":"` + strings.Repeat("a", 60*1024) + `"}`)}
	if a, err := h2.round(app.CallToolCommand{}); err != nil || a.InputRequired == nil || len(a.InputRequired.RequestState.Reveal()) > domain.MaxEnvelopeChars {
		t.Fatalf("plain state: %+v %v", a, err)
	}
}

// A first round whose arguments RFC 8785 cannot canonicalize (a lone surrogate) cannot be bound to
// a state: an input request is answered as one the client cannot provide.
func TestALoneSurrogateInTheArgumentsCannotBeBound(t *testing.T) {
	h, _ := inputHarness()
	h.up.steps = []upstreamStep{modernStep(elicit)}
	a, err := h.round(app.CallToolCommand{Arguments: json.RawMessage(`{"a":"\ud800"}`)})
	if err != nil || a.InputRequired != nil {
		t.Fatalf("%+v %v", a, err)
	}
	wantText(t, a.Result, "Gitea asked for input your client cannot provide.")
	h.wantOneRow(t, domain.OutcomeUpstreamError)
}

// The digest of the arguments is computed only to issue or open a state, never for a call that
// needs neither.
func TestTheDigestIsComputedOnlyWhenNeeded(t *testing.T) {
	h, env := inputHarness()
	if _, err := h.round(app.CallToolCommand{Arguments: json.RawMessage(`{"a":1}`)}); err != nil {
		t.Fatal(err)
	}
	if env.digests != 0 {
		t.Fatalf("a plain call computed %d digests", env.digests)
	}
	h.up.steps = []upstreamStep{modernStep(elicit)}
	a, err := h.round(app.CallToolCommand{Arguments: json.RawMessage(`{"a":1}`)})
	if err != nil || a.InputRequired == nil || env.digests != 1 {
		t.Fatalf("issuing: %+v %v, %d digests", a, err, env.digests)
	}
	h.up.steps = []upstreamStep{okResult(`{"content":[]}`)}
	if _, err := h.round(app.CallToolCommand{Arguments: json.RawMessage(`{"a":1}`), InputResponses: json.RawMessage(`{}`), RequestState: a.InputRequired.RequestState}); err != nil || env.digests != 2 {
		t.Fatalf("retry: %v, %d digests", err, env.digests)
	}
}

// resultType means something only in the 2026-07-28 era: a classic upstream's result that carries
// one is projected as 2.4.0 did, for a modern agent too.
func TestAClassicUpstreamsResultTypeIsProjected(t *testing.T) {
	for name, body := range map[string]string{
		"input_required": `{"resultType":"input_required","content":[{"type":"text","text":"x"}],"inputRequests":{"q":{"method":"elicitation/create","params":{}}},"requestState":"s"}`,
		"task":           `{"resultType":"task","content":[{"type":"text","text":"x"}],"taskId":"up-7","status":"working","createdAt":"c","lastUpdatedAt":"l"}`,
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := inputHarness()
			h.up.steps = []upstreamStep{okResult(body)}
			a, err := h.round(app.CallToolCommand{ClientCapabilities: json.RawMessage(`{"elicitation":{},"extensions":{"io.modelcontextprotocol/tasks":{}}}`)})
			if err != nil || a.InputRequired != nil || a.Task != nil {
				t.Fatalf("%+v %v", a, err)
			}
			if got := string(a.Result.JSON()); got != `{"content":[{"type":"text","text":"x"}]}` {
				t.Fatalf("result %s", got)
			}
			h.wantOneRow(t, domain.OutcomeOK)
		})
	}
}

// A tool closed to the person between two rounds is not_found on the retry, however good its state.
func TestARetryOfAToolNoLongerUsableIsNotFound(t *testing.T) {
	h, _ := inputHarness()
	h.up.steps = []upstreamStep{modernStep(elicit)}
	first, err := h.round(app.CallToolCommand{Arguments: json.RawMessage(`{}`)})
	if err != nil || first.InputRequired == nil {
		t.Fatal(first, err)
	}
	delete(h.cat.tools, "gitea.create_issue")
	second, err := h.round(app.CallToolCommand{Arguments: json.RawMessage(`{}`), InputResponses: json.RawMessage(`{}`), RequestState: first.InputRequired.RequestState})
	if err != nil || second.InputRequired != nil || len(h.up.calls) != 1 || h.log.entries[1].Outcome != domain.OutcomeDeniedNotFound {
		t.Fatalf("retry %+v %v, %d upstream calls, rows %+v", second, err, len(h.up.calls), h.log.entries)
	}
}
