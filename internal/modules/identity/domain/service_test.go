package domain_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestServiceSub(t *testing.T) {
	cases := []struct{ name, want string }{
		{"CI Bot", "svc-ci-bot"},
		{"  a__b ", "svc-a-b"},
		{"Deploy-Bot 2", "svc-deploy-bot-2"},
		{"--x--", "svc-x"},
		{"Ünïcode bot", "svc-n-code-bot"},
		{strings.Repeat("a", 60), "svc-" + strings.Repeat("a", 50)},
		// The cut never leaves a trailing dash.
		{strings.Repeat("a", 49) + " b", "svc-" + strings.Repeat("a", 49)},
	}
	for _, c := range cases {
		got, err := domain.ServiceSub(c.name)
		if err != nil || got != c.want {
			t.Errorf("ServiceSub(%q) = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	for _, name := range []string{"!!!", "", "   ", "__-__", "ÄÖÜ"} {
		_, err := domain.ServiceSub(name)
		if err == nil || err.Code != domain.CodeInvalidInput || err.Message != "service account name must contain a letter or digit" {
			t.Errorf("ServiceSub(%q) error = %v", name, err)
		}
	}
}

func TestServiceName(t *testing.T) {
	for in, want := range map[string]string{
		"  CI Bot ":              "CI Bot",
		"x":                      "x",
		strings.Repeat("é", 100): strings.Repeat("é", 100),
	} {
		got, err := domain.ServiceName(in)
		if err != nil || got != want {
			t.Errorf("ServiceName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "   ", strings.Repeat("é", 101), " " + strings.Repeat("a", 101) + " "} {
		_, err := domain.ServiceName(in)
		if err == nil || err.Code != domain.CodeInvalidInput || err.Message != "service account name must be from 1 to 100 characters" {
			t.Errorf("ServiceName(%q) error = %v", in, err)
		}
	}
	if domain.ServiceNameMax != 100 {
		t.Fatalf("ServiceNameMax = %d", domain.ServiceNameMax)
	}
}

func TestServiceGroups(t *testing.T) {
	got, err := domain.ServiceGroups([]string{" ops ", "", "ops", "dev", "  "})
	if err != nil || !slices.Equal(got, []string{"ops", "dev"}) {
		t.Fatalf("ServiceGroups = %v, %v", got, err)
	}
	if got, err := domain.ServiceGroups(nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("ServiceGroups(nil) = %#v, %v", got, err)
	}
	fifty := make([]string, 0, 51)
	for i := range 50 {
		fifty = append(fifty, fmt.Sprintf("g%d", i))
	}
	if got, err := domain.ServiceGroups(fifty); err != nil || len(got) != 50 {
		t.Fatalf("50 groups = %d, %v", len(got), err)
	}
	// Repeats do not count against the limit.
	if _, err := domain.ServiceGroups(append(slices.Clone(fifty), "g0")); err != nil {
		t.Fatalf("50 distinct groups and a repeat: %v", err)
	}
	_, err = domain.ServiceGroups(append(fifty, "g50"))
	if err == nil || err.Code != domain.CodeInvalidInput || err.Message != "a service account has at most 50 groups" {
		t.Fatalf("51 groups: %v", err)
	}
	if _, err := domain.ServiceGroups([]string{strings.Repeat("é", 200)}); err != nil {
		t.Fatalf("200 characters: %v", err)
	}
	_, err = domain.ServiceGroups([]string{strings.Repeat("é", 201)})
	if err == nil || err.Code != domain.CodeInvalidInput || err.Message != "a group name has at most 200 characters" {
		t.Fatalf("201 characters: %v", err)
	}
}

func TestExempt(t *testing.T) {
	u := baseUser()
	if domain.Exempt(u) {
		t.Fatal("a person is exempt")
	}
	u.Kind = domain.KindPerson
	if domain.Exempt(u) {
		t.Fatal("a person is exempt")
	}
	u.Kind = domain.KindService
	if !domain.Exempt(u) {
		t.Fatal("a service account is not exempt")
	}
}

func TestIsServiceAccount(t *testing.T) {
	if domain.IsServiceAccount(nil) {
		t.Fatal("nobody is a service account")
	}
	u := baseUser()
	if domain.IsServiceAccount(&u) {
		t.Fatal("a person is a service account")
	}
	u.Kind = domain.KindService
	if !domain.IsServiceAccount(&u) {
		t.Fatal("a service account is not one")
	}
}

func TestBootstrapIsNotDueForAServiceAccountAlone(t *testing.T) {
	// A service account is no person: the database below holds nobody the bootstrap counts.
	svc := baseUser()
	svc.Kind = domain.KindService
	if got := domain.PeopleOf([]domain.User{svc}); len(got) != 0 {
		t.Fatalf("people = %+v", got)
	}
	person := baseUser()
	at := time.Unix(10, 0)
	person.LastLoginAt = &at
	got := domain.PeopleOf([]domain.User{svc, person})
	if len(got) != 1 || got[0].Sub != person.OIDCSub || got[0].LastLoginAt == nil || !got[0].LastLoginAt.Equal(at) || !got[0].CreatedAt.Equal(person.CreatedAt) {
		t.Fatalf("people = %+v", got)
	}
}

// A seat of the enterprise licence is a person who has signed in at least once and is enabled:
// neither a service account, a disabled person nor one the directory pre-provisioned takes one.
func TestANeverSignedInPersonTakesNoSeat(t *testing.T) {
	at := time.Unix(100, 0)
	cases := []struct {
		name string
		mod  func(u *domain.User)
		want bool
	}{
		{"signed in", func(u *domain.User) { u.LastLoginAt = &at }, true},
		{"never signed in", func(*domain.User) {}, false},
		{"disabled", func(u *domain.User) { u.LastLoginAt = &at; u.Disabled = true }, false},
		{"service account", func(u *domain.User) { u.LastLoginAt = &at; u.Kind = domain.KindService }, false},
	}
	for _, c := range cases {
		u := baseUser()
		c.mod(&u)
		if got := domain.TakesASeat(u); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
