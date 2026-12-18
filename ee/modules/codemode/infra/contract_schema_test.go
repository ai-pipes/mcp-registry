// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// onlyParsePack are the invalid fixtures contract.schema.json accepts: their rule cannot be stated
// in JSON Schema (or not without a regular expression over every string), so only
// domain.ParsePack refuses them.
var onlyParsePack = map[string]bool{
	"invalid-duplicate-tool":  true, // unique by tool
	"invalid-unsorted-tools":  true, // sorted by tool
	"invalid-when-keys":       true, // one argument across the variants
	"invalid-when-values":     true, // distinct values across the variants
	"invalid-when-empty":      true, // every when names the argument when there are two variants
	"invalid-structured-root": true, // depends on decode
	"invalid-output-keyword":  true, // the output schema subset
	"invalid-nul":             true, // a NUL anywhere
	"invalid-not-json":        true, // a duplicate member name
}

type refuseLoader struct{}

func (refuseLoader) Load(url string) (any, error) {
	return nil, errors.New("no schema is loaded from " + url)
}

func compileContractSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	raw, err := os.ReadFile("contract.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(refuseLoader{})
	if err := c.AddResource("contract.schema.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("contract.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestContractSchemaAgrees runs domain's contract fixtures through contract.schema.json: a valid
// file passes both, and every file the schema refuses ParsePack refuses too.
func TestContractSchemaAgrees(t *testing.T) {
	schema := compileContractSchema(t)
	fixtures := os.DirFS("../domain/testdata/contracts")
	files, err := fs.Glob(fixtures, "*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("fixtures: %v (%d)", err, len(files))
	}
	for _, f := range files {
		name := strings.TrimSuffix(f, ".json")
		raw, err := fs.ReadFile(fixtures, f)
		if err != nil {
			t.Fatal(err)
		}
		_, issues := domain.ParsePack(raw)
		var schemaErr error
		if inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw)); err != nil {
			schemaErr = err
		} else {
			schemaErr = schema.Validate(inst)
		}
		switch {
		case strings.HasPrefix(name, "valid-"):
			if schemaErr != nil || len(issues) > 0 {
				t.Errorf("%s: schema %v, ParsePack %v; want both to accept", name, schemaErr, issues)
			}
		case schemaErr != nil && len(issues) == 0:
			t.Errorf("%s: the schema refuses it (%v), ParsePack accepts it", name, schemaErr)
		case schemaErr == nil && !onlyParsePack[name]:
			t.Errorf("%s: the schema accepts it; list it in onlyParsePack or tighten the schema", name)
		case schemaErr != nil && onlyParsePack[name]:
			t.Errorf("%s: the schema refuses it now; remove it from onlyParsePack", name)
		}
	}
}
