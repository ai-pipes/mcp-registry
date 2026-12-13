package httpx_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// artifactCodeStatus is the HTTP status of every error code of the artifacts domain. A code added
// to internal/modules/artifacts/domain/errors.go without a row here fails
// TestEveryArtifactCodeHasAStatus: decide its status (and add it to StatusFor when the default is
// wrong) in the same change. The file is read as source, not imported: platform leaves import no
// module.
var artifactCodeStatus = map[string]int{
	"invalid_slug": 422, "invalid_path": 422, "invalid_frontmatter": 422, "missing_entry_file": 422,
	"name_mismatch": 422, "duplicate_path": 422, "version_conflict": 409, "not_found": 404,
	"archived": 409, "exists": 409, "limit_exceeded": 413, "invalid_folder": 422,
	"invalid_policy": 422, "invalid_source": 422, "not_imported": 409, "forbidden": 403,
	"no_pending": 409, "unknown_kind": 422, "invalid_input": 422, "invalid_access": 422,
}

// artifactDomainCodes reads the Code* string constants of the artifacts domain's errors.go.
func artifactDomainCodes(t *testing.T) map[string]string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(filepath.Dir(file), "..", "..", "modules", "artifacts", "domain", "errors.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]string{}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "Code") || i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("%s is not a string literal", name.Name)
				}
				v, _ := strconv.Unquote(lit.Value)
				codes[name.Name] = v
			}
		}
	}
	return codes
}

func TestEveryArtifactCodeHasAStatus(t *testing.T) {
	codes := artifactDomainCodes(t)
	if len(codes) < 20 {
		t.Fatalf("read %d codes from domain/errors.go: the check would pass vacuously", len(codes))
	}
	seen := map[string]bool{}
	for name, code := range codes {
		seen[code] = true
		want, ok := artifactCodeStatus[code]
		if !ok {
			t.Errorf("%s (%q) has no status row: decide its HTTP status", name, code)
			continue
		}
		if got := httpx.StatusFor(code); got != want {
			t.Errorf("StatusFor(%q) = %d, want %d", code, got, want)
		}
	}
	for code := range artifactCodeStatus {
		if !seen[code] {
			t.Errorf("status row %q names no code of domain/errors.go", code)
		}
	}
}
