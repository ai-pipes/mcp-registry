//go:build compat

package compat_test

// The cap on a person's call_tool calls in flight (MCP_MAX_CONCURRENT_PER_USER, 2.1; decided
// deviation concurrent-call-limit): the reference runs every call; the image under test refuses a
// call over the cap at once, before credentials and the daily limit, with a fixed text, and logs
// it denied:quota. Other people are not affected, and a finished call gives its slot back. Each
// subtest boots a stack of its own: the harness turns the cap off on every other stack (see
// harness.Start), so the default is judged only here.

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// gwcHold is how long the fake upstream holds every call, so all calls of a burst are in flight
// together (well under the server's 5 s timeout).
const gwcHold = 3 * time.Second

// gwcAnswer is one call of a burst: the answer and how long it took.
type gwcAnswer struct {
	res  *mcp.CallToolResult
	took time.Duration
}

// gwcBurst sends one call_tool per session, all at once, and returns the answers in session order.
func gwcBurst(t *testing.T, sessions []*mcp.ClientSession, ref string) []gwcAnswer {
	t.Helper()
	out := make([]gwcAnswer, len(sessions))
	errs := make([]error, len(sessions))
	var wg sync.WaitGroup
	for i, sess := range sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "call_tool", Arguments: map[string]any{"tool": ref, "arguments": map[string]any{"text": "hi"}}})
			out[i], errs[i] = gwcAnswer{res: res, took: time.Since(start)}, err
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d: protocol error %v", i, err)
		}
	}
	return out
}

func gwcRepeat(sess *mcp.ClientSession, n int) []*mcp.ClientSession {
	return slices.Repeat([]*mcp.ClientSession{sess}, n)
}

// gwcSplit counts the echo answers and the refusals with exactly want; anything else fails.
func gwcSplit(t *testing.T, answers []gwcAnswer, want string) (ok, refused []gwcAnswer) {
	t.Helper()
	for i, a := range answers {
		switch {
		case !a.res.IsError && catalogText(a.res) == `{"text":"hi"}`:
			ok = append(ok, a)
		case a.res.IsError && catalogText(a.res) == want:
			refused = append(refused, a)
		default:
			t.Fatalf("call %d: isError %v %q, want the echo or %q", i, a.res.IsError, catalogText(a.res), want)
		}
	}
	return ok, refused
}

func gwcUserOutcomes(t *testing.T, s *harness.Stack, slug, userID string) []string {
	t.Helper()
	got := gwOutcomes(gwRowsWhere(t, s, "server = $1 and user_id = $2::uuid", slug, userID))
	slices.Sort(got)
	return got
}

func TestGatewayConcurrentCallLimit(t *testing.T) {
	t.Run("MCP_MAX_CONCURRENT_PER_USER=2: the third call of one person is refused at once, another person is not", func(t *testing.T) {
		s := harness.Start(t, harness.Options{Env: map[string]string{"MCP_MAX_CONCURRENT_PER_USER": "2"}})
		admin := s.Admin(t)
		led := newMCPLedger(t, s)
		alice, bob := gwNewPerson(t, s, led), gwNewPerson(t, s, led)
		e := gwNewServer(t, led, admin, nil, "none", fakes.WithDailyLimit(10))
		e.up.Delay(gwcHold)

		// Alice's three calls and Bob's one, all at once: Bob's is last.
		answers := gwcBurst(t, append(gwcRepeat(alice.mcp, 3), bob.mcp), e.ref("echo"))
		const tooMany = "Too many calls in progress for you (limit 2). Try again when one finishes."
		aliceOK, aliceRefused := gwcSplit(t, answers[:3], tooMany)
		bobOK, _ := gwcSplit(t, answers[3:], tooMany)
		if len(bobOK) != 1 {
			t.Fatal("Bob's call was refused because of Alice's calls")
		}
		if s.Fixed(harness.DevConcurrentCallLimit) {
			if len(aliceOK) != 2 || len(aliceRefused) != 1 {
				t.Fatalf("Alice: %d answered, %d refused; want 2 and 1", len(aliceOK), len(aliceRefused))
			}
			if took := aliceRefused[0].took; took >= gwcHold-time.Second {
				t.Fatalf("the refusal took %s: it must not wait for a call in flight (upstream holds %s)", took, gwcHold)
			}
			if got, want := gwcUserOutcomes(t, s, e.slug, alice.id), []string{"denied:quota", "ok", "ok"}; !slices.Equal(got, want) {
				t.Fatalf("Alice's call log outcomes %v, want %v", got, want)
			}
			if n := len(e.up.Calls()); n != 3 {
				t.Fatalf("%d calls reached the upstream, want 3 (the refused one never does)", n)
			}
			if n := gwQuotaCount(t, s, alice.id, e.slug); n != 2 {
				t.Fatalf("Alice's daily counter %d, want 2 (the refused call spends no quota)", n)
			}
		} else {
			if len(aliceOK) != 3 {
				t.Fatalf("Alice: %d of 3 answered, want all (the reference has no cap)", len(aliceOK))
			}
			if got, want := gwcUserOutcomes(t, s, e.slug, alice.id), []string{"ok", "ok", "ok"}; !slices.Equal(got, want) {
				t.Fatalf("Alice's call log outcomes %v, want %v", got, want)
			}
			if n := len(e.up.Calls()); n != 4 {
				t.Fatalf("%d calls reached the upstream, want 4", n)
			}
		}
		if got := gwcUserOutcomes(t, s, e.slug, bob.id); !slices.Equal(got, []string{"ok"}) {
			t.Fatalf("Bob's call log outcomes %v, want [ok]", got)
		}

		// Every call has ended, so both slots are free again: two more at once both answer.
		e.up.Reset()
		e.up.Delay(gwcHold)
		again, refused := gwcSplit(t, gwcBurst(t, gwcRepeat(alice.mcp, 2), e.ref("echo")), tooMany)
		if len(again) != 2 || len(refused) != 0 {
			t.Fatalf("after the burst: %d answered, %d refused; want 2 and 0 (a finished call gives its slot back)", len(again), len(refused))
		}
	})

	t.Run("unset: eight calls of one person in flight at once, not nine", func(t *testing.T) {
		s := harness.Start(t, harness.Options{Unset: []string{"MCP_MAX_CONCURRENT_PER_USER"}})
		admin := s.Admin(t)
		led := newMCPLedger(t, s)
		alice := gwNewPerson(t, s, led)
		e := gwNewServer(t, led, admin, nil, "none")
		e.up.Delay(gwcHold)

		ok, refused := gwcSplit(t, gwcBurst(t, gwcRepeat(alice.mcp, 9), e.ref("echo")), "Too many calls in progress for you (limit 8). Try again when one finishes.")
		want := []string{"ok", "ok", "ok", "ok", "ok", "ok", "ok", "ok", "ok"}
		if s.Fixed(harness.DevConcurrentCallLimit) {
			if len(ok) != 8 || len(refused) != 1 {
				t.Fatalf("%d answered, %d refused; want 8 and 1 (the default cap is 8)", len(ok), len(refused))
			}
			want = append([]string{"denied:quota"}, want[1:]...)
		} else if len(ok) != 9 {
			t.Fatalf("%d of 9 answered, want all (the reference has no cap)", len(ok))
		}
		if got := gwcUserOutcomes(t, s, e.slug, alice.id); !slices.Equal(got, want) {
			t.Fatalf("call log outcomes %v, want %v", got, want)
		}
		if n := len(e.up.Calls()); n != len(ok) {
			t.Fatalf("%d calls reached the upstream, want %d", n, len(ok))
		}
	})
}
