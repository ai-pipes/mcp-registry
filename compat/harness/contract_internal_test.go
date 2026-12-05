//go:build compat

package harness

import (
	"fmt"
	"strings"
	"testing"
)

// ContractFor and Response.JSON pick the frozen 2.2.1 schema for the reference and the current one
// for an image that selects the deviation; a response built by hand is never frozen. The frozen
// AuditEntry refuses what 2.3 adds, the current one requires it.
func TestContractForPicksTheFrozenSchema(t *testing.T) {
	fixed := &Stack{fixed: map[Deviation]bool{DevAuditContext: true}}
	reference := &Stack{fixed: map[Deviation]bool{}}
	if got := ContractFor(fixed, "AuditList", DevAuditContext); got != "AuditList" {
		t.Errorf("fixed: %q", got)
	}
	if got := ContractFor(reference, "AuditList", DevAuditContext); got != "2.2.1:AuditList" {
		t.Errorf("reference: %q", got)
	}
	cases := []struct {
		fixed      map[Deviation]bool
		name, want string
	}{
		{fixed.fixed, "AuditEntry[]", "AuditEntry[]"},
		{reference.fixed, "AuditEntry[]", "2.2.1:AuditEntry[]"},
		{reference.fixed, "AuditList", "2.2.1:AuditList"},
		{reference.fixed, "2.2.1:AuditList", "2.2.1:AuditList"},
		{reference.fixed, "CatalogResponse", "CatalogResponse"},
		{reference.fixed, "ServerView", "2.2.1:ServerView"},
		{map[Deviation]bool{DevAccessUsers: true}, "ServerList", "ServerList"},
		{nil, "AuditList", "AuditList"},
	}
	for _, c := range cases {
		if got := contractFor(c.fixed, c.name); got != c.want {
			t.Errorf("contractFor(%v, %q) = %q, want %q", c.fixed, c.name, got, c.want)
		}
	}
	// A response is judged by the image that gave it: the image under test with COMPAT_FIXED, any
	// other image (the reference, an upgrade source) as 2.2.1.
	underTest := &Stack{image: DefaultImage(), fixed: map[Deviation]bool{DevAuditContext: true}}
	if !underTest.servingFixed()[DevAuditContext] {
		t.Error("the image under test lost its selection")
	}
	other := &Stack{image: DefaultImage() + "-other", fixed: map[Deviation]bool{DevAuditContext: true}}
	if f := other.servingFixed(); f == nil || f[DevAuditContext] {
		t.Errorf("another image: %v", f)
	}
	if (*Stack)(nil).servingFixed() != nil {
		t.Error("no stack: something is frozen")
	}
	// Every frozen contract has its frozen schema, and its deviations are registered.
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
	// The frozen AuditEntry is 2.2.1's: the five fields and meta, nothing else.
	old := `{"id":"1","at":"a","actorId":null,"action":"x","target":null,"meta":{}`
	if err := ValidateSchema("2.2.1:AuditEntry", []byte(old+`}`)); err != nil {
		t.Errorf("the frozen AuditEntry refuses a 2.2.1 record: %v", err)
	}
	if ValidateSchema("2.2.1:AuditEntry", []byte(old+`,"ip":null,"requestId":null,"via":null}`)) == nil {
		t.Error("the frozen AuditEntry accepts ip, requestId and via")
	}
	if ValidateSchema("2.2.1:AuditList", []byte(`[`+old+`,"ip":"127.0.0.1","requestId":"r","via":"session"}]`)) == nil {
		t.Error("the frozen AuditList accepts ip, requestId and via")
	}
	if err := ValidateSchema("AuditEntry", []byte(old+`,"ip":"127.0.0.1","requestId":"r","via":"session"}`)); err != nil {
		t.Errorf("the current AuditEntry refuses the request context: %v", err)
	}
	if ValidateSchema("AuditEntry", []byte(old+`}`)) == nil {
		t.Error("the current AuditEntry accepts a record without ip, requestId and via")
	}
	if ValidateSchema("AuditEntry", []byte(old+`,"ip":null,"requestId":null,"via":"elsewhere"}`)) == nil {
		t.Error("the current AuditEntry accepts an unknown via")
	}
	// The frozen ServerView is 2.2.1's: groups only, at least one; the current one also takes people.
	view := func(access string) []byte {
		return []byte(`{"slug":"s","name":"n","description":"","url":"https://x.example","auth":{"kind":"none"},"secretSet":false,"access":` + access +
			`,"timeoutMs":1000,"dailyLimit":null,"status":"active","lastSyncAt":null,"lastSyncError":null,"toolCount":0}`)
	}
	const person = `"0b9f7c1e-2d4a-4c6b-9e8f-1a2b3c4d5e6f"`
	if err := ValidateSchema("2.2.1:ServerView", view(`{"kind":"groups","groups":["dev"]}`)); err != nil {
		t.Errorf("the frozen ServerView refuses a 2.2.1 view: %v", err)
	}
	for _, access := range []string{`{"kind":"groups","groups":["dev"],"users":[` + person + `]}`, `{"kind":"groups","groups":[]}`} {
		if ValidateSchema("2.2.1:ServerView", view(access)) == nil {
			t.Errorf("the frozen ServerView accepts %s", access)
		}
	}
	if err := ValidateSchema("ServerView", view(`{"kind":"groups","groups":[],"users":[`+person+`]}`)); err != nil {
		t.Errorf("the current ServerView refuses people: %v", err)
	}
	if ValidateSchema("ServerView", view(`{"kind":"groups","groups":[],"users":["bob"]}`)) == nil {
		t.Error("the current ServerView accepts a person who is not a UUID")
	}
	// A frozen name that tries to leave the schema directories is refused.
	for _, bad := range []string{"2.2.1:", "2.2.1:../schemas/AuditList", "2.2.1:2.2.1:AuditList"} {
		if _, err := compileSchema(bad); err == nil || !strings.Contains(err.Error(), "invalid schema name") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// The table lists every deviation that shapes a frozen contract; each one alone already gives the
// current schema, an unrelated one does not.
func TestFrozenContractsListEveryDeviationThatShapesThem(t *testing.T) {
	want := map[string][]Deviation{
		"AuditEntry": {DevAuditContext},
		"AuditList":  {DevAuditContext},
		"ServerView": {DevAccessUsers},
		"ServerList": {DevAccessUsers},
	}
	if len(frozenContracts) != len(want) {
		t.Fatalf("frozenContracts: %v, want %v", frozenContracts, want)
	}
	for name, devs := range want {
		if fmt.Sprint(frozenContracts[name]) != fmt.Sprint(devs) {
			t.Errorf("%s: %v, want %v", name, frozenContracts[name], devs)
		}
		if got := contractFor(map[Deviation]bool{}, name); got != frozenPrefix+name {
			t.Errorf("none selected, %s: %q", name, got)
		}
		for _, dev := range devs {
			if got := contractFor(map[Deviation]bool{dev: true}, name); got != name {
				t.Errorf("%s selected, %s: %q", dev, name, got)
			}
		}
	}
	if got := contractFor(map[Deviation]bool{DevMigrations23: true}, "AuditList"); got != "2.2.1:AuditList" {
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
	// The real table through the environment: all, none and either deviation alone boot.
	for _, value := range []string{"all", "", string(DevAuditContext), string(DevMigrations23)} {
		t.Setenv(FixedEnv, value)
		if _, err := fixedFromEnv(); err != nil {
			t.Errorf("%q: %v", value, err)
		}
	}
}
