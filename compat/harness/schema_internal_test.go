//go:build compat

package harness

import "testing"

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
	for name, dev := range frozenContracts {
		if _, err := loadSchema(frozenPrefix + name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		registered := false
		for _, d := range AllDeviations {
			registered = registered || d.ID == dev
		}
		if !registered {
			t.Errorf("%s: deviation %q is not in AllDeviations", name, dev)
		}
	}
}
