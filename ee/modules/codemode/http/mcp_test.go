// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// mcpExtension is the gateway's MCPExtension (internal/modules/gateway/http), restated: the
// http layer may not import the gateway, so the structural match is checked here.
type mcpExtension interface {
	MCPTools() []json.RawMessage
	MCPCallTool(ctx context.Context, p identity.Principal, name string, args map[string]json.RawMessage) ([]byte, bool, error)
	MCPMethods() []string
	MCPServe(ctx context.Context, p identity.Principal, method string, params map[string]json.RawMessage) ([]byte, int, string, error)
	MCPCapabilities() map[string]json.RawMessage
	MCPExtensions() map[string]json.RawMessage
	MCPInstructions() string
}

var _ mcpExtension = (*MCP)(nil)

// toolResult is a tools/call result as the tests read it.
type toolResult struct {
	Content []struct {
		Type, Text string
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           *bool           `json:"isError"`
}

func decodeResult(t *testing.T, raw []byte) toolResult {
	t.Helper()
	var r toolResult
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatalf("result is not JSON: %v: %s", err, raw)
	}
	if len(r.Content) != 1 || r.Content[0].Type != "text" {
		t.Fatalf("want one text block: %s", raw)
	}
	return r
}

func call(t *testing.T, m *MCP, name string, args string) ([]byte, error) {
	t.Helper()
	var a map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		t.Fatal(err)
	}
	res, handled, err := m.MCPCallTool(context.Background(), admin, name, a)
	if !handled {
		t.Fatalf("%s not handled", name)
	}
	return res, err
}

func scriptArgs(script string) string {
	b, _ := json.Marshal(map[string]string{"code": script})
	return string(b)
}

func TestToolDefinitionsAreTheGatewaysShape(t *testing.T) {
	m := NewMCP(newFixture().d, nil)
	defs := m.MCPTools()
	if len(defs) != 2 {
		t.Fatalf("got %d tools, want 2", len(defs))
	}
	// With the default limits, the texts the plan gave verbatim.
	want := []struct{ name, description, schema string }{
		{toolDescribe, describeText, describeSchema},
		{
			toolExecute, "Run one Python script that calls tools as functions and returns only its answer. Get the functions' types from describe_functions first. Arguments are keyword-only; a function ending in _all reads every page. Assign the answer to result, as JSON. The result and the script are size-limited; an error from a limit states the exact limit. A failed tool call raises RuntimeError, which the script may catch. The script is type-checked before it runs, so a type error costs no tool call.",
			`{"type":"object","properties":{"code":{"type":"string","minLength":1,"maxLength":262144}},"required":["code"]}`,
		},
	}
	for i, def := range defs {
		if !json.Valid(def) {
			t.Fatalf("tool %d is not JSON: %s", i, def)
		}
		dec := json.NewDecoder(bytes.NewReader(def))
		var keys []string
		_, _ = dec.Token()
		for dec.More() {
			k, _ := dec.Token()
			keys = append(keys, k.(string))
			var skip json.RawMessage
			_ = dec.Decode(&skip)
		}
		if strings.Join(keys, ",") != "name,description,inputSchema,annotations" {
			t.Errorf("tool %d keys %v", i, keys)
		}
		var got struct {
			Name, Description string
			InputSchema       json.RawMessage `json:"inputSchema"`
			Annotations       json.RawMessage `json:"annotations"`
		}
		_ = json.Unmarshal(def, &got)
		if got.Name != want[i].name || got.Description != want[i].description {
			t.Errorf("tool %d: %s %q", i, got.Name, got.Description)
		}
		if string(got.InputSchema) != want[i].schema || string(got.Annotations) != `{"readOnlyHint":true}` {
			t.Errorf("tool %d: schema %s annotations %s", i, got.InputSchema, got.Annotations)
		}
	}
	if m.MCPMethods() != nil || m.MCPCapabilities() != nil || m.MCPExtensions() != nil {
		t.Error("the extension serves no method, capability or extension")
	}
	if m.MCPInstructions() != instructionsText {
		t.Errorf("instructions %q", m.MCPInstructions())
	}
	for _, s := range []string{describeText, executeText, instructionsText} {
		if len([]rune(s)) > 2000 {
			t.Errorf("text over 2000 characters: %q", s)
		}
	}
}

func TestOtherNamesAreNotHandled(t *testing.T) {
	m := NewMCP(newFixture().d, nil)
	if _, handled, _ := m.MCPCallTool(context.Background(), admin, "call_tool", nil); handled {
		t.Error("call_tool is the gateway's")
	}
	if _, code, _, err := m.MCPServe(context.Background(), admin, "skills/list", nil); code == 0 || err != nil {
		t.Errorf("MCPServe: code %d err %v", code, err)
	}
}

func TestExecuteCodeOKIsStructuredWithoutIsError(t *testing.T) {
	f := newFixture()
	res, err := call(t, NewMCP(f.d, nil), toolExecute, scriptArgs("result = 1"))
	if err != nil {
		t.Fatal(err)
	}
	r := decodeResult(t, res)
	want := `{"ok":true,"result":{"n":1},"calls":0}`
	if string(r.StructuredContent) != want || r.Content[0].Text != want {
		t.Errorf("got %s / %s", r.StructuredContent, r.Content[0].Text)
	}
	if r.IsError != nil || bytes.Contains(res, []byte("isError")) {
		t.Errorf("ok:true carries isError: %s", res)
	}
}

func TestExecuteCodeFailureCarriesIsErrorAndOmitsEmptyFields(t *testing.T) {
	cases := []struct {
		step app.Step
		want string
	}{
		{
			app.Step{Type: app.StepFailed, Kind: "syntax", Message: "invalid syntax", Line: 3},
			`{"ok":false,"error":{"kind":"syntax","message":"invalid syntax","line":3},"calls":0}`,
		},
		{
			app.Step{Type: app.StepFailed, Kind: "limit", Message: "out of memory", Limit: "memory"},
			`{"ok":false,"error":{"kind":"limit","message":"out of memory","limit":"memory"},"calls":0}`,
		},
		{
			app.Step{Type: app.StepFailed, Kind: "runtime", Message: "boom"},
			`{"ok":false,"error":{"kind":"runtime","message":"boom"},"calls":0}`,
		},
	}
	for _, c := range cases {
		f := newFixture()
		f.runner.step = c.step
		res, err := call(t, NewMCP(f.d, nil), toolExecute, scriptArgs("result = 1"))
		if err != nil {
			t.Fatal(err)
		}
		r := decodeResult(t, res)
		if string(r.StructuredContent) != c.want || r.Content[0].Text != c.want {
			t.Errorf("got %s, want %s", r.StructuredContent, c.want)
		}
		if r.IsError == nil || !*r.IsError {
			t.Errorf("ok:false without isError: %s", res)
		}
	}
}

func TestExecuteCodeScriptOutOfBoundsIsRefusedWithoutARun(t *testing.T) {
	for name, args := range map[string]string{
		"too many bytes":                  scriptArgs(strings.Repeat("x", domain.DefaultLimits().ScriptBytes+1)),
		"too many bytes, few code points": scriptArgs(strings.Repeat("é", domain.DefaultLimits().ScriptBytes/2+1)),
		"empty":                           scriptArgs(""),
		"absent":                          `{}`,
		"not a string":                    `{"code":1}`,
		"the old name script":             `{"script":"result = 1"}`,
	} {
		f := newFixture()
		res, err := call(t, NewMCP(f.d, nil), toolExecute, args)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r := decodeResult(t, res)
		if r.IsError == nil || !*r.IsError || !strings.HasPrefix(r.Content[0].Text, "Input validation error: Invalid arguments for tool execute_code: code: ") {
			t.Errorf("%s: %s", name, res)
		}
		if f.runner.starts() != 0 || f.runs.slots != 0 || len(f.runs.recorded()) != 0 {
			t.Errorf("%s: a run was started or logged", name)
		}
	}
	// Exactly the limit runs.
	f := newFixture()
	res, _ := call(t, NewMCP(f.d, nil), toolExecute, scriptArgs(strings.Repeat("é", domain.DefaultLimits().ScriptBytes/2)))
	if r := decodeResult(t, res); r.IsError != nil {
		t.Errorf("a script of 65536 bytes is refused: %s", res)
	}
}

// The tool definition and the size check follow the current limits.
// The gateway builds tools/list once, at start-up, so the definitions must not depend on the
// settings: no limit number in the text, the schema's maxLength at scriptBytes' ceiling. The
// per-call check follows the current scriptBytes.
func TestTheToolDefinitionsDoNotDependOnTheSettings(t *testing.T) {
	f := newFixture()
	before := NewMCP(f.d, nil).MCPTools()
	for _, l := range []domain.Limits{
		{ScriptBytes: 1024, ResultBytes: 1000},
		{ScriptBytes: 262144, ResultBytes: 100000},
	} {
		d := domain.DefaultLimits()
		d.ScriptBytes, d.ResultBytes = l.ScriptBytes, l.ResultBytes
		l = d
		f.withLimits(l)
		after := NewMCP(f.d, nil).MCPTools()
		for i := range before {
			if string(after[i]) != string(before[i]) {
				t.Fatalf("definition %d changed with the limits:\n%s\n%s", i, before[i], after[i])
			}
		}
	}
	if ceiling := domain.Bounds()[domain.FieldScriptBytes].Max; !strings.Contains(string(before[1]), `"maxLength":`+strconv.Itoa(ceiling)+`}`) {
		t.Fatalf("maxLength is not the ceiling: %s", before[1])
	}
}

func TestExecuteCodeChecksTheCurrentScriptBytes(t *testing.T) {
	f := newFixture()
	l := domain.DefaultLimits()
	l.ScriptBytes, l.ResultBytes = 2048, 5000
	f.withLimits(l)
	m := NewMCP(f.d, nil)
	res, _ := call(t, m, toolExecute, scriptArgs(strings.Repeat("é", 1025)))
	if r := decodeResult(t, res); !strings.HasSuffix(r.Content[0].Text, "code: Too big: expected string to have <=2048 bytes") {
		t.Fatalf("2050 bytes: %s", res)
	}
	if f.runner.starts() != 0 {
		t.Fatal("a script over the limit started")
	}
	res, _ = call(t, m, toolExecute, scriptArgs(strings.Repeat("é", 1024)))
	if r := decodeResult(t, res); r.IsError != nil {
		t.Fatalf("a script of exactly 2048 bytes is refused: %s", res)
	}
}

func TestExecuteCodeUnlicensedIsUnavailableBeforeAnyCheck(t *testing.T) {
	want := `{"ok":false,"error":{"kind":"unavailable","message":"` + app.MessageNotLicensed + `"},"calls":0}`
	for _, args := range []string{scriptArgs("result = 1"), scriptArgs(strings.Repeat("x", domain.DefaultLimits().ScriptBytes+1)), `{}`} {
		f := newFixture()
		f.lic = false
		res, err := call(t, NewMCP(f.d, nil), toolExecute, args)
		if err != nil {
			t.Fatal(err)
		}
		r := decodeResult(t, res)
		if string(r.StructuredContent) != want || r.IsError == nil || !*r.IsError {
			t.Errorf("got %s", res)
		}
		if f.runner.starts() != 0 || f.runs.slots != 0 || len(f.runs.recorded()) != 0 {
			t.Error("an unlicensed gateway started or logged a run")
		}
	}
}

func TestExecuteCodeUnexpectedErrorIsReturned(t *testing.T) {
	f := newFixture()
	f.reg.err = errors.New("store failed")
	res, err := call(t, NewMCP(f.d, nil), toolExecute, scriptArgs("result = 1"))
	if err == nil || res != nil {
		t.Fatalf("got %s, %v", res, err)
	}
}

func TestExecuteCodeClientLeftIsQuiet(t *testing.T) {
	f := newFixture()
	f.runner.block = true
	m := NewMCP(f.d, f.d.Logger)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for f.runner.starts() == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	script := "result = 'do-not-log-me'"
	raw, _ := json.Marshal(script)
	args := map[string]json.RawMessage{"code": raw}
	res, handled, err := m.MCPCallTool(ctx, admin, toolExecute, args)
	if !handled || err != nil {
		t.Fatalf("handled %v err %v", handled, err)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(res, &obj) != nil {
		t.Fatalf("not a JSON object: %s", res)
	}
	rows := f.runs.recorded()
	if len(rows) != 1 || rows[0].Outcome != domain.OutcomeCancelled {
		t.Fatalf("run rows %+v", rows)
	}
	logs := f.logs.String()
	if strings.Contains(logs, "level=ERROR") || strings.Contains(logs, "do-not-log-me") {
		t.Errorf("logs: %s", logs)
	}
}

func TestDescribeFunctions(t *testing.T) {
	f := newFixture()
	res, err := call(t, NewMCP(f.d, nil), toolDescribe, `{"tools":["git.nope","git.get_repo"]}`)
	if err != nil {
		t.Fatal(err)
	}
	r := decodeResult(t, res)
	if r.IsError != nil {
		t.Fatalf("isError: %s", res)
	}
	var got struct {
		Stubs       *string `json:"stubs"`
		Unavailable []struct {
			Tool, Reason string
		} `json:"unavailable"`
	}
	if err := json.Unmarshal(r.StructuredContent, &got); err != nil {
		t.Fatal(err)
	}
	if got.Stubs == nil || len(got.Unavailable) != 2 ||
		got.Unavailable[0] != (struct{ Tool, Reason string }{"git.nope", "not_found"}) ||
		got.Unavailable[1] != (struct{ Tool, Reason string }{"git.get_repo", "no_contract"}) {
		t.Errorf("got %s", r.StructuredContent)
	}
	if r.Content[0].Text != string(r.StructuredContent) {
		t.Error("the text is not the structured content")
	}
}

func TestDescribeFunctionsRefusesBadArguments(t *testing.T) {
	many, _ := json.Marshal(map[string][]string{"tools": strings.Split(strings.Repeat("git.a,", 21)[:6*21-1], ",")})
	for _, args := range []string{`{}`, `{"tools":[]}`, `{"tools":[""]}`, `{"tools":"git.a"}`, string(many)} {
		res, err := call(t, NewMCP(newFixture().d, nil), toolDescribe, args)
		if err != nil {
			t.Fatal(err)
		}
		r := decodeResult(t, res)
		if r.IsError == nil || !strings.HasPrefix(r.Content[0].Text, "Input validation error: Invalid arguments for tool describe_functions: tools") {
			t.Errorf("%s: %s", args, res)
		}
	}
}

func TestDescribeFunctionsUnlicensedAndUnexpected(t *testing.T) {
	f := newFixture()
	f.lic = false
	res, err := call(t, NewMCP(f.d, nil), toolDescribe, `{"tools":["git.get_repo"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if r := decodeResult(t, res); r.IsError == nil || r.Content[0].Text != app.MessageNotLicensed {
		t.Errorf("got %s", res)
	}
	f = newFixture()
	f.cat.err = errors.New("catalog down")
	if res, err := call(t, NewMCP(f.d, nil), toolDescribe, `{"tools":["git.get_repo"]}`); err == nil || res != nil {
		t.Errorf("got %s, %v", res, err)
	}
}
