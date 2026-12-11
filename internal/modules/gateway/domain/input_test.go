package domain_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

func TestInputStateRoundTripAndAccepts(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	bind := domain.InputState{UserID: "u1", Via: "token", TokenID: "t1", Ref: "s.echo", ArgsDigest: "d1"}
	first := domain.NextInputState(nil, now, bind, kernel.NewSecret("up-1"))
	got, err := domain.DecodeInputState(first.Encode())
	if err != nil || got.UpstreamState.Reveal() != "up-1" || got.Round != 1 || !got.ExpiresAt.Equal(now.Add(10*time.Minute)) || !got.StartedAt.Equal(now) {
		t.Fatalf("decoded %+v %v", got, err)
	}
	ok := func(s domain.InputState, at time.Time, u, via, tok, ref, d string) bool {
		return s.Accepts(at, u, via, tok, ref, d)
	}
	if !ok(got, now.Add(time.Minute), "u1", "token", "t1", "s.echo", "d1") {
		t.Fatal("the same caller is refused")
	}
	for name, refused := range map[string]bool{
		"user":    ok(got, now, "u2", "token", "t1", "s.echo", "d1"),
		"via":     ok(got, now, "u1", "oauth", "t1", "s.echo", "d1"),
		"token":   ok(got, now, "u1", "token", "t2", "s.echo", "d1"),
		"ref":     ok(got, now, "u1", "token", "t1", "s.other", "d1"),
		"digest":  ok(got, now, "u1", "token", "t1", "s.echo", "d2"),
		"expired": ok(got, now.Add(10*time.Minute), "u1", "token", "t1", "s.echo", "d1"),
	} {
		if refused {
			t.Errorf("%s: accepted", name)
		}
	}
	// The gateway issues states up to round MaxInputRounds; the retry of the last is still
	// accepted (it may finish), a later round never was issued.
	last := got
	last.Round = domain.MaxInputRounds
	if !last.Accepts(now, "u1", "token", "t1", "s.echo", "d1") {
		t.Fatal("round 10 refused")
	}
	last.Round = domain.MaxInputRounds + 1
	if last.Accepts(now, "u1", "token", "t1", "s.echo", "d1") {
		t.Fatal("round 11 accepted")
	}
	noState := domain.NextInputState(nil, now, bind, kernel.Secret{})
	if d, _ := domain.DecodeInputState(noState.Encode()); d.UpstreamState.IsSet() {
		t.Fatal("an absent upstream state came back set")
	}
}

func TestNextInputStateKeepsTheFirstExpiry(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	first := domain.NextInputState(nil, now, domain.InputState{UserID: "u"}, kernel.Secret{})
	second := domain.NextInputState(&first, now.Add(9*time.Minute), domain.InputState{UserID: "u"}, kernel.NewSecret("x"))
	if second.Round != 2 || !second.ExpiresAt.Equal(first.ExpiresAt) || !second.StartedAt.Equal(first.StartedAt) {
		t.Fatalf("second %+v", second)
	}
	if domain.RoundOf(nil) != 1 || domain.RoundOf(&second) != 3 {
		t.Fatal("RoundOf")
	}
}

func TestDecodeInputStateRefusals(t *testing.T) {
	for _, in := range []string{``, `{}`, `{"v":2,"p":1,"r":1}`, `{"v":1,"p":2,"r":1}`, `{"v":1,"p":1,"r":0}`, `{"v":1,"p":1,"r":1,"x":1}`, `[]`} {
		if _, err := domain.DecodeInputState([]byte(in)); err == nil {
			t.Errorf("%s decoded", in)
		}
	}
}

func TestParseInputRequired(t *testing.T) {
	long := make([]byte, domain.MaxUpstreamRequestState+1)
	for i := range long {
		long[i] = 'a'
	}
	cases := []struct {
		in        string
		ok        bool
		reqs      string
		withState bool
	}{
		{`{"resultType":"input_required","inputRequests":{"a":{"method":"elicitation/create","params":{"message":"x"}}},"requestState":"s"}`, true, `{"a":{"method":"elicitation/create","params":{"message":"x"}}}`, true},
		{`{"resultType":"input_required","requestState":"only"}`, true, "", true},
		{`{"resultType":"input_required","inputRequests":{}}`, true, `{}`, false},
		{`{"resultType":"input_required"}`, false, "", false},
		{`{"inputRequests":[]}`, false, "", false},
		{`{"inputRequests":{"a":1}}`, false, "", false},
		{`{"inputRequests":{"a":{"params":{}}}}`, false, "", false},
		{`{"inputRequests":{"a":{"method":"elicitation/create","params":{"mode":3}}}}`, false, "", false},
		{`{"requestState":1}`, false, "", false},
		{`{"requestState":"` + string(long) + `"}`, false, "", false},
		{`[]`, false, "", false},
	}
	for _, c := range cases {
		got, ok := domain.ParseInputRequired([]byte(c.in))
		if ok != c.ok || string(got.InputRequests) != c.reqs || got.UpstreamState.IsSet() != c.withState {
			t.Errorf("%.80s: %v %s %v", c.in, ok, got.InputRequests, got.UpstreamState.IsSet())
		}
	}
	if domain.ResultTypeOf([]byte(`{"resultType":"task"}`)) != "task" || domain.ResultTypeOf([]byte(`{"resultType":1}`)) != "" || domain.ResultTypeOf([]byte(`x`)) != "" {
		t.Fatal("ResultTypeOf")
	}
}

func TestInputRequestsAllowed(t *testing.T) {
	el := func(mode string) string {
		if mode == "" {
			return `{"q":{"method":"elicitation/create","params":{"message":"m"}}}`
		}
		return `{"q":{"method":"elicitation/create","params":{"mode":"` + mode + `","message":"m"}}}`
	}
	sampling := `{"q":{"method":"sampling/createMessage","params":{}}}`
	roots := `{"q":{"method":"roots/list"}}`
	cases := []struct {
		reqs, caps string
		want       bool
	}{
		{el(""), `{"elicitation":{}}`, true},
		{el("form"), `{"elicitation":{"form":{}}}`, true},
		{el(""), `{"elicitation":{"url":{}}}`, false},
		{el("url"), `{"elicitation":{}}`, false},
		{el("url"), `{"elicitation":{"url":{}}}`, true},
		{el("other"), `{"elicitation":{"form":{},"url":{}}}`, false},
		{el(""), `{}`, false},
		{el(""), `{"elicitation":true}`, false},
		{sampling, `{"elicitation":{}}`, false},
		{sampling, `{"sampling":{}}`, true},
		{roots, `{"roots":{}}`, true},
		{roots, `null`, false},
		{`{"q":{"method":"tools/call"}}`, `{"elicitation":{},"sampling":{},"roots":{}}`, false},
		{`{"a":` + el("")[5:len(el(""))-1] + `,"b":{"method":"roots/list"}}`, `{"elicitation":{}}`, false},
		{`[]`, `{"elicitation":{}}`, false},
	}
	for _, c := range cases {
		if got := domain.InputRequestsAllowed(json.RawMessage(c.reqs), json.RawMessage(c.caps)); got != c.want {
			t.Errorf("%s with %s: %v", c.reqs, c.caps, got)
		}
	}
	if !domain.InputRequestsAllowed(nil, nil) {
		t.Fatal("absent requests refused")
	}
}

func TestUpstreamCapabilities(t *testing.T) {
	cases := map[string]string{
		``:     `{}`,
		`null`: `{}`,
		`{"experimental":{"x":{}},"roots":{},"elicitation":{ "form" : {} },"sampling":{"tools":{}},"extensions":{"other/x":{},"io.modelcontextprotocol/tasks":{}}}`: `{"elicitation":{"form":{}},"sampling":{"tools":{}},"roots":{},"extensions":{"io.modelcontextprotocol/tasks":{}}}`,
		`{"elicitation":true,"extensions":{"other/x":{}}}`: `{}`,
	}
	for in, want := range cases {
		if got := domain.UpstreamCapabilities(json.RawMessage(in)); string(got) != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
	if domain.TasksDeclared(json.RawMessage(`{"extensions":{"io.modelcontextprotocol/tasks":true}}`)) {
		t.Fatal("a non-object extension counts")
	}
}

func TestInputTexts(t *testing.T) {
	if domain.TextInputUnsupported("Git") != "Git asked for input your client cannot provide." ||
		domain.TextInputLegacyAgent("Git") != "Git asked for user input, which your client's protocol version does not support." ||
		domain.TextInputKeptAsking("Git") != "Git kept asking for input; the call was stopped." {
		t.Fatal("texts")
	}
}
