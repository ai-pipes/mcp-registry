//go:build !windows

package kit

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Files get 0666 and directories 0777 less the umask, as node's writeFile and mkdir made them; the
// private file is 0600 whatever the umask.
func TestModesHonourTheUmask(t *testing.T) {
	for _, mask := range []os.FileMode{0o022, 0o077, 0o002, 0o000} {
		root := t.TempDir()
		old := syscall.Umask(int(mask))
		dir := filepath.Join(root, "d")
		errDir := MkdirAll(dir)
		tmp, errTmp := MkdirTemp(root, "x")
		errFile := WriteFile(filepath.Join(root, "f"), []byte("x"))
		errPrivate := WritePrivateFile(filepath.Join(root, "p"), []byte("x"))
		syscall.Umask(old)
		for _, err := range []error{errDir, errTmp, errFile, errPrivate} {
			if err != nil {
				t.Fatal(err)
			}
		}
		for p, want := range map[string]os.FileMode{
			dir:                      0o777 &^ mask,
			tmp:                      0o777 &^ mask,
			filepath.Join(root, "f"): 0o666 &^ mask,
			filepath.Join(root, "p"): 0o600,
		} {
			st, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if st.Mode().Perm() != want {
				t.Errorf("umask %o: %s mode %v, want %v", mask, filepath.Base(p), st.Mode().Perm(), want)
			}
		}
	}
}
