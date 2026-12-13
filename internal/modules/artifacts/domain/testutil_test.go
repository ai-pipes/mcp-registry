package domain

import (
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func code(t *testing.T, err error) string {
	t.Helper()
	de, ok := kernel.AsDomainError(err)
	if !ok {
		t.Fatalf("not a domain error: %v", err)
	}
	return de.Code
}

func groups(g ...string) kernel.Access { return kernel.Access{Kind: kernel.AccessGroups, Groups: g} }
