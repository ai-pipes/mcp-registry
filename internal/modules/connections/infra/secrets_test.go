package infra

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestConstantTimeSecretsEqual(t *testing.T) {
	c := ConstantTimeSecrets{}
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"R1", "R1", true},
		{"R1", "R2", false},
		{"R1", "R1x", false},
		{"", "", true},
	} {
		if got := c.Equal(kernel.NewSecret(tc.a), kernel.NewSecret(tc.b)); got != tc.want {
			t.Errorf("Equal(%q, %q) = %v", tc.a, tc.b, got)
		}
	}
}
