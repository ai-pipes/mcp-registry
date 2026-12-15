package domain

import "context"

// NamedText is a text that is not a file of a version: Name says what it is, in a finding's Path.
type NamedText struct{ Name, Text string }

// CheckTexts runs the content checks over texts another module shows to agents (the tools of the
// upstream servers). Findings carry the name of the text and no line.
func CheckTexts(ctx context.Context, texts []NamedText) (CheckReport, error) {
	c := NewContentChecker()
	for _, t := range texts {
		if err := c.File(ctx, t.Name, t.Text); err != nil {
			return CheckReport{}, err
		}
	}
	report := c.Report()
	for i := range report.Findings {
		report.Findings[i].Line = 0
	}
	return report, nil
}
