package domain

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// CheckMode says what the content checks do with a version that has a high finding.
type CheckMode string

// The modes of ARTIFACT_CONTENT_CHECKS: only report (the zero value counts as it), or refuse to
// create, publish, approve or restore such a version.
const (
	ChecksWarn  CheckMode = "warn"
	ChecksBlock CheckMode = "block"
)

// CheckSeverity ranks a finding. Only a high one can refuse a version.
type CheckSeverity string

// The severities. High is for what has no legitimate use in a skill, a warning for what a reviewer
// should look at.
const (
	SeverityHigh    CheckSeverity = "high"
	SeverityWarning CheckSeverity = "warning"
)

// The rules of the content checks. The ids are part of the REST contract.
const (
	RuleTagCharacters    = "tag-characters"
	RuleBidiControl      = "bidi-control"
	RuleZeroWidth        = "zero-width"
	RuleInvisible        = "invisible-character"
	RuleSecret           = "secret"
	RuleEncodedCommand   = "encoded-command"
	RuleDownloadToShell  = "download-to-shell"
	RuleOverridePhrase   = "override-phrase"
	RuleHiddenDirections = "comment-instructions"
)

// CheckFinding is one thing a content check found. Line counts from 1; 0 means the file's path.
// Description is safe to show: it names code points and token kinds, never the content itself.
type CheckFinding struct {
	Rule        string
	Severity    CheckSeverity
	Path        string
	Line        int
	Description string
}

// CheckReport is the outcome of the checks of one version. High and Warnings count every finding;
// Findings holds at most maxFindingsPerRule of each rule and severity, the high ones first, then
// by path and line.
type CheckReport struct {
	Findings       []CheckFinding
	High, Warnings int
}

const (
	maxFindingsPerRule = 20
	maxNamedFindings   = 10
)

// Truncated reports whether the report names fewer findings than it counted.
func (r CheckReport) Truncated() bool { return len(r.Findings) < r.High+r.Warnings }

// Refusal is the error of a version with high findings where the mode is block: it names the
// first of them. Nil in every other case: warnings never refuse.
func (r CheckReport) Refusal(mode CheckMode) error {
	if mode != ChecksBlock || r.High == 0 {
		return nil
	}
	named := make([]string, 0, maxNamedFindings)
	for _, f := range r.Findings {
		if f.Severity != SeverityHigh || len(named) == maxNamedFindings {
			break
		}
		where := VisibleText(f.Path)
		if f.Line > 0 {
			where = fmt.Sprintf("%s:%d", where, f.Line)
		}
		named = append(named, fmt.Sprintf("%s: %s (%s)", where, f.Description, f.Rule))
	}
	message := "refused by the content checks: " + strings.Join(named, "; ")
	if more := r.High - len(named); more > 0 {
		message += fmt.Sprintf("; and %d more", more)
	}
	return newError(CodeContentRefused, message)
}

// ContentChecker runs the content checks over the text files of one version, one file at a time,
// so that a caller need not hold them all. The checks are deterministic, read nothing else and
// take time linear in the text; the size of a version is bounded by the upload limits.
type ContentChecker struct {
	report CheckReport
	kept   map[string]int
}

// NewContentChecker starts the checks of a version.
func NewContentChecker() *ContentChecker { return &ContentChecker{kept: map[string]int{}} }

// File checks one text file and its path. It stops between two rules once ctx is done and returns
// its error; the report is then incomplete.
func (c *ContentChecker) File(ctx context.Context, path, text string) error {
	return c.file(ctx, path, text, func(report hiddenReport) { scanHidden(text, report) })
}

// BinaryFile checks a file whose content is not text, as File does: one NUL or one invalid byte is
// enough to count as binary, and a shell or an agent still reads the rest. Hidden characters are
// looked for only on the lines that are mostly text or spell something in tag characters: in
// compressed data single ones come up by chance.
func (c *ContentChecker) BinaryFile(ctx context.Context, path, content string) error {
	return c.file(ctx, path, content, func(report hiddenReport) {
		readable := func(line string) bool { return mostlyText(line) || hasTagRun(line) }
		scanHiddenLines(strings.Map(binaryRune, withoutNULs(content, "")), readable, report)
	})
}

// withoutNULs is valid UTF-8 with something in place of the NULs. They go first: one may stand
// inside a character.
func withoutNULs(content, instead string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(content, "\x00", instead), "\uFFFD")
}

// binaryRune prepares binary content for the search for hidden characters: control characters are
// ordinary data there, so they count as invalid bytes do; carriage returns are left out.
func binaryRune(r rune) rune {
	switch {
	case r == '\r':
		return -1
	case r < 0x20 && r != '\t' && r != '\n', r >= 0x7F && r < 0xA0:
		return utf8.RuneError
	}
	return r
}

// mostlyText reports whether fewer than one character in ten stands for binary data.
func mostlyText(line string) bool {
	return strings.Count(line, "\uFFFD")*10 < utf8.RuneCountInString(line)
}

// hasTagRun reports four tag characters in a row: 16 bytes that do not come up by chance.
func hasTagRun(line string) bool {
	run := 0
	for _, r := range line {
		if !isTag(r) {
			run = 0
		} else if run++; run == 4 {
			return true
		}
	}
	return false
}

func (c *ContentChecker) file(ctx context.Context, path, content string, hidden func(hiddenReport)) error {
	scanHidden(path, func(_ int, rule string, s CheckSeverity, d string) {
		c.add(path, 0, rule, s, "the file name has "+d)
	})
	if err := ctx.Err(); err != nil {
		return err
	}
	hidden(func(line int, rule string, s CheckSeverity, d string) { c.add(path, line, rule, s, d) })
	if !strings.Contains(content, "\x00") {
		return scanText(ctx, path, withoutNULs(content, ""), func(f CheckFinding) { c.add(f.Path, f.Line, f.Rule, f.Severity, f.Description) })
	}
	// A shell drops NULs, and ASCII in UTF-16 has one after every letter; elsewhere they end a word.
	// Both readings are checked, and what both find is reported once.
	seen := map[CheckFinding]struct{}{}
	err := scanText(ctx, path, withoutNULs(content, ""), func(f CheckFinding) {
		seen[f] = struct{}{}
		c.add(f.Path, f.Line, f.Rule, f.Severity, f.Description)
	})
	if err != nil {
		return err
	}
	return scanText(ctx, path, withoutNULs(content, " "), func(f CheckFinding) {
		if _, ok := seen[f]; !ok {
			c.add(f.Path, f.Line, f.Rule, f.Severity, f.Description)
		}
	})
}

// scanText runs the rules about what a text says.
func scanText(ctx context.Context, path, text string, report func(CheckFinding)) error {
	lower := asciiLower(text)
	lineAt := lineCounter(text)
	add := func(offset int, rule string, s CheckSeverity, d string) {
		report(CheckFinding{Rule: rule, Severity: s, Path: path, Line: lineAt(offset), Description: d})
	}
	rules := []func(){
		func() { scanSecrets(text, lower, add) },
		func() { scanCommands(lower, add) },
		func() { scanPhrases(lower, add) },
	}
	if isMarkdown(path) {
		rules = append(rules, func() { scanComments(lower, add) })
	}
	for _, rule := range rules {
		if err := ctx.Err(); err != nil {
			return err
		}
		rule()
	}
	return nil
}

// Frontmatter checks the decoded frontmatter of the entry file for hidden characters its text does
// not show: YAML writes any character as an escape ("\u202E"), and agents get the decoded value. A
// finding is left out only when the text has the very same one, which File reported: the same
// characters may be allowed, or a mere warning, elsewhere in the text.
func (c *ContentChecker) Frontmatter(entryFile, text string, p Parsed) {
	type finding struct {
		rule        string
		severity    CheckSeverity
		description string
	}
	var shown map[finding]struct{} // what File reported for the text
	for _, value := range frontmatterStrings(p) {
		scanHidden(value, func(_ int, rule string, s CheckSeverity, d string) {
			if shown == nil {
				shown = map[finding]struct{}{}
				scanHidden(text, func(_ int, rule string, s CheckSeverity, d string) { shown[finding{rule, s, d}] = struct{}{} })
			}
			if _, ok := shown[finding{rule, s, d}]; !ok {
				c.add(entryFile, 1, rule, s, "the decoded frontmatter has "+d)
			}
		})
	}
}

// Report is the outcome so far.
func (c *ContentChecker) Report() CheckReport {
	out := c.report
	out.Findings = slices.Clone(c.report.Findings)
	slices.SortStableFunc(out.Findings, func(a, b CheckFinding) int {
		return cmp.Or(
			cmp.Compare(severityRank(a.Severity), severityRank(b.Severity)),
			cmp.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Rule, b.Rule),
		)
	})
	return out
}

func severityRank(s CheckSeverity) int {
	if s == SeverityHigh {
		return 0
	}
	return 1
}

func (c *ContentChecker) add(path string, line int, rule string, s CheckSeverity, description string) {
	if s == SeverityHigh {
		c.report.High++
	} else {
		c.report.Warnings++
	}
	key := rule + "/" + string(s)
	if c.kept[key] >= maxFindingsPerRule {
		return
	}
	c.kept[key]++
	c.report.Findings = append(c.report.Findings, CheckFinding{Rule: rule, Severity: s, Path: path, Line: line, Description: description})
}

// frontmatterStrings is every string of the parsed frontmatter, keys included, at any depth, in a
// fixed order.
func frontmatterStrings(p Parsed) []string {
	out := []string{p.Name, p.Description}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			out = append(out, x)
		case []string:
			out = append(out, x...)
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				out = append(out, k)
				walk(x[k])
			}
		}
	}
	walk(p.Fields)
	return out
}

// lineCounter answers the line (from 1) of an offset. Offsets that grow are counted on from the
// last one, so a scan that reports in order costs one pass however much it finds.
func lineCounter(text string) func(offset int) int {
	last, line := 0, 1
	return func(offset int) int {
		if offset < last {
			last, line = 0, 1
		}
		line += strings.Count(text[last:offset], "\n")
		last = offset
		return line
	}
}

// asciiLower lowers A-Z only, so offsets in it are offsets in the text.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func isMarkdown(path string) bool {
	p := asciiLower(path)
	return strings.HasSuffix(p, ".md") || strings.HasSuffix(p, ".markdown") || strings.HasSuffix(p, ".mdx")
}
