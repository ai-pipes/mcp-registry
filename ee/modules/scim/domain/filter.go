// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import "strings"

// Filter is a parsed SCIM equality filter: Attr is the canonical attribute name.
type Filter struct {
	Attr  string
	Value string
}

// filterAttrs maps the lower-cased attribute names a list filter may name to their canonical form.
var filterAttrs = map[string]string{"username": "userName", "externalid": "externalId", "displayname": "displayName"}

// ParseFilter reads the one filter shape the identity providers send to find a resource:
// `<attr> eq "<value>"`, attr one of userName, externalId and displayName in any case, the
// operator in any case, the value a quoted string with \" and \\ escapes. Anything else is a 400
// invalidFilter.
func ParseFilter(s string) (Filter, error) {
	attr, value, ok := parseEq(s)
	if !ok {
		return Filter{}, badRequest(ScimTypeInvalidFilter, `the filter must be <attribute> eq "<value>"`)
	}
	canonical, ok := filterAttrs[strings.ToLower(attr)]
	if !ok {
		return Filter{}, badRequest(ScimTypeInvalidFilter, "the filter may name userName, externalId or displayName only")
	}
	return Filter{Attr: canonical, Value: value}, nil
}

// parseEq splits `<attr> eq "<value>"` (surrounding blanks allowed, the operator in any case) into
// the attribute as written and the unquoted value.
func parseEq(s string) (attr, value string, ok bool) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && isAttrChar(s[i]) {
		i++
	}
	if i == 0 {
		return "", "", false
	}
	attr = s[:i]
	rest := s[i:]
	op := strings.TrimLeft(rest, " ")
	if len(op) == len(rest) || len(op) < 2 || !strings.EqualFold(op[:2], "eq") {
		return "", "", false
	}
	quoted := strings.TrimLeft(op[2:], " ")
	if len(quoted) == len(op)-2 || quoted == "" || quoted[0] != '"' {
		return "", "", false
	}
	var b strings.Builder
	for j := 1; j < len(quoted); j++ {
		switch c := quoted[j]; c {
		case '\\':
			if j+1 >= len(quoted) || (quoted[j+1] != '"' && quoted[j+1] != '\\') {
				return "", "", false
			}
			j++
			b.WriteByte(quoted[j])
		case '"':
			if strings.TrimSpace(quoted[j+1:]) != "" {
				return "", "", false
			}
			return attr, b.String(), true
		default:
			b.WriteByte(c)
		}
	}
	return "", "", false
}

func isAttrChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}
