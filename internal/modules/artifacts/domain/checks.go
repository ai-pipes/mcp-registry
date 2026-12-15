package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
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

// File checks one text file and its path.
func (c *ContentChecker) File(path, text string) {
	c.path(path)
	scanHidden(text, func(line int, rule string, s CheckSeverity, d string) { c.add(path, line, rule, s, d) })
	lower := asciiLower(text)
	lineAt := lineCounter(text)
	add := func(offset int, rule string, s CheckSeverity, d string) { c.add(path, lineAt(offset), rule, s, d) }
	scanSecrets(text, lower, add)
	scanCommands(text, lower, add)
	scanPhrases(text, lower, add)
	if isMarkdown(path) {
		scanComments(text, lower, add)
	}
}

// path checks a path alone (a binary file's content is not checked).
func (c *ContentChecker) path(path string) {
	scanHidden(path, func(_ int, rule string, s CheckSeverity, d string) {
		c.add(path, 0, rule, s, "the file name has "+d)
	})
}

// BinaryFile checks the path of a file whose content is not text.
func (c *ContentChecker) BinaryFile(path string) { c.path(path) }

// Frontmatter checks the decoded frontmatter of the entry file for hidden characters its text does
// not show: YAML writes any character as an escape ("\u202E"), and agents get the decoded value.
func (c *ContentChecker) Frontmatter(entryFile, text string, p Parsed) {
	for _, value := range frontmatterStrings(p) {
		scanHidden(value, func(_ int, rule string, s CheckSeverity, d string) {
			if !escapedOnly(value, text) {
				return // the file's own text has the character and File reported it
			}
			c.add(entryFile, 1, rule, s, "the decoded frontmatter has "+d)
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
