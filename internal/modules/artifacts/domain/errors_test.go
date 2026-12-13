package domain

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestCodesListsEveryCode reads the Code* constants of errors.go: each must be in Codes() exactly
// once, so a new code cannot miss the status decision the interfaces pin over Codes().
func TestCodesListsEveryCode(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "errors.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var declared []string
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "Code") {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("%s is not a string literal", name.Name)
				}
				v, _ := strconv.Unquote(lit.Value)
				declared = append(declared, v)
			}
		}
	}
	codes := Codes()
	if len(declared) < 20 {
		t.Fatalf("read %d codes from errors.go", len(declared))
	}
	slices.Sort(declared)
	sorted := slices.Clone(codes)
	slices.Sort(sorted)
	if !slices.Equal(declared, sorted) {
		t.Fatalf("Codes() = %v\nerrors.go declares %v", sorted, declared)
	}
}
