package domain

import (
	"slices"
	"strings"
)

// ManifestEntry is one file of a version: its path, content hash (hex SHA-256), size and kind.
type ManifestEntry struct {
	Path   string
	SHA256 string
	Size   int64
	Binary bool
}

// Manifest is the immutable file list of a version. Paths are unique case-insensitively and
// the kind's entry file (SKILL.md / SUBAGENT.md) is present.
type Manifest struct {
	entries []ManifestEntry
	byPath  map[string]ManifestEntry
}

// NewManifest checks the entries and builds a manifest; it keeps its own copy of the slice.
func NewManifest(entries []ManifestEntry, entryFile string) (Manifest, error) {
	seen := make(map[string]struct{}, len(entries))
	byPath := make(map[string]ManifestEntry, len(entries))
	hasEntry := false
	for _, e := range entries {
		key := strings.ToLower(e.Path)
		if _, dup := seen[key]; dup {
			return Manifest{}, newError(CodeDuplicatePath, "duplicate path: "+e.Path)
		}
		seen[key] = struct{}{}
		byPath[e.Path] = e
		hasEntry = hasEntry || e.Path == entryFile
	}
	if !hasEntry {
		return Manifest{}, newError(CodeMissingEntryFile, "manifest must contain "+entryFile)
	}
	return Manifest{entries: slices.Clone(entries), byPath: byPath}, nil
}

// Entries returns a copy of the entries in their original order.
func (m Manifest) Entries() []ManifestEntry { return slices.Clone(m.entries) }

// Get finds an entry by its exact path.
func (m Manifest) Get(path string) (ManifestEntry, bool) {
	e, ok := m.byPath[path]
	return e, ok
}

// TotalSize is the sum of the entry sizes.
func (m Manifest) TotalSize() int64 {
	var sum int64
	for _, e := range m.entries {
		sum += e.Size
	}
	return sum
}
