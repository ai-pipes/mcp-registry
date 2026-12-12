package domain

import (
	"bytes"
	"encoding/json"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The input relay's rules (design Part C; MCP 2026-07-28, "Multi Round-Trip Requests").

// TasksExtension is the identifier of the tasks extension (io.modelcontextprotocol/tasks).
const TasksExtension = "io.modelcontextprotocol/tasks"

// InputRequired is what the gateway keeps of an upstream's InputRequiredResult: its inputRequests
// (raw, nil when absent) and its requestState (unset when absent).
type InputRequired struct {
	InputRequests json.RawMessage
	UpstreamState kernel.Secret
}

// ResultTypeOf is the top-level resultType of a result object; "" when absent, not a string or the
// body is not an object.
func ResultTypeOf(raw []byte) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ""
	}
	var rt string
	if json.Unmarshal(fields["resultType"], &rt) != nil {
		return ""
	}
	return rt
}

// ParseInputRequired reads an InputRequiredResult. ok is false when it is malformed: not an
// object; inputRequests present and not an object of request objects with a string method;
// requestState present and not a string, or longer than MaxUpstreamRequestState bytes; neither
// present (the spec requires at least one).
func ParseInputRequired(raw []byte) (InputRequired, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return InputRequired{}, false
	}
	var out InputRequired
	reqs, hasReqs := fields["inputRequests"]
	if hasReqs {
		if _, ok := requestMethods(reqs); !ok {
			return InputRequired{}, false
		}
		out.InputRequests = compact(reqs)
	}
	state, hasState := fields["requestState"]
	if hasState {
		var s string
		if !isKind(state, '"') || json.Unmarshal(state, &s) != nil || len(s) > MaxUpstreamRequestState {
			return InputRequired{}, false
		}
		out.UpstreamState = kernel.NewSecret(s)
	}
	if !hasReqs && !hasState {
		return InputRequired{}, false
	}
	return out, true
}

type inputRequest struct {
	Method string
	Mode   string
}

// requestMethods reads the method (and the elicitation mode) of each request of an inputRequests map.
func requestMethods(raw json.RawMessage) ([]inputRequest, bool) {
	var entries map[string]json.RawMessage
	if !isKind(raw, '{') || json.Unmarshal(raw, &entries) != nil {
		return nil, false
	}
	out := make([]inputRequest, 0, len(entries))
	for _, e := range entries {
		var req struct {
			Method *string         `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if !isKind(e, '{') || json.Unmarshal(e, &req) != nil || req.Method == nil {
			return nil, false
		}
		r := inputRequest{Method: *req.Method}
		if isKind(req.Params, '{') {
			var p struct {
				Mode json.RawMessage `json:"mode"`
			}
			_ = json.Unmarshal(req.Params, &p) // an object always decodes into this
			var mode string
			if p.Mode != nil && json.Unmarshal(p.Mode, &mode) != nil {
				return nil, false
			}
			r.Mode = mode
		}
		out = append(out, r)
	}
	return out, true
}

// InputRequestsAllowed covers MCP 2026-07-28 "Multi Round-Trip Requests", server requirement 7:
// every request must be one the agent's client declared. elicitation/create needs elicitation (a
// url-mode one its url, a form-mode one an empty object or its form), sampling/createMessage
// needs sampling, roots/list needs roots; any other method is refused. Absent requests are allowed.
func InputRequestsAllowed(requests, agentCaps json.RawMessage) bool {
	if requests == nil {
		return true
	}
	reqs, ok := requestMethods(requests)
	if !ok {
		return false
	}
	caps := objectOf(agentCaps)
	for _, r := range reqs {
		switch r.Method {
		case "elicitation/create":
			el, has := caps["elicitation"]
			if !has || !isKind(el, '{') {
				return false
			}
			modes := objectOf(el)
			switch r.Mode {
			case "url":
				if _, ok := modes["url"]; !ok {
					return false
				}
			case "", "form":
				if _, ok := modes["form"]; !ok && len(modes) > 0 {
					return false
				}
			default:
				return false
			}
		case "sampling/createMessage":
			if !isKind(caps["sampling"], '{') {
				return false
			}
		case "roots/list":
			if !isKind(caps["roots"], '{') {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// TasksDeclared covers: the agent's capabilities declare the tasks extension.
func TasksDeclared(agentCaps json.RawMessage) bool {
	return isKind(objectOf(objectOf(agentCaps)["extensions"])[TasksExtension], '{')
}

// UpstreamCapabilities is what the gateway declares to a modern upstream for an agent's request:
// exactly the agent's elicitation, sampling and roots objects and, when declared, the tasks
// extension; nothing else. A classic request (nil) declares nothing.
func UpstreamCapabilities(agentCaps json.RawMessage) json.RawMessage {
	caps := objectOf(agentCaps)
	var b bytes.Buffer
	b.WriteByte('{')
	add := func(key string, v json.RawMessage) {
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(key) // a string always encodes
		b.Write(k)
		b.WriteByte(':')
		b.Write(compact(v))
	}
	for _, key := range []string{"elicitation", "sampling", "roots"} {
		if v, ok := caps[key]; ok && isKind(v, '{') {
			add(key, v)
		}
	}
	if TasksDeclared(agentCaps) {
		ext := objectOf(caps["extensions"])[TasksExtension]
		var inner bytes.Buffer
		inner.WriteString(`{"` + TasksExtension + `":`)
		inner.Write(compact(ext))
		inner.WriteByte('}')
		add("extensions", inner.Bytes())
	}
	b.WriteByte('}')
	return b.Bytes()
}

func objectOf(raw json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if !isKind(raw, '{') || json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

func compact(raw json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return raw
	}
	return b.Bytes()
}
