package install

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
)

// CheckPath refuses a server-provided file path that is not a plain relative '/'-path inside the
// skill directory: empty, the marker itself, a control character (an escape sequence
// in a file name runs in the terminal that lists it) or a backslash, absolute or with a volume, an
// empty, "." or ".." segment, or (on Windows) a reserved name.
func CheckPath(p string) error {
	bad := p == "" || p == MarkerName || strings.ContainsRune(p, '\\') || strings.ContainsFunc(p, unicode.IsControl) ||
		strings.HasPrefix(p, "/") || filepath.IsAbs(p) || filepath.VolumeName(filepath.FromSlash(p)) != "" ||
		!filepath.IsLocal(filepath.FromSlash(p))
	for _, s := range strings.Split(p, "/") {
		bad = bad || s == "" || s == "." || s == ".."
	}
	if bad {
		return fmt.Errorf("unsafe file path \"%s\"", p)
	}
	return nil
}

// inside is root/p for a checked p, refused when it would leave root.
func inside(root, p string) (string, error) {
	if err := CheckPath(p); err != nil {
		return "", err
	}
	full := filepath.Join(root, filepath.FromSlash(p))
	if !strings.HasPrefix(full, root+string(filepath.Separator)) {
		return "", fmt.Errorf("unsafe file path \"%s\"", p)
	}
	return full, nil
}

// WriteSkillDir writes files and the marker into a temporary sibling of target, then renames it
// into place (kit's write policy: directories and files get the umask's share of 0777 and 0666); a previous target (a symlink included, never followed) is moved aside first and
// removed after the rename (a *LeftoverError when it cannot be), or put back if the rename fails. Every path is checked before
// anything is written.
func WriteSkillDir(target string, files map[string][]byte, m Marker) error {
	for p := range files {
		if err := CheckPath(p); err != nil {
			return err
		}
	}
	marker, err := kit.EncodeJSON(m) // the TypeScript CLI's bytes, files sorted by path
	if err != nil {
		return err
	}
	parent := filepath.Dir(target)
	if err := kit.MkdirAll(parent); err != nil {
		return err
	}
	tmp, err := kit.MkdirTemp(parent, filepath.Base(target))
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }() // renamed into place on success; a leftover only on failure
	// The files go straight into the temporary directory, which is the unit renamed into place.
	for p, b := range files {
		full, err := inside(tmp, p)
		if err != nil {
			return err
		}
		if err := kit.MkdirAll(filepath.Dir(full)); err != nil {
			return err
		}
		if err := os.WriteFile(full, b, kit.FileMode); err != nil { //nolint:gosec // G306: a skill file the coding agent and the project read, as the TypeScript CLI wrote it (the umask applies)
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, MarkerName), marker, kit.FileMode); err != nil { //nolint:gosec // G306: the marker holds no secret (server URL, slug, version, hashes)
		return err
	}
	old := tmp + ".old"
	moved := false
	if err := os.Rename(target, old); err == nil {
		moved = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		if moved {
			_ = os.Rename(old, target) // best effort: the rename's error is the one reported
		}
		return err
	}
	if moved {
		if err := os.RemoveAll(old); err != nil {
			return &LeftoverError{Path: old, Err: err}
		}
	}
	return nil
}

// LeftoverError is WriteSkillDir's report that the new copy is in place but the previous one,
// moved aside to Path, could not be removed: a warning, not a failed install.
type LeftoverError struct {
	Path string
	Err  error
}

func (e *LeftoverError) Error() string {
	return fmt.Sprintf("cannot remove the previous copy %s: %v", e.Path, e.Err)
}

func (e *LeftoverError) Unwrap() error { return e.Err }
