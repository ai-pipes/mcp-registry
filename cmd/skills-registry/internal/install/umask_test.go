//go:build !windows

package install

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The skill directory, its subdirectories and files, the marker and a copy get 0777 (directories)
// and 0666 (files) less the umask, as the TypeScript CLI's mkdir and writeFile made them: a user
// with umask 077 keeps private skill directories, one with 002 group-writable ones.
func TestSkillWritesHonourTheUmask(t *testing.T) {
	for _, mask := range []os.FileMode{0o022, 0o077, 0o002} {
		root := t.TempDir()
		target := filepath.Join(root, ".agents", "skills", "x")
		cp := filepath.Join(root, ".roo", "skills", "x")
		old := syscall.Umask(int(mask))
		errWrite := WriteSkillDir(target, map[string][]byte{"SKILL.md": []byte("# x"), "scripts/run.sh": []byte("echo")}, marker(1))
		var errCopy error
		if errWrite == nil {
			_, errCopy = LinkOrCopy(target, cp, true)
		}
		syscall.Umask(old)
		if errWrite != nil || errCopy != nil {
			t.Fatal(errWrite, errCopy)
		}
		// The copy is made in a temporary sibling renamed into place: nothing else is left there.
		if list, _ := os.ReadDir(filepath.Dir(cp)); len(list) != 1 || list[0].Name() != "x" {
			t.Fatalf("beside the copy: %v", list)
		}
		dirMode, fileMode := 0o777&^mask, 0o666&^mask
		for p, want := range map[string]os.FileMode{
			filepath.Dir(target):                    dirMode,
			target:                                  dirMode,
			filepath.Join(target, "scripts"):        dirMode,
			filepath.Join(target, "SKILL.md"):       fileMode,
			filepath.Join(target, "scripts/run.sh"): fileMode,
			filepath.Join(target, MarkerName):       fileMode,
			filepath.Dir(cp):                        dirMode,
			cp:                                      dirMode,
			filepath.Join(cp, "scripts"):            dirMode,
			filepath.Join(cp, "SKILL.md"):           fileMode,
		} {
			st, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if st.Mode().Perm() != want {
				t.Errorf("umask %o: %s mode %v, want %v", mask, p, st.Mode().Perm(), want)
			}
		}
	}
}
