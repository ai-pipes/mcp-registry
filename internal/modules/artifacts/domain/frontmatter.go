package domain

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const maxDescriptionLength = 1024

func invalidFrontmatter(message string) error { return newError(CodeInvalidFrontmatter, message) }

// SplitFrontmatter splits a "---" frontmatter block off a markdown file; the YAML text is
// returned undecoded (decoding is a port). A leading BOM is dropped and CRLF becomes LF. Same
// grammar as the regexp ^---\n(?:(.*?)\n)?---(?:\n(.*))?$ (dot matches newlines): the YAML
// block may be empty and the body may be missing.
func SplitFrontmatter(text, fileName string) (yamlText, body string, err error) {
	normalized := strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	rest, ok := strings.CutPrefix(normalized, "---\n")
	if !ok {
		return "", "", invalidFrontmatter(fileName + " must start with a frontmatter block delimited by ---")
	}
	// the closing "---" is the first "\n---" followed by the end of the text or a newline
	for offset := 0; ; {
		i := strings.Index(rest[offset:], "\n---")
		if i < 0 {
			break
		}
		i += offset
		if after := rest[i+4:]; after == "" {
			return rest[:i], "", nil
		} else if after[0] == '\n' {
			return rest[:i], after[1:], nil
		}
		offset = i + 1
	}
	// an empty YAML block: the closing "---" comes right after the opening line
	if after, ok := strings.CutPrefix(rest, "---"); ok {
		if after == "" {
			return "", "", nil
		}
		if after[0] == '\n' {
			return "", after[1:], nil
		}
	}
	return "", "", invalidFrontmatter(fileName + " must start with a frontmatter block delimited by ---")
}

// ParseNameAndDescription takes the name and description every SKILL.md / SUBAGENT.md
// frontmatter must carry: non-blank strings, the description at most 1024 characters.
func ParseNameAndDescription(data map[string]any) (name, description string, err error) {
	name, ok := data["name"].(string)
	if !ok || strings.TrimSpace(name) == "" {
		return "", "", invalidFrontmatter(`frontmatter "name" must be a non-empty string`)
	}
	description, ok = data["description"].(string)
	if !ok || strings.TrimSpace(description) == "" {
		return "", "", invalidFrontmatter(`frontmatter "description" must be a non-empty string`)
	}
	if utf8.RuneCountInString(description) > maxDescriptionLength {
		return "", "", invalidFrontmatter(fmt.Sprintf(`frontmatter "description" exceeds %d characters`, maxDescriptionLength))
	}
	return name, description, nil
}
