// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"encoding/json"
	"errors"
	"testing"
)

// ops decodes a PATCH request's Operations array the way the http layer hands it over.
func ops(t *testing.T, s string) []PatchOp {
	t.Helper()
	var raw []struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value"`
	}
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		t.Fatalf("bad test operations: %v", err)
	}
	out := make([]PatchOp, len(raw))
	for i, r := range raw {
		out[i] = PatchOp{Op: r.Op, Path: r.Path, Value: r.Value}
	}
	return out
}

// attrs decodes a resource body (POST, PUT).
func attrs(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("bad test body: %v", err)
	}
	return m
}

// wantSCIMError checks err is a domain Error with status 400 and the scimType.
func wantSCIMError(t *testing.T, err error, scimType string) {
	t.Helper()
	var e Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want a SCIM Error %s", err, scimType)
	}
	if e.Status != 400 || e.ScimType != scimType || e.Detail == "" || e.Error() != e.Detail {
		t.Fatalf("err = %+v, want 400 %s with a detail", e, scimType)
	}
}
