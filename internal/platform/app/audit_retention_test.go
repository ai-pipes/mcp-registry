package app

import (
	"slices"
	"testing"
	"time"
)

func auditJobNames(t *testing.T, days int, mods ...Module) []string {
	t.Helper()
	rt := bareRuntime(t)
	rt.Config.AuditRetentionDays = days
	a, err := assemble(append(modules(rt), mods...))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, j := range a.jobs {
		if j.Name == "audit-retention" {
			out = append(out, j.Name)
		}
	}
	return out
}

func TestTheAuditRetentionJobIsRegisteredForAPolicy(t *testing.T) {
	policy := Module{AuditRetention: &AuditRetentionPolicy{Rules: []AuditRetentionRule{{Prefix: "auth.", Days: 90}}}}
	if got := auditJobNames(t, 0); len(got) != 0 {
		t.Errorf("no days, no policy: %v", got)
	}
	if got := auditJobNames(t, 30); len(got) != 1 {
		t.Errorf("days only: %v", got)
	}
	if got := auditJobNames(t, 0, policy); len(got) != 1 {
		t.Errorf("policy only: %v", got)
	}
	if got := auditJobNames(t, 30, policy); len(got) != 1 {
		t.Errorf("both: %v", got)
	}
	empty := Module{AuditRetention: &AuditRetentionPolicy{}}
	if got := auditJobNames(t, 0, empty); len(got) != 0 {
		t.Errorf("a policy with no rules and no days: %v", got)
	}
	if !slices.Equal(auditJobNames(t, 30), []string{"audit-retention"}) {
		t.Error("unexpected")
	}
	_ = time.Second
}

func TestTwoPoliciesAreAnAssemblyError(t *testing.T) {
	p := &AuditRetentionPolicy{}
	_, err := assemble([]Module{{AuditRetention: p}, {AuditRetention: p}})
	if err == nil || err.Error() != "audit retention policy is registered twice" {
		t.Fatalf("err = %v", err)
	}
}
