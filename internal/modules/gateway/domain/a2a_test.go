package domain_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

func TestA2ASendBodyV1(t *testing.T) {
	cases := []struct {
		data json.RawMessage
		want string
	}{
		{nil, `{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"m-1","role":"ROLE_USER","parts":[{"text":"read <a&b>"}]}}}`},
		{json.RawMessage(`{ "url": "https://x.example/?a=1&b=2" }`), `{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"m-1","role":"ROLE_USER","parts":[{"text":"read <a&b>"},{"data":{"url":"https://x.example/?a=1&b=2"}}]}}}`},
	}
	for _, c := range cases {
		if got := string(domain.A2ASendBody(domain.A2AV1, "m-1", "read <a&b>", c.data)); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}

func TestA2ASendBodyV03(t *testing.T) {
	cases := []struct {
		data json.RawMessage
		want string
	}{
		{nil, `{"jsonrpc":"2.0","id":1,"method":"message/send","params":{"message":{"kind":"message","messageId":"m-1","role":"user","parts":[{"kind":"text","text":"hi"}]}}}`},
		{json.RawMessage(`{"a":1}`), `{"jsonrpc":"2.0","id":1,"method":"message/send","params":{"message":{"kind":"message","messageId":"m-1","role":"user","parts":[{"kind":"text","text":"hi"},{"kind":"data","data":{"a":1}}]}}}`},
	}
	for _, c := range cases {
		if got := string(domain.A2ASendBody(domain.A2AV03, "m-1", "hi", c.data)); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}

func TestA2AGetTaskBody(t *testing.T) {
	for d, want := range map[domain.A2ADialect]string{
		domain.A2AV1:  `{"jsonrpc":"2.0","id":1,"method":"GetTask","params":{"id":"t-1"}}`,
		domain.A2AV03: `{"jsonrpc":"2.0","id":1,"method":"tasks/get","params":{"id":"t-1"}}`,
	} {
		if got := string(domain.A2AGetTaskBody(d, "t-1")); got != want {
			t.Errorf("%s: got %s want %s", d, got, want)
		}
	}
}

func parsed(t *testing.T, d domain.A2ADialect, body string) domain.AgentReply {
	t.Helper()
	r, err := domain.ParseA2AReply(d, []byte(body))
	if err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return r
}

func TestParseA2AReplyV1Task(t *testing.T) {
	want := domain.AgentReply{TaskID: "t", State: domain.AgentTaskCompleted, Parts: []domain.AgentPart{
		{Data: json.RawMessage(`{"success":true}`)}, {Text: "T"}, {File: "a.pdf"}, {File: "image/png"},
	}}
	task := `{"id":"t","status":{"state":"TASK_STATE_COMPLETED","message":{"parts":[{"text":"not this"}]}},` +
		`"artifacts":[{"parts":[{"data":{"success":true}},{"text":"T","mediaType":"text/markdown"}]},` +
		`{"parts":[{"url":"https://x.example/a","filename":"a.pdf","mediaType":"application/pdf"},{"raw":"aGk=","mediaType":"image/png"}]}]}`
	// SendMessage wraps the task, GetTask answers with the task itself.
	for _, body := range []string{`{"jsonrpc":"2.0","id":1,"result":{"task":` + task + `}}`, `{"jsonrpc":"2.0","id":1,"result":` + task + `}`} {
		if got := parsed(t, domain.A2AV1, body); !reflect.DeepEqual(want, got) {
			t.Errorf("%s: got %+v", body, got)
		}
	}
}

func TestParseA2AReplyStates(t *testing.T) {
	v1 := map[string]domain.AgentTaskState{
		"TASK_STATE_SUBMITTED": domain.AgentTaskSubmitted, "TASK_STATE_WORKING": domain.AgentTaskWorking,
		"TASK_STATE_COMPLETED": domain.AgentTaskCompleted, "TASK_STATE_FAILED": domain.AgentTaskFailed,
		"TASK_STATE_CANCELED": domain.AgentTaskCanceled, "TASK_STATE_REJECTED": domain.AgentTaskRejected,
		"TASK_STATE_INPUT_REQUIRED": domain.AgentTaskInputRequired, "TASK_STATE_AUTH_REQUIRED": domain.AgentTaskAuthRequired,
		"TASK_STATE_UNSPECIFIED": domain.AgentTaskUnknown, "completed": domain.AgentTaskUnknown,
	}
	for in, want := range v1 {
		got := parsed(t, domain.A2AV1, `{"result":{"task":{"id":"t","status":{"state":"`+in+`"}}}}`)
		if got.State != want {
			t.Errorf("1.0 %s: got %q want %q", in, got.State, want)
		}
	}
	v03 := map[string]domain.AgentTaskState{
		"submitted": domain.AgentTaskSubmitted, "working": domain.AgentTaskWorking, "completed": domain.AgentTaskCompleted,
		"failed": domain.AgentTaskFailed, "canceled": domain.AgentTaskCanceled, "rejected": domain.AgentTaskRejected,
		"input-required": domain.AgentTaskInputRequired, "auth-required": domain.AgentTaskAuthRequired,
		"unknown": domain.AgentTaskUnknown, "TASK_STATE_COMPLETED": domain.AgentTaskUnknown,
	}
	for in, want := range v03 {
		got := parsed(t, domain.A2AV03, `{"result":{"kind":"task","id":"t","status":{"state":"`+in+`"}}}`)
		if got.State != want {
			t.Errorf("0.3 %s: got %q want %q", in, got.State, want)
		}
	}
}

func TestParseA2AReplyUnfinishedTaskReadsStatusMessage(t *testing.T) {
	got := parsed(t, domain.A2AV1, `{"result":{"task":{"id":"t","status":{"state":"TASK_STATE_FAILED","message":{"parts":[{"text":"no luck"}]}},"artifacts":[{"parts":[{"text":"half"}]}]}}}`)
	want := domain.AgentReply{TaskID: "t", State: domain.AgentTaskFailed, Parts: []domain.AgentPart{{Text: "no luck"}}}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("got %+v want %+v", got, want)
	}
}

func TestParseA2AReplyV03Task(t *testing.T) {
	got := parsed(t, domain.A2AV03, `{"result":{"kind":"task","id":"t","status":{"state":"completed"},"artifacts":[{"parts":[`+
		`{"kind":"text","text":"T"},{"kind":"data","data":[1]},{"kind":"file","file":{"name":"a.pdf","uri":"https://x.example/a"}},{"kind":"file","file":{"mimeType":"image/png","bytes":"aGk="}},{"kind":"new"}]}]}}`)
	want := domain.AgentReply{TaskID: "t", State: domain.AgentTaskCompleted, Parts: []domain.AgentPart{
		{Text: "T"}, {Data: json.RawMessage(`[1]`)}, {File: "a.pdf"}, {File: "image/png"},
	}}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("got %+v want %+v", got, want)
	}
}

func TestParseA2AReplyMessage(t *testing.T) {
	want := domain.AgentReply{State: domain.AgentTaskCompleted, Parts: []domain.AgentPart{{Text: "hello"}}}
	for d, body := range map[domain.A2ADialect]string{
		domain.A2AV1:  `{"result":{"message":{"messageId":"m","role":"ROLE_AGENT","parts":[{"text":"hello"}]}}}`,
		domain.A2AV03: `{"result":{"kind":"message","messageId":"m","role":"agent","parts":[{"kind":"text","text":"hello"}]}}`,
	} {
		if got := parsed(t, d, body); !reflect.DeepEqual(want, got) {
			t.Errorf("%s: got %+v", d, got)
		}
	}
}

func TestParseA2AReplyRPCError(t *testing.T) {
	for _, d := range []domain.A2ADialect{domain.A2AV1, domain.A2AV03} {
		got := parsed(t, d, `{"jsonrpc":"2.0","id":1,"error":{"code":-32001,"message":"Task not found"}}`)
		code := -32001
		if !reflect.DeepEqual(domain.AgentReply{RPCErrorCode: &code}, got) {
			t.Errorf("got %+v", got)
		}
	}
}

func TestParseA2AReplyMalformed(t *testing.T) {
	bodies := []string{
		``, `<html>`, `[]`, `null`, `{}`, `{"result":null}`, `{"result":1}`, `{"result":{}}`, `{"error":"x"}`, `{"error":{}}`,
		`{"result":{"task":null}}`, `{"result":{"task":{"id":"t"}}}`, `{"result":{"task":{"status":{"state":"TASK_STATE_WORKING"}}}}`,
		`{"result":{"task":{"id":"t","status":{"state":"TASK_STATE_COMPLETED"},"artifacts":{}}}}`, `{"result":{"message":{"parts":1}}}`,
	}
	for _, d := range []domain.A2ADialect{domain.A2AV1, domain.A2AV03} {
		for _, body := range bodies {
			if r, err := domain.ParseA2AReply(d, []byte(body)); err == nil {
				t.Errorf("%s %q parsed as %+v", d, body, r)
			}
		}
	}
}

func TestAgentTaskStateTerminal(t *testing.T) {
	terminal := []domain.AgentTaskState{domain.AgentTaskCompleted, domain.AgentTaskFailed, domain.AgentTaskCanceled, domain.AgentTaskRejected}
	for _, s := range terminal {
		if !s.Terminal() {
			t.Errorf("%s is terminal", s)
		}
	}
	for _, s := range []domain.AgentTaskState{domain.AgentTaskSubmitted, domain.AgentTaskWorking, domain.AgentTaskInputRequired, domain.AgentTaskAuthRequired, domain.AgentTaskUnknown} {
		if s.Terminal() {
			t.Errorf("%s is not terminal", s)
		}
	}
}

func TestProjectAgentReplyCompleted(t *testing.T) {
	got := domain.ProjectAgentReply(domain.AgentReply{State: domain.AgentTaskCompleted, Parts: []domain.AgentPart{
		{Data: json.RawMessage("{\n \"success\": true\n}")}, {Text: "T <b>"}, {File: "a.pdf"}, {Data: json.RawMessage(`{"second":1}`)},
	}})
	want := `{"content":[{"type":"text","text":"{\"success\":true}"},{"type":"text","text":"T <b>"},{"type":"text","text":"[file: a.pdf]"},{"type":"text","text":"{\"second\":1}"}],"structuredContent":{"success":true}}`
	if string(got.JSON()) != want {
		t.Errorf("got  %s\nwant %s", got.JSON(), want)
	}
}

func TestProjectAgentReplyWithoutStructuredContent(t *testing.T) {
	// only an object as the first data part is structured content
	got := domain.ProjectAgentReply(domain.AgentReply{State: domain.AgentTaskCompleted, Parts: []domain.AgentPart{
		{Data: json.RawMessage(`[1]`)}, {Data: json.RawMessage(`{"a":1}`)},
	}})
	if got.StructuredContent != nil || got.IsError != nil {
		t.Errorf("got %s", got.JSON())
	}
	empty := domain.ProjectAgentReply(domain.AgentReply{State: domain.AgentTaskCompleted})
	if string(empty.JSON()) != `{"content":[]}` {
		t.Errorf("got %s", empty.JSON())
	}
}

func TestProjectAgentReplyFailed(t *testing.T) {
	for _, s := range []domain.AgentTaskState{domain.AgentTaskFailed, domain.AgentTaskRejected, domain.AgentTaskCanceled} {
		got := domain.ProjectAgentReply(domain.AgentReply{State: s, Parts: []domain.AgentPart{{Text: "no luck"}}})
		if want := `{"content":[{"type":"text","text":"no luck"}],"isError":true}`; string(got.JSON()) != want {
			t.Errorf("%s: got %s", s, got.JSON())
		}
		none := domain.ProjectAgentReply(domain.AgentReply{State: s})
		if want := `{"content":[{"type":"text","text":"The agent could not do it."}],"isError":true}`; string(none.JSON()) != want {
			t.Errorf("%s without message: got %s", s, none.JSON())
		}
	}
}

// Some agents finish with the answer in the status message and no artifacts.
func TestParseA2AReplyCompletedWithoutArtifactsReadsStatusMessage(t *testing.T) {
	for _, artifacts := range []string{``, `,"artifacts":[]`, `,"artifacts":[{"parts":[]}]`} {
		got := parsed(t, domain.A2AV1, `{"result":{"task":{"id":"t","status":{"state":"TASK_STATE_COMPLETED","message":{"parts":[{"text":"done"}]}}`+artifacts+`}}}`)
		if want := []domain.AgentPart{{Text: "done"}}; !reflect.DeepEqual(want, got.Parts) {
			t.Errorf("%q: %+v", artifacts, got.Parts)
		}
	}
}

func TestA2ASendBodyWithoutData(t *testing.T) {
	for _, d := range []domain.A2ADialect{domain.A2AV1, domain.A2AV03} {
		want := string(domain.A2ASendBody(d, "m", "hi", nil))
		for _, data := range []string{`null`, " null\n"} {
			if got := string(domain.A2ASendBody(d, "m", "hi", json.RawMessage(data))); got != want {
				t.Errorf("%s %q: %s", d, data, got)
			}
		}
		if got := domain.A2ASendBody(d, "m", "hi", json.RawMessage(`{`)); got != nil {
			t.Errorf("%s: a body with broken data: %s", d, got)
		}
	}
}

func TestA2ADialectOf(t *testing.T) {
	for protocol, want := range map[string]domain.A2ADialect{"0.3": domain.A2AV03, "1.0": domain.A2AV1, "": domain.A2AV1} {
		if got := domain.A2ADialectOf(protocol); got != want {
			t.Fatalf("%q: %q, want %q", protocol, got, want)
		}
	}
}
