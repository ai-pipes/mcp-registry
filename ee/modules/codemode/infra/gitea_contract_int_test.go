// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package infra_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/infra"
)

// giteaContractFile is the shipped contract this test verifies (design 5.4).
const giteaContractFile = "../../../contracts/gitea-mcp.json"

// giteaFieldExceptions are the fields of the contract the seed cannot show both ways, with the
// reason. A field is named "<tool>[<when value>] <path>", the path through the output with [] for
// a list's items. The test fails for an exception it does not need, so the list stays honest.
//
// Every exception below is a field gitea-mcp writes only when Gitea filled it (a nil check in its
// slim.go), which Gitea always does: the contract keeps it optional, as the source does.
var giteaFieldExceptions = map[string]string{
	"commit_read[list] /[]/author":        "Gitea always sends a commit's commit.author",
	"commit_read[list] /[]/message":       "Gitea always sends a commit's commit object",
	"list_pull_requests /[]/base":         "Gitea always sends a pull request's base",
	"list_pull_requests /[]/head":         "Gitea always sends a pull request's head",
	"pull_request_read[get] /base":        "Gitea always sends a pull request's base",
	"pull_request_read[get] /base/repo":   "the base repository is the pull request's own (only a deleted head fork drops head/repo, which the seed shows)",
	"pull_request_read[get] /head":        "Gitea always sends a pull request's head",
	"repo_read[list_my_repos] /[]/owner":  "Gitea always sends a repository's owner",
	"repo_read[list_org_repos] /[]/owner": "Gitea always sends a repository's owner",
}

// TestGiteaContract runs gitea-mcp (the version the contract names) against a seeded Gitea and
// checks the shipped contract against it: the input schemas it was written for, every answer of
// every variant, every field present and (when optional) absent, no field the contract lacks, the
// page past the last one and the page size the server allows.
func TestGiteaContract(t *testing.T) {
	raw, err := os.ReadFile(giteaContractFile)
	if err != nil {
		t.Fatalf("read the contract: %v", err)
	}
	pack, issues := domain.ParsePack(raw)
	if len(issues) > 0 {
		t.Fatalf("the contract is refused: %v", issues)
	}
	if pack.Name != "gitea-mcp" || pack.Version != "1.13.0" {
		t.Fatalf("the contract is %s %s, the test runs gitea-mcp 1.13.0", pack.Name, pack.Version)
	}

	stack := startGiteaStack(t)
	seed := stack.seed()
	v := newVerifier(t, stack.mcpURL, pack)
	v.checkInputs()

	const owner, repo = seedOrg, "repo-a"
	at := func(extra map[string]any) map[string]any {
		args := map[string]any{"owner": owner, "repo": repo}
		for k, val := range extra {
			args[k] = val
		}
		return args
	}

	// repo_read: the authenticated user's and the organisation's repositories.
	v.readAll("repo_read", map[string]any{"method": "list_my_repos"}, seed.orgRepoCount)
	v.readAll("repo_read", map[string]any{"method": "list_org_repos", "org": seedOrg}, seed.orgRepoCount)

	// list_pull_requests: every state, and a repository without pull requests.
	v.readAll("list_pull_requests", at(map[string]any{"state": "all"}), seed.pullCount)
	v.readAll("list_pull_requests", map[string]any{"owner": owner, "repo": "repo-b", "state": "all"}, 0)

	// pull_request_read get: every seeded kind of pull request.
	for _, n := range []int64{seed.labelled, seed.plain, seed.closed, seed.merged, seed.manyFiles, seed.deletedFork} {
		v.call("pull_request_read", at(map[string]any{"method": "get", "pull_number": n}))
	}
	// get_files: two pages, and a single page.
	v.readAll("pull_request_read", at(map[string]any{"method": "get_files", "pull_number": seed.manyFiles}), seedBulk)
	v.readAll("pull_request_read", at(map[string]any{"method": "get_files", "pull_number": seed.plain}), 1)
	// get_reviews: two pages, and a pull request without reviews.
	v.readAll("pull_request_read", at(map[string]any{"method": "get_reviews", "pull_number": seed.labelled}), seedBulk)
	v.readAll("pull_request_read", at(map[string]any{"method": "get_reviews", "pull_number": seed.plain}), 0)

	// list_issues: issues and pull requests together, then issues alone.
	v.readAll("list_issues", at(map[string]any{"state": "all"}), seed.issueCount)
	v.readAll("list_issues", at(map[string]any{"state": "all", "type": "issues"}), 2)

	// commit_read list: two pages, and a repository with its initial commit only.
	v.readAll("commit_read", at(map[string]any{"method": "list"}), seed.commitCount)
	v.readAll("commit_read", map[string]any{"owner": owner, "repo": "repo-b", "method": "list"}, 1)

	v.checkCoverage()
}

// verifier calls gitea-mcp and holds what its answers showed.
type verifier struct {
	t         *testing.T
	client    *mcpClient
	pack      domain.Pack
	validator *infra.AnswerValidator
	// fields are every object property of every variant's output, by name (see
	// giteaFieldExceptions), with whether it is required.
	fields  map[string]bool
	present map[string]bool
	absent  map[string]bool
	called  map[string]bool // variants called, by their label
}

func newVerifier(t *testing.T, endpoint string, pack domain.Pack) *verifier {
	t.Helper()
	v := &verifier{
		t: t, client: &mcpClient{t: t, url: endpoint}, pack: pack, validator: infra.NewAnswerValidator(),
		fields: map[string]bool{}, present: map[string]bool{}, absent: map[string]bool{}, called: map[string]bool{},
	}
	for _, c := range pack.Tools {
		for _, vr := range c.Variants {
			v.collectFields(variantLabel(c.Tool, vr), decodeSchema(t, vr.Output), "")
		}
	}
	return v
}

// checkInputs compares each contract with the tool gitea-mcp lists: the hash of its input schema
// and the contract's arguments.
func (v *verifier) checkInputs() {
	v.t.Helper()
	listed := v.client.inputSchemas()
	for _, c := range v.pack.Tools {
		schema, ok := listed[c.Tool]
		if !ok {
			v.t.Errorf("%s: gitea-mcp has no such tool", c.Tool)
			continue
		}
		digest, err := infra.DigestJSON(schema)
		if err != nil {
			v.t.Fatal(err)
		}
		if digest != c.InputSchemaSHA256 {
			v.t.Errorf("%s: inputSchemaSha256 is %s, the installed input schema's is %s", c.Tool, c.InputSchemaSHA256, digest)
		}
		if issues := c.CheckInput(schema); len(issues) > 0 {
			v.t.Errorf("%s: CheckInput: %v", c.Tool, issues)
		}
	}
}

// variantFor is the contract of tool and its variant that args select.
func (v *verifier) variantFor(tool string, args map[string]any) (domain.Contract, domain.Variant) {
	v.t.Helper()
	for _, c := range v.pack.Tools {
		if c.Tool != tool {
			continue
		}
		for _, vr := range c.Variants {
			if vr.When == nil || fmt.Sprint(args[vr.When.Name]) == fmt.Sprint(vr.When.Value) {
				return c, vr
			}
		}
	}
	v.t.Fatalf("the contract has no variant of %s for %v", tool, args)
	return domain.Contract{}, domain.Variant{}
}

// call calls the tool, checks the answer against its variant and records the fields it shows. It
// returns the decoded value.
func (v *verifier) call(tool string, args map[string]any) any {
	v.t.Helper()
	c, vr := v.variantFor(tool, args)
	label := variantLabel(tool, vr)
	v.called[label] = true
	res := v.client.callTool(tool, args)
	if res.IsError {
		v.t.Fatalf("%s %v: the tool failed: %s", label, args, res.Content)
	}
	value, err := v.validator.Decode(c.Decode, vr.Output, res.Content, res.StructuredContent)
	if err != nil {
		v.t.Fatalf("%s %v: %v", label, args, err)
	}
	decoded := decodeValue(v.t, value)
	v.observe(label, decodeSchema(v.t, vr.Output), decoded, "")
	return decoded
}

// readAll reads a paged variant to its end as the gateway's _all does (design 6.3): pages of
// maxSize until the first empty one. It checks the total against want, what the empty page is,
// and, for a list longer than a page, that the server cuts a page of maxSize+1 to maxSize.
func (v *verifier) readAll(tool string, args map[string]any, want int) {
	v.t.Helper()
	_, vr := v.variantFor(tool, args)
	label := variantLabel(tool, vr)
	p := vr.Paging
	if p == nil || p.Kind != "page" {
		v.t.Fatalf("%s: the contract has no page paging", label)
	}
	page := func(n, size int) (items []any, null bool, raw string) {
		a := map[string]any{p.PageParam: n, p.SizeParam: size}
		for k, val := range args {
			a[k] = val
		}
		list := pointerValue(v.t, v.call(tool, a), p.Items)
		if list == nil {
			return nil, true, "null"
		}
		items, ok := list.([]any)
		if !ok {
			v.t.Fatalf("%s: %q is not a list", label, p.Items)
		}
		text, _ := json.Marshal(items)
		return items, false, string(text)
	}
	total := 0
	for n := 1; ; n++ {
		items, null, raw := page(n, p.MaxSize)
		if len(items) == 0 {
			v.t.Logf("%s %v: the page past the last (page %d) is %s", label, args, n, raw)
			if null != schemaAllowsNull(v.t, vr.Output, p.Items) {
				v.t.Errorf("%s: the empty page is %s, the contract's items type does not say so", label, raw)
			}
			break
		}
		if len(items) > p.MaxSize {
			v.t.Errorf("%s: page %d has %d items, more than maxSize %d", label, n, len(items), p.MaxSize)
		}
		total += len(items)
	}
	if total != want {
		v.t.Errorf("%s %v: read %d items, the seed made %d", label, args, total, want)
	}
	if want > p.MaxSize {
		items, _, _ := page(1, p.MaxSize+1)
		if len(items) != p.MaxSize {
			v.t.Errorf("%s: a page of %d gave %d items, the contract's maxSize is %d", label, p.MaxSize+1, len(items), p.MaxSize)
		}
		v.t.Logf("%s: a page of %d gave %d items", label, p.MaxSize+1, len(items))
	}
}

// checkCoverage fails for a variant never called, a field never seen, an optional field never
// seen missing, and an exception the answers did not need.
func (v *verifier) checkCoverage() {
	v.t.Helper()
	for _, c := range v.pack.Tools {
		for _, vr := range c.Variants {
			if label := variantLabel(c.Tool, vr); !v.called[label] {
				v.t.Errorf("%s: never called", label)
			}
		}
	}
	names := make([]string, 0, len(v.fields))
	for name := range v.fields {
		names = append(names, name)
	}
	sort.Strings(names)
	needed := map[string]bool{}
	for _, name := range names {
		var gaps []string
		if !v.present[name] {
			gaps = append(gaps, "never present")
		}
		if !v.fields[name] && !v.absent[name] {
			gaps = append(gaps, "never absent")
		}
		if len(gaps) == 0 {
			continue
		}
		if reason, ok := giteaFieldExceptions[name]; ok {
			needed[name] = true
			v.t.Logf("exception %s (%s): %s", name, strings.Join(gaps, ", "), reason)
			continue
		}
		v.t.Errorf("%s: %s", name, strings.Join(gaps, ", "))
	}
	for name := range giteaFieldExceptions {
		if !needed[name] {
			v.t.Errorf("exception %s is not needed (or names no field of the contract)", name)
		}
	}
}

// collectFields records every property of the object schemas under schema.
func (v *verifier) collectFields(label string, schema map[string]any, path string) {
	if props, ok := schema["properties"].(map[string]any); ok {
		required := stringSet(schema["required"])
		for name, sub := range props {
			v.fields[fieldName(label, path+"/"+name)] = required[name]
			if s, ok := sub.(map[string]any); ok {
				v.collectFields(label, s, path+"/"+name)
			}
		}
	}
	if items, ok := schema["items"].(map[string]any); ok {
		v.collectFields(label, items, path+"/[]")
	}
}

// observe records which properties value has where schema declares them, and fails for one it
// does not declare.
func (v *verifier) observe(label string, schema map[string]any, value any, path string) {
	switch val := value.(type) {
	case map[string]any:
		props, _ := schema["properties"].(map[string]any)
		for name := range props {
			key := fieldName(label, path+"/"+name)
			if sub, ok := val[name]; ok {
				v.present[key] = true
				if s, ok := props[name].(map[string]any); ok {
					v.observe(label, s, sub, path+"/"+name)
				}
			} else {
				v.absent[key] = true
			}
		}
		for name := range val {
			if _, ok := props[name]; !ok {
				v.t.Errorf("%s: the answer has field %s, the contract does not", label, path+"/"+name)
			}
		}
	case []any:
		if items, ok := schema["items"].(map[string]any); ok {
			for _, item := range val {
				v.observe(label, items, item, path+"/[]")
			}
		}
	}
}

func variantLabel(tool string, vr domain.Variant) string {
	if vr.When == nil {
		return tool
	}
	return tool + "[" + fmt.Sprint(vr.When.Value) + "]"
}

func fieldName(label, path string) string { return label + " " + path }

func stringSet(v any) map[string]bool {
	set := map[string]bool{}
	list, _ := v.([]any)
	for _, s := range list {
		if name, ok := s.(string); ok {
			set[name] = true
		}
	}
	return set
}

func decodeSchema(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	return schema
}

func decodeValue(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// pointerValue follows a JSON Pointer through the objects of value.
func pointerValue(t *testing.T, value any, ptr string) any {
	t.Helper()
	if ptr == "" {
		return value
	}
	for _, tok := range strings.Split(ptr[1:], "/") {
		obj, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("%q does not resolve", ptr)
		}
		value = obj[strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")]
	}
	return value
}

// schemaAllowsNull says whether the schema at the JSON Pointer ptr (through properties) admits null.
func schemaAllowsNull(t *testing.T, output json.RawMessage, ptr string) bool {
	t.Helper()
	schema := decodeSchema(t, output)
	if ptr != "" {
		for _, tok := range strings.Split(ptr[1:], "/") {
			props, _ := schema["properties"].(map[string]any)
			schema, _ = props[tok].(map[string]any)
		}
	}
	switch typ := schema["type"].(type) {
	case string:
		return typ == "null"
	case []any:
		for _, x := range typ {
			if x == "null" {
				return true
			}
		}
	}
	return false
}

// mcpClient is the least of an MCP client over the streamable HTTP transport, enough for
// gitea-mcp's stateless server: one JSON-RPC request per POST, the answer as JSON or as one
// server-sent event. It keeps results as raw JSON, as the gateway receives them.
type mcpClient struct {
	t      *testing.T
	url    string
	lastID int
}

type toolResult struct {
	Content           json.RawMessage `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

// inputSchemas lists the server's tools: their input schemas by name.
func (c *mcpClient) inputSchemas() map[string]json.RawMessage {
	c.t.Helper()
	schemas := map[string]json.RawMessage{}
	cursor := ""
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page struct {
			Tools []struct {
				Name        string          `json:"name"`
				InputSchema json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		c.rpc("tools/list", params, &page)
		for _, tool := range page.Tools {
			schemas[tool.Name] = tool.InputSchema
		}
		if cursor = page.NextCursor; cursor == "" {
			return schemas
		}
	}
}

func (c *mcpClient) callTool(name string, args map[string]any) toolResult {
	c.t.Helper()
	var res toolResult
	c.rpc("tools/call", map[string]any{"name": name, "arguments": args}, &res)
	return res
}

func (c *mcpClient) rpc(method string, params, result any) {
	c.t.Helper()
	c.lastID++
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.lastID, "method": method, "params": params})
	if err != nil {
		c.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatalf("%s: %v", method, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		c.t.Fatalf("%s: HTTP %d: %s", method, res.StatusCode, raw)
	}
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		raw = sseData(c.t, raw, c.lastID)
	}
	var reply struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		c.t.Fatalf("%s: %v: %s", method, err, raw)
	}
	if reply.Error != nil {
		c.t.Fatalf("%s: JSON-RPC error %d: %s", method, reply.Error.Code, reply.Error.Message)
	}
	if err := json.Unmarshal(reply.Result, result); err != nil {
		c.t.Fatalf("%s: %v", method, err)
	}
}

// sseData is the data of the event of a server-sent event stream that answers request id.
func sseData(t *testing.T, stream []byte, id int) []byte {
	t.Helper()
	for _, event := range strings.Split(strings.ReplaceAll(string(stream), "\r\n", "\n"), "\n\n") {
		var data []string
		for _, line := range strings.Split(event, "\n") {
			if rest, ok := strings.CutPrefix(line, "data:"); ok {
				data = append(data, strings.TrimPrefix(rest, " "))
			}
		}
		raw := []byte(strings.Join(data, "\n"))
		var msg struct {
			ID *int `json:"id"`
		}
		if json.Unmarshal(raw, &msg) == nil && msg.ID != nil && *msg.ID == id {
			return raw
		}
	}
	t.Fatalf("no answer to request %d in the event stream: %s", id, stream)
	return nil
}
