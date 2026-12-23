// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/platform/license"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// The end-to-end tests of code mode: the edition served as cmd/mcp-registry-ee serves it, a fake
// upstream registered with the operator's create-server, contracts imported and tools enabled
// through the admin API, and scripts run by the agent's sk_ token on a real runner container.

// The fake upstream's server and tools: get_item answers one item, list_items pages through the
// items 1 to 5 (both json-text, with the pinned contract cmPack).
const (
	cmServer        = "fake"
	getItemInput    = `{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}`
	getItemOutput   = `{"type":"object","required":["id","name"],"properties":{"id":{"type":"integer"},"name":{"type":"string"}}}`
	listItemsInput  = `{"type":"object","properties":{"page":{"type":"integer"},"per_page":{"type":"integer"}}}`
	listItemsOutput = `{"type":"array","items":{"type":"integer"}}`
	listItemsPaging = `{"kind":"page","pageParam":"page","sizeParam":"per_page","maxSize":2,"items":""}`
	// callsGraceForTests is the core's calls grace (internal/platform/app callsGrace).
	callsGraceForTests = 5 * time.Second
)

// getItem answers the item id with the name "item".
func getItem(args map[string]any) string {
	return textResult(fmt.Sprintf(`{"id":%v,"name":"item"}`, args["id"]))
}

// listItems answers one page of the items 1 to 5.
func listItems(args map[string]any) string {
	page, _ := args["page"].(float64)
	size, _ := args["per_page"].(float64)
	var items []string
	for i := int(page-1) * int(size); i < int(page)*int(size) && i < 5; i++ {
		items = append(items, strconv.Itoa(i+1))
	}
	return textResult("[" + strings.Join(items, ",") + "]")
}

// newCodeModeStack is newEEStack with the code mode module built with runTimeout as its whole-run
// limit, which no variable sets (every limit of design 9 is a constant; tests only).
func newCodeModeStack(t *testing.T, env map[string]string, runTimeout time.Duration) *eeStack {
	t.Helper()
	s := newEEStack(t, env, nil)
	settings, err := codeModeSettingsOf(env)
	if err != nil {
		t.Fatal(err)
	}
	settings.runTimeout = runTimeout
	key, err := config.SecretVar(env, "LICENSE_KEY", readTextFile)
	if err != nil {
		t.Fatal(err)
	}
	// The code mode module is the last of extensionsWith's.
	s.ext[len(s.ext)-1] = codeModeExtension(settings, license.Load(license.Config{Key: key}, testKeys(t)), key)
	return s
}

// cmOptions shape a code mode fixture.
type cmOptions struct {
	runner     bool           // start a runner container (skipped with CODE_RUNNER_INT_SKIP=1)
	workers    int            // its workers (default 2)
	runTimeout time.Duration  // the whole-run limit (0 = the constant)
	access     map[string]any // the server's access (nil = all)
	stoppable  bool           // serve with serveStoppable
	bare       bool           // import no contract and enable no tool
	clock      *stepClock     // the extensions' clock (then runTimeout is not set)
	licence    string         // LICENSE_KEY (default: code_mode for a year)
}

// cmStack is a served edition with code mode, the fake upstream registered as the server fake,
// the administrator root (signed in, and with an sk_ token) and the member agent (an sk_ token).
type cmStack struct {
	*eeStack
	up         *fakeUpstream
	runner     runnerContainer
	admin      *http.Cookie
	adminToken string
	agent      string
	stop       func() // with stoppable
}

func newCodeModeFixture(t *testing.T, o cmOptions) *cmStack {
	t.Helper()
	runnerURL := "http://127.0.0.1:9"
	var rc runnerContainer
	if o.runner {
		if o.workers == 0 {
			o.workers = 2
		}
		runnerURL, rc = startCodeRunner(t, o.workers)
	}
	up := newFakeUpstream(t)
	up.setTool("get_item", getItemInput, "", getItem)
	up.setTool("list_items", listItemsInput, "", listItems)
	if o.licence == "" {
		o.licence = testLicence(t, time.Now().Add(365*24*time.Hour), false, codeModeFeature)
	}
	env := map[string]string{"CODE_MODE": "on", "CODE_RUNNER_URL": runnerURL, "CODE_RUNNER_TOKEN": runnerToken, "LICENSE_KEY": o.licence}
	var s *eeStack
	if o.clock != nil {
		s = newEEStack(t, env, o.clock)
	} else {
		s = newCodeModeStack(t, env, o.runTimeout)
	}
	c := &cmStack{eeStack: s, up: up, runner: rc}
	if o.stoppable {
		c.stop = s.serveStoppable()
	} else {
		s.serve()
	}
	s.mustCLI("create-user", "--sub", "root", "--name", "root", "--admin")
	s.mustCLI("create-user", "--sub", "agent", "--name", "agent")
	c.adminToken = s.mustCLI("create-token", "root", "--name", "admin")
	c.agent = s.mustCLI("create-token", "agent", "--name", "agent")
	access := o.access
	if access == nil {
		access = map[string]any{"kind": "all"}
	}
	raw, _ := json.Marshal(map[string]any{
		"slug": cmServer, "name": cmServer, "description": "d", "url": up.url(), "auth": map[string]any{"kind": "none"}, "access": access,
	})
	file := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	s.mustCLI("create-server", "--json", file, "--as", "root")
	c.admin = s.signIn("root")
	if !o.bare {
		c.importPack()
		c.enable("get_item")
		c.enable("list_items")
	}
	return c
}

// api sends an admin API request with the administrator's session: the status and the body.
func (c *cmStack) api(method, path, body string) (int, string) {
	c.t.Helper()
	code, out, _ := c.request(method, path, body, "Cookie", c.admin.Name+"="+c.admin.Value, "Origin", c.base,
		"Content-Type", "application/json")
	return code, out
}

// setLimits replaces the limits through PUT /api/codemode/settings: the defaults with maxCalls and
// runsPerPerson (a JSON value, "null" for off).
func (c *cmStack) setLimits(maxCalls int, runsPerPerson string) {
	c.t.Helper()
	body := `{"limits":{"scriptBytes":65536,"runTimeoutMs":120000,"cpuMs":10000,"memoryBytes":67108864,"maxCalls":` +
		strconv.Itoa(maxCalls) + `,"resultBytes":24000,"answerBytes":2097152,"runsPerPerson":` + runsPerPerson + `}}`
	if code, out := c.api(http.MethodPut, "/api/codemode/settings", body); code != http.StatusOK {
		c.t.Fatalf("PUT settings: %d %s", code, out)
	}
}

// toolState is a tool of GET /api/codemode/tools.
type toolState struct {
	Tool           string  `json:"tool"`
	State          string  `json:"state"`
	Reason         string  `json:"reason"`
	ContractSHA256 *string `json:"contractSha256"`
	InputSHA256    string  `json:"inputSchemaSha256"`
}

// tools are the server's tools for code mode, by name.
func (c *cmStack) tools() map[string]toolState {
	c.t.Helper()
	code, body := c.api(http.MethodGet, "/api/codemode/tools?server="+cmServer, "")
	var list []toolState
	if err := json.Unmarshal([]byte(body), &list); code != http.StatusOK || err != nil {
		c.t.Fatalf("GET tools: %d %s", code, body)
	}
	out := map[string]toolState{}
	for _, s := range list {
		out[s.Tool] = s
	}
	return out
}

// importPack imports the pinned contracts of get_item and list_items, written for the input
// schemas the server has now.
func (c *cmStack) importPack() {
	c.t.Helper()
	st := c.tools()
	pack := fmt.Sprintf(`{"contractVersion":1,"name":"fake-pack","version":"1.0.0","tools":[
		{"tool":"get_item","inputSchemaSha256":%q,"decode":"json-text","variants":[{"when":{},"output":%s}]},
		{"tool":"list_items","inputSchemaSha256":%q,"decode":"json-text","variants":[{"when":{},"output":%s,"paging":%s}]}]}`,
		st["get_item"].InputSHA256, getItemOutput, st["list_items"].InputSHA256, listItemsOutput, listItemsPaging)
	code, body := c.api(http.MethodPut, "/api/codemode/contracts/"+cmServer, pack)
	if code != http.StatusOK || body != `{"tools":[{"tool":"get_item","result":"ready"},{"tool":"list_items","result":"ready"}]}` {
		c.t.Fatalf("PUT contracts: %d %s", code, body)
	}
}

// enable enables a tool against its current contract and input schema; its state then is enabled.
func (c *cmStack) enable(tool string) {
	c.t.Helper()
	st := c.tools()[tool]
	if st.ContractSHA256 == nil {
		c.t.Fatalf("%s has no contract: %+v", tool, st)
	}
	body := fmt.Sprintf(`{"contractSha256":%q,"inputSchemaSha256":%q}`, *st.ContractSHA256, st.InputSHA256)
	code, out := c.api(http.MethodPut, "/api/codemode/tools/"+cmServer+"/"+tool, body)
	if code != http.StatusOK || !strings.Contains(out, `"state":"enabled"`) {
		c.t.Fatalf("PUT tools/%s: %d %s", tool, code, out)
	}
}

// mcpReply is the answer to one tools/call.
type mcpReply struct {
	status     int
	raw        string
	requestID  string
	isError    bool
	text       string
	structured json.RawMessage
}

// mcpCall sends one tools/call of name with args by token. It does not touch t, so a test's own
// goroutines may call it.
func (s *eeStack) mcpCall(token, name string, args any) (mcpReply, error) {
	params, err := json.Marshal(map[string]any{"name": name, "arguments": args})
	if err != nil {
		return mcpReply{}, err
	}
	req, err := http.NewRequest(http.MethodPost, s.base+"/mcp", bytes.NewReader(
		append(append([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`), params...), '}')))
	if err != nil {
		return mcpReply{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return mcpReply{}, err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return mcpReply{}, err
	}
	out := mcpReply{status: res.StatusCode, raw: string(raw), requestID: res.Header.Get("X-Request-Id")}
	var env struct {
		Result *struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			Structured json.RawMessage `json:"structuredContent"`
			IsError    bool            `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.Result == nil {
		return out, fmt.Errorf("tools/call %s: %d %s", name, res.StatusCode, raw)
	}
	out.isError, out.structured = env.Result.IsError, env.Result.Structured
	if len(env.Result.Content) > 0 {
		out.text = env.Result.Content[0].Text
	}
	return out, nil
}

// executed is what execute_code answered.
type executed struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Calls  int             `json:"calls"`
	Error  *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
		Line    int    `json:"line"`
		Tool    string `json:"tool"`
		Limit   string `json:"limit"`
	} `json:"error"`
	isError   bool
	requestID string
}

// kind is the error's kind and limit ("kind/limit"), or "ok".
func (e executed) kind() string {
	if e.Error == nil {
		return "ok"
	}
	if e.Error.Limit != "" {
		return e.Error.Kind + "/" + e.Error.Limit
	}
	return e.Error.Kind
}

// tryExecute runs a script as token; safe in a test's goroutines.
func (s *eeStack) tryExecute(token, script string) (executed, error) {
	r, err := s.mcpCall(token, "execute_code", map[string]any{"script": script})
	if err != nil {
		return executed{}, err
	}
	var e executed
	if err := json.Unmarshal(r.structured, &e); err != nil {
		return executed{}, fmt.Errorf("execute_code: %s", r.raw)
	}
	e.isError, e.requestID = r.isError, r.requestID
	if e.isError == e.OK {
		return executed{}, fmt.Errorf("execute_code: isError %v with ok %v: %s", r.isError, e.OK, r.raw)
	}
	return e, nil
}

// execute runs a script as the agent.
func (c *cmStack) execute(script string) executed {
	c.t.Helper()
	e, err := c.tryExecute(c.agent, script)
	if err != nil {
		c.t.Fatal(err)
	}
	return e
}

// described is what describe_functions answered.
type described struct {
	Stubs       string `json:"stubs"`
	Unavailable []struct {
		Tool   string `json:"tool"`
		Reason string `json:"reason"`
	} `json:"unavailable"`
}

// unavailable is the unavailable tools as "tool:reason".
func (d described) unavailable() []string {
	out := []string{}
	for _, u := range d.Unavailable {
		out = append(out, u.Tool+":"+u.Reason)
	}
	return out
}

// describe asks describe_functions for refs as token.
func (c *cmStack) describe(token string, refs ...string) described {
	c.t.Helper()
	r, err := c.mcpCall(token, "describe_functions", map[string]any{"tools": refs})
	if err != nil {
		c.t.Fatal(err)
	}
	var d described
	if err := json.Unmarshal(r.structured, &d); r.isError || err != nil {
		c.t.Fatalf("describe_functions: %s", r.raw)
	}
	return d
}

// count is one integer the database answers.
func (s *eeStack) count(sql string, args ...any) int {
	s.t.Helper()
	var n int
	if err := s.db.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

// toolNames are the names tools/list gives an sk_ token of a new member.
func toolNames(t *testing.T, s *eeStack) []string {
	t.Helper()
	s.mustCLI("create-user", "--sub", "lister", "--name", "lister")
	token := s.mustCLI("create-token", "lister", "--name", "lister")
	code, body, _ := s.request(http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		"Authorization", "Bearer "+token, "Content-Type", "application/json", "Accept", "application/json, text/event-stream")
	var env struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &env); code != http.StatusOK || err != nil {
		t.Fatalf("tools/list: %d %s", code, body)
	}
	var names []string
	for _, tl := range env.Result.Tools {
		names = append(names, tl.Name)
	}
	return names
}

// The two tools are on /mcp only with CODE_MODE=on and a licence with code_mode, after the core's
// own (get_skill is the last of them); without the feature the server says so once and adds
// nothing.
func TestCodeModeTools(t *testing.T) {
	licensed := testLicence(t, time.Now().Add(365*24*time.Hour), false, codeModeFeature)
	t.Run("off", func(t *testing.T) {
		s := newEEStack(t, map[string]string{"LICENSE_KEY": licensed}, nil)
		s.serve()
		if names := toolNames(t, s); slices.Contains(names, "describe_functions") || slices.Contains(names, "execute_code") {
			t.Fatalf("tools without CODE_MODE: %v", names)
		}
	})
	t.Run("on", func(t *testing.T) {
		env := codeModeOn()
		env["LICENSE_KEY"] = licensed
		s := newEEStack(t, env, nil)
		s.serve()
		names := toolNames(t, s)
		i := slices.Index(names, "get_skill")
		if i < 0 || !slices.Equal(names[i+1:], []string{"describe_functions", "execute_code"}) {
			t.Fatalf("tools: %v", names)
		}
		if strings.Contains(s.logs.String(), msgCodeModeNotLicensed) {
			t.Fatalf("records: %s", s.logs.String())
		}
	})
	t.Run("without the feature", func(t *testing.T) {
		env := codeModeOn()
		env["LICENSE_KEY"] = testLicence(t, time.Now().Add(365*24*time.Hour), false, "scim")
		s := newEEStack(t, env, nil)
		s.serve()
		if names := toolNames(t, s); slices.Contains(names, "describe_functions") || slices.Contains(names, "execute_code") {
			t.Fatalf("tools without code_mode: %v", names)
		}
		if n := strings.Count(s.logs.String(), msgCodeModeNotLicensed); n != 1 {
			t.Fatalf("%d records %q: %s", n, msgCodeModeNotLicensed, s.logs.String())
		}
	})
}

// A script reads every page of a pinned contract with _all: one call per page and one for the
// empty page that ends the list, all in the call log under the request id of the run, whose row
// holds the script's hash and size but never its text.
func TestCodeModeOK(t *testing.T) {
	c := newCodeModeFixture(t, cmOptions{runner: true})
	const script = "# the marker of TestCodeModeOK\nresult = fake_list_items_all()\n"
	got := c.execute(script)
	if !got.OK || string(got.Result) != "[1,2,3,4,5]" || got.Calls != 4 {
		t.Fatalf("execute_code: %+v %s", got, got.Result)
	}
	if n := c.up.calls(); n != 4 {
		t.Fatalf("upstream calls: %d", n)
	}
	var (
		requestID, sha, outcome string
		functions               []string
		calls, size             int
	)
	if err := c.db.QueryRow(context.Background(), `select request_id, code_sha256, code_bytes, functions, calls, outcome
		from ee_codemode.runs`).Scan(&requestID, &sha, &size, &functions, &calls, &outcome); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(script))
	if outcome != "ok" || sha != hex.EncodeToString(sum[:]) || size != len(script) || calls != 4 ||
		!slices.Equal(functions, []string{"fake_list_items_all"}) || requestID == "" {
		t.Fatalf("run row: %s %s %d %v %d %q", outcome, sha, size, functions, calls, requestID)
	}
	if got.requestID != "" && got.requestID != requestID {
		t.Fatalf("X-Request-Id %q, the run's %q", got.requestID, requestID)
	}
	if n := c.count(`select count(*) from gateway.calls where request_id = $1 and server = $2 and tool = 'list_items' and outcome = 'ok'`,
		requestID, cmServer); n != 4 || c.count(`select count(*) from gateway.calls`) != 4 {
		t.Fatalf("call log rows of the run: %d", n)
	}
	var row string
	if err := c.db.QueryRow(context.Background(), `select r::text from ee_codemode.runs r`).Scan(&row); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(row, "marker") || strings.Contains(row, "result =") || strings.Contains(row, "fake_list_items_all()") {
		t.Fatalf("the run row holds the script: %s", row)
	}
}

// Every kind of design 7.1, each with the tool calls it cost the upstream.
func TestCodeModeErrorKinds(t *testing.T) {
	c := newCodeModeFixture(t, cmOptions{runner: true})
	check := func(t *testing.T, script, kind string, calls int) executed {
		t.Helper()
		before := c.up.calls()
		got := c.execute(script)
		if got.kind() != kind || got.Calls != calls || c.up.calls()-before != calls {
			t.Fatalf("got %s with %d calls (upstream %d), want %s with %d: %+v %+v",
				got.kind(), got.Calls, c.up.calls()-before, kind, calls, got, got.Error)
		}
		return got
	}
	t.Run("syntax", func(t *testing.T) { check(t, "result = (", "syntax", 0) })
	t.Run("type", func(t *testing.T) { check(t, `result = fake_get_item(id="one")`, "type", 0) })
	t.Run("runtime", func(t *testing.T) { check(t, "result = 1 / 0", "runtime", 0) })
	t.Run("tool", func(t *testing.T) {
		c.up.setTool("get_item", getItemInput, "", func(map[string]any) string { return errorResult("the item is gone") })
		defer c.up.setTool("get_item", getItemInput, "", getItem)
		if got := check(t, "result = fake_get_item(id=1)", "tool", 1); got.Error.Tool != cmServer+".get_item" {
			t.Fatalf("tool %q", got.Error.Tool)
		}
		got := check(t, "try:\n    fake_get_item(id=1)\nexcept RuntimeError as e:\n    result = str(e)\n", "ok", 1)
		if string(got.Result) != `"the item is gone"` {
			t.Fatalf("a caught RuntimeError: %s", got.Result)
		}
	})
	t.Run("contract", func(t *testing.T) {
		c.up.setTool("get_item", getItemInput, "", func(map[string]any) string { return textResult(`{"id":"one","name":"item"}`) })
		defer c.up.setTool("get_item", getItemInput, "", getItem)
		if got := check(t, "result = fake_get_item(id=1)", "contract", 1); got.Error.Tool != cmServer+".get_item" {
			t.Fatalf("tool %q", got.Error.Tool)
		}
	})
	t.Run("calls", func(t *testing.T) {
		// The administrator's maxCalls, applied at once on this replica.
		c.setLimits(200, "null")
		defer c.setLimits(1000, "null")
		check(t, "for i in range(201):\n    fake_get_item(id=i)\nresult = 1\n", "limit/calls", 200)
	})
	t.Run("answer_size", func(t *testing.T) {
		const prefix, suffix = `{"id":1,"name":"`, `"}`
		big := prefix + strings.Repeat("x", 2<<20+1-len(prefix)-len(suffix)) + suffix
		c.up.setTool("get_item", getItemInput, "", func(map[string]any) string { return textResult(big) })
		defer c.up.setTool("get_item", getItemInput, "", getItem)
		check(t, "result = fake_get_item(id=1)", "limit/answer_size", 1)
	})
	t.Run("result_size", func(t *testing.T) { check(t, `result = "x" * 30000`, "limit/result_size", 0) })
	t.Run("cpu_time", func(t *testing.T) { check(t, "while True:\n    pass\n", "limit/cpu_time", 0) })
	t.Run("runs_in_progress", func(t *testing.T) {
		// The cap is off by default; the administrator sets 2.
		c.setLimits(1000, "2")
		defer c.setLimits(1000, "null")
		before := c.up.calls()
		release := c.up.hold()
		defer release()
		var wg sync.WaitGroup
		results := make([]executed, 2)
		errs := make([]error, 2)
		for i := range 2 {
			wg.Go(func() { results[i], errs[i] = c.tryExecute(c.agent, "result = fake_get_item(id=1)") })
		}
		waitFor(t, 60*time.Second, func() bool { return c.up.calls()-before == 2 }, func() string { return "two held calls" })
		check(t, "result = 1", "limit/runs_in_progress", 0)
		release()
		wg.Wait()
		for i := range 2 {
			if errs[i] != nil || results[i].kind() != "ok" || results[i].Calls != 1 {
				t.Fatalf("held run %d: %+v %v", i, results[i], errs[i])
			}
		}
	})
	// Last: the runner is gone after it.
	t.Run("unavailable", func(t *testing.T) {
		c.runner.stop(t)
		check(t, "result = 1", "unavailable", 0)
	})
}

// The whole-run limit fires while a tool call is in flight: the agent hears at once, the runner
// drops the run, and the call finishes in the background into the call log.
func TestCodeModeRunTime(t *testing.T) {
	c := newCodeModeFixture(t, cmOptions{runner: true, runTimeout: 2 * time.Second})
	release := c.up.hold()
	defer release()
	start := time.Now()
	got := c.execute("result = fake_get_item(id=1)")
	took := time.Since(start)
	if got.kind() != "limit/run_time" || got.Calls != 1 || took > 3*time.Second {
		t.Fatalf("after %s: %+v %+v", took, got, got.Error)
	}
	t.Logf("run_time answered after %s", took)
	waitFor(t, 5*time.Second, func() bool { return c.runner.busy(t) == 0 }, func() string { return "the runner still holds the run" })
	if n := c.count(`select count(*) from gateway.calls`); n != 0 {
		t.Fatalf("%d call log rows while the call is held", n)
	}
	release()
	waitFor(t, 10*time.Second, func() bool {
		return c.count(`select count(*) from gateway.calls where tool = 'get_item' and outcome = 'ok'`) == 1
	}, func() string { return "no call log row after the release" })
	if n := c.count(`select count(*) from ee_codemode.runs where outcome = 'limit' and calls = 1`); n != 1 {
		t.Fatalf("run rows: %d", n)
	}
}

// A tool whose input schema changed after it was enabled is stale after a sync: describe_functions
// says so, and a script naming its function gets no stub and makes no call.
func TestCodeModeStale(t *testing.T) {
	c := newCodeModeFixture(t, cmOptions{runner: true})
	if d := c.describe(c.agent, cmServer+".get_item"); len(d.Unavailable) != 0 || !strings.Contains(d.Stubs, "def fake_get_item(") {
		t.Fatalf("before the change: %+v", d)
	}
	c.up.setTool("get_item", `{"type":"object","properties":{"id":{"type":"integer"},"full":{"type":"boolean"}},"required":["id"]}`, "", getItem)
	c.mustCLI("sync", cmServer, "--as", "root")
	if d := c.describe(c.agent, cmServer+".get_item"); !slices.Equal(d.unavailable(), []string{"fake.get_item:stale"}) ||
		strings.Contains(d.Stubs, "fake_get_item") {
		t.Fatalf("after the change: %+v", d)
	}
	if st := c.tools()["get_item"]; st.State != "stale" {
		t.Fatalf("state %+v", st)
	}
	before := c.up.calls()
	got := c.execute("result = fake_get_item(id=1)")
	t.Logf("a stale function in a script: %s: %+v", got.kind(), got.Error)
	// The script names a function the run defines no stub for: the runner's type check refuses it
	// before any call.
	if got.OK || got.kind() != staleKind || got.Calls != 0 || c.up.calls() != before {
		t.Fatalf("execute_code: %+v %+v, upstream calls %d", got, got.Error, c.up.calls()-before)
	}
}

// staleKind is the kind of a script that calls a function it was given no stub for, as a probe of
// the runner found it: its type check reports the name as unresolved (error[unresolved-reference]).
const staleKind = "type"

// Contract violations make a tool violated once three within 24 hours come from at least two
// people; one person's alone never do. Violated lasts until an administrator enables it again.
func TestCodeModeViolated(t *testing.T) {
	c := newCodeModeFixture(t, cmOptions{runner: true})
	c.up.setTool("get_item", getItemInput, "", func(map[string]any) string { return textResult(`{"id":1}`) })
	for i := range 3 {
		if got := c.execute("result = fake_get_item(id=1)"); got.kind() != "contract" {
			t.Fatalf("run %d: %+v %+v", i, got, got.Error)
		}
	}
	if st := c.tools()["get_item"]; st.State != "enabled" {
		t.Fatalf("after three violations of one person: %+v", st)
	}
	got, err := c.tryExecute(c.adminToken, "result = fake_get_item(id=1)")
	if err != nil || got.kind() != "contract" {
		t.Fatalf("the second person's run: %+v %v", got, err)
	}
	if d := c.describe(c.agent, cmServer+".get_item"); !slices.Equal(d.unavailable(), []string{"fake.get_item:violated"}) {
		t.Fatalf("after a second person's violation: %+v", d)
	}
	if st := c.tools()["get_item"]; st.State != "violated" {
		t.Fatalf("state %+v", st)
	}
	c.up.setTool("get_item", getItemInput, "", getItem)
	c.enable("get_item")
	if d := c.describe(c.agent, cmServer+".get_item"); len(d.Unavailable) != 0 || !strings.Contains(d.Stubs, "def fake_get_item(") {
		t.Fatalf("enabled again: %+v", d)
	}
	if got := c.execute("result = fake_get_item(id=7)"); string(got.Result) != `{"id":7,"name":"item"}` {
		t.Fatalf("enabled again: %+v %s", got, got.Result)
	}
}

// A person who may not use the server gets not_found for its tool, the answer for a tool that does
// not exist.
func TestCodeModeNotFound(t *testing.T) {
	c := newCodeModeFixture(t, cmOptions{access: map[string]any{"kind": "groups", "groups": []string{"dev"}}})
	refs := []string{cmServer + ".get_item", cmServer + ".nope", "ghost.get_item"}
	want := []string{"fake.get_item:not_found", "fake.nope:not_found", "ghost.get_item:not_found"}
	if d := c.describe(c.agent, refs...); !slices.Equal(d.unavailable(), want) || d.Stubs != c.describe(c.agent, refs[1:]...).Stubs {
		t.Fatalf("the agent: %+v", d)
	}
	if d := c.describe(c.adminToken, cmServer+".get_item"); len(d.Unavailable) != 0 || !strings.Contains(d.Stubs, "def fake_get_item(") {
		t.Fatalf("the administrator: %+v", d)
	}
}

// Once the licence stops counting, execute_code answers unavailable, describe_functions an error
// with the same text, and the admin API 403.
func TestCodeModeLicenceLapse(t *testing.T) {
	clock := &stepClock{t: time.Now()}
	c := newCodeModeFixture(t, cmOptions{clock: clock, licence: testLicence(t, time.Now().Add(time.Hour), true, codeModeFeature)})
	if d := c.describe(c.agent, cmServer+".get_item"); len(d.Unavailable) != 0 {
		t.Fatalf("licensed: %+v", d)
	}
	clock.set(time.Now().Add(2 * time.Hour))
	const text = "Code mode is unavailable: the licence does not include it."
	if got := c.execute("result = 1"); got.kind() != "unavailable" || got.Error.Message != text || got.Calls != 0 {
		t.Fatalf("execute_code: %+v %+v", got, got.Error)
	}
	r, err := c.mcpCall(c.agent, "describe_functions", map[string]any{"tools": []string{cmServer + ".get_item"}})
	if err != nil || !r.isError || r.text != text {
		t.Fatalf("describe_functions: %+v %v", r, err)
	}
	if code, body := c.api(http.MethodGet, "/api/codemode/runs", ""); code != http.StatusForbidden || !strings.Contains(body, msgCodeModeForbidden) {
		t.Fatalf("the admin API: %d %s", code, body)
	}
	if n := c.count(`select count(*) from ee_codemode.runs`); n != 0 {
		t.Fatalf("%d runs logged", n)
	}
}

// A run paused at a held call when the server stops: once the calls grace is over the gateway
// sends DELETE, so the runner holds nothing within the grace plus 5 s.
func TestCodeModeShutdownDeletesOpenRuns(t *testing.T) {
	c := newCodeModeFixture(t, cmOptions{runner: true, stoppable: true})
	release := c.up.hold()
	defer release()
	type answer struct {
		got executed
		err error
	}
	done := make(chan answer, 1)
	go func() {
		got, err := c.tryExecute(c.agent, "result = fake_get_item(id=1)")
		done <- answer{got, err}
	}()
	waitFor(t, 60*time.Second, func() bool { return c.up.calls() == 1 && c.runner.busy(t) == 1 }, func() string { return "a held run" })
	start := time.Now()
	c.stop()
	stopped := time.Since(start)
	waitFor(t, callsGraceForTests+5*time.Second-stopped, func() bool { return c.runner.busy(t) == 0 }, func() string {
		return "the runner still holds the run " + time.Since(start).String() + " after the stop"
	})
	t.Logf("the server stopped after %s, the runner was free after %s", stopped, time.Since(start))
	// The server answers the agent before it stops: the gateway is shutting down.
	if a := <-done; a.err != nil || a.got.kind() != "unavailable" || a.got.Error.Message != "The gateway is shutting down. Try again." {
		t.Fatalf("the agent's answer: %+v %v", a.got, a.err)
	}
}

// The settings round-trip through the real stack: no row is the defaults, a PUT is stored, audited
// and read back, a bad PUT is a 422 naming every field and stores nothing.
// memberTokenStatus is what a member's sk_ token gets on an admin route of /api/codemode: the
// session guard refuses any token there ("tokens do not work on the web API").
const memberTokenStatus = http.StatusUnauthorized

func TestCodeModeSettingsAPI(t *testing.T) {
	c := newCodeModeFixture(t, cmOptions{bare: true})
	code, body := c.api(http.MethodGet, "/api/codemode/settings", "")
	if code != http.StatusOK || !strings.Contains(body, `"limits":{"scriptBytes":65536,"runTimeoutMs":120000,"cpuMs":10000,`+
		`"memoryBytes":67108864,"maxCalls":1000,"resultBytes":24000,"answerBytes":2097152,"runsPerPerson":null}`) {
		t.Fatalf("GET: %d %s", code, body)
	}
	c.setLimits(50, "3")
	if code, body := c.api(http.MethodGet, "/api/codemode/settings", ""); code != http.StatusOK ||
		!strings.Contains(body, `"maxCalls":50,"resultBytes":24000,"answerBytes":2097152,"runsPerPerson":3}`) {
		t.Fatalf("GET after PUT: %d %s", code, body)
	}
	if n := c.count(`select count(*) from ee_codemode.settings where max_calls = 50 and runs_per_person = 3`); n != 1 {
		t.Fatalf("stored rows: %d", n)
	}
	if n := c.count(`select count(*) from platform.audit_log a join identity.users u on u.id = a.actor_id
		where a.action = 'codemode.limits_update' and u.oidc_sub = 'root'
		and a.meta->'old'->>'maxCalls' = '1000' and a.meta->'new'->>'maxCalls' = '50'`); n != 1 {
		t.Fatalf("audit records with old and new: %d", n)
	}
	code, body = c.api(http.MethodPut, "/api/codemode/settings", `{"limits":{"scriptBytes":1,"runTimeoutMs":120000,"cpuMs":10000,`+
		`"memoryBytes":67108864,"maxCalls":0,"resultBytes":24000,"answerBytes":2097152,"runsPerPerson":null}}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, `"code":"invalid_limits"`) || !strings.Contains(body, `"field":"scriptBytes"`) || !strings.Contains(body, `"field":"maxCalls"`) {
		t.Fatalf("bad PUT: %d %s", code, body)
	}
	if n := c.count(`select count(*) from ee_codemode.settings where max_calls = 50`); n != 1 {
		t.Fatal("a refused PUT changed the row")
	}
	// The agent's member token is not an administrator's session: refused like every admin route,
	// with the same status.
	for _, r := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/codemode/runs", ""},
		{http.MethodGet, "/api/codemode/settings", ""},
		{http.MethodPut, "/api/codemode/settings", "{}"},
	} {
		// Same origin, so the PUT passes the CSRF check and meets the session guard.
		code, body, _ := c.request(r.method, r.path, r.body, "Authorization", "Bearer "+c.agent, "Origin", c.base,
			"Content-Type", "application/json")
		if code != memberTokenStatus || !strings.Contains(body, `"code":"unauthenticated"`) {
			t.Errorf("a member's token, %s %s: %d %s", r.method, r.path, code, body)
		}
	}
}

// Importing, enabling and disabling write one audit record each.
func TestCodeModeAudit(t *testing.T) {
	c := newCodeModeFixture(t, cmOptions{bare: true})
	c.importPack()
	c.enable("get_item")
	if code, body := c.api(http.MethodDelete, "/api/codemode/tools/"+cmServer+"/get_item", ""); code != http.StatusNoContent {
		t.Fatalf("DELETE: %d %s", code, body)
	}
	for action, target := range map[string]string{
		"codemode.contract_import": cmServer, "codemode.tool_enable": cmServer + ".get_item", "codemode.tool_disable": cmServer + ".get_item",
	} {
		if n := c.count(`select count(*) from platform.audit_log where action = $1`, action); n != 1 {
			t.Errorf("%d records of %s", n, action)
		}
		if n := c.count(`select count(*) from platform.audit_log a join identity.users u on u.id = a.actor_id
			where a.action = $1 and a.target = $2 and u.oidc_sub = 'root'`, action, target); n != 1 {
			t.Errorf("%s: no record of root on %s", action, target)
		}
	}
}
