package install

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
)

// MarkerName is the service file in an installed skill directory (no token in it).
const MarkerName = ".skills-registry.json"

// Marker says which server, skill and version a directory holds, and the sha256 of each of its
// files ('/'-paths, the marker itself excluded). The TypeScript CLI's format, field for field.
type Marker struct {
	Server  string            `json:"server"`
	Slug    string            `json:"slug"`
	Version int               `json:"version"`
	Files   map[string]string `json:"files"`
}

// maxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER: the largest version zod accepted.
const maxSafeInteger = 1<<53 - 1

// ReadMarker is the marker of dir; nil when there is none, it is not a regular file, or it is not
// a valid marker: an object with exactly-named keys server and slug (strings), version (an
// integer ≥ 1) and files (an object of strings), as the TypeScript CLI's schema reads it.
func ReadMarker(dir string) *Marker {
	p := filepath.Join(dir, MarkerName)
	if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: the marker of a directory the command was given, checked to be a regular file
	if err != nil {
		return nil
	}
	m, ok := parseMarker(b)
	if !ok {
		return nil
	}
	return m
}

// parseMarker decodes a marker. encoding/json matches keys ignoring case, so the object is read
// as a map and only the exact keys count.
func parseMarker(b []byte) (*Marker, bool) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil || raw == nil {
		return nil, false
	}
	var (
		server, slug *string
		version      *float64
		files        map[string]any
	)
	if json.Unmarshal(raw["server"], &server) != nil || json.Unmarshal(raw["slug"], &slug) != nil ||
		json.Unmarshal(raw["version"], &version) != nil || json.Unmarshal(raw["files"], &files) != nil {
		return nil, false
	}
	if server == nil || slug == nil || version == nil || files == nil {
		return nil, false
	}
	v := *version
	if v < 1 || v > maxSafeInteger || v != math.Trunc(v) {
		return nil, false
	}
	m := &Marker{Server: *server, Slug: *slug, Version: int(v), Files: make(map[string]string, len(files))}
	for p, h := range files {
		s, ok := h.(string)
		if !ok {
			return nil, false
		}
		m.Files[p] = s
	}
	return m, true
}

// listFiles is every regular file under dir as '/'-paths; ok is false when anything else (a
// symlink, a device...) is there. Nothing is followed.
func listFiles(dir, prefix string) (out []string, ok bool, err error) {
	entries, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(prefix)))
	if err != nil {
		return nil, false, err
	}
	for _, e := range entries {
		rel := path.Join(prefix, e.Name())
		switch {
		case e.IsDir():
			sub, ok, err := listFiles(dir, rel)
			if err != nil || !ok {
				return nil, ok, err
			}
			out = append(out, sub...)
		case e.Type().IsRegular():
			out = append(out, rel)
		default:
			return nil, false, nil
		}
	}
	return out, true, nil
}

// VerifyMarker reports whether the files under dir are exactly the marker's (same paths and
// sha256), besides the marker itself, and nothing else is there.
func VerifyMarker(dir string, m Marker) (bool, error) {
	found, ok, err := listFiles(dir, "")
	if err != nil || !ok {
		return false, err
	}
	n := 0
	for _, p := range found {
		if p == MarkerName {
			continue
		}
		n++
		want, listed := m.Files[p]
		if !listed {
			return false, nil
		}
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p))) //nolint:gosec // G304: a regular file listed under the directory being checked
		if err != nil {
			return false, err
		}
		if sha256Hex(b) != want {
			return false, nil
		}
	}
	return n == len(m.Files), nil
}

// sha256Hex is the lower-case hex SHA-256 of b.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// State is what is at a skill's path.
type State int

const (
	// Absent means nothing is there.
	Absent State = iota
	// Foreign is something that is not an intact install of ours (a symlink included).
	Foreign
	// Ours is a directory with a valid marker and exactly the marked files.
	Ours
)

// InspectDir tells whether dir holds an intact install of slug (from server; "" = any): a real
// directory (a symlink is never followed) with a valid marker and exactly the marked files. The
// marker is returned for Ours.
func InspectDir(dir, slug, server string) (State, *Marker, error) {
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return Absent, nil, nil
	}
	if err != nil {
		return Absent, nil, err
	}
	if !st.IsDir() {
		return Foreign, nil, nil
	}
	m := ReadMarker(dir)
	if m == nil || m.Slug != slug || (server != "" && m.Server != server) {
		return Foreign, nil, nil
	}
	ok, err := VerifyMarker(dir, *m)
	if err != nil || !ok {
		return Foreign, nil, err
	}
	return Ours, m, nil
}

// LinkState is what is at an agent's path to a skill.
type LinkState int

const (
	// LinkAbsent means nothing is there.
	LinkAbsent LinkState = iota
	// LinkSymlink is a symlink that resolves to the canonical copy.
	LinkSymlink
	// LinkCopy is an intact copy of ours.
	LinkCopy
	// LinkForeign is anything else (a symlink elsewhere or dangling, a foreign or modified directory).
	LinkForeign
)

// InspectLink tells what is at an agent's path: nothing, our symlink to canonical, our copy, or
// something else.
func InspectLink(p, canonical, slug, server string) (LinkState, error) {
	st, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return LinkAbsent, nil
	}
	if err != nil {
		return LinkAbsent, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		target, err1 := filepath.EvalSymlinks(p)
		canon, err2 := filepath.EvalSymlinks(canonical)
		if err1 == nil && err2 == nil && target == canon {
			return LinkSymlink, nil
		}
		return LinkForeign, nil
	}
	s, _, err := InspectDir(p, slug, server)
	if err != nil {
		return LinkAbsent, err
	}
	if s == Ours {
		return LinkCopy, nil
	}
	return LinkForeign, nil
}
