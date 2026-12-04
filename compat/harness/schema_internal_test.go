//go:build compat

package harness

import (
	"fmt"
	"strings"
	"testing"
)

// ContractFor and Response.JSON pick the frozen 2.1.0 schema for the reference and the current one
// for an image that selects the deviation; a response built by hand is never frozen.
func TestContractForPicksTheFrozenSchemaWithoutTheDeviation(t *testing.T) {
	fixed := &Stack{fixed: map[Deviation]bool{DevTokenExpiry: true}}
	reference := &Stack{fixed: map[Deviation]bool{}}
	if got := ContractFor(fixed, "TokenSummary", DevTokenExpiry); got != "TokenSummary" {
		t.Errorf("fixed: %q", got)
	}
	if got := ContractFor(reference, "TokenSummary", DevTokenExpiry); got != "2.1.0:TokenSummary" {
		t.Errorf("reference: %q", got)
	}
	cases := []struct {
		fixed      map[Deviation]bool
		name, want string
	}{
		{fixed.fixed, "TokenSummary[]", "TokenSummary[]"},
		{reference.fixed, "TokenSummary[]", "2.1.0:TokenSummary[]"},
		{reference.fixed, "CreateTokenResponse", "2.1.0:CreateTokenResponse"},
		{reference.fixed, "2.1.0:TokenSummary", "2.1.0:TokenSummary"},
		{reference.fixed, "ServerView", "ServerView"},
		{nil, "TokenSummary", "TokenSummary"},
	}
	for _, c := range cases {
		if got := contractFor(c.fixed, c.name); got != c.want {
			t.Errorf("contractFor(%v, %q) = %q, want %q", c.fixed, c.name, got, c.want)
		}
	}
	// A response is judged by the image that gave it: the image under test with COMPAT_FIXED, any
	// other image (the reference, an upgrade source) as 2.1.0.
	underTest := &Stack{image: DefaultImage(), fixed: map[Deviation]bool{DevTokenExpiry: true}}
	if !underTest.servingFixed()[DevTokenExpiry] {
		t.Error("the image under test lost its selection")
	}
	other := &Stack{image: DefaultImage() + "-other", fixed: map[Deviation]bool{DevTokenExpiry: true}}
	if f := other.servingFixed(); f == nil || f[DevTokenExpiry] {
		t.Errorf("another image: %v", f)
	}
	if (*Stack)(nil).servingFixed() != nil {
		t.Error("no stack: something is frozen")
	}
	// Every frozen contract has its frozen schema, and the deviation is registered.
	for name, devs := range frozenContracts {
		if _, err := loadSchema(frozenPrefix + name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if len(devs) == 0 {
			t.Errorf("%s: no deviation", name)
		}
		for _, dev := range devs {
			registered := false
			for _, d := range AllDeviations {
				registered = registered || d.ID == dev
			}
			if !registered {
				t.Errorf("%s: deviation %q is not in AllDeviations", name, dev)
			}
		}
	}
}

// A frozen contract shaped by several deviations is frozen only while none of them is selected:
// each one alone already gives the current schema.
func TestFrozenContractsListEveryDeviationThatShapesThem(t *testing.T) {
	want := map[string][]Deviation{
		"CreateTokenResponse": {DevTokenExpiry, DevTokenRotation, DevServiceAccounts},
		"TokenSummary":        {DevTokenExpiry, DevAdminListsTokens},
		"UserSummary":         {DevSuspendOnRefusedLogin, DevServiceAccounts},
		"AuthMethods":         {DevLoginLinksSetting},
	}
	if len(frozenContracts) != len(want) {
		t.Fatalf("frozenContracts: %v, want %v", frozenContracts, want)
	}
	for name, devs := range want {
		if fmt.Sprint(frozenContracts[name]) != fmt.Sprint(devs) {
			t.Errorf("%s: %v, want %v", name, frozenContracts[name], devs)
		}
		if got := contractFor(map[Deviation]bool{}, name+"[]"); got != frozenPrefix+name+"[]" {
			t.Errorf("none selected, %s: %q", name, got)
		}
		for _, dev := range devs {
			if got := contractFor(map[Deviation]bool{dev: true}, name); got != name {
				t.Errorf("%s selected, %s: %q", dev, name, got)
			}
		}
	}
	// A deviation outside the contract's list does not unfreeze it.
	if got := contractFor(map[Deviation]bool{DevLogoutAll: true}, "UserSummary"); got != "2.1.0:UserSummary" {
		t.Errorf("unrelated deviation: %q", got)
	}
}

// A selection that picks some but not all deviations of one frozen contract is refused at stack
// start, naming the contract and what is missing; all of them or none is fine.
func TestFixedRefusesAPartialPickOfAFrozenContract(t *testing.T) {
	table := map[string][]Deviation{"Shape": {"first-example", "second-example"}, "Other": {"third-example"}}
	for _, ok := range []map[Deviation]bool{
		{},
		{"first-example": true, "second-example": true},
		{"third-example": true},
		{"first-example": true, "second-example": true, "third-example": true},
	} {
		if err := frozenSelectionProblem(ok, table); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	err := frozenSelectionProblem(map[Deviation]bool{"second-example": true, "third-example": true}, table)
	if err == nil {
		t.Fatal("a partial pick was accepted")
	}
	for _, part := range []string{FixedEnv, "Shape", "but not first-example", "has second-example"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q lacks %q", err, part)
		}
	}
	// The real table through the environment: all and none boot, a partial pick fails the start.
	t.Setenv(FixedEnv, "all")
	if _, err := fixedFromEnv(); err != nil {
		t.Errorf("all: %v", err)
	}
	t.Setenv(FixedEnv, "")
	if _, err := fixedFromEnv(); err != nil {
		t.Errorf("none: %v", err)
	}
	t.Setenv(FixedEnv, string(DevServiceAccounts))
	if _, err := fixedFromEnv(); err == nil || !strings.Contains(err.Error(), "UserSummary") && !strings.Contains(err.Error(), "CreateTokenResponse") {
		t.Errorf("service-accounts alone: %v", err)
	}
	if _, err := boot(Options{}, false); err == nil || !strings.Contains(err.Error(), "select all of them or none") {
		t.Errorf("boot with a partial pick: %v", err)
	}
	t.Setenv(FixedEnv, strings.Join([]string{string(DevTokenExpiry), string(DevTokenRotation), string(DevServiceAccounts), string(DevAdminListsTokens), string(DevSuspendOnRefusedLogin)}, ","))
	if _, err := fixedFromEnv(); err != nil {
		t.Errorf("every deviation of the token and user contracts: %v", err)
	}
}
