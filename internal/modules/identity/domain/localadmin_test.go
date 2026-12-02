package domain_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestLocalAdminStillEnabled(t *testing.T) {
	cases := []struct {
		name string
		p    *domain.Person
		want bool
	}{
		{"nobody", nil, false},
		{"disabled", &domain.Person{Sub: "local-admin", Disabled: true}, false},
		{"another sub", &domain.Person{Sub: "alice"}, false},
		{"enabled", &domain.Person{Sub: "local-admin"}, true},
	}
	for _, c := range cases {
		if got := domain.LocalAdminStillEnabled(c.p, "local-admin"); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
