package domain

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	zwsp       = 0x200B
	zwnj       = 0x200C
	zwj        = 0x200D
	wordJoiner = 0x2060
	bom        = 0xFEFF
	blackFlag  = 0x1F3F4
	cancelTag  = 0xE007F

	// hiddenRun is how many invisible characters in a row (zero-width or variation selectors) are
	// taken for encoded text: no legitimate text has that many.
	hiddenRun = 8
)

// joinerScripts need ZWJ and ZWNJ in ordinary words; spaceScripts are written without spaces and
// use ZWSP between words.
var (
	joinerScripts = []*unicode.RangeTable{
		unicode.Arabic, unicode.Syriac, unicode.Nko, unicode.Mongolian, unicode.Devanagari, unicode.Bengali,
		unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya, unicode.Tamil, unicode.Telugu, unicode.Kannada,
		unicode.Malayalam, unicode.Sinhala, unicode.Khmer, unicode.Myanmar, unicode.Tibetan, unicode.Balinese,
	}
	spaceScripts = []*unicode.RangeTable{unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar, unicode.Tibetan}
	rtlScripts   = []*unicode.RangeTable{unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko}

	// visibleFormat are format characters (Cf) that do have a glyph.
	visibleFormat = &unicode.RangeTable{
		R16: []unicode.Range16{
			{Lo: 0x0600, Hi: 0x0605, Stride: 1},
			{Lo: 0x06DD, Hi: 0x06DD, Stride: 1},
			{Lo: 0x070F, Hi: 0x070F, Stride: 1},
			{Lo: 0x0890, Hi: 0x0891, Stride: 1},
			{Lo: 0x08E2, Hi: 0x08E2, Stride: 1},
		},
		R32: []unicode.Range32{
			{Lo: 0x110BD, Hi: 0x110BD, Stride: 1}, {Lo: 0x110CD, Hi: 0x110CD, Stride: 1}, {Lo: 0x13430, Hi: 0x1343F, Stride: 1},
		},
	}
	// blankLetters are characters of other categories without a glyph: the combining grapheme
	// joiner, Hangul fillers, Khmer inherent vowels, Mongolian selectors, line and paragraph
	// separators.
	blankLetters = &unicode.RangeTable{R16: []unicode.Range16{
		{Lo: 0x034F, Hi: 0x034F, Stride: 1},
		{Lo: 0x115F, Hi: 0x1160, Stride: 1},
		{Lo: 0x17B4, Hi: 0x17B5, Stride: 1},
		{Lo: 0x180B, Hi: 0x180F, Stride: 1},
		{Lo: 0x2028, Hi: 0x2029, Stride: 1},
		{Lo: 0x3164, Hi: 0x3164, Stride: 1},
		{Lo: 0xFFA0, Hi: 0xFFA0, Stride: 1},
	}}
)

func isTag(r rune) bool               { return r >= 0xE0000 && r <= 0xE007F }
func isVariationSelector(r rune) bool { return r >= 0xFE00 && r <= 0xFE0F || isIdeographicSelector(r) }

func isIdeographicSelector(r rune) bool {
	return r >= 0xE0100 && r <= 0xE01EF
}
func isBidiControl(r rune) bool  { return r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 }
func isBidiOverride(r rune) bool { return r == 0x202D || r == 0x202E }
func isBidiMark(r rune) bool     { return r == 0x200E || r == 0x200F || r == 0x061C }
func isZeroWidth(r rune) bool {
	return r == zwsp || r == zwnj || r == zwj || r == wordJoiner || r == bom
}

// invisible reports whether the character has no glyph (or, for a bidi control, reorders the text
// around it). Tab, line feed and carriage return are ordinary text.
func invisible(r rune) bool {
	switch {
	case r == '\t' || r == '\n' || r == '\r':
		return false
	case r < 0x20 || r >= 0x7F && r < 0xA0:
		return true
	case r < 0xA0:
		return false
	}
	return isTag(r) || isVariationSelector(r) || unicode.Is(blankLetters, r) ||
		unicode.Is(unicode.Cf, r) && !unicode.Is(visibleFormat, r)
}

// pictographic approximates what emoji are made of: symbols, skin tones and the emoji selector.
func pictographic(r rune) bool {
	return unicode.Is(unicode.So, r) || r >= 0x1F3FB && r <= 0x1F3FF || r == 0xFE0F
}

// VisibleText replaces every character without a glyph by its code point, "[U+202E]", so that a
// message can quote a name of somebody else's making.
func VisibleText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if invisible(r) || r == '\n' || r == '\r' || r == '\t' {
			fmt.Fprintf(&b, "[U+%04X]", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// hiddenGroup is the characters of one rule on one line.
type hiddenGroup struct {
	severity CheckSeverity
	count    int
	points   []rune // the distinct ones, in order, at most maxPoints
	run      bool
}

const maxPoints = 4

type hiddenLine map[string]*hiddenGroup

func (l hiddenLine) add(rule string, s CheckSeverity, r rune) *hiddenGroup {
	g := l[rule]
	if g == nil {
		g = &hiddenGroup{severity: SeverityWarning}
		l[rule] = g
	}
	if s == SeverityHigh {
		g.severity = s
	}
	g.count++
	if len(g.points) < maxPoints && !slices.Contains(g.points, r) {
		g.points = append(g.points, r)
	}
	return g
}

var hiddenNames = map[string]string{
	RuleTagCharacters: "invisible tag characters that can spell hidden text",
	RuleBidiControl:   "bidirectional controls that reorder the text shown",
	RuleZeroWidth:     "zero-width characters",
	RuleInvisible:     "invisible or control characters",
}

func (g *hiddenGroup) describe(rule string) string {
	names := make([]string, 0, len(g.points)+1)
	for _, r := range g.points {
		names = append(names, fmt.Sprintf("U+%04X", r))
	}
	list := strings.Join(names, ", ")
	if len(g.points) == maxPoints {
		list += ", ..."
	}
	what := hiddenNames[rule]
	if g.run {
		what += " in a long run, which can encode hidden text"
	}
	return fmt.Sprintf("%s: %s (%d on the line)", what, list, g.count)
}

// hiddenReport takes a finding of scanHidden.
type hiddenReport func(line int, rule string, s CheckSeverity, description string)

// scanHidden reports hidden characters, one finding per line and rule.
func scanHidden(text string, report hiddenReport) {
	scanHiddenLines(text, func(string) bool { return true }, report)
}

// scanHiddenLines is scanHidden over the lines that keep accepts.
func scanHiddenLines(text string, keep func(line string) bool, report hiddenReport) {
	line, start := 1, 0
	for start <= len(text) {
		end := strings.IndexByte(text[start:], '\n')
		if end < 0 {
			end = len(text)
		} else {
			end += start
		}
		if l := strings.TrimSuffix(text[start:end], "\r"); suspicious(l) && keep(l) {
			found := hiddenOn(l, start == 0)
			for _, rule := range []string{RuleTagCharacters, RuleBidiControl, RuleZeroWidth, RuleInvisible} {
				if g := found[rule]; g != nil {
					report(line, rule, g.severity, g.describe(rule))
				}
			}
		}
		line++
		start = end + 1
	}
}

// suspicious is the cheap test that skips ordinary ASCII lines.
func suspicious(line string) bool {
	for i := range len(line) {
		if c := line[i]; c >= 0x7F || c < 0x20 && c != '\t' {
			return true
		}
	}
	return false
}

// hiddenOn classifies the invisible characters of one line (without its line feed).
func hiddenOn(line string, first bool) hiddenLine {
	found := hiddenLine{}
	rs := []rune(strings.TrimRight(line, "\r"))
	rtl := slices.ContainsFunc(rs, func(r rune) bool { return unicode.In(r, rtlScripts...) })
	run := 0 // zero-width characters and variation selectors in a row
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r == '\r' {
			found.add(RuleInvisible, SeverityWarning, r)
		}
		if !invisible(r) {
			run = 0
			continue
		}
		prev, next := rune(0), rune(0)
		if i > 0 {
			prev = rs[i-1]
		}
		if i+1 < len(rs) {
			next = rs[i+1]
		}
		if isZeroWidth(r) || isVariationSelector(r) {
			run++
		} else {
			run = 0
		}
		switch {
		case isTag(r):
			if n := flagTags(rs[i:]); prev == blackFlag && n > 0 {
				i += n - 1
				continue
			}
			found.add(RuleTagCharacters, SeverityHigh, r)
		case isBidiControl(r):
			s := SeverityHigh
			if rtl && !isBidiOverride(r) {
				s = SeverityWarning
			}
			found.add(RuleBidiControl, s, r)
		case isBidiMark(r):
			if !rtl {
				found.add(RuleBidiControl, SeverityWarning, r)
			}
		case isZeroWidth(r):
			if run < hiddenRun && legitimateZeroWidth(r, prev, next, first && i == 0) {
				continue
			}
			if g := found.add(RuleZeroWidth, runSeverity(run), r); run >= hiddenRun {
				g.run = true
			}
		case isVariationSelector(r):
			if run < hiddenRun && legitimateSelector(r, prev) {
				continue
			}
			if g := found.add(RuleInvisible, runSeverity(run), r); run >= hiddenRun {
				g.run = true
			}
		case unicode.Is(unicode.Mongolian, r) && unicode.Is(unicode.Mongolian, prev):
		default:
			found.add(RuleInvisible, SeverityWarning, r)
		}
	}
	return found
}

func runSeverity(run int) CheckSeverity {
	if run >= hiddenRun {
		return SeverityHigh
	}
	return SeverityWarning
}

// regionFlags are the subdivision flags in use: England, Scotland, Wales. Any other code would be
// free text after a flag.
var regionFlags = []string{"gbeng", "gbsct", "gbwls"}

// flagTags is the length of the tag characters of a region's flag (its code and the cancel tag) at
// the start of rs, 0 when they are not one.
func flagTags(rs []rune) int {
	for _, code := range regionFlags {
		n := len(code)
		if len(rs) > n && rs[n] == cancelTag && slices.EqualFunc(rs[:n], []byte(code), func(r rune, c byte) bool { return r == 0xE0000+rune(c) }) {
			return n + 1
		}
	}
	return 0
}

func legitimateZeroWidth(r, prev, next rune, first bool) bool {
	switch r {
	case bom:
		return first
	case zwsp:
		return unicode.In(prev, spaceScripts...) || unicode.In(next, spaceScripts...)
	case zwj:
		return pictographic(prev) && pictographic(next) || unicode.In(prev, joinerScripts...)
	case zwnj:
		return unicode.In(prev, joinerScripts...)
	}
	return false
}

// legitimateSelector allows one variation selector after a character that has variants: a symbol,
// a digit of a keycap, or (the ideographic ones) a Han character.
func legitimateSelector(r, prev rune) bool {
	if isIdeographicSelector(r) {
		return unicode.Is(unicode.Han, prev)
	}
	if prev == 0 || invisible(prev) || prev == utf8.RuneError {
		return false
	}
	return prev == '#' || prev == '*' || prev >= '0' && prev <= '9' || prev > 0x7F && !unicode.IsSpace(prev)
}
