// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// MCP is what code mode adds to /mcp: describe_functions and execute_code (design 7.1). It
// satisfies the gateway's MCPExtension structurally (standard-library and identity types only), so
// the module never imports the gateway.
type MCP struct {
	d   app.Deps
	log *slog.Logger
}

// NewMCP is the extension over the use cases' dependencies; log notes an agent that left during a
// run (nil is slog's default). Nothing it logs holds a script, an argument or a value.
func NewMCP(d app.Deps, log *slog.Logger) *MCP {
	if log == nil {
		log = slog.Default()
	}
	return &MCP{d: d, log: log}
}

// toolDefinition is a tool as tools/list carries it, in the gateway's key order.
type toolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations json.RawMessage `json:"annotations"`
}

// tools are the two definitions with the limits l: execute_code's names its resultBytes and
// scriptBytes.
func tools(l domain.Limits) []json.RawMessage {
	var out []json.RawMessage
	for _, t := range []toolDefinition{
		{toolDescribe, describeText, json.RawMessage(describeSchema), json.RawMessage(readOnly)},
		{toolExecute, fmt.Sprintf(executeText, l.ResultBytes), json.RawMessage(fmt.Sprintf(executeSchema, l.ScriptBytes)), json.RawMessage(readOnly)},
	} {
		raw, err := httpx.MarshalJS(t)
		if err != nil {
			panic("codemode http: a tool definition is not JSON")
		}
		out = append(out, raw)
	}
	return out
}

// MCPTools are describe_functions and execute_code, with the current limits (the settings' cache:
// a change shows within its TTL).
func (m *MCP) MCPTools() []json.RawMessage { return tools(m.d.Settings.Limits(context.Background())) }

// MCPMethods is empty: code mode serves no method of its own.
func (m *MCP) MCPMethods() []string { return nil }

// codeMethodNotFound is JSON-RPC's method not found.
const codeMethodNotFound = -32601

// MCPServe is never asked (MCPMethods is empty); a method is not found.
func (m *MCP) MCPServe(context.Context, identity.Principal, string, map[string]json.RawMessage) ([]byte, int, string, error) {
	return nil, codeMethodNotFound, "Method not found", nil
}

// MCPCapabilities is empty: code mode adds no capability.
func (m *MCP) MCPCapabilities() map[string]json.RawMessage { return nil }

// MCPExtensions is empty: code mode declares no extension.
func (m *MCP) MCPExtensions() map[string]json.RawMessage { return nil }

// MCPInstructions is code mode's paragraph of the instructions.
func (m *MCP) MCPInstructions() string { return instructionsText }

// MCPCallTool serves describe_functions and execute_code (handled false for any other name).
// Agent-facing failures are isError results; an unexpected error is returned for the gateway to
// answer "Internal error." and log by its label.
func (m *MCP) MCPCallTool(ctx context.Context, p identity.Principal, name string, args map[string]json.RawMessage) ([]byte, bool, error) {
	var res []byte
	var err error
	switch name {
	case toolDescribe:
		res, err = m.describe(ctx, p, args)
	case toolExecute:
		res, err = m.execute(ctx, p, args)
	default:
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	return res, true, nil
}

// unavailableEntry is one tool of describe_functions' unavailable.
type unavailableEntry struct {
	Tool   string `json:"tool"`
	Reason string `json:"reason"`
}

// describe is describe_functions: 1 to domain.MaxDescribeTools refs.
func (m *MCP) describe(ctx context.Context, p identity.Principal, args map[string]json.RawMessage) ([]byte, error) {
	var is httpx.ToolArgs
	refs := is.StringList("tools", args["tools"], 1, domain.MaxDescribeTools, 1, math.MaxInt)
	if len(is) > 0 {
		return httpx.Failure(is.Text(toolDescribe)), nil
	}
	got, err := app.DescribeFunctions(ctx, m.d, p, refs)
	if errors.Is(err, app.ErrNotLicensed) {
		return httpx.Failure(app.MessageNotLicensed), nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]unavailableEntry, 0, len(got.Unavailable))
	for _, u := range got.Unavailable {
		out = append(out, unavailableEntry{u.Tool, u.Reason})
	}
	return httpx.Structured(struct {
		Stubs       string             `json:"stubs"`
		Unavailable []unavailableEntry `json:"unavailable"`
	}{got.Stubs, out})
}

// scriptError is a ScriptError as the agent reads it: line, tool and limit only when set.
type scriptError struct {
	Kind    domain.ErrorKind `json:"kind"`
	Message string           `json:"message"`
	Line    int              `json:"line,omitempty"`
	Tool    string           `json:"tool,omitempty"`
	Limit   domain.LimitName `json:"limit,omitempty"`
}

// executeOK and executeFailed are the two ExecuteResults (design 7.1).
type executeOK struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Calls  int             `json:"calls"`
}

type executeFailed struct {
	OK    bool        `json:"ok"`
	Error scriptError `json:"error"`
	Calls int         `json:"calls"`
}

// execute is execute_code, in design 7.2's order: the licence, then the script's size, then the
// run (which counts the person's runs in progress). Neither refusal starts or logs a run.
func (m *MCP) execute(ctx context.Context, p identity.Principal, args map[string]json.RawMessage) ([]byte, error) {
	if !m.d.Licensed() {
		return failed(scriptError{Kind: domain.ErrUnavailable, Message: app.MessageNotLicensed}, 0)
	}
	var is httpx.ToolArgs
	maxBytes := m.d.Settings.Limits(ctx).ScriptBytes
	script, ok := is.Str("script", args["script"], 1, maxBytes)
	if ok && len(is) == 0 && len(script) > maxBytes {
		// The schema's maxLength counts characters; the limit is bytes (design 9).
		is = append(is, "script: Too big: expected string to have <="+strconv.Itoa(maxBytes)+" bytes")
	}
	if len(is) > 0 {
		return httpx.Failure(is.Text(toolExecute)), nil
	}
	got, err := app.ExecuteCode(ctx, m.d, p, script)
	switch {
	case errors.Is(err, app.ErrNotLicensed):
		// The licence lapsed between the check above and the run.
		return failed(scriptError{Kind: domain.ErrUnavailable, Message: app.MessageNotLicensed}, 0)
	case err != nil && ctx.Err() != nil:
		// The agent left: the run is logged as cancelled and no one reads this answer. Like
		// call_tool for a client that has gone, it is not a failure of the gateway.
		m.log.Debug("codemode: the agent left during a run", "tool", toolExecute)
		return failed(scriptError{Kind: domain.ErrUnavailable, Message: msgLeft}, got.Calls)
	case err != nil:
		return nil, err
	case !got.OK:
		e := got.Error
		return failed(scriptError{Kind: e.Kind, Message: e.Message, Line: e.Line, Tool: e.Tool, Limit: e.Limit}, got.Calls)
	}
	return httpx.Structured(executeOK{OK: true, Result: got.Result, Calls: got.Calls})
}

// failed is ok:false as structuredContent and as JSON text, with isError: httpx.Structured has
// no isError, so it is added after structuredContent.
func failed(e scriptError, calls int) ([]byte, error) {
	res, err := httpx.Structured(executeFailed{OK: false, Error: e, Calls: calls})
	if err != nil {
		return nil, err
	}
	res = bytes.TrimSuffix(res, []byte("}"))
	return append(res, `,"isError":true}`...), nil
}
