package http_test

import (
	"net/http"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

// valid checks a 2xx body against the exported contract of the same name (compat/schemas).
func valid(t *testing.T, name, body string) {
	t.Helper()
	schematest.Valid(t, name, body)
}

// validList checks every item of a JSON array body against the named contract.
func validList(t *testing.T, name, body string) {
	t.Helper()
	schematest.ValidList(t, name, body)
}

// artifactCodeStatus is the HTTP status of every error code of the artifacts domain. A code added
// to internal/modules/artifacts/domain (any file) must get a row here (and in httpx.StatusFor when
// the default is wrong) in the same change: TestEveryArtifactCodeHasAStatus enumerates them.
var artifactCodeStatus = map[string]int{
	domain.CodeInvalidSlug:        http.StatusUnprocessableEntity,
	domain.CodeInvalidPath:        http.StatusUnprocessableEntity,
	domain.CodeInvalidFrontmatter: http.StatusUnprocessableEntity,
	domain.CodeMissingEntryFile:   http.StatusUnprocessableEntity,
	domain.CodeNameMismatch:       http.StatusUnprocessableEntity,
	domain.CodeDuplicatePath:      http.StatusUnprocessableEntity,
	domain.CodeVersionConflict:    http.StatusConflict,
	domain.CodeNotFound:           http.StatusNotFound,
	domain.CodeArchived:           http.StatusConflict,
	domain.CodeExists:             http.StatusConflict,
	domain.CodeLimitExceeded:      http.StatusRequestEntityTooLarge,
	domain.CodeInvalidFolder:      http.StatusUnprocessableEntity,
	domain.CodeInvalidPolicy:      http.StatusUnprocessableEntity,
	domain.CodeInvalidSource:      http.StatusUnprocessableEntity,
	domain.CodeInvalidImport:      http.StatusUnprocessableEntity,
	domain.CodeNotImported:        http.StatusConflict,
	domain.CodeForbidden:          http.StatusForbidden,
	domain.CodeNoPending:          http.StatusConflict,
	domain.CodeUnknownKind:        http.StatusUnprocessableEntity,
	domain.CodeInvalidInput:       http.StatusUnprocessableEntity,
	domain.CodeInvalidAccess:      http.StatusUnprocessableEntity,
	domain.CodeContentRefused:     http.StatusUnprocessableEntity,
}

func TestEveryArtifactCodeHasAStatus(t *testing.T) {
	codes := domain.Codes()
	if len(codes) < 20 {
		t.Fatalf("domain.Codes() lists %d codes: the check would pass vacuously", len(codes))
	}
	seen := map[string]bool{}
	for _, code := range codes {
		seen[code] = true
		want, ok := artifactCodeStatus[code]
		if !ok {
			t.Errorf("%q has no status row: decide its HTTP status", code)
			continue
		}
		if got := httpx.StatusFor(code); got != want {
			t.Errorf("StatusFor(%q) = %d, want %d", code, got, want)
		}
	}
	for code := range artifactCodeStatus {
		if !seen[code] {
			t.Errorf("status row %q names no code of domain.Codes()", code)
		}
	}
}
