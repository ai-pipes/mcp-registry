package domain

import "testing"

func TestCheckSeen(t *testing.T) {
	f := RehydrateFolder(FolderState{ID: "f", Slug: "ops", Name: "Ops", Description: "d", Status: FolderActive, Revision: 4, CreatedAt: t0, UpdatedAt: t0})
	st := newTestArtifact(t, false).State()
	st.Revision = 4
	a := RehydrateArtifact(st)
	for name, check := range map[string]func(int) error{"folder": f.CheckSeen, "artifact": a.CheckSeen} {
		for _, revision := range []int{0, 4} {
			if err := check(revision); err != nil {
				t.Errorf("%s at 4, seen at %d: %v", name, revision, err)
			}
		}
		for _, revision := range []int{3, 5} {
			err := check(revision)
			if err == nil {
				t.Errorf("%s at 4, seen at %d: accepted", name, revision)
			} else if code(t, err) != CodeVersionConflict {
				t.Errorf("%s at 4, seen at %d: %v", name, revision, err)
			}
		}
	}
	// A change made here does not move what the check compares with.
	if _, err := f.Edit("Other", "d", t0); err != nil || f.CheckSeen(4) != nil {
		t.Fatal("an edited folder is no longer at the revision it was loaded at")
	}
}
