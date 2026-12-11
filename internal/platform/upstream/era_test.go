package upstream

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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
		{"429", probeAnswer{status: 429, unparsable: true}, probeVerdict{era: eraLegacy}},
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
