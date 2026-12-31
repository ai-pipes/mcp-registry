//go:build compat

package fakes

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

// A2ACall is what the fake agent saw of one request.
type A2ACall struct {
	Method, Authorization, Traceparent, Version, Text string
}

// A2AAgent is an agent that speaks A2A 1.0 over JSON-RPC at /a2a: SendMessage and GetTask answer
// a completed task whose artifact echoes the text of the message.
type A2AAgent struct {
	url string

	mu    sync.Mutex
	calls []A2ACall
	tasks map[string]string // task id -> the text of its message
}

// StartA2AAgent starts an agent that stops with the test.
func StartA2AAgent(t *testing.T) *A2AAgent {
	t.Helper()
	a := &A2AAgent{tasks: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /a2a", a.serve)
	a.url = baseURL(serve(t, mux))
	return a
}

// URL is the agent's origin as the app container reaches it.
func (a *A2AAgent) URL() string { return a.url }

// Host is host:port of the agent, the value A2A_ALLOWED_HOSTS wants.
func (a *A2AAgent) Host() string { return strings.TrimPrefix(a.url, "http://") }

// Calls are the requests received, in order.
func (a *A2AAgent) Calls() []A2ACall {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.calls)
}

func (a *A2AAgent) serve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			ID      string `json:"id"`
			Message struct {
				MessageID string `json:"messageId"`
				Parts     []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"message"`
		} `json:"params"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || json.Unmarshal(raw, &in) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	call := A2ACall{
		Method: in.Method, Authorization: r.Header.Get("Authorization"),
		Traceparent: r.Header.Get("Traceparent"), Version: r.Header.Get("A2A-Version"),
	}
	task, text, known := "", "", false
	switch in.Method {
	case "SendMessage":
		for _, p := range in.Params.Message.Parts {
			text += p.Text
		}
		task, known = "task-"+in.Params.Message.MessageID, true
		a.tasks[task] = text
	case "GetTask":
		task = in.Params.ID
		text, known = a.tasks[task]
	}
	call.Text = text
	a.calls = append(a.calls, call)
	if !known {
		writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": in.ID, "error": map[string]any{"code": -32601, "message": "unknown"}})
		return
	}
	result := map[string]any{
		"id": task, "contextId": "ctx", "status": map[string]any{"state": "TASK_STATE_COMPLETED"},
		"artifacts": []any{map[string]any{"artifactId": "a1", "parts": []any{map[string]any{"text": "AGENT-ECHO: " + text}}}},
	}
	// SendMessage wraps the task; GetTask answers it bare.
	if in.Method == "SendMessage" {
		result = map[string]any{"task": result}
	}
	writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": in.ID, "result": result})
}
