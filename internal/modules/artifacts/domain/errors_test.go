package domain

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestCodesListsEveryCode reads the Code* constants of every non-test Go file of this package: each
// must be in Codes() exactly once, so a new code cannot miss the status decision the interfaces pin
// over Codes(), wherever it is declared.
func TestCodesListsEveryCode(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var declared []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		declared = append(declared, codeConstants(t, name)...)
	}
	codes := Codes()
	if len(declared) < 20 {
		t.Fatalf("read %d codes from the package", len(declared))
	}
	slices.Sort(declared)
	sorted := slices.Clone(codes)
	slices.Sort(sorted)
	if !slices.Equal(declared, sorted) {
		t.Fatalf("Codes() = %v\nthe package declares %v", sorted, declared)
	}
}

// codeConstants is the values of the Code* string constants a file declares.
func codeConstants(t *testing.T, name string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, n := range vs.Names {
				if !strings.HasPrefix(n.Name, "Code") {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("%s: %s is not a string literal", name, n.Name)
				}
				v, _ := strconv.Unquote(lit.Value)
				out = append(out, v)
			}
		}
	}
	return out
}
