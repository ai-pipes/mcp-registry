package upstream

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func intp(i int) *int { return &i }

func fixtureAnswer(t *testing.T, file string) probeAnswer {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "probe", filepath.Base(file))) // #nosec G304 -- fixed fixture names from the test table
	if err != nil {
		t.Fatal(err)
	}
	a := probeAnswer{status: 200}
	if strings.HasSuffix(file, ".sse") {
		for _, line := range strings.Split(string(raw), "\n") {
			raw = []byte(strings.TrimPrefix(line, "data: "))
			if strings.HasPrefix(line, "data: ") {
				break
			}
		}
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code int             `json:"code"`
			Data json.RawMessage `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	a.result = env.Result
	if env.Error != nil {
		a.rpcCode = intp(env.Error.Code)
		a.rpcData = env.Error.Data
	}
	return a
}

func TestClassifyProbe(t *testing.T) {
	rows := []struct {
		name string
		in   probeAnswer
		want probeVerdict
	}{
		{"context7 modern fixture", fixtureAnswer(t, "context7-modern.json"), probeVerdict{era: eraModern, version: "2026-07-28"}},
		{"context7 bare sse fixture", fixtureAnswer(t, "context7-bare.sse"), probeVerdict{era: eraLegacy}},
		{"404 html", probeAnswer{status: 404, unparsable: true}, probeVerdict{era: eraLegacy}},
		{"405 empty", probeAnswer{status: 405, unparsable: true}, probeVerdict{era: eraLegacy}},
		{"400 plain text", probeAnswer{status: 400, unparsable: true}, probeVerdict{era: eraLegacy}},
		{"400 -32600", probeAnswer{status: 400, rpcCode: intp(-32600)}, probeVerdict{era: eraLegacy}},
		{"429", probeAnswer{status: 429, unparsable: true}, probeVerdict{era: eraUnknown}},
		{"400 -32022 modern", probeAnswer{status: 400, rpcCode: intp(-32022), rpcData: json.RawMessage(`{"supported":["2026-07-28"]}`)}, probeVerdict{era: eraModern, version: "2026-07-28"}},
		{"400 -32022 legacy", probeAnswer{status: 400, rpcCode: intp(-32022), rpcData: json.RawMessage(`{"supported":["2025-06-18"]}`)}, probeVerdict{era: eraLegacy}},
		{"400 -32022 unknown", probeAnswer{status: 400, rpcCode: intp(-32022), rpcData: json.RawMessage(`{"supported":["2027-01-01"]}`)}, probeVerdict{unsupported: []string{"2027-01-01"}}},
		{"-32022 no data", probeAnswer{status: 400, rpcCode: intp(-32022)}, probeVerdict{unsupported: []string{}}},
		{"-32022 bad data", probeAnswer{status: 400, rpcCode: intp(-32022), rpcData: json.RawMessage(`"x"`)}, probeVerdict{unsupported: []string{}}},
		{"200 -32020", probeAnswer{status: 200, rpcCode: intp(-32020)}, probeVerdict{era: eraModern, version: "2026-07-28"}},
		{"200 -32021", probeAnswer{status: 200, rpcCode: intp(-32021)}, probeVerdict{era: eraModern, version: "2026-07-28"}},
		{"400 -32020", probeAnswer{status: 400, rpcCode: intp(-32020)}, probeVerdict{era: eraModern, version: "2026-07-28"}},
		{"200 -32601", probeAnswer{status: 200, rpcCode: intp(-32601)}, probeVerdict{era: eraLegacy}},
		{"200 unknown and junk", probeAnswer{status: 200, result: json.RawMessage(`{"supportedVersions":["2027-01-01","junk"]}`)}, probeVerdict{unsupported: []string{"2027-01-01"}}},
		{"200 more than five", probeAnswer{status: 200, result: json.RawMessage(`{"supportedVersions":["2027-01-01","2027-01-02","2027-01-03","2027-01-04","2027-01-05","2027-01-06"]}`)}, probeVerdict{unsupported: []string{"2027-01-01", "2027-01-02", "2027-01-03", "2027-01-04", "2027-01-05"}}},
		{"200 legacy list", probeAnswer{status: 200, result: json.RawMessage(`{"supportedVersions":["2025-11-25"]}`)}, probeVerdict{era: eraLegacy}},
		{"200 modern wins over legacy", probeAnswer{status: 200, result: json.RawMessage(`{"supportedVersions":["2025-11-25","2026-07-28"]}`)}, probeVerdict{era: eraModern, version: "2026-07-28"}},
		{"200 empty list", probeAnswer{status: 200, result: json.RawMessage(`{"supportedVersions":[]}`)}, probeVerdict{unsupported: []string{}}},
		{"200 non-string entries", probeAnswer{status: 200, result: json.RawMessage(`{"supportedVersions":[1,null,"2027-01-01"]}`)}, probeVerdict{unsupported: []string{"2027-01-01"}}},
		{"200 result without supportedVersions", probeAnswer{status: 200, result: json.RawMessage(`{"x":1}`)}, probeVerdict{era: eraLegacy}},
		{"200 supportedVersions not an array", probeAnswer{status: 200, result: json.RawMessage(`{"supportedVersions":"2026-07-28"}`)}, probeVerdict{era: eraLegacy}},
		{"200 result not an object", probeAnswer{status: 200, result: json.RawMessage(`5`)}, probeVerdict{era: eraLegacy}},
		{"200 unparsable", probeAnswer{status: 200, unparsable: true}, probeVerdict{era: eraLegacy}},
		{"500", probeAnswer{status: 500, unparsable: true}, probeVerdict{era: eraUnknown}},
		{"503 with modern error", probeAnswer{status: 503, rpcCode: intp(-32020)}, probeVerdict{era: eraUnknown}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			if got := classifyProbe(r.in); !reflect.DeepEqual(got, r.want) {
				t.Fatalf("got %+v, want %+v", got, r.want)
			}
		})
	}
}

func TestEraOfStored(t *testing.T) {
	for v, want := range map[string]era{"2026-07-28": eraModern, "2025-11-25": eraLegacy, "2024-10-07": eraLegacy, "2027-01-01": eraUnknown, "": eraUnknown} {
		if got := eraOfStored(v); got != want {
			t.Errorf("%q: got %v want %v", v, got, want)
		}
	}
}

// recordedAnswer parses a recording of a probe answer (status line, headers, blank line,
// body) the way the client reads one: an event-stream body is read by its first data line.
func recordedAnswer(t *testing.T, file string) (probeAnswer, map[string]string, json.RawMessage) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "probe", filepath.Base(file))) // #nosec G304 -- fixed fixture names from the test table
	if err != nil {
		t.Fatal(err)
	}
	head, body, ok := strings.Cut(string(raw), "\n\n")
	if !ok {
		t.Fatalf("%s: no blank line after the headers", file)
	}
	lines := strings.Split(head, "\n")
	fields := strings.Fields(lines[0])
	if len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") {
		t.Fatalf("%s: bad status line %q", file, lines[0])
	}
	status, err := strconv.Atoi(fields[1])
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{}
	for _, l := range lines[1:] {
		k, v, _ := strings.Cut(l, ":")
		headers[strings.ToLower(k)] = strings.TrimSpace(v)
	}
	if strings.HasPrefix(headers["content-type"], "text/event-stream") {
		data := ""
		for _, l := range strings.Split(body, "\n") {
			if rest, ok := strings.CutPrefix(l, "data: "); ok {
				data = rest
				break
			}
		}
		body = data
	}
	a := probeAnswer{status: status}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code int             `json:"code"`
			Data json.RawMessage `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("%s: body is no JSON-RPC answer (the recordings are cut at 3000 bytes, none of these is): %v", file, err)
	}
	a.result = env.Result
	if env.Error != nil {
		a.rpcCode = intp(env.Error.Code)
		a.rpcData = env.Error.Data
	}
	return a, headers, env.Result
}

// TestRecordedProbeAnswers judges what the real upstreams answered to server/discover,
// recorded 2026-12-11 with the modern headers ("modern") and without them ("bare"). Every
// one lists 2026-07-28. The classic servers answer the bare request HTTP 200 -32601 (JSON or
// event stream); Coolify answers a full result even bare, and YouTrack too, with a session id.
func TestRecordedProbeAnswers(t *testing.T) {
	modern := probeVerdict{era: eraModern, version: modernVersion}
	legacy := probeVerdict{era: eraLegacy}
	rows := []struct {
		file    string
		want    probeVerdict
		tools   bool     // the result advertises the tools capability (modern only)
		list    []string // supportedVersions of the result
		session bool     // the answer sets Mcp-Session-Id
		code    int      // the JSON-RPC error code, 0 = a result
		ctype   string   // content-type prefix
	}{
		{file: "coolify-modern.txt", want: modern, tools: true, list: []string{"2026-07-28"}, ctype: "application/json"},
		{file: "coolify-bare.txt", want: modern, tools: true, list: []string{"2026-07-28"}, ctype: "application/json"},
		{file: "gitea-modern.txt", want: modern, tools: true, list: []string{"2026-07-28", "2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}, ctype: "text/event-stream"},
		{file: "gitea-bare.txt", want: legacy, code: -32601, ctype: "text/event-stream"},
		{file: "grafana-modern.txt", want: modern, tools: true, list: []string{"2026-07-28", "2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}, ctype: "application/json"},
		{file: "grafana-bare.txt", want: legacy, code: -32601, ctype: "application/json"},
		{file: "umami-modern.txt", want: modern, tools: true, list: []string{"2026-07-28"}, ctype: "application/json"},
		{file: "umami-bare.txt", want: legacy, code: -32601, ctype: "text/event-stream"},
		{file: "youtrack-modern.txt", want: modern, tools: true, list: []string{"2026-07-28", "2025-06-18"}, ctype: "application/json"},
		{file: "youtrack-bare.txt", want: modern, tools: true, list: []string{"2026-07-28", "2025-06-18"}, session: true, ctype: "application/json"},
	}
	for _, r := range rows {
		t.Run(r.file, func(t *testing.T) {
			a, headers, result := recordedAnswer(t, r.file)
			if a.status != 200 {
				t.Fatalf("status %d", a.status)
			}
			if !strings.HasPrefix(headers["content-type"], r.ctype) {
				t.Fatalf("content-type %q, want %s", headers["content-type"], r.ctype)
			}
			if got := classifyProbe(a); !reflect.DeepEqual(got, r.want) {
				t.Fatalf("got %+v, want %+v", got, r.want)
			}
			if _, has := headers["mcp-session-id"]; has != r.session {
				t.Fatalf("Mcp-Session-Id present = %v, want %v", has, r.session)
			}
			if r.code != 0 {
				if a.rpcCode == nil || *a.rpcCode != r.code {
					t.Fatalf("rpc code %v, want %d", a.rpcCode, r.code)
				}
				return
			}
			var res struct {
				SupportedVersions []string `json:"supportedVersions"`
				Capabilities      struct {
					Tools json.RawMessage `json:"tools"`
				} `json:"capabilities"`
			}
			if err := json.Unmarshal(result, &res); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(res.SupportedVersions, r.list) {
				t.Fatalf("supportedVersions %v, want %v", res.SupportedVersions, r.list)
			}
			if has := len(res.Capabilities.Tools) > 0 && string(res.Capabilities.Tools) != "null"; has != r.tools {
				t.Fatalf("tools capability %v, want %v", has, r.tools)
			}
		})
	}
}
