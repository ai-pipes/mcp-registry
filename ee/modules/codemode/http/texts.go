// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

// The tool names (design 7.1).
const (
	toolDescribe = "describe_functions"
	toolExecute  = "execute_code"
)

// The texts the agent reads: the tools' descriptions and the paragraph appended to the gateway's
// instructions, verbatim from the plan. They are constants: the gateway
// builds tools/list once, at start-up, so no text names a limit that an administrator may change.
const (
	describeText     = "Get the Python types of tools that a script for execute_code may call. Pass 1 to 20 tool refs (\"<server>.<tool>\") from search_tools. Returns stubs (the functions with their arguments and result types) and the tools that scripts cannot call, with the reason."
	executeText      = "Run one Python script that calls tools as functions and returns only its answer. Get the functions' types from describe_functions first. Arguments are keyword-only; a function ending in _all reads every page. Assign the answer to result, as JSON. The result and the script are size-limited; an error from a limit states the exact limit. A failed tool call raises RuntimeError, which the script may catch. The script is type-checked before it runs, so a type error costs no tool call."
	instructionsText = "For a task that needs many tool calls (reading every page of a list, joining two services), find the tools with search_tools, get their types with describe_functions and send one script to execute_code."
)

// The input schemas of the tools. execute_code's maxLength is scriptBytes' ceiling (262144, a
// constant like the texts); each call is checked against the current scriptBytes.
const (
	describeSchema = `{"type":"object","properties":{"tools":{"type":"array","minItems":1,"maxItems":20,"items":{"type":"string","minLength":1}}},"required":["tools"]}`
	executeSchema  = `{"type":"object","properties":{"script":{"type":"string","minLength":1,"maxLength":262144}},"required":["script"]}`
	readOnly       = `{"readOnlyHint":true}`
)

// msgLeft answers execute_code when the agent left during the run: the answer goes nowhere, the
// connection is gone; it is only there so the gateway has a result and logs no failure.
const msgLeft = "The request was cancelled."
