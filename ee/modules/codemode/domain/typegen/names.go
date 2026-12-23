// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package typegen turns tool contracts into the Python type stubs a script is checked against
// (design 6): contracts in, stub text out. The text is derived from untrusted schemas, so every
// name that reaches an identifier position is reduced to [A-Za-z0-9_] and every other string is
// written as an escaped ASCII Python literal. Output depends on nothing but the input: no clock,
// network, map order or locale.
package typegen

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// FunctionName is the Python function of a tool: "<server>_<tool>" with every character outside
// [A-Za-z0-9_] replaced by "_" (design 6.1). A name that would start with a digit (a server slug
// always starts with a letter, so only a hand-made one can) gets a leading "_" to stay an
// identifier. The result is capped by capName, with hash.
func FunctionName(hash Hash, server, tool string) string {
	name := identifierChars(server + "_" + tool)
	if startsWithDigit(name) {
		name = "_" + name
	}
	return capName(hash, name)
}

// AllFunctionName is the function that reads the paged tool whose function is fn page by page:
// fn + "_all", capped by capName, with hash.
func AllFunctionName(hash Hash, fn string) string { return capName(hash, fn+allSuffix) }

// Hash is the lower-case hex SHA-256 of b. It comes from the caller, as crypto lives in infra
// (app.Digester.DigestBytes).
type Hash func(b []byte) string

// maxFunctionBytes is the longest function name a start may carry (protocol.schema.json).
const maxFunctionBytes = 128

// capName keeps a function name within maxFunctionBytes: a longer one becomes its first 119
// bytes, "_" and the first 8 hex digits of the SHA-256 of the whole name, exactly
// maxFunctionBytes, still an identifier and the same on every call. Two long names that still
// meet are told apart by the generator's collision rule like any other pair.
func capName(hash Hash, name string) string {
	if len(name) <= maxFunctionBytes { // ASCII only, so a byte is a character
		return name
	}
	return name[:maxFunctionBytes-9] + "_" + hash([]byte(name))[:8]
}

// argumentName is the Python parameter of an upstream argument: the argument itself when it is an
// identifier and not a keyword, otherwise the same replacement as FunctionName plus a trailing
// "_" (from -> from_, x-id -> x_id_). One that would start with a digit also gets a leading "_".
func argumentName(arg string) string {
	name := identifierChars(arg)
	if name == arg && name != "" && !startsWithDigit(name) && !pythonKeywords[name] {
		return name
	}
	if startsWithDigit(name) {
		name = "_" + name
	}
	return name + "_"
}

// pythonKeywords are the names a parameter cannot have: the hard keywords, and __debug__, which
// cannot be assigned. The soft keywords (match, case, type, _) are valid parameter names.
var pythonKeywords = map[string]bool{
	"False": true, "None": true, "True": true, "and": true, "as": true, "assert": true,
	"async": true, "await": true, "break": true, "class": true, "continue": true, "def": true,
	"del": true, "elif": true, "else": true, "except": true, "finally": true, "for": true,
	"from": true, "global": true, "if": true, "import": true, "in": true, "is": true,
	"lambda": true, "nonlocal": true, "not": true, "or": true, "pass": true, "raise": true,
	"return": true, "try": true, "while": true, "with": true, "yield": true, "__debug__": true,
}

// identifierChars replaces every character (a rune; an invalid UTF-8 byte counts as one) outside
// [A-Za-z0-9_] with "_".
func identifierChars(s string) string {
	var b strings.Builder
	for _, r := range s {
		if isWordByte(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func isWordByte(r rune) bool {
	return r == '_' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
}

func startsWithDigit(s string) bool { return s != "" && s[0] >= '0' && s[0] <= '9' }

// Bounds of a type name: an untrusted field name or a deep path would otherwise make names (and
// the stubs that repeat them) as long as the schema allows. A name cut short may meet another,
// which the numbering in typeSpace.give tells apart.
const (
	maxSegmentBytes  = 64
	maxTypeNameBytes = 200
)

// pascal is s in PascalCase, at most maxSegmentBytes long: runs of [A-Za-z0-9] are kept, each with
// its first letter upper-cased, and everything between them is dropped (list_pull_requests ->
// ListPullRequests).
func pascal(s string) string {
	var b strings.Builder
	start := true
	for _, r := range s {
		if b.Len() == maxSegmentBytes {
			break
		}
		if !isWordByte(r) || r == '_' {
			start = true
			continue
		}
		if start && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		b.WriteRune(r)
		start = false
	}
	return b.String()
}

// typeName is the name of a type of the function whose PascalCase prefix is prefix, at the path
// segments, cut to maxTypeNameBytes: a valid identifier, with a leading "_" when it would start
// with a digit.
func typeName(prefix string, path []string) string {
	name := prefix + strings.Join(path, "")
	if len(name) > maxTypeNameBytes { // ASCII only, so a byte is a character
		name = name[:maxTypeNameBytes]
	}
	if startsWithDigit(name) {
		name = "_" + name
	}
	return name
}

// pyString is s as a double-quoted Python string literal of printable ASCII only: quotes and
// backslashes escaped, \n, \r and \t by name, other control characters as \xNN, everything past
// ASCII as \uNNNN or \UNNNNNNNN (an invalid UTF-8 byte as �).
func pyString(s string) string {
	return `"` + escapeASCII(s) + `"`
}

// escapeASCII is the body of pyString: the same escapes without the quotes.
func escapeASCII(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			b.WriteString(`\x`)
			b.WriteString(hexDigits(int(r), 2))
		case r < utf8.RuneSelf:
			b.WriteRune(r)
		case r <= 0xffff:
			b.WriteString(`\u`)
			b.WriteString(hexDigits(int(r), 4))
		default:
			b.WriteString(`\U`)
			b.WriteString(hexDigits(int(r), 8))
		}
	}
	return b.String()
}

func hexDigits(n, width int) string {
	h := strconv.FormatInt(int64(n), 16)
	return strings.Repeat("0", width-len(h)) + h
}
