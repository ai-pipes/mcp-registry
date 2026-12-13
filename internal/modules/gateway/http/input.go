package http

import (
	"encoding/json"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The input checks of the four meta-tools (httpx.ToolArgs, the reference's wording): the problems
// in the order of the schema's keys; the answer to a refused input is an isError result of
// ToolArgs.Text.

// searchInput is search_tools' input: query 1..500, limit integer 1..25 (default 10), servers
// optional, 1..20 slugs of 1..64.
type searchInput struct {
	query      string
	limit      int
	servers    []string
	hasServers bool
}

func parseSearch(args map[string]json.RawMessage) (searchInput, httpx.ToolArgs) {
	var is httpx.ToolArgs
	in := searchInput{limit: 10}
	in.query, _ = is.Str("query", args["query"], 1, 500)
	if raw, ok := args["limit"]; ok {
		in.limit = is.Integer("limit", raw, 1, 25)
	}
	if raw, ok := args["servers"]; ok {
		in.servers, in.hasServers = is.StringList("servers", raw, 1, 20, 1, 64), true
	}
	return in, is
}

// parseTool is the input of describe_tool: tool 1..300.
func parseTool(args map[string]json.RawMessage) (string, httpx.ToolArgs) {
	var is httpx.ToolArgs
	ref, _ := is.Str("tool", args["tool"], 1, 300)
	return ref, is
}

// parseCall is the input of call_tool: tool 1..300, arguments an object (omitted: none, nil).
func parseCall(args map[string]json.RawMessage) (string, json.RawMessage, httpx.ToolArgs) {
	var is httpx.ToolArgs
	ref, _ := is.Str("tool", args["tool"], 1, 300)
	var arguments json.RawMessage
	if raw, ok := args["arguments"]; ok {
		arguments = is.Record("arguments", raw)
	}
	return ref, arguments, is
}
