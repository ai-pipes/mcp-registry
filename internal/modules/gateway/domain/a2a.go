package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// A2ADialect is the protocol version an agent's card offers.
type A2ADialect string

// The dialects.
const (
	A2AV1  A2ADialect = "1.0"
	A2AV03 A2ADialect = "0.3"
)

// A2ADialectOf is the dialect of the protocol version a server was synced with.
func A2ADialectOf(protocol string) A2ADialect {
	if protocol == string(A2AV03) {
		return A2AV03
	}
	return A2AV1
}

// AgentTaskState is the state of an agent's task, the same for both dialects.
type AgentTaskState string

// The states.
const (
	AgentTaskSubmitted     AgentTaskState = "submitted"
	AgentTaskWorking       AgentTaskState = "working"
	AgentTaskCompleted     AgentTaskState = "completed"
	AgentTaskFailed        AgentTaskState = "failed"
	AgentTaskCanceled      AgentTaskState = "canceled"
	AgentTaskRejected      AgentTaskState = "rejected"
	AgentTaskInputRequired AgentTaskState = "input_required"
	AgentTaskAuthRequired  AgentTaskState = "auth_required"
	AgentTaskUnknown       AgentTaskState = "unknown"
)

// AgentPart is one part of an agent's answer: exactly one of the three is set.
type AgentPart struct {
	Text string
	Data json.RawMessage
	// File is the name of a file, or its media type when it has none.
	File string
}

// AgentReply is an agent's answer to a message or a task read.
type AgentReply struct {
	TaskID string
	State  AgentTaskState
	Parts  []AgentPart
	// RPCErrorCode is set when the agent answered with a JSON-RPC error; the rest is then empty.
	RPCErrorCode *int
}

// A2ASendBody is the JSON-RPC request that sends one message: the text and, when given and not
// null, data as a data part. It is nil when data is not JSON.
func A2ASendBody(d A2ADialect, messageID, text string, data json.RawMessage) []byte {
	type part struct {
		Kind string          `json:"kind,omitempty"`
		Text *string         `json:"text,omitempty"`
		Data json.RawMessage `json:"data,omitempty"`
	}
	type message struct {
		Kind      string `json:"kind,omitempty"`
		MessageID string `json:"messageId"`
		Role      string `json:"role"`
		Parts     []part `json:"parts"`
	}
	method, m := "SendMessage", message{MessageID: messageID, Role: "ROLE_USER"}
	textPart, dataPart := part{Text: &text}, part{Data: data}
	if d == A2AV03 {
		method, m.Kind, m.Role = "message/send", "message", "user"
		textPart.Kind, dataPart.Kind = "text", "data"
	}
	m.Parts = []part{textPart}
	if len(data) > 0 && !isJSONNull(data) {
		m.Parts = append(m.Parts, dataPart)
	}
	return a2aRequest(method, struct {
		Message message `json:"message"`
	}{m})
}

// A2AGetTaskBody is the JSON-RPC request that reads a task.
func A2AGetTaskBody(d A2ADialect, taskID string) []byte {
	method := "GetTask"
	if d == A2AV03 {
		method = "tasks/get"
	}
	return a2aRequest(method, struct {
		ID string `json:"id"`
	}{taskID})
}

func isJSONNull(v json.RawMessage) bool { return string(bytes.TrimSpace(v)) == "null" }

// a2aRequest is nil only when a data part is not JSON, which validated arguments cannot be.
func a2aRequest(method string, params any) []byte {
	return encodeJSON(struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{"2.0", 1, method, params})
}

// encodeJSON is json.Marshal without the HTML escaping.
func encodeJSON(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return nil
	}
	return bytes.TrimRight(b.Bytes(), "\n")
}

// ErrMalformedReply covers: an agent's answer is not a JSON-RPC answer with a task, a message or an
// error. The caller treats it as a transport failure.
var ErrMalformedReply = errors.New("agent reply is malformed")

var (
	a2aStatesV1 = map[string]AgentTaskState{
		"TASK_STATE_SUBMITTED": AgentTaskSubmitted, "TASK_STATE_WORKING": AgentTaskWorking,
		"TASK_STATE_COMPLETED": AgentTaskCompleted, "TASK_STATE_FAILED": AgentTaskFailed,
		"TASK_STATE_CANCELED": AgentTaskCanceled, "TASK_STATE_REJECTED": AgentTaskRejected,
		"TASK_STATE_INPUT_REQUIRED": AgentTaskInputRequired, "TASK_STATE_AUTH_REQUIRED": AgentTaskAuthRequired,
	}
	a2aStatesV03 = map[string]AgentTaskState{
		"submitted": AgentTaskSubmitted, "working": AgentTaskWorking, "completed": AgentTaskCompleted,
		"failed": AgentTaskFailed, "canceled": AgentTaskCanceled, "rejected": AgentTaskRejected,
		"input-required": AgentTaskInputRequired, "auth-required": AgentTaskAuthRequired,
	}
)

type a2aTask struct {
	ID     string `json:"id"`
	Status *struct {
		State   string      `json:"state"`
		Message *a2aMessage `json:"message"`
	} `json:"status"`
	Artifacts []a2aMessage `json:"artifacts"`
}

// a2aMessage is a message or an artifact: what carries parts.
type a2aMessage struct {
	Parts []map[string]json.RawMessage `json:"parts"`
}

// ParseA2AReply reads the answer to either request. In 1.0 SendMessage wraps the result in "task"
// or "message" while GetTask answers with the task itself; in 0.3 the result says its kind. A
// message is a finished answer.
func ParseA2AReply(d A2ADialect, body []byte) (AgentReply, error) {
	var answer struct {
		Result map[string]json.RawMessage `json:"result"`
		Error  *struct {
			Code *int `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return AgentReply{}, ErrMalformedReply
	}
	if answer.Error != nil {
		if answer.Error.Code == nil {
			return AgentReply{}, ErrMalformedReply
		}
		return AgentReply{RPCErrorCode: answer.Error.Code}, nil
	}
	if answer.Result == nil {
		return AgentReply{}, ErrMalformedReply
	}
	whole := encodeJSON(answer.Result)
	var task, message json.RawMessage
	if d == A2AV03 {
		var kind string
		_ = json.Unmarshal(answer.Result["kind"], &kind)
		switch kind {
		case "task":
			task = whole
		case "message":
			message = whole
		}
	} else {
		task, message = answer.Result["task"], answer.Result["message"]
		if _, bare := answer.Result["status"]; bare && task == nil && message == nil {
			task = whole
		}
	}
	switch {
	case task != nil:
		return parseA2ATask(d, task)
	case message != nil:
		var m a2aMessage
		if json.Unmarshal(message, &m) != nil {
			return AgentReply{}, ErrMalformedReply
		}
		return AgentReply{State: AgentTaskCompleted, Parts: agentParts(d, m.Parts)}, nil
	default:
		return AgentReply{}, ErrMalformedReply
	}
}

// parseA2ATask takes the parts from the artifacts of a completed task, and from the status message
// of any other and of a completed one whose artifacts hold none.
func parseA2ATask(d A2ADialect, raw json.RawMessage) (AgentReply, error) {
	var t a2aTask
	if json.Unmarshal(raw, &t) != nil || t.ID == "" || t.Status == nil {
		return AgentReply{}, ErrMalformedReply
	}
	states := a2aStatesV1
	if d == A2AV03 {
		states = a2aStatesV03
	}
	r := AgentReply{TaskID: t.ID, State: states[t.Status.State]}
	if r.State == "" {
		r.State = AgentTaskUnknown
	}
	if r.State == AgentTaskCompleted {
		for _, a := range t.Artifacts {
			r.Parts = append(r.Parts, agentParts(d, a.Parts)...)
		}
	}
	if len(r.Parts) == 0 && t.Status.Message != nil {
		r.Parts = agentParts(d, t.Status.Message.Parts)
	}
	return r, nil
}

// agentParts drops a part of a kind it does not know.
func agentParts(d A2ADialect, raw []map[string]json.RawMessage) []AgentPart {
	var out []AgentPart
	for _, p := range raw {
		str := func(key string) string {
			var s string
			_ = json.Unmarshal(p[key], &s)
			return s
		}
		has := func(key string) bool { _, ok := p[key]; return ok }
		switch {
		case has("text"):
			out = append(out, AgentPart{Text: str("text")})
		case has("data"):
			out = append(out, AgentPart{Data: p["data"]})
		case d == A2AV03 && has("file"):
			var f struct {
				Name     string `json:"name"`
				MimeType string `json:"mimeType"`
			}
			_ = json.Unmarshal(p["file"], &f)
			out = append(out, filePart(f.Name, f.MimeType))
		case d != A2AV03 && (has("url") || has("raw")):
			out = append(out, filePart(str("filename"), str("mediaType")))
		}
	}
	return out
}

func filePart(name, mediaType string) AgentPart {
	for _, s := range []string{name, mediaType} {
		if strings.TrimSpace(s) != "" {
			return AgentPart{File: s}
		}
	}
	return AgentPart{File: "unnamed"}
}

// Terminal reports a state the task never leaves.
func (s AgentTaskState) Terminal() bool {
	switch s {
	case AgentTaskCompleted, AgentTaskFailed, AgentTaskCanceled, AgentTaskRejected:
		return true
	default:
		return false
	}
}

// textAgentFailed is the answer for a failed task that says nothing.
const textAgentFailed = "The agent could not do it."

// ProjectAgentReply is the tool result of a task that ended: each part as a text block, the first
// data part also as structuredContent when it is an object. A task that did not complete is an
// error.
func ProjectAgentReply(r AgentReply) ToolResult {
	var blocks []string
	var structured json.RawMessage
	seenData := false
	for _, p := range r.Parts {
		switch {
		case p.Data != nil:
			var b bytes.Buffer
			if json.Compact(&b, p.Data) != nil {
				continue
			}
			blocks = append(blocks, b.String())
			if !seenData && isKind(p.Data, '{') {
				structured = b.Bytes()
			}
			seenData = true
		case p.File != "":
			blocks = append(blocks, "[file: "+p.File+"]")
		default:
			blocks = append(blocks, p.Text)
		}
	}
	res := ToolResult{}
	if r.State == AgentTaskCompleted {
		res.StructuredContent = structured
	} else {
		failed := true
		res.IsError = &failed
		if len(blocks) == 0 {
			blocks = []string{textAgentFailed}
		}
	}
	content := [][]byte{}
	for _, text := range blocks {
		content = append(content, textBlock(text))
	}
	res.Content = append(append([]byte("["), bytes.Join(content, []byte(","))...), ']')
	return res
}
