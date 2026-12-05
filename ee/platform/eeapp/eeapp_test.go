// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import "testing"

// The edition is named ee and adds no module yet (the licence comes with 2.5.0's next step).
func TestTheEditionIsEE(t *testing.T) {
	ed := Edition()
	if ed.Name != "ee" || len(ed.MigrationSets) != 1 || ed.MigrationSets[0].Name != "ee" {
		t.Fatalf("edition %+v", ed)
	}
	if ext, err := ed.Extensions(nil); err != nil || len(ext) != 0 {
		t.Fatalf("extensions %v (%v)", ext, err)
	}
}
