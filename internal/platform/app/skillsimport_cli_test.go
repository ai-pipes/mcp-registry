package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func TestAuthorMatcher(t *testing.T) {
	sp := func(s string) *string { return &s }
	users := map[string]tsUser{
		"u-alice": {ID: "u-alice", Login: "alice", OIDCIss: sp("https://idp.example.test/"), OIDCSub: sp("sub-alice")},
		"u-admin": {ID: "u-admin", Login: "Admin"},
		"u-bob":   {ID: "u-bob", Login: "bob", OIDCIss: sp("https://other-idp.test"), OIDCSub: sp("sub-bob")},
		"u-carol": {ID: "u-carol", Login: "carol", OIDCSub: sp("sub-alice")}, // a sub without an issuer
	}
	people := func(_ context.Context, sub string) (string, bool, error) {
		switch sub {
		case "sub-alice":
			return "id-alice", true, nil
		case "sub-bob":
			return "id-bob", true, nil
		}
		return "", false, nil
	}
	const issuer = "https://idp.example.test"
	mapAdmin, err := parseAuthorMaps([]string{"ADMIN=sub-alice"})
	if err != nil {
		t.Fatal(err)
	}
	oidc := &config.OIDCClient{Issuer: issuer}
	for _, tc := range []struct {
		name         string
		issuer       string
		maps         map[string]string
		author       string
		wantID       string
		wantRecorded string
		wantErr      string
	}{
		{name: "sub and issuer match but for a trailing slash", issuer: issuer, author: "u-alice", wantID: "id-alice", wantRecorded: "alice"},
		{name: "another issuer", issuer: issuer, author: "u-bob", wantRecorded: "bob"},
		{name: "a password user", issuer: issuer, author: "u-admin", wantRecorded: "Admin"},
		{name: "a sub without an issuer", issuer: issuer, author: "u-carol", wantRecorded: "carol"},
		{name: "an unknown author id", issuer: issuer, author: "u-gone", wantRecorded: "skills-registry:u-gone"},
		{name: "--map-author ADMIN=sub-alice", issuer: issuer, maps: mapAdmin, author: "u-admin", wantID: "id-alice", wantRecorded: "Admin"},
		{name: "a mapped unknown login", issuer: issuer, maps: map[string]string{"nobody": "sub-alice"}, wantErr: "--map-author: skills-registry has no user nobody"},
		{name: "a mapped unknown sub", issuer: issuer, maps: map[string]string{"admin": "sub-nobody"}, wantErr: "--map-author: no person here has the sub sub-nobody"},
		{name: "no issuer configured", issuer: matcherIssuer(config.Config{}), author: "u-alice", wantRecorded: "alice"},
		{name: "another subject claim", issuer: matcherIssuer(config.Config{OIDC: oidc, OIDCSubjectClaim: "oid"}), author: "u-alice", wantRecorded: "alice"},
		{name: "the sub claim", issuer: matcherIssuer(config.Config{OIDC: oidc, OIDCSubjectClaim: "sub"}), author: "u-alice", wantID: "id-alice", wantRecorded: "alice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := newAuthorMatcher(context.Background(), users, tc.maps, tc.issuer, people)
			if tc.wantErr != "" {
				var ce *CommandErr
				if !errors.As(err, &ce) || ce.Msg != tc.wantErr {
					t.Fatalf("error %v, want CommandError %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			id, recorded := m.Author(tc.author)
			if id != tc.wantID || recorded == nil || *recorded != tc.wantRecorded {
				t.Fatalf("Author = %q, %v; want %q, %q", id, recorded, tc.wantID, tc.wantRecorded)
			}
		})
	}
}

func TestAuthorMatcherPassesPeopleFailures(t *testing.T) {
	sp := func(s string) *string { return &s }
	users := map[string]tsUser{"u": {ID: "u", Login: "alice", OIDCIss: sp("https://idp"), OIDCSub: sp("s")}}
	boom := errors.New("boom")
	people := func(context.Context, string) (string, bool, error) { return "", false, boom }
	if _, err := newAuthorMatcher(context.Background(), users, nil, "https://idp", people); !errors.Is(err, boom) {
		t.Fatalf("linked: %v", err)
	}
	if _, err := newAuthorMatcher(context.Background(), users, map[string]string{"alice": "s"}, "", people); !errors.Is(err, boom) {
		t.Fatalf("mapped: %v", err)
	}
}

func TestImportArgs(t *testing.T) {
	wantUsage := func(t *testing.T, err error, want string) {
		t.Helper()
		var ue *UsageErr
		if !errors.As(err, &ue) || (want != "" && ue.Msg != want) {
			t.Fatalf("error %v (%T), want UsageError %q", err, err, want)
		}
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "expected 1 argument(s), got 0"},
		{[]string{"postgres://a", "postgres://b"}, "expected 1 argument(s), got 2"},
		{[]string{""}, "the skills-registry database URL is empty"},
		{[]string{"postgres://a", "--map-author", "x"}, "--map-author must be <login>=<sub>"},
		{[]string{"postgres://a", "--map-author", "=sub"}, "--map-author must be <login>=<sub>"},
		{[]string{"postgres://a", "--map-author", "admin="}, "--map-author must be <login>=<sub>"},
		{[]string{"postgres://a", "--force"}, ""},
		{[]string{"postgres://a", "--map-author", "Admin=sub-a", "--map-author", "admin=sub-b"}, "--map-author: admin is given twice"},
	} {
		_, err := parseImportArgs(tc.args)
		wantUsage(t, err, tc.want)
	}
	got, err := parseImportArgs([]string{"postgres://a", "--dry-run", "--map-author", "Admin=sub-a", "--map-author=bob=sub=b"})
	if err != nil {
		t.Fatal(err)
	}
	want := importArgs{url: "postgres://a", dryRun: true, maps: map[string]string{"admin": "sub-a", "bob": "sub=b"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parsed %+v, want %+v", got, want)
	}
}

func TestImportReportLines(t *testing.T) {
	refusal := kernel.NewDomainError("invalid_slug", "slug \"new\" is reserved")
	for _, dry := range []bool{false, true} {
		r := &importTally{dryRun: dry}
		verb := map[bool]string{false: "imported", true: "would import"}[dry]
		lines := []struct{ got, want string }{
			{r.folderLine("devops", artifacts.FolderImportResult{Outcome: artifacts.FolderImported}, false), "folder devops: " + verb},
			{r.folderLine("general", artifacts.FolderImportResult{Outcome: artifacts.FolderExists}, false), "folder general: exists"},
			{r.folderLine("general", artifacts.FolderImportResult{Outcome: artifacts.FolderExists, Differences: []string{"name", "status"}}, false), "folder general: exists (differs: name, status)"},
			{r.folderLine("ops", artifacts.FolderImportResult{Outcome: artifacts.FolderMerged, Status: artifacts.FolderActive}, false), "folder ops: merged into the existing folder"},
			{r.folderLine("ops", artifacts.FolderImportResult{Outcome: artifacts.FolderMerged, Status: artifacts.FolderArchived}, false), "folder ops: merged into the existing folder, which is archived"},
			{r.folderLine("old", artifacts.FolderImportResult{Outcome: artifacts.FolderMerged, Status: artifacts.FolderArchived}, true), "folder old: merged into the existing folder"},
			{r.refusedLine("folder new", refusal), "folder new: refused: invalid_slug: slug \"new\" is reserved"},
			{r.artifactLine(artifacts.KindSkill, "deploy", artifacts.ImportResult{Outcome: artifacts.ImportImported, Versions: 3}, false), "skill deploy: " + verb + " (3 version(s))"},
			{r.artifactLine(artifacts.KindSkill, "deploy", artifacts.ImportResult{Outcome: artifacts.ImportImported, Versions: 1, FolderArchived: true}, false), "skill deploy: " + verb + " (1 version(s)) into an archived folder"},
			{r.artifactLine(artifacts.KindSkill, "legacy", artifacts.ImportResult{Outcome: artifacts.ImportImported, Versions: 1, FolderArchived: true}, true), "skill legacy: " + verb + " (1 version(s))"},
			{r.artifactLine(artifacts.KindSubagent, "reviewer", artifacts.ImportResult{Outcome: artifacts.ImportUnchanged, Versions: 2}, false), "subagent reviewer: unchanged"},
			{r.artifactLine(artifacts.KindSkill, "deploy", artifacts.ImportResult{Outcome: artifacts.ImportDiffers, Differences: []string{"a", "b"}}, false), "skill deploy: differs: a; b"},
			{r.refusedLine("subagent x", refusal), "subagent x: refused: invalid_slug: slug \"new\" is reserved"},
		}
		for _, l := range lines {
			if l.got != l.want {
				t.Errorf("line %q, want %q", l.got, l.want)
			}
		}
		if got, want := r.summaryLine(), verb+" 1 folder(s), 3 skill(s), 0 subagent(s); 1 unchanged; 1 differ; 2 refused"; got != want {
			t.Errorf("summary %q, want %q", got, want)
		}
		if r.failures() != 3 {
			t.Errorf("failures %d", r.failures())
		}
	}

	r := &importTally{}
	if got := r.authorsLine(); got != "authors: 0 matched, 0 recorded by name" {
		t.Errorf("no authors: %q", got)
	}
	sp := func(s string) *string { return &s }
	r.author("u1", "id-1", sp("alice"))
	r.author("u1", "id-1", sp("alice"))
	r.author("u2", "", sp("bob"))
	r.author("u3", "", sp("Admin"))
	r.author("u2", "", sp("bob"))
	if got, want := r.authorsLine(), "authors: 1 matched, 2 recorded by name: Admin, bob"; got != want {
		t.Errorf("authors %q, want %q", got, want)
	}
}

// The refusal text of a domain error carries its code; anything else is not a refusal.
func TestImportRefusal(t *testing.T) {
	if _, ok := refusal(errors.New("dial tcp")); ok {
		t.Fatal("a plain error is a refusal")
	}
	if text, ok := refusal(kernel.NewDomainError("exists", "taken")); !ok || text != "exists: taken" {
		t.Fatalf("refusal %q %v", text, ok)
	}
	if !strings.Contains(importUsage, "import-skills-registry <source-database-url> [--dry-run] [--map-author <login>=<sub> ...]") {
		t.Fatalf("usage %q", importUsage)
	}
}

// An artifact whose current version is not its last one is refused before anything is read.
func TestImportChecksTheCurrentVersion(t *testing.T) {
	versions := []tsVersion{{Number: 1}, {Number: 2}}
	if err := checkCurrentVersion(tsArtifact{CurrentVersion: 2, Versions: versions}); err != nil {
		t.Fatalf("current is last: %v", err)
	}
	for _, tc := range []struct {
		a    tsArtifact
		want string
	}{
		{tsArtifact{CurrentVersion: 1, Versions: versions}, "invalid_import: current version 1 is not the last version 2"},
		{tsArtifact{CurrentVersion: 3, Versions: versions}, "invalid_import: current version 3 is not the last version 2"},
		{tsArtifact{CurrentVersion: 1}, "invalid_import: current version 1 is not the last version 0"},
	} {
		err := checkCurrentVersion(tc.a)
		if text, ok := refusal(err); !ok || text != tc.want {
			t.Errorf("%+v: %q %v, want %q", tc.a, text, err, tc.want)
		}
	}
}
