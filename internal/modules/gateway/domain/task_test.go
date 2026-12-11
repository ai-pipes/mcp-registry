package domain_test

import (
	"math"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

func i64(v int64) *int64 { return &v }

func TestTaskHandleRoundTripAndAccepts(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	h := domain.TaskHandle{UserID: "u1", Server: "git", Tool: "build", UpstreamTaskID: kernel.NewSecret("up-7"), ExpiresAt: now.Add(time.Hour)}
	got, err := domain.DecodeTaskHandle(h.Encode())
	if err != nil || got.UserID != "u1" || got.Server != "git" || got.Tool != "build" || got.UpstreamTaskID.Reveal() != "up-7" || !got.ExpiresAt.Equal(h.ExpiresAt) {
		t.Fatalf("decoded %+v %v", got, err)
	}
	if !got.Accepts(now, "u1") || got.Accepts(now, "u2") || got.Accepts(now.Add(time.Hour), "u1") {
		t.Fatal("Accepts")
	}
	for _, in := range []string{``, `{"v":1,"p":1,"tid":"x"}`, `{"v":2,"p":2,"tid":"x"}`, `{"v":1,"p":2,"tid":""}`, `{"v":1,"p":2,"tid":"x","z":1}`} {
		if _, err := domain.DecodeTaskHandle([]byte(in)); err == nil {
			t.Errorf("%s decoded", in)
		}
	}
	// an input state never reads as a task handle and the other way round
	in := domain.InputState{Round: 1}
	if _, err := domain.DecodeTaskHandle(in.Encode()); err == nil {
		t.Error("an input state read as a task handle")
	}
	if _, err := domain.DecodeInputState(h.Encode()); err == nil {
		t.Error("a task handle read as an input state")
	}
}

func TestTaskExpiryAndShownValues(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	week := 7 * 24 * time.Hour
	for _, c := range []struct {
		ttl  *int64
		want time.Duration
	}{
		{nil, week},
		{i64(60000), time.Minute},
		{i64(0), 0},
		{i64(week.Milliseconds() + 1), week},
		// past the int64 nanoseconds of a duration (about 9.2e15 ms), and the largest: never an overflow
		{i64(9_300_000_000_000_000), week},
		{i64(math.MaxInt64), week},
		// negative is treated as absent
		{i64(-1), week},
		{i64(math.MinInt64), week},
	} {
		if got := domain.TaskExpiry(now, c.ttl); !got.Equal(now.Add(c.want)) {
			t.Errorf("TaskExpiry(%v) = %v", c.ttl, got)
		}
	}
	if domain.ShownTTL(nil) != 604800000 || domain.ShownTTL(i64(60000)) != 60000 || domain.ShownTTL(i64(604800001)) != 604800000 || domain.ShownTTL(i64(-5)) != 604800000 {
		t.Error("ShownTTL")
	}
	if domain.ShownPoll(nil) != 1000 || domain.ShownPoll(i64(200)) != 1000 || domain.ShownPoll(i64(5000)) != 5000 {
		t.Error("ShownPoll")
	}
}

const taskBase = `"taskId":"up-7","createdAt":"2026-12-11T10:00:00Z","lastUpdatedAt":"2026-12-11T10:00:01Z","ttlMs":60000`

func TestParseCreateTaskResult(t *testing.T) {
	ok := []string{
		`{"resultType":"task",` + taskBase + `,"status":"working","pollIntervalMs":200,"statusMessage":"queued"}`,
		`{"taskId":"x","status":"completed","createdAt":"a","lastUpdatedAt":"b","ttlMs":null}`,
		`{"taskId":"x","status":"working","createdAt":"a","lastUpdatedAt":"b"}`,
	}
	for _, in := range ok {
		if _, good := domain.ParseCreateTaskResult([]byte(in)); !good {
			t.Errorf("refused %s", in)
		}
	}
	s, _ := domain.ParseCreateTaskResult([]byte(ok[0]))
	if s.UpstreamTaskID.Reveal() != "up-7" || s.Status != "working" || *s.TTLMs != 60000 || *s.PollIntervalMs != 200 || *s.StatusMessage != "queued" {
		t.Fatalf("parsed %+v", s)
	}
	long := make([]byte, domain.MaxUpstreamTaskID+1)
	for i := range long {
		long[i] = 'a'
	}
	bad := []string{
		`[]`, `{}`,
		`{"taskId":"","status":"working","createdAt":"a","lastUpdatedAt":"b"}`,
		`{"taskId":"` + string(long) + `","status":"working","createdAt":"a","lastUpdatedAt":"b"}`,
		`{"taskId":1,"status":"working","createdAt":"a","lastUpdatedAt":"b"}`,
		`{"taskId":"x","status":"running","createdAt":"a","lastUpdatedAt":"b"}`,
		`{"taskId":"x","status":"working","lastUpdatedAt":"b"}`,
		`{"taskId":"x","status":"working","createdAt":"a","lastUpdatedAt":1}`,
		`{"taskId":"x","status":"working","createdAt":"a","lastUpdatedAt":"b","ttlMs":-1}`,
		`{"taskId":"x","status":"working","createdAt":"a","lastUpdatedAt":"b","ttlMs":1.5}`,
		`{"taskId":"x","status":"working","createdAt":"a","lastUpdatedAt":"b","pollIntervalMs":null}`,
		`{"taskId":"x","status":"working","createdAt":"a","lastUpdatedAt":"b","statusMessage":3}`,
	}
	for _, in := range bad {
		if _, good := domain.ParseCreateTaskResult([]byte(in)); good {
			t.Errorf("accepted %.120s", in)
		}
	}
}

func TestParseTaskResultNeedsTheMemberOfItsStatus(t *testing.T) {
	cases := map[string]bool{
		`{` + taskBase + `,"status":"working"}`:                                                      true,
		`{` + taskBase + `,"status":"cancelled"}`:                                                    true,
		`{` + taskBase + `,"status":"input_required","inputRequests":{"q":{"method":"roots/list"}}}`: true,
		`{` + taskBase + `,"status":"input_required"}`:                                               false,
		`{` + taskBase + `,"status":"completed","result":{"content":[]}}`:                            true,
		`{` + taskBase + `,"status":"completed","result":[]}`:                                        false,
		`{` + taskBase + `,"status":"failed","error":{"code":-32000,"message":"boom"}}`:              true,
		`{` + taskBase + `,"status":"failed","error":{"message":"boom"}}`:                            false,
		`{` + taskBase + `,"status":"failed","error":{"code":1.5}}`:                                  false,
		`{` + taskBase + `,"status":"failed"}`:                                                       false,
		`{"status":"working"}`:                                                                       false,
	}
	for in, want := range cases {
		if _, got := domain.ParseTaskResult([]byte(in)); got != want {
			t.Errorf("%s: %v", in, got)
		}
	}
	s, _ := domain.ParseTaskResult([]byte(`{` + taskBase + `,"status":"failed","error":{"code":-32000,"message":"boom","data":{"x":1}}}`))
	if s.ErrorCode != -32000 {
		t.Fatalf("code %d", s.ErrorCode)
	}
}

func TestTaskAgentJSONKeyOrder(t *testing.T) {
	s, _ := domain.ParseTaskResult([]byte(`{"result":{"content":[]},"status":"completed","pollIntervalMs":200,"statusMessage":"done <ok>",` + taskBase + `}`))
	got := string(s.AgentJSON("env-1", []byte(`{"result":{ "content" : [] }}`)))
	want := `{"taskId":"env-1","status":"completed","statusMessage":"done <ok>","createdAt":"2026-12-11T10:00:00Z","lastUpdatedAt":"2026-12-11T10:00:01Z","ttlMs":60000,"pollIntervalMs":1000,"result":{"content":[]}}`
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	w, _ := domain.ParseCreateTaskResult([]byte(`{"taskId":"x","status":"working","createdAt":"a","lastUpdatedAt":"b","ttlMs":null}`))
	if got := string(w.AgentJSON("e", nil)); got != `{"taskId":"e","status":"working","createdAt":"a","lastUpdatedAt":"b","ttlMs":604800000,"pollIntervalMs":1000}` {
		t.Fatalf("no extra: %s", got)
	}
}

func TestTerminalOutcome(t *testing.T) {
	isErr, notErr := true, false
	for _, c := range []struct {
		status string
		res    *domain.ToolResult
		want   domain.CallOutcome
		ok     bool
	}{
		{"completed", &domain.ToolResult{IsError: &notErr}, domain.OutcomeOK, true},
		{"completed", &domain.ToolResult{IsError: &isErr}, domain.OutcomeUpstreamError, true},
		{"completed", nil, domain.OutcomeOK, true},
		{"failed", nil, domain.OutcomeUpstreamError, true},
		{"cancelled", nil, domain.OutcomeCancelled, true},
		{"working", nil, "", false},
		{"input_required", nil, "", false},
	} {
		got, ok := domain.TerminalOutcome(domain.TaskState{Status: c.status}, c.res)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: %s %v", c.status, got, ok)
		}
	}
}

func TestFailedTaskExtraCarriesTheRejectionText(t *testing.T) {
	s, ok := domain.ParseTaskResult([]byte(`{` + taskBase + `,"status":"failed","error":{"code":-32000,"message":"disk <full>","data":{"secret":1}}}`))
	if !ok {
		t.Fatal("not parsed")
	}
	want := `{"error":{"code":-32000,"message":"Gitea rejected the call (JSON-RPC -32000): disk <full>"}}`
	if got := string(s.FailedExtra("Gitea")); got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	s, _ = domain.ParseTaskResult([]byte(`{` + taskBase + `,"status":"failed","error":{"code":7,"message":3}}`))
	if got := string(s.FailedExtra("Gitea")); got != `{"error":{"code":7,"message":"Gitea rejected the call (JSON-RPC 7)."}}` {
		t.Fatalf("no string message: %s", got)
	}
}
