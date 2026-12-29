//go:build !windows

package subagent

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestWritesHonourTheUmask: the subagent file and the manifest get 0666 less the umask, as the
// TypeScript CLI's writeFile made them.
func TestWritesHonourTheUmask(t *testing.T) {
	for _, mask := range []os.FileMode{0o022, 0o077, 0o002} {
		old := syscall.Umask(int(mask))
		dir := filepath.Join(t.TempDir(), "agents")
		_, errFile := Install(dir, "devops", ".md", "x", Manifest{Subagents: map[string]Entry{}}, Entry{})
		errManifest := WriteManifest(dir, Manifest{})
		syscall.Umask(old)
		if errFile != nil || errManifest != nil {
			t.Fatal(errFile, errManifest)
		}
		want := 0o666 &^ mask
		for _, name := range []string{"devops.md", ManifestName} {
			st, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if st.Mode().Perm() != want {
				t.Errorf("umask %o: %s mode %v, want %v", mask, name, st.Mode().Perm(), want)
			}
		}
	}
}
