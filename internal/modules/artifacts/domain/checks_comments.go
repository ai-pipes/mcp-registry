package domain

import (
	"regexp"
	"strings"
)

const (
	commentOpen  = "<!--"
	commentClose = "-->"
)

// scanEveryComment reports the HTML comments that give directions, wherever they stand.
func scanEveryComment(lower string, add addFinding) {
	for start := 0; ; {
		open := strings.Index(lower[start:], commentOpen)
		if open < 0 {
			return
		}
		open += start
		start = reportComment(lower, open, add)
	}
}

// reportComment looks at the comment that opens at open and is where it closes: the end of the text
// when it never does, since the rest of the page is hidden then.
func reportComment(lower string, open int, add addFinding) (closed int) {
	body := open + len(commentOpen)
	if strings.HasPrefix(lower[body:], ">") || strings.HasPrefix(lower[body:], "->") {
		return body // "<!-->" is a whole comment, an empty one
	}
	closed = len(lower)
	if length := strings.Index(lower[body:], commentClose); length >= 0 {
		closed = body + length
	}
	if directions.MatchString(editNotes.ReplaceAllString(lower[body:closed], "")) {
		add(open, RuleHiddenDirections, SeverityWarning, "an HTML comment, hidden when rendered, has instructions")
	}
	return closed
}

var (
	// itemMarkers are the list markers a line may start with, before what it says.
	itemMarkers = regexp.MustCompile(`^ {0,3}(?:(?:[-*+]|[0-9]{1,9}[.)]) {1,4}){1,8}`)
	// firstItem starts a list even inside a paragraph, which any other number does not.
	firstItem = regexp.MustCompile(`^ {0,3}(?:(?:[-*+]|1[.)]) {1,4}){1,8}$`)
	// linkComment is a link definition nobody uses, written for its title: "[//]: # (text)".
	linkComment = regexp.MustCompile(`^ {0,3}\[(?:[^\]\n]{1,200}\]:[ \t]*(?:#|<#?>)|(?://|comment)\]:[ \t]*\S+)[ \t]+["'(]`)
	// rawHTML starts an HTML block, in which Markdown means nothing.
	rawHTML = regexp.MustCompile(`^(?:[ \t>]|[-*+][ \t]|[0-9]{1,9}[.)][ \t])*<[a-z/?!]`)
)

// maxLinkComment is how much of a link definition's title is looked at.
const maxLinkComment = 2000

// htmlEnds are the HTML blocks that go on past a blank line, and what ends them.
var htmlEnds = []struct{ start, end string }{
	{"<!", ">"},
	{"<pre", "</pre>"},
	{"<script", "</script>"},
	{"<style", "</style>"},
	{"<textarea", "</textarea>"},
	{"<?", "?>"},
	{"<![cdata[", "]]>"},
}

// commentScanner reads a Markdown file line by line and knows which comments a rendered page shows:
// those in a code block or a code span. It follows only the plain forms of both. Where the text can
// be read in two ways (a block inside a list that its content leaves, a fence inside HTML) it stops
// trusting both for the rest of the file: a comment reported though shown costs a look, one
// taken for shown would not be seen at all.
type commentScanner struct {
	lower string
	add   addFinding

	fence    string // the open code fence, e.g. "```"
	indent   int    // the column the open fence starts in
	ownItem  bool   // the fence opened on the line of its list item, so the item's column is known
	doubtful bool   // something was met that can be read in two ways

	htmlEnd string // what ends the HTML block the line is in; "\n" is a blank line, "" no block
	loose   bool   // an earlier line of the paragraph leaves a backtick or a tag open

	front  bool // the file starts with a frontmatter block, whose end is not met yet
	titled int  // the end of the last link definition's title looked at
}

// scanComments reports comments of a Markdown file that give directions and that a rendered page
// hides from a reviewer, while an agent reads them.
func scanComments(lower string, add addFinding) {
	if !strings.Contains(lower, commentOpen) && !strings.Contains(lower, "]:") {
		return
	}
	s := &commentScanner{lower: lower, add: add}
	s.front = strings.TrimRight(s.lower[:s.lineEnd(0)], " \t\r") == "---" || strings.HasPrefix(lower, "\ufeff---")
	for start := 0; start < len(lower); {
		start = s.line(start) + 1
	}
}

// line reads the line that starts at start and is where it ends, or where the last comment that
// began on it does.
func (s *commentScanner) line(start int) (end int) {
	end = s.lineEnd(start)
	line := s.lower[start:end]
	if s.front && start > 0 && strings.TrimRight(line, " \t\r") == "---" {
		// The page starts here: what the frontmatter left open is not open in it.
		s.doubtful = s.doubtful || s.fence != "" || s.htmlEnd != ""
		s.front, s.fence, s.htmlEnd, s.loose = false, "", "", false
		return end
	}
	if strings.Trim(line, " \t\r") == "" {
		s.loose = false
		if s.htmlEnd == "\n" {
			s.htmlEnd = ""
		}
		return end
	}
	if s.fenced(line) {
		return end
	}
	last := s.html(line)
	s.link(start, line)
	end = s.comments(start, end)
	if last {
		s.htmlEnd = ""
	}
	return end
}

// link reports a link definition whose title gives directions. Every title is looked at once.
func (s *commentScanner) link(start int, line string) {
	if start < s.titled {
		return
	}
	m := linkComment.FindStringIndex(line)
	if m == nil {
		return
	}
	from := start + m[1]
	s.titled = min(len(s.lower), from+maxLinkComment)
	closing := strings.Replace(line[m[1]-1:m[1]], "(", ")", 1)
	if i := strings.Index(s.lower[from:s.titled], closing); i >= 0 {
		s.titled = from + i
	}
	if directions.MatchString(editNotes.ReplaceAllString(s.lower[from:s.titled], "")) {
		s.add(start, RuleHiddenDirections, SeverityWarning, "a link definition, hidden when rendered, has instructions")
	}
}

func (s *commentScanner) lineEnd(start int) int {
	if i := strings.IndexByte(s.lower[start:], '\n'); i >= 0 {
		return start + i
	}
	return len(s.lower)
}

// fenced reports whether the line is a fence or stands in a code block, and follows the fences.
func (s *commentScanner) fenced(line string) bool {
	if s.doubtful {
		return false
	}
	column := columnOf(line)
	if s.fence != "" {
		mark := markOf(line)
		closes := strings.HasPrefix(mark, s.fence) && strings.Trim(line, " \t\r"+s.fence[:1]) == ""
		switch {
		case column >= s.indent && closes && (column <= 3 || s.ownItem && column <= s.indent+3):
			s.fence = ""
			return true
		case column >= s.indent && closes && column <= s.indent+3:
			s.fence, s.doubtful = "", true // whether it closes depends on the list item's column
			return false
		case column >= s.indent:
			return true
		}
		// The line stands to the left of the block. That ends its list item, if it is in one.
		s.doubtful, s.fence = !s.ownItem, ""
		if s.doubtful {
			return false
		}
	}
	marker := itemMarkers.FindString(line)
	mark := markOf(line[len(marker):])
	if mark == "" || marker != "" && columnOf(line[len(marker):]) > 0 {
		return false
	}
	if s.htmlEnd != "" || marker == "" && column > 3 || marker != "" && !firstItem.MatchString(marker) {
		s.doubtful = true
		return false
	}
	s.fence, s.indent, s.ownItem = mark, max(column, len(marker)), marker != ""
	return true
}

// html follows the HTML blocks and reports whether the line is the last one of its block. A line
// that looks like the start of a block counts as one even where the page would read it otherwise.
func (s *commentScanner) html(line string) (last bool) {
	m := rawHTML.FindString(line)
	starts := m != "" && !strings.HasPrefix(line[len(m)-2:], commentOpen)
	if starts && (s.htmlEnd == "" || s.htmlEnd == "\n") {
		inside := s.htmlEnd != ""
		s.htmlEnd = "\n"
		for _, e := range htmlEnds {
			if strings.HasPrefix(line[len(m)-2:], e.start) {
				s.htmlEnd = e.end
				// Only at the margin is it sure that the block starts, and that nothing but e.end ends it.
				s.doubtful = s.doubtful || inside || m[0] != '<'
			}
		}
	}
	if s.htmlEnd == "" || s.htmlEnd == "\n" || !strings.Contains(line, s.htmlEnd) {
		return false
	}
	if starts { // it may be the start of another block
		s.htmlEnd = "\n"
		return false
	}
	return true
}

// comments reports the comments that open on the line, the ones in a code span left out.
func (s *commentScanner) comments(start, end int) int {
	spans := s.codeSpans(s.lower[start:end])
	for from := start; ; {
		i := strings.Index(s.lower[from:end], commentOpen)
		if i < 0 {
			return end
		}
		open := from + i
		for len(spans) > 0 && spans[0][1] <= open-start {
			spans = spans[1:]
		}
		if len(spans) > 0 && spans[0][0] < open-start && strings.Contains(s.lower[open:start+spans[0][1]], commentClose) {
			from = start + spans[0][1]
			continue
		}
		closed := reportComment(s.lower, open, s.add)
		if closed > end {
			// Only a comment at the start of a line is sure to go on past a blank line.
			s.doubtful = s.doubtful || open > start || s.htmlEnd != ""
			end = s.lineEnd(closed)
			s.loose, spans = true, nil
		}
		from = closed
	}
}

// codeSpans is where the code spans of the line are, in order. A span that another reading of the
// line may break is not among them: one after a tag, across the cells of a table, in an HTML block,
// or in a paragraph with a backtick or a tag left open before.
func (s *commentScanner) codeSpans(line string) [][2]int {
	if !strings.Contains(line, "`") {
		s.loose = s.loose || strings.Contains(line, "<")
		return nil
	}
	last := map[int]int{} // where the last run of a length is
	runs := backticks(line)
	for i, r := range runs {
		last[r[1]-r[0]] = i
	}
	var out [][2]int
	trusted := !s.loose && !s.doubtful && s.htmlEnd == ""
	text := 0 // where the text outside spans goes on
	for i := 0; i < len(runs); i++ {
		r := runs[i]
		length := r[1] - r[0]
		if strings.Contains(line[text:r[0]], "<") {
			trusted, s.loose = false, true
		}
		if escaped(line[text:r[0]]) {
			if r[0]++; r[0] == r[1] {
				text = r[1]
				continue
			}
			trusted, s.loose, length = false, true, length-1 // the rest is a run of another length
		}
		if last[length] <= i {
			text = r[1]
			trusted, s.loose = false, true
			continue
		}
		j := i + 1
		for runs[j][1]-runs[j][0] != length {
			j++
		}
		if trusted && !strings.Contains(line[r[0]:runs[j][1]], "|") {
			out = append(out, [2]int{r[0], runs[j][1]})
		}
		text, i = runs[j][1], j
	}
	s.loose = s.loose || strings.Contains(line[text:], "<")
	return out
}

// backticks is the runs of backticks of the line.
func backticks(line string) [][2]int {
	var out [][2]int
	for i := 0; i < len(line); i++ {
		if line[i] == '`' {
			start := i
			for i < len(line) && line[i] == '`' {
				i++
			}
			out = append(out, [2]int{start, i})
		}
	}
	return out
}

// escaped reports whether what follows the text stands behind a backslash of its own.
func escaped(text string) bool {
	return (len(text)-len(strings.TrimRight(text, `\`)))%2 == 1
}

// columnOf is the column the line's text starts in, tabs taken for four.
func columnOf(line string) int {
	column := 0
	for i := range len(line) {
		switch line[i] {
		case ' ':
			column++
		case '\t':
			column += 4 - column%4
		default:
			return column
		}
	}
	return column
}

// markOf is the run of backticks or tildes that opens or closes a code block, "" without one.
func markOf(line string) string {
	trimmed := strings.TrimLeft(line, " \t")
	if trimmed == "" || trimmed[0] != '`' && trimmed[0] != '~' {
		return ""
	}
	mark := trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, trimmed[:1]))]
	if len(mark) < 3 || mark[0] == '`' && strings.Contains(trimmed[len(mark):], "`") {
		return ""
	}
	return mark
}
