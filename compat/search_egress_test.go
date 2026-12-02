//go:build compat

package compat_test

// The app reaches nothing outside its stack while it indexes and searches. ONNX Runtime 1.30.0,
// which both images load for the local embedder, carries Microsoft's 1DS telemetry on Linux, on by
// default: it posts to mobile.events.data.microsoft.com about ten seconds after the first session
// (onnxruntime/core/platform/posix/telemetry.cc of v1.30.0). The 1.x image could not complete
// such an upload only because it had no CA certificates; the 2.x image has them and switches the
// telemetry off (ORT_DISABLE_TELEMETRY before the environment is created). Not a golden and not a
// deviation: the reference must pass it too.

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// egressQuietWindow is how long the app is watched after its documents are embedded: the runtime
// is up by then, and its first upload attempt came about 10 s after the first session, retried at
// 5, 8, 15 and 30 s, when the telemetry was on (measured on the 2.0.0 image, the release that sent it).
const egressQuietWindow = 30 * time.Second

// egressCanary is a name only the scenario's own server registration looks up.
const egressCanary = "egress-canary.compat.test"

func TestSearchMakesNoUnexpectedOutboundConnections(t *testing.T) {
	trap := &harness.EgressTrap{}
	s := harness.Start(t, harness.Options{Egress: trap})
	admin := s.Admin(t)
	token := admin.Token(t, "egress")

	gitea := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.FixtureTools("gitea")})
	youtrack := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.FixtureTools("youtrack")})
	catalogRegister(t, admin, fakes.ServerInput(gitea, "gitea", "none", fakes.WithName("Gitea"), catalogWithDescription("Git hosting: repositories, pull requests")))
	catalogRegister(t, admin, fakes.ServerInput(youtrack, "youtrack", "none", fakes.WithName("YouTrack"), catalogWithDescription("Issue tracker")))
	catalogWaitDocs(t, s, "gitea", 61)
	catalogWaitDocs(t, s, "youtrack", 23)
	embedded := time.Now()

	c := s.MCP(t, token)
	for _, q := range catalogSearchQueries {
		catalogSearch(t, c, q.query, 10, []string{"gitea", "youtrack"})
	}

	// Whatever the app looked up so far, and anything until the window closes, fails the test; it
	// stops at the first record.
	t.Run("nothing outside the stack while indexing and searching", func(t *testing.T) {
		for {
			records, err := trap.Records()
			if err != nil {
				t.Fatal(err)
			}
			if outside := egressOutside(records); len(outside) > 0 {
				t.Fatalf("the app looked up or connected to names outside its stack:\n  %s", strings.Join(outside, "\n  "))
			}
			if time.Since(embedded) >= egressQuietWindow {
				return
			}
			time.Sleep(time.Second)
		}
	})

	// The self-check: a lookup the app does make (the first sync of a server at a name nobody
	// serves) reaches the trap, so the silence above is the app's and not a trap that hears
	// nothing. Registration answers 201 whatever the sync did.
	t.Run("the trap hears a lookup the app makes", func(t *testing.T) {
		body := map[string]any{
			"slug": "egress-canary", "name": "Egress canary", "description": "Nothing serves it",
			"url":    "http://" + egressCanary + "/mcp",
			"auth":   map[string]any{"kind": "none"},
			"access": map[string]any{"kind": "all"},
		}
		if r := admin.Do(t, "POST", "/api/servers", body); r.Status != 201 {
			t.Fatalf("POST /api/servers: %d %.300s", r.Status, r.Body)
		}
		harness.Eventually(t, "the trap to record the lookup of "+egressCanary, func() bool {
			records, err := trap.Records()
			if err != nil {
				t.Fatal(err)
			}
			return slices.ContainsFunc(records, func(r string) bool { return strings.HasSuffix(r, " "+egressCanary+".") })
		})
	})
}

// egressOutside drops the records that are the stack's own: a lookup of the database's alias
// (an older Docker forwards its AAAA query). Everything else is outside.
func egressOutside(records []string) []string {
	var out []string
	for _, r := range records {
		if strings.HasPrefix(r, "dns ") && strings.HasSuffix(r, " db.") {
			continue
		}
		out = append(out, r)
	}
	return out
}
