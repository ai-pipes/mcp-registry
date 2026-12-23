// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import "testing"

func TestLimitsMatchDesign(t *testing.T) {
	if MaxScriptBytes != 65536 || MaxCalls != 200 || MaxResultBytes != 24000 || MaxRunsInProgress != 2 ||
		MaxAnswerBytes != 2<<20 || MaxMessage != 2000 || MaxDescribeTools != 20 || ViolationsToBlock != 3 {
		t.Fatal("a limit differs from design section 9")
	}
	if RunSlotWindow != RunTimeout+10_000_000_000 {
		t.Fatalf("RunSlotWindow = %v", RunSlotWindow)
	}
	if CPUMs != 10_000 || MemoryBytes != 64<<20 || IdleMs != 130_000 {
		t.Fatal("a runner limit differs from design section 9")
	}
}
