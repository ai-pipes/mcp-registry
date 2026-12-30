package infra_test

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

// The call log's check constraint and the outcomes are the same list in the same order.
func TestAllOutcomesMatchMigration0037(t *testing.T) {
	sql, err := os.ReadFile("../../../../migrations/0037_gateway_call_bridge.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, check, ok := strings.Cut(string(sql), "check (outcome in (")
	if !ok {
		t.Fatal("no outcome check in the migration")
	}
	var want []string
	for _, m := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(check, -1) {
		want = append(want, m[1])
	}
	var got []string
	for _, o := range domain.AllOutcomes() {
		got = append(got, string(o))
	}
	if !slices.Equal(want, got) {
		t.Errorf("outcomes %v, the migration has %v", got, want)
	}
}
