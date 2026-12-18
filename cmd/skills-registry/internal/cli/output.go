package cli

import "strings"

// safe makes a server- or GitHub-provided string safe for a terminal: every C0/C1 control
// character (escape sequences, tabs and newlines inside a field included) becomes '?'.
func safe(s string) string {
	return strings.Map(func(r rune) rune {
		if r <= 0x1f || (r >= 0x7f && r <= 0x9f) {
			return '?'
		}
		return r
	}, s)
}
