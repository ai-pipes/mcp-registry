package install

import (
	"os"
	"path/filepath"
)

// symlink makes a symbolic link (replaced in tests).
var symlink = os.Symlink

// LinkOrCopy makes link a relative directory symlink to canonical, computed between real paths
// (the agent's skills directory may itself be a symlink), on every OS: no Windows junctions. With
// asCopy, or when the OS denies the symlink (see denied), it makes an independent copy instead and
// returns "copy" (the caller warns in the second case). Any other error is returned.
func LinkOrCopy(canonical, link string, asCopy bool) (made string, err error) {
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil { //nolint:gosec // G301: an agent's skills directory, readable like the project around it (the umask applies)
		return "", err
	}
	if !asCopy {
		from, err := filepath.EvalSymlinks(filepath.Dir(link))
		if err != nil {
			return "", err
		}
		to, err := filepath.EvalSymlinks(canonical)
		if err != nil {
			return "", err
		}
		rel, err := filepath.Rel(from, to)
		if err != nil {
			return "", err
		}
		err = symlink(rel, link)
		if err == nil {
			return "link", nil
		}
		if !denied(err) {
			return "", err
		}
	}
	if err := os.CopyFS(link, os.DirFS(canonical)); err != nil {
		return "", err
	}
	return "copy", nil
}
