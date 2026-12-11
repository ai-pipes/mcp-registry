package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/internal/entry"
	"github.com/ai-pipes/mcp-registry/ee/platform/eeapp"
)

// help lists the enterprise edition's commands after the core's, without configuration or
// database (decided cli-own-usage).
func TestHelpListsTheEnterpriseCommands(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := entry.Run(context.Background(), eeapp.Edition(), []string{"help"}, nil, strings.NewReader(""), &out, &errOut); code != 0 || errOut.Len() != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	got := out.String()
	last := strings.Index(got, "\n  reset-key-check")
	for _, c := range []string{"license", "create-scim-token", "list-scim-tokens", "revoke-scim-token", "verify-audit", "audit-export-status"} {
		i := strings.Index(got, "\n  "+c)
		if i < 0 || i < last {
			t.Errorf("%s is not listed after the core's commands:\n%s", c, got)
		}
		last = i
	}
}
