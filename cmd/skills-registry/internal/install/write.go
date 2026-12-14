package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// CheckPath refuses a server-provided file path that is not a plain relative '/'-path inside the
// skill directory: empty, the marker itself, a NUL or a backslash, absolute or with a volume, an
// empty, "." or ".." segment, or (on Windows) a reserved name.
func CheckPath(p string) error {
	bad := p == "" || p == MarkerName || strings.ContainsAny(p, "\x00\\") ||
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

// encodeMarker is JSON.stringify(m, null, 2) + "\n": 2-space indent, no HTML escaping (the
// TypeScript CLI's bytes, files sorted by path).
func encodeMarker(m Marker) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteSkillDir writes files and the marker into a temporary sibling of target, then renames it
// into place; a previous target (a symlink included, never followed) is moved aside first and
// removed after the rename (a *LeftoverError when it cannot be), or put back if the rename fails. Every path is checked before
// anything is written.
func WriteSkillDir(target string, files map[string][]byte, m Marker) error {
	for p := range files {
		if err := CheckPath(p); err != nil {
			return err
		}
	}
	marker, err := encodeMarker(m)
	if err != nil {
		return err
	}
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil { //nolint:gosec // G301: an agent's skills directory, readable like the project around it (the umask applies)
		return err
	}
	tmp, err := os.MkdirTemp(parent, "."+filepath.Base(target)+".tmp-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }() // renamed into place on success; a leftover only on failure
	// MkdirTemp makes 0700; the skill directory is readable like any other the agent reads.
	if err := os.Chmod(tmp, 0o755); err != nil { //nolint:gosec // G302: a directory needs its search bit; a skill directory readable like the project
		return err
	}
	for p, b := range files {
		full, err := inside(tmp, p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil { //nolint:gosec // G301: a directory of the skill, inside the temporary directory
			return err
		}
		if err := os.WriteFile(full, b, 0o644); err != nil { //nolint:gosec // G306: a skill file the coding agent and the project read, as the TypeScript CLI wrote it (the umask applies)
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, MarkerName), marker, 0o644); err != nil { //nolint:gosec // G306: the marker holds no secret (server URL, slug, version, hashes)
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
