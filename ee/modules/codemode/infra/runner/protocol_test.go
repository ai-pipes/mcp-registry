// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The constant is the schema file, byte for byte: the generator copies it, CI checks the copy.
func TestProtocolSchemaMatchesFile(t *testing.T) {
	raw, err := os.ReadFile("../../../../code-runner/protocol.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if protocolSchema != string(raw) {
		t.Fatal("protocolSchema differs from ee/code-runner/protocol.schema.json: run pnpm gen:code-runner-protocol")
	}
}

type refuseLoader struct{}

func (refuseLoader) Load(url string) (any, error) {
	return nil, errors.New("no schema is loaded from " + url)
}

const protocolID = "urn:mcp-registry:code-runner-protocol"

func compileDef(t *testing.T, def string) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(protocolSchema)))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(refuseLoader{})
	c.AssertFormat()
	if err := c.AddResource(protocolID, doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(protocolID + "#/$defs/" + def)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// validate marshals v as the gateway would and validates it against the definition.
func validate(t *testing.T, s *jsonschema.Schema, v any) error {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return s.Validate(doc)
}

// The schema compiles, and the Go types marshal to messages it accepts.
func TestProtocolSchemaCompiles(t *testing.T) {
	step := compileDef(t, "Step")
	good := map[string]Step{
		"call": {
			Type: "call", Seq: 1, Function: "gitea_get_me",
			Arguments: map[string]json.RawMessage{}, Line: 1,
		},
		"call with arguments": {
			Type: "call", Seq: 2, Function: "f",
			Arguments: map[string]json.RawMessage{"a": json.RawMessage(`{"b":[1]}`)}, Line: 3,
		},
		"done":         {Type: "done", Result: json.RawMessage(`{"n":1}`)},
		"done null":    {Type: "done", Result: json.RawMessage(`null`)},
		"failed":       {Type: "failed", Kind: "runtime", Message: "boom", Line: 4},
		"failed limit": {Type: "failed", Kind: "limit", Message: "too long", Limit: "cpu_time"},
	}
	for name, v := range good {
		if err := validate(t, step, v); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]Step{
		"call without seq":    {Type: "call", Function: "f", Arguments: map[string]json.RawMessage{}, Line: 1},
		"done without result": {Type: "done"},
		"unknown kind":        {Type: "failed", Kind: "contract", Message: "x"},
	}
	for name, v := range bad {
		if err := validate(t, step, v); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	start := StartRun{
		Protocol: 1, RunID: "0b7e8f3a-4c2d-4e6f-9a1b-2c3d4e5f6a7b", Script: "result = 1", Stubs: "",
		Functions: []string{"gitea_get_me"},
		Limits:    Limits{CPUMs: 10000, MemoryBytes: 64 << 20, IdleMs: 130000, ResultBytes: 24000},
	}
	startRun := compileDef(t, "StartRun")
	if err := validate(t, startRun, start); err != nil {
		t.Error(err)
	}
	// A start names functions of at most 128 bytes, as a call step does.
	start.Functions = []string{strings.Repeat("f", 128)}
	if err := validate(t, startRun, start); err != nil {
		t.Errorf("a 128-byte function name: %v", err)
	}
	start.Functions = []string{strings.Repeat("f", 129)}
	if err := validate(t, startRun, start); err == nil {
		t.Error("a 129-byte function name: accepted")
	}
	resume := compileDef(t, "Resume")
	for _, v := range []Resume{
		{Seq: 1, Outcome: Outcome{OK: true, Value: json.RawMessage(`[1,"a"]`)}},
		{Seq: 1000, Outcome: Outcome{OK: false, Message: "not found"}},
	} {
		if err := validate(t, resume, v); err != nil {
			t.Error(err)
		}
	}
	health := Health{Protocol: 1, Engine: "monty", EngineVersion: "1.7.0"}
	if err := validate(t, compileDef(t, "Health"), health); err != nil {
		t.Error(err)
	}
}

// The script travels as "script": the name a Go field named Code could not take (internal/archtest
// refuses it as secret-like) and the same one the runner and the execute_code input use.
func TestStartRunScriptWireName(t *testing.T) {
	raw, err := json.Marshal(StartRun{Script: "result = 1"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["script"] != "result = 1" {
		t.Errorf("no script member: %s", raw)
	}
	if _, ok := m["code"]; ok {
		t.Errorf("a code member is left: %s", raw)
	}
}
