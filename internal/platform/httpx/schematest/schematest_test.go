package schematest_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

const okVersion = `{"id":"v1","number":null,"state":"pending","baseVersion":1,"name":"n","description":"d",
"fields":{"tools":["Read"],"model":"x"},"files":[{"path":"SKILL.md","size":3,"binary":false,"sha256":"ab"}],
"authorId":"u","authorName":null,"message":null,"restoredFrom":null,"sourceCommit":null,
"createdAt":"2026-12-13T00:00:00Z","publishedAt":null,"reviewerId":null,"reviewNote":null}`

func TestCheckAcceptsValidDocuments(t *testing.T) {
	cases := []struct{ schema, doc string }{
		{"VersionView", okVersion},
		{"AccessInput", `{"kind":"all"}`},
		{"AccessInput", `{"kind":"groups","groups":["a"],"users":["7c9e6679-7425-40de-944b-e07fc1f90ae7"]}`},
		{"DiffQuery", `{"from":0,"to":"pending"}`},
		{"DiffQuery", `{"from":1,"to":2}`},
		{"CreateFolderRequest", `{"slug":"team-a","name":"Team","description":"d"}`},
		{"FileDiff", `{"path":"a","status":"added","patch":null,"tooLarge":true}`},
		{"CallsQuery", `{"before":"2026-12-13T10:00:00+01:00","limit":5,"beforeId":"12"}`},
		{"ServerView", `{"slug":"s","name":"n","description":"","url":"https://x.example","auth":{"kind":"none"},
			"secretSet":false,"access":{"kind":"all"},"timeoutMs":1000,"dailyLimit":null,"status":"active",
			"lastSyncAt":null,"lastSyncError":null,"toolCount":0}`},
	}
	for _, c := range cases {
		if err := schematest.Check(c.schema, c.doc); err != nil {
			t.Errorf("%s: %v", c.schema, err)
		}
	}
}

func oauth(extra string) string {
	return `{"authorizeUrl":"https://a.example","tokenUrl":"https://a.example","clientId":"c","scopes":[],"extraAuthorizeParams":` + extra + `}`
}

func TestCheckRefusesEachKeyword(t *testing.T) {
	cases := []struct{ name, schema, doc, want string }{
		{"type", "KindCounts", `{"active":"1","archived":0}`, "$.active: type string, want integer"},
		{"integer", "KindCounts", `{"active":1.5,"archived":0}`, "$.active: type number, want integer"},
		{"required", "KindCounts", `{"active":1}`, "$: missing archived"},
		{"additionalProperties false", "KindCounts", `{"active":1,"archived":0,"x":1}`, "$: extra field x"},
		{"enum", "ArtifactKind", `"rule"`, "$: not in the enum"},
		{"const", "FileDiff", `{"path":"a","status":"added","patch":null,"tooLarge":false}`, "$.tooLarge: not the constant"},
		{"items", "SkillSetChoices", `{"skills":[1],"folders":[],"hidden":[]}`, "$.skills[0]: type number, want string"},
		{"anyOf", "DiffQuery", `{"from":0,"to":"latest"}`, "$.to: matches none of anyOf"},
		{"oneOf", "AccessInput", `{"kind":"groups"}`, "$: matches none of oneOf"},
		{"minimum", "DiffQuery", `{"from":-1,"to":1}`, "$.from: below the minimum 0"},
		{"maximum", "CallsQuery", `{"limit":501}`, "$.limit: above the maximum 500"},
		{"minLength", "CreateFolderRequest", `{"slug":"","name":"n","description":"d"}`, "$.slug: shorter than 1"},
		{"maxLength", "CreateFolderRequest", `{"slug":"` + strings.Repeat("a", 65) + `","name":"n","description":"d"}`, "$.slug: longer than 64"},
		{"pattern", "CreateFolderRequest", `{"slug":"Team_A","name":"n","description":"d"}`, "$.slug: does not match"},
		{"maxItems", "AccessInput", `{"kind":"groups","groups":[` + strings.Repeat(`"g",`, 100) + `"g"]}`, "$: matches none of oneOf"},
		{"format uuid", "ReviewRequest", `{"versionId":"not-a-uuid"}`, "$.versionId: not a uuid"},
		{"format date-time", "CallsQuery", `{"limit":1,"before":"yesterday"}`, "$.before: not a date-time"},
		{"format uri", "OAuthConfig", `{"authorizeUrl":"ftp://a.example","tokenUrl":"https://a.example","clientId":"c","scopes":[]}`, "$.authorizeUrl: not an http(s) URL"},
		{"additionalProperties schema", "OAuthConfig", oauth(`{"a":1}`), "$.extraAuthorizeParams.a: type number, want string"},
		{"propertyNames", "OAuthConfig", oauth(`{"` + strings.Repeat("k", 101) + `":"v"}`), "$.extraAuthorizeParams: property name: longer than 100"},
		{"not JSON", "KindCounts", `{`, "not JSON"},
		{"unknown schema", "NoSuchSchema", `{}`, "NoSuchSchema"},
	}
	for _, c := range cases {
		err := schematest.Check(c.schema, c.doc)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error containing %q", c.name, err, c.want)
		}
	}
}

func TestCheckListChecksEveryItem(t *testing.T) {
	if err := schematest.CheckList("KindCounts", `[{"active":1,"archived":0}]`); err != nil {
		t.Fatal(err)
	}
	if err := schematest.CheckList("KindCounts", `[{"active":1,"archived":0},{"active":1}]`); err == nil ||
		!strings.Contains(err.Error(), "$[1]: missing archived") {
		t.Fatalf("got %v", err)
	}
	if err := schematest.CheckList("KindCounts", `{}`); err == nil || !strings.Contains(err.Error(), "not a JSON array") {
		t.Fatalf("got %v", err)
	}
}

// Every keyword every exported schema uses is one Check implements (an unknown keyword is an
// error, never silently skipped), and every pattern compiles.
func TestEveryExportedSchemaIsSupported(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(schematest.Dir(), "*.json"))
	if err != nil || len(files) < 90 {
		t.Fatalf("found %d schema files (%v): the check would pass vacuously", len(files), err)
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		if err := schematest.Supported(name); err != nil {
			t.Error(err)
		}
	}
}

func writeSchema(t *testing.T, schema map[string]any) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "schemas")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(schema)
	if err := os.WriteFile(filepath.Join(dir, "Odd.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUnsupportedSchemaIsAnError(t *testing.T) {
	cases := []struct {
		schema map[string]any
		want   string
	}{
		// on a branch the document never reaches
		{map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"if": true}}}, "$.properties: unimplemented keyword if"},
		{map[string]any{"anyOf": []any{map[string]any{"minContains": 1}}}, "$.anyOf: unimplemented keyword minContains"},
		{map[string]any{"type": "string", "format": "email"}, "$: unimplemented format email"},
		{map[string]any{"type": "string", "pattern": "(?=x)"}, "$: pattern does not compile"},
	}
	for _, c := range cases {
		if err := schematest.CheckIn(writeSchema(t, c.schema), "Odd", `{}`); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("got %v, want %q", err, c.want)
		}
	}
}

func TestMaxItems(t *testing.T) {
	dir := writeSchema(t, map[string]any{"type": "array", "maxItems": 1})
	if err := schematest.CheckIn(dir, "Odd", `[1,2]`); err == nil || !strings.Contains(err.Error(), "$: more than 1 items") {
		t.Fatalf("got %v", err)
	}
	if err := schematest.CheckIn(dir, "Odd", `[1]`); err != nil {
		t.Fatal(err)
	}
}

func TestMinItems(t *testing.T) {
	dir := writeSchema(t, map[string]any{"type": "array", "minItems": 1})
	if err := schematest.CheckIn(dir, "Odd", `[]`); err == nil || !strings.Contains(err.Error(), "$: fewer than 1 items") {
		t.Fatalf("got %v", err)
	}
	if err := schematest.CheckIn(dir, "Odd", `[1]`); err != nil {
		t.Fatal(err)
	}
}

func TestOneOfRefusesAnAmbiguousMatch(t *testing.T) {
	dir := writeSchema(t, map[string]any{"oneOf": []any{map[string]any{"type": "integer"}, map[string]any{"type": "number"}}})
	if err := schematest.CheckIn(dir, "Odd", `1`); err == nil || !strings.Contains(err.Error(), "matches more than one of oneOf") {
		t.Fatalf("got %v", err)
	}
	if err := schematest.CheckIn(dir, "Odd", `1.5`); err != nil {
		t.Fatal(err)
	}
}
