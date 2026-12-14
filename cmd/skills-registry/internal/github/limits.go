package github

import (
	"regexp"
	"strconv"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

// The registry's limits (the server enforces the same ones), checked before anything is uploaded.
// Path lengths count code points, as the registry does.
const (
	maxFiles      = 500
	maxFileBytes  = 1048576
	maxSkillBytes = 10485760
	maxPath       = 255
	maxSegment    = 100
)

// Caps on what an extraction keeps. A first pass keeps every SKILL.md of the repository, so a
// huge or hostile repository must not fill memory: a few skills' worth is plenty.
const (
	maxKeptMembers = 4 * maxFiles
	maxKeptBytes   = 4 * maxSkillBytes
)

// Limits cap reading a GitHub tarball (the whole repository is downloaded and unpacked):
// CompressedBytes the download, UnpackedBytes the decompressed stream (kept and skipped members
// alike).
type Limits struct{ CompressedBytes, UnpackedBytes int64 }

// maxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER, the TypeScript CLI's ceiling.
const maxSafeInteger = 1<<53 - 1

var digits = regexp.MustCompile(`^[0-9]+$`)

// LimitsFromEnv is 200 MiB and 1 GiB, or SKILLS_REGISTRY_MAX_TARBALL_BYTES and
// SKILLS_REGISTRY_MAX_UNPACKED_BYTES; a value that is not a positive integer is a usage error.
func LimitsFromEnv(getenv func(string) string) (Limits, error) {
	compressed, err := positiveInt(getenv, "SKILLS_REGISTRY_MAX_TARBALL_BYTES", 209715200)
	if err != nil {
		return Limits{}, err
	}
	unpacked, err := positiveInt(getenv, "SKILLS_REGISTRY_MAX_UNPACKED_BYTES", 1073741824)
	if err != nil {
		return Limits{}, err
	}
	return Limits{CompressedBytes: compressed, UnpackedBytes: unpacked}, nil
}

func positiveInt(getenv func(string) string, key string, fallback int64) (int64, error) {
	raw := getenv(key)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if !digits.MatchString(raw) || err != nil || n < 1 || n > maxSafeInteger {
		return 0, usage.Errorf("%s must be a positive integer", key)
	}
	return n, nil
}
