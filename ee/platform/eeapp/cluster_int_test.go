// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// A cluster whose licence has ended starts, is ready and leads as before, with one record about it.
func TestAClusterWithAnEndedLicenceKeepsServing(t *testing.T) {
	s := newEEStack(t, map[string]string{
		"CLUSTER_MODE": "on",
		"LICENSE_KEY":  testLicence(t, time.Now().Add(-30*24*time.Hour), false, "ha"),
	}, nil)
	s.serve()
	resp, err := http.Get(s.base + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/readyz %d", resp.StatusCode)
	}
	waitFor(t, 30*time.Second, func() bool { return strings.Contains(s.logs.String(), msgClusterNotLicensed) }, s.logs.String)
	if n := strings.Count(s.logs.String(), msgClusterNotLicensed); n != 1 {
		t.Fatalf("%d records about the licence", n)
	}
}
