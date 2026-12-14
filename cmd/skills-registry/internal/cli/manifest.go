package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
)

// sha256Hex is the lower-case hex SHA-256 of b.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// hashFiles is the manifest of files: path -> sha256 hex.
func hashFiles(files map[string][]byte) map[string]string {
	m := make(map[string]string, len(files))
	for p, b := range files {
		m[p] = sha256Hex(b)
	}
	return m
}

// diffManifests is what changes from a to b: the paths added, modified and removed, each sorted.
func diffManifests(a, b map[string]string) (added, modified, removed []string) {
	for _, p := range slices.Sorted(maps.Keys(b)) {
		h, ok := a[p]
		switch {
		case !ok:
			added = append(added, p)
		case h != b[p]:
			modified = append(modified, p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(a)) {
		if _, ok := b[p]; !ok {
			removed = append(removed, p)
		}
	}
	return added, modified, removed
}

// sameManifest reports whether a and b hold the same paths with the same hashes.
func sameManifest(a, b map[string]string) bool { return maps.Equal(a, b) }

// sourceName is owner/repo/path, or owner/repo for a skill at the repository root.
func sourceName(repo, path string) string {
	if path == "" {
		return repo
	}
	return repo + "/" + path
}

// sourceLabel is owner/repo/path@sha7: the source and commit in version messages and output.
func sourceLabel(repo, path, commit string) string {
	return sourceName(repo, path) + "@" + commit[:min(7, len(commit))]
}
