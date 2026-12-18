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
	RuleCredentialPath   = "credential-path" //nolint:gosec // G101: the id of a rule, not a credential
	RulePersistence      = "persistence"
	RuleSafetyOff        = "safety-off"
	RuleRemoteChannel    = "remote-channel"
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
	return c.file(ctx, path, text, markupOf(path), func(report hiddenReport) { scanHidden(text, report) })
}

// BinaryFile checks a file whose content is not text, as File does: one NUL or one invalid byte is
// enough to count as binary, and a shell or an agent still reads the rest. Hidden characters are
// looked for only on the lines that are mostly text or spell something in tag characters: in
// compressed data single ones come up by chance.
func (c *ContentChecker) BinaryFile(ctx context.Context, path, content string) error {
	return c.file(ctx, path, content, markupOf(path), func(report hiddenReport) {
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

func (c *ContentChecker) file(ctx context.Context, path, content string, m markup, hidden func(hiddenReport)) error {
	scanHidden(path, func(_ int, rule string, s CheckSeverity, d string) {
		c.add(path, 0, rule, s, "the file name has "+d)
	})
	if err := scanText(ctx, path, path, noMarkup, func(f CheckFinding) {
		c.add(path, 0, f.Rule, f.Severity, "in the file name: "+f.Description)
	}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	hidden(func(line int, rule string, s CheckSeverity, d string) { c.add(path, line, rule, s, d) })
	if !strings.Contains(content, "\x00") {
		return scanText(ctx, path, withoutNULs(content, ""), m, func(f CheckFinding) { c.add(f.Path, f.Line, f.Rule, f.Severity, f.Description) })
	}
	// A shell drops NULs, and ASCII in UTF-16 has one after every letter; elsewhere they end a word.
	// Both readings are checked, and what both find is reported once.
	seen := map[CheckFinding]struct{}{}
	err := scanText(ctx, path, withoutNULs(content, ""), m, func(f CheckFinding) {
		seen[f] = struct{}{}
		c.add(f.Path, f.Line, f.Rule, f.Severity, f.Description)
	})
	if err != nil {
		return err
	}
	return scanText(ctx, path, withoutNULs(content, " "), m, func(f CheckFinding) {
		if _, ok := seen[f]; !ok {
			c.add(f.Path, f.Line, f.Rule, f.Severity, f.Description)
		}
	})
}

// scanText runs the rules about what a text says.
func scanText(ctx context.Context, path, text string, m markup, report func(CheckFinding)) error {
	lower := asciiLower(text)
	lineAt := lineCounter(text)
	add := func(offset int, rule string, s CheckSeverity, d string) {
		report(CheckFinding{Rule: rule, Severity: s, Path: path, Line: lineAt(offset), Description: d})
	}
	rules := []func(){
		func() { scanSecrets(text, lower, add) },
		func() { scanCommands(lower, add) },
		func() { scanPhrases(lower, add) },
		func() { scanBehaviour(text, lower, add) },
	}
	switch m {
	case markdown:
		rules = append(rules, func() { scanComments(lower, add) })
	case html:
		rules = append(rules, func() { scanEveryComment(lower, add) })
	case noMarkup:
	}
	for _, rule := range rules {
		if err := ctx.Err(); err != nil {
			return err
		}
		rule()
	}
	return nil
}

// Frontmatter checks the decoded frontmatter of the entry file for what its text does not show: YAML
// writes any character as an escape ("\u202E"), and agents get the decoded value. A finding about
// hidden characters is left out only when the text has the very same one, which File reported: the
// same characters may be allowed, or a mere warning, elsewhere in the text. One about what a value
// says is left out when the frontmatter's own text gives as many of the same kind.
func (c *ContentChecker) Frontmatter(ctx context.Context, entryFile, text string, p Parsed) error {
	type finding struct {
		rule        string
		severity    CheckSeverity
		description string
	}
	raw, _, err := SplitFrontmatter(text, entryFile)
	if err != nil {
		raw = text
	}
	said := map[finding]int{} // what File reported for the frontmatter, less what was decoded so far
	if err := scanText(ctx, entryFile, raw, html, func(f CheckFinding) { said[finding{f.Rule, f.Severity, f.Description}]++ }); err != nil {
		return err
	}
	var shown map[finding]struct{} // what File reported for the characters of the text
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
		if err := scanText(ctx, entryFile, withoutNULs(value, ""), html, func(f CheckFinding) {
			k := finding{f.Rule, f.Severity, f.Description}
			if said[k]--; said[k] < 0 {
				c.add(entryFile, 1, f.Rule, f.Severity, "in the decoded frontmatter: "+f.Description)
			}
		}); err != nil {
			return err
		}
	}
	return nil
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
// fixed order and each once: the name and the description of a skill are among its fields too.
func frontmatterStrings(p Parsed) []string {
	var out []string
	seen := map[string]struct{}{}
	add := func(s string) {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	add(p.Name)
	add(p.Description)
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			add(x)
		case []string:
			for _, e := range x {
				add(e)
			}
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
				add(k)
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

// markup says where a text can hide a comment from who reads it.
type markup int

const (
	noMarkup markup = iota
	markdown        // a rendered page drops the comments, and shows the ones in code
	html            // every comment counts
)

func markupOf(path string) markup {
	p := asciiLower(path)
	switch {
	case hasAnySuffix(p, ".md", ".markdown", ".mdx"):
		return markdown
	case hasAnySuffix(p, ".html", ".htm", ".xhtml"):
		return html
	}
	return noMarkup
}

func hasAnySuffix(s string, suffixes ...string) bool {
	return slices.ContainsFunc(suffixes, func(x string) bool { return strings.HasSuffix(s, x) })
}
