// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package domain holds the Code Mode module's pure rules. It uses only the standard library.
package domain

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// ErrNotJSON is returned for input that is not valid JSON or cannot be canonicalised: a syntax
// error, a duplicate object key, a lone surrogate escape, a number outside float64, invalid UTF-8
// or nesting deeper than maxDepth.
var ErrNotJSON = errors.New("codemode: not JSON")

// maxDepth bounds the nesting of arrays and objects so hostile input cannot exhaust the stack.
const maxDepth = 512

// maxQuotedKey bounds the bytes of a duplicate key quoted in an error, so a hostile document cannot
// make the error as large as itself.
const maxQuotedKey = 64

// Canonical returns raw in the JSON Canonicalization Scheme (RFC 8785): no insignificant
// whitespace, object members sorted by the UTF-16 code units of their names, strings with the
// minimal escaping and numbers in the ECMAScript Number::toString form. Equal JSON values give
// equal bytes whatever their member order, spacing or number spelling.
func Canonical(raw []byte) ([]byte, error) {
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("%w: invalid UTF-8", ErrNotJSON)
	}
	p := &parser{src: raw}
	p.skipSpace()
	if err := p.value(0); err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.pos != len(p.src) {
		return nil, p.fail("trailing data")
	}
	return p.out, nil
}

type parser struct {
	src []byte
	pos int
	out []byte
}

func (p *parser) fail(msg string) error {
	return fmt.Errorf("%w: %s at offset %d", ErrNotJSON, msg, p.pos)
}

func (p *parser) skipSpace() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *parser) value(depth int) error {
	if p.pos >= len(p.src) {
		return p.fail("unexpected end")
	}
	switch c := p.src[p.pos]; {
	case c == '{':
		return p.object(depth + 1)
	case c == '[':
		return p.array(depth + 1)
	case c == '"':
		s, err := p.str()
		if err != nil {
			return err
		}
		p.out = appendString(p.out, s)
		return nil
	case c == '-' || (c >= '0' && c <= '9'):
		return p.number()
	default:
		return p.literal()
	}
}

func (p *parser) literal() error {
	for _, l := range []string{"true", "false", "null"} {
		if strings.HasPrefix(string(p.src[p.pos:min(len(p.src), p.pos+len(l))]), l) {
			p.pos += len(l)
			p.out = append(p.out, l...)
			return nil
		}
	}
	return p.fail("unexpected character")
}

func (p *parser) array(depth int) error {
	if depth > maxDepth {
		return p.fail("nesting too deep")
	}
	p.pos++ // [
	p.out = append(p.out, '[')
	p.skipSpace()
	if p.pos < len(p.src) && p.src[p.pos] == ']' {
		p.pos++
		p.out = append(p.out, ']')
		return nil
	}
	for {
		p.skipSpace()
		if err := p.value(depth); err != nil {
			return err
		}
		p.skipSpace()
		if p.pos >= len(p.src) {
			return p.fail("unterminated array")
		}
		switch p.src[p.pos] {
		case ',':
			p.pos++
			p.out = append(p.out, ',')
		case ']':
			p.pos++
			p.out = append(p.out, ']')
			return nil
		default:
			return p.fail("expected , or ]")
		}
	}
}

type member struct {
	name  string
	units []uint16
	value []byte
}

func (p *parser) object(depth int) error {
	if depth > maxDepth {
		return p.fail("nesting too deep")
	}
	p.pos++ // {
	var members []member
	seen := map[string]bool{}
	p.skipSpace()
	if p.pos < len(p.src) && p.src[p.pos] == '}' {
		p.pos++
		p.out = append(p.out, '{', '}')
		return nil
	}
	for {
		p.skipSpace()
		if p.pos >= len(p.src) || p.src[p.pos] != '"' {
			return p.fail("expected a member name")
		}
		name, err := p.str()
		if err != nil {
			return err
		}
		if seen[name] {
			return p.fail("duplicate key " + strconv.Quote(clip(name, maxQuotedKey)))
		}
		seen[name] = true
		p.skipSpace()
		if p.pos >= len(p.src) || p.src[p.pos] != ':' {
			return p.fail("expected :")
		}
		p.pos++
		p.skipSpace()
		outer := p.out
		p.out = nil
		if err := p.value(depth); err != nil {
			return err
		}
		members = append(members, member{name: name, units: utf16.Encode([]rune(name)), value: p.out})
		p.out = outer
		p.skipSpace()
		if p.pos >= len(p.src) {
			return p.fail("unterminated object")
		}
		c := p.src[p.pos]
		p.pos++
		if c == '}' {
			break
		}
		if c != ',' {
			p.pos--
			return p.fail("expected , or }")
		}
	}
	sort.Slice(members, func(i, j int) bool { return lessUnits(members[i].units, members[j].units) })
	p.out = append(p.out, '{')
	for i, m := range members {
		if i > 0 {
			p.out = append(p.out, ',')
		}
		p.out = appendString(p.out, m.name)
		p.out = append(p.out, ':')
		p.out = append(p.out, m.value...)
	}
	p.out = append(p.out, '}')
	return nil
}

// clip returns the longest prefix of s of at most n bytes that ends on a rune boundary.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func lessUnits(a, b []uint16) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// str reads a string literal at p.pos and returns its decoded value.
func (p *parser) str() (string, error) {
	p.pos++ // opening quote
	var sb strings.Builder
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		switch {
		case c == '"':
			p.pos++
			return sb.String(), nil
		case c < 0x20:
			return "", p.fail("control character in string")
		case c != '\\':
			r, n := utf8.DecodeRune(p.src[p.pos:])
			sb.WriteRune(r)
			p.pos += n
		default:
			r, err := p.escape()
			if err != nil {
				return "", err
			}
			sb.WriteRune(r)
		}
	}
	return "", p.fail("unterminated string")
}

// escape reads the escape sequence at p.pos (a backslash) and returns its rune.
func (p *parser) escape() (rune, error) {
	p.pos++
	if p.pos >= len(p.src) {
		return 0, p.fail("unterminated escape")
	}
	c := p.src[p.pos]
	p.pos++
	switch c {
	case '"', '\\', '/':
		return rune(c), nil
	case 'b':
		return '\b', nil
	case 'f':
		return '\f', nil
	case 'n':
		return '\n', nil
	case 'r':
		return '\r', nil
	case 't':
		return '\t', nil
	case 'u':
		u, ok := p.hex4()
		if !ok {
			return 0, p.fail("bad \\u escape")
		}
		switch {
		case utf16.IsSurrogate(u) && u >= 0xDC00:
			return 0, p.fail("lone low surrogate")
		case utf16.IsSurrogate(u):
			if p.pos+1 >= len(p.src) || p.src[p.pos] != '\\' || p.src[p.pos+1] != 'u' {
				return 0, p.fail("lone high surrogate")
			}
			p.pos += 2
			lo, ok := p.hex4()
			if !ok {
				return 0, p.fail("bad \\u escape")
			}
			r := utf16.DecodeRune(u, lo)
			if r == utf8.RuneError {
				return 0, p.fail("lone high surrogate")
			}
			return r, nil
		}
		return u, nil
	}
	p.pos--
	return 0, p.fail("bad escape")
}

func (p *parser) hex4() (rune, bool) {
	if p.pos+4 > len(p.src) {
		return 0, false
	}
	// ParseUint with base 16 takes neither a sign nor underscores (those need base 0).
	v, err := strconv.ParseUint(string(p.src[p.pos:p.pos+4]), 16, 16)
	if err != nil {
		return 0, false
	}
	p.pos += 4
	return rune(uint16(v)), true
}

func (p *parser) number() error {
	start := p.pos
	if p.src[p.pos] == '-' {
		p.pos++
	}
	if p.pos >= len(p.src) {
		return p.fail("bad number")
	}
	switch {
	case p.src[p.pos] == '0':
		p.pos++
	case p.src[p.pos] >= '1' && p.src[p.pos] <= '9':
		p.digits()
	default:
		return p.fail("bad number")
	}
	if p.pos < len(p.src) && p.src[p.pos] == '.' {
		p.pos++
		if !p.digits() {
			return p.fail("bad number")
		}
	}
	if p.pos < len(p.src) && (p.src[p.pos] == 'e' || p.src[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.src) && (p.src[p.pos] == '+' || p.src[p.pos] == '-') {
			p.pos++
		}
		if !p.digits() {
			return p.fail("bad number")
		}
	}
	f, err := strconv.ParseFloat(string(p.src[start:p.pos]), 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return p.fail("number out of range")
	}
	p.out = append(p.out, formatNumber(f)...)
	return nil
}

func (p *parser) digits() bool {
	n := 0
	for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
		p.pos++
		n++
	}
	return n > 0
}

// formatNumber is the ECMAScript Number::toString of a finite float64 (RFC 8785 section 3.2.2.3).
func formatNumber(f float64) string {
	if f == 0 {
		return "0" // also -0
	}
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	// 'e' with the shortest digits gives d[.ddd]e±XX: the digits and the decimal exponent.
	e := strconv.FormatFloat(f, 'e', -1, 64)
	mant, expStr, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expStr)
	digits := strings.Replace(mant, ".", "", 1)
	k, n := len(digits), exp+1
	switch {
	case k <= n && n <= 21:
		return sign + digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return sign + digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return sign + "0." + strings.Repeat("0", -n) + digits
	}
	x := n - 1
	es := "+"
	if x < 0 {
		es, x = "-", -x
	}
	if k == 1 {
		return sign + digits + "e" + es + strconv.Itoa(x)
	}
	return sign + digits[:1] + "." + digits[1:] + "e" + es + strconv.Itoa(x)
}

const hexDigits = "0123456789abcdef"

func appendString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			dst = append(dst, '\\', '"')
		case c == '\\':
			dst = append(dst, '\\', '\\')
		case c == '\b':
			dst = append(dst, '\\', 'b')
		case c == '\f':
			dst = append(dst, '\\', 'f')
		case c == '\n':
			dst = append(dst, '\\', 'n')
		case c == '\r':
			dst = append(dst, '\\', 'r')
		case c == '\t':
			dst = append(dst, '\\', 't')
		case c < 0x20:
			dst = append(dst, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&15])
		default:
			dst = append(dst, c)
		}
	}
	return append(dst, '"')
}
