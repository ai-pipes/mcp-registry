package domain

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	maxPathLength    = 255
	maxSegmentLength = 100
)

// ParsePath normalizes a file path inside an artifact: "\" becomes "/", empty segments and a
// leading "./" are dropped; "." elsewhere, "..", NUL, over-long segments and paths are refused.
func ParsePath(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", newError(CodeInvalidPath, "path contains NUL")
	}
	var segments []string
	for _, segment := range strings.Split(strings.ReplaceAll(raw, `\`, "/"), "/") {
		if segment == "" {
			continue
		}
		// a leading "./" is stripped; "." anywhere else is rejected
		if segment == "." && len(segments) == 0 {
			continue
		}
		if segment == "." || segment == ".." {
			return "", newError(CodeInvalidPath, `path contains "." or ".." segment`)
		}
		if utf8.RuneCountInString(segment) > maxSegmentLength {
			return "", newError(CodeInvalidPath, fmt.Sprintf("path segment exceeds %d", maxSegmentLength))
		}
		segments = append(segments, segment)
	}
	if len(segments) == 0 {
		return "", newError(CodeInvalidPath, "path is empty")
	}
	value := strings.Join(segments, "/")
	if utf8.RuneCountInString(value) > maxPathLength {
		return "", newError(CodeInvalidPath, fmt.Sprintf("path exceeds %d characters", maxPathLength))
	}
	return value, nil
}
