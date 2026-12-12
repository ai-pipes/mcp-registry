// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"errors"
	"strings"
	"testing"
)

// boundError checks err is a 400 invalidValue and returns it.
func boundError(t *testing.T, err error) Error {
	t.Helper()
	wantSCIMError(t, err, ScimTypeInvalidValue)
	var e Error
	errors.As(err, &e)
	return e
}

// A User's strings are at most 256 characters (counted as code points), a Group's displayName and
// externalId at most 200 (as the core's group names): longer is a 400 invalidValue naming the
// attribute.
func TestLengthBounds(t *testing.T) {
	long := func(n int) string { return strings.Repeat("é", n) }
	base := map[string]any{"userName": "ann", "externalId": "ann-oid"}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for kk, vv := range base {
			m[kk] = vv
		}
		m[k] = v
		return m
	}
	for _, c := range []struct {
		name  string
		attrs map[string]any
	}{
		{"userName", with("userName", long(257))},
		{"externalId", with("externalId", long(257))},
		{"displayName", with("displayName", long(257))},
		{"name.formatted", with("name", map[string]any{"formatted": long(257)})},
		{"name.givenName", with("name", map[string]any{"givenName": long(257)})},
		{"name.familyName", with("name", map[string]any{"familyName": long(257)})},
		{"emails", with("emails", []any{map[string]any{"value": long(257)}})},
	} {
		_, err := NewUser(c.attrs)
		e := boundError(t, err)
		if !strings.Contains(e.Detail, c.name) || !strings.Contains(e.Detail, "256") {
			t.Errorf("%s: %q", c.name, e.Detail)
		}
	}
	at := with("displayName", long(256))
	at["name"] = map[string]any{"formatted": long(256), "givenName": long(256), "familyName": long(256)}
	at["emails"] = []any{map[string]any{"value": long(256)}}
	at["userName"], at["externalId"] = long(256), long(256)
	if _, err := NewUser(at); err != nil {
		t.Errorf("at the bound: %v", err)
	}
	// The bound holds for a PATCH too.
	u, _ := NewUser(base)
	if _, err := ApplyUserPatch(u, []PatchOp{{Op: "replace", Path: "displayName", Value: long(257)}}); err == nil {
		t.Error("patch over the bound accepted")
	}

	for _, attrs := range []map[string]any{
		{"displayName": long(201)},
		{"displayName": "g", "externalId": long(201)},
	} {
		_, err := NewGroup(attrs)
		e := boundError(t, err)
		if !strings.Contains(e.Detail, "200") {
			t.Errorf("group %q", e.Detail)
		}
	}
	if _, err := NewGroup(map[string]any{"displayName": long(200), "externalId": long(200)}); err != nil {
		t.Errorf("group at the bound: %v", err)
	}
}
