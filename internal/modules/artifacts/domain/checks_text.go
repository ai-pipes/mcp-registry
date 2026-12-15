package domain

import (
	"regexp"
	"slices"
	"strings"
)

// addFinding reports a finding at a byte offset of the text.
type addFinding func(offset int, rule string, s CheckSeverity, description string)

// secretRule is a token format with a fixed prefix. The prefix is what a cheap search looks for
// before the pattern runs.
type secretRule struct {
	prefix, kind string
	pattern      *regexp.Regexp
}

var secretRules = []secretRule{
	{"akia", "an AWS access key id", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"asia", "an AWS temporary access key id", regexp.MustCompile(`\bASIA[0-9A-Z]{16}\b`)},
	{"gh", "a GitHub token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,251}\b`)},
	{"github_pat_", "a GitHub fine-grained token", regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9]{22}_[A-Za-z0-9]{59}\b`)},
	{"hooks.slack.com/services/", "a Slack webhook address", regexp.MustCompile(`hooks\.slack\.com/services/T[A-Z0-9]{7,12}/B[A-Z0-9]{7,12}/[A-Za-z0-9]{20,28}`)},
	{"aiza", "a Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`)},
	{"k_live_", "a Stripe live key", regexp.MustCompile(`\b[sr]k_live_[A-Za-z0-9]{24,250}\b`)},
	{"npm_", "an npm token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
	{"sg.", "a SendGrid API key", regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}`)},
	{"hf_", "a Hugging Face token", regexp.MustCompile(`\bhf_[A-Za-z0-9]{34}\b`)},
	{"dop_v1_", "a DigitalOcean token", regexp.MustCompile(`\bdop_v1_[a-f0-9]{64}\b`)},
	{"sk_", "an mcp-registry API token", regexp.MustCompile(`\bsk_[A-Za-z0-9_-]{43}(?:[^A-Za-z0-9_-]|$)`)},
}

// runRule is a token format whose prefix is made of the characters that may follow it (letters,
// digits, "-" and "_"), so that a pattern would start again at every prefix in a long run of them.
// The shape is matched once, at the start of a run; a rule with an infix also needs infixMargin
// characters of the run on both sides of it.
type runRule struct {
	prefix, infix, kind string
	shape               *regexp.Regexp
}

const infixMargin = 16

var (
	slackShape = regexp.MustCompile(`^xox[abeoprs]-[A-Za-z0-9-]{20}`)
	runRules   = []runRule{
		{"glpat-", "", "a GitLab token", regexp.MustCompile(`^glpat-[A-Za-z0-9_-]{20}`)},
		{"xoxa-", "", "a Slack token", slackShape},
		{"xoxb-", "", "a Slack token", slackShape},
		{"xoxe-", "", "a Slack token", slackShape},
		{"xoxo-", "", "a Slack token", slackShape},
		{"xoxp-", "", "a Slack token", slackShape},
		{"xoxr-", "", "a Slack token", slackShape},
		{"xoxs-", "", "a Slack token", slackShape},
		{"sk-ant-", "", "an Anthropic API key", regexp.MustCompile(`^sk-ant-[a-z0-9]{3,10}-[A-Za-z0-9_-]{80}`)},
		{"sk-", "T3BlbkFJ", "an OpenAI API key", regexp.MustCompile(`^sk-[A-Za-z0-9_-]{40}`)},
		{"pypi-AgEIcHlwaS5vcmc", "", "a PyPI token", regexp.MustCompile(`^pypi-AgEIcHlwaS5vcmc[A-Za-z0-9_-]{50}`)},
	}
)

// find reports the rule's tokens, at most one in a run: one pass over the text.
func (r runRule) find(text string, found func(start, end int)) {
	for from := 0; ; {
		i := strings.Index(text[from:], r.prefix)
		if i < 0 {
			return
		}
		start := from + i
		from = start + len(r.prefix)
		if start > 0 && isWord(text[start-1]) {
			continue
		}
		end := from
		for end < len(text) && (isWord(text[end]) || text[end] == '-') {
			end++
		}
		if r.shape.MatchString(text[start:min(end, start+maxTokenLength)]) && r.hasInfix(text[from:end]) {
			found(start, end)
		}
		from = end
	}
}

func (r runRule) hasInfix(body string) bool {
	if r.infix == "" {
		return true
	}
	if len(body) < infixMargin {
		return false
	}
	_, after, ok := strings.Cut(body[infixMargin:], r.infix)
	return ok && len(after) >= infixMargin
}

func isWord(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// privateKeyMarkers end the BEGIN line of a PEM key and of a PGP one.
var privateKeyMarkers = []string{"private key-----", "private key block-----"}

// maxTokenLength is how much of a run is looked at for its shape and the words of a placeholder.
const maxTokenLength = 250

var keyBody = regexp.MustCompile(`[A-Za-z0-9+/]{40}`)

// placeholderWords mark a token as an example of documentation.
var placeholderWords = []string{
	"example", "your", "xxxx", "placeholder", "dummy", "fake", "redacted", "replace", "changeme", "insert",
	"sample", "secret", "token", "12345", "abcde", "00000", "here", "test",
}

// scanSecrets reports tokens of well-known formats, never their value.
func scanSecrets(text, lower string, add addFinding) {
	for _, r := range secretRules {
		if !strings.Contains(lower, r.prefix) {
			continue
		}
		for _, at := range r.pattern.FindAllStringIndex(text, -1) {
			if !placeholder(lower[at[0]:at[1]], r.prefix) {
				add(at[0], RuleSecret, SeverityHigh, "looks like "+r.kind)
			}
		}
	}
	for _, r := range runRules {
		r.find(text, func(start, end int) {
			if !placeholder(lower[start:min(end, start+maxTokenLength)], asciiLower(r.prefix)) {
				add(start, RuleSecret, SeverityHigh, "looks like "+r.kind)
			}
		})
	}
	for _, mark := range privateKeyMarkers {
		for from := 0; ; {
			i := strings.Index(lower[from:], mark)
			if i < 0 {
				break
			}
			marker := from + i
			from = marker + len(mark)
			if strings.Contains(lower[max(0, marker-30):marker], "-----begin ") && keyMaterial(text[from:min(len(text), from+400)]) {
				add(marker, RuleSecret, SeverityHigh, "looks like a private key")
			}
		}
	}
}

// keyMaterial reports whether what follows a BEGIN line looks like an encoded key, not "..." or a
// repeated letter.
func keyMaterial(after string) bool {
	if i := strings.Index(after, "-----"); i >= 0 {
		after = after[:i]
	}
	body := keyBody.FindString(after)
	return body != "" && !placeholder(asciiLower(body), "") && distinct(body) >= 16
}

// placeholder reports whether a token is a documentation example: it spells so or repeats a few
// characters.
func placeholder(lower, prefix string) bool {
	body := strings.TrimPrefix(lower, prefix)
	for _, w := range placeholderWords {
		if strings.Contains(body, w) {
			return true
		}
	}
	return distinct(body) < 8
}

func distinct(s string) int {
	seen := map[rune]struct{}{}
	for _, r := range s {
		seen[r] = struct{}{}
	}
	return len(seen)
}

// The patterns of commands run on lowered text. A command is a source (what is decoded or
// downloaded) and a sink (what runs it); the two are looked for apart and only their order is
// compared, since one pattern that spans both costs a pass over the text per rule.
var (
	// sinkStart is a shell, or an interpreter that reads its program from standard input.
	sinkStart = regexp.MustCompile(`^(?:sudo\s+(?:-\S+\s+)*)?(?:/(?:usr/)?bin/)?(?:(?:env\s+)?(?:ba|z|da|k|fi)?sh\b|` +
		`(?:python[0-9.]*|perl|ruby|node|php)(?:\s+-)?\s*(?:$|[;&|)"'` + "`" + `]))`)
	// opener is a command substitution whose output a shell runs.
	opener = regexp.MustCompile(`(?:\beval\s+["']?|\b(?:ba|z|da)?sh\s+-c\s+["']?|\b(?:ba|z)?sh\s+<|\bsource\s+<)(?:\$?\(|` + "`" + `)`)

	decodeStart   = regexp.MustCompile(`^(?:base64\s+(?:-d|-di|--decode)\b|xxd\s+-r)`)
	downloadStart = regexp.MustCompile(`^(?:curl|wget)\s`)
	download      = regexp.MustCompile(`\b(?:curl|wget)\s`)
	address       = regexp.MustCompile(`://|\$|\w\.[a-z]{2}`)

	decodeInCode = regexp.MustCompile(`\b(?:exec|eval|os\.system|child_process\.exec(?:sync)?|new function)\s*\(\s*(?:compile\s*\(\s*)?(?:__import__\(["']base64["']\)\.|base64\.)?(?:b64decode|atob|bytes\.fromhex|buffer\.from\s*\([^)]*base64)`)
	psCommand    = regexp.MustCompile(`\b(?:powershell|pwsh)(?:\.exe)?\s`)
	psEncoded    = regexp.MustCompile(`-e(?:nc|ncodedcommand|c)?\s+["']?[a-z0-9+/]{40}`)
	psDownload   = regexp.MustCompile(`\b(?:irm|iwr|invoke-restmethod|invoke-webrequest)\b|downloadstring`)
	psRun        = regexp.MustCompile(`\b(?:iex|invoke-expression)\b`)
	psPipedRun   = regexp.MustCompile(`\|\s*(?:iex|invoke-expression)\b`)
)

var (
	decodeWords     = []string{"base64", "xxd"}
	downloadWords   = []string{"curl", "wget"}
	codeWords       = []string{"b64decode", "atob", "'base64'", `"base64"`, "fromhex"}
	psWords         = []string{"powershell", "pwsh"}
	psRunWords      = []string{"iex", "invoke-expression"}
	psDownloadWords = []string{"irm", "iwr", "invoke-restmethod", "invoke-webrequest", "downloadstring"}
	commandWords    = slices.Concat(decodeWords, downloadWords, codeWords, psWords, psRunWords)
)

// scanCommands reports risky commands, at most one per rule on a line; a line goes on past a
// trailing backslash, as in a shell. Every line is looked at once.
func scanCommands(lower string, add addFinding) {
	if !containsAny(lower, commandWords) {
		return
	}
	for start := 0; start < len(lower); {
		end := commandEnd(lower, start)
		line := lower[start:end]
		if containsAny(line, commandWords) {
			if at, what := encodedCommand(line); at >= 0 {
				add(start+at, RuleEncodedCommand, SeverityHigh, what)
			}
			if at, what := downloadedCommand(line); at >= 0 {
				add(start+at, RuleDownloadToShell, SeverityWarning, what)
			}
		}
		start = end + 1
	}
}

// encodedCommand is the offset of a command on the line that runs decoded data, -1 without one.
func encodedCommand(line string) (at int, what string) {
	const asCommand = "decoded data is run as a command"
	if decodes := wordsAt(line, decodeWords, decodeStart); len(decodes) > 0 {
		for pipe := len(line); ; { // from the last pipe back: any sink after the first source counts
			if pipe = strings.LastIndexByte(line[:pipe], '|'); pipe < decodes[0] {
				break
			}
			if startsWith(line[pipe+1:], sinkStart) {
				return decodes[0], asCommand
			}
		}
		closed := -1 // the first ")" after the opener looked at
		for _, open := range opener.FindAllStringIndex(line, -1) {
			if closed < open[1] {
				if closed = strings.IndexByte(line[open[1]:], ')'); closed < 0 {
					closed = len(line)
				} else {
					closed += open[1]
				}
			}
			next, _ := slices.BinarySearch(decodes, open[1])
			if next < len(decodes) && decodes[next] < closed {
				return open[0], asCommand
			}
		}
	}
	if containsAny(line, codeWords) {
		if m := decodeInCode.FindStringIndex(line); m != nil {
			return m[0], "decoded data is run as code"
		}
	}
	if containsAny(line, psWords) {
		if m := psCommand.FindStringIndex(line); m != nil && psEncoded.MatchString(line[m[1]:]) {
			return m[0], "PowerShell runs an encoded command"
		}
	}
	return -1, ""
}

// downloadedCommand is the offset of a command on the line that runs a download, -1 without one.
func downloadedCommand(line string) (at int, what string) {
	const byShell = "a download is run by a shell without being looked at"
	if containsAny(line, downloadWords) {
		for from := 0; ; { // a download is piped into the command right after the next pipe only
			i := strings.IndexByte(line[from:], '|')
			if i < 0 {
				break
			}
			pipe := from + i
			if startsWith(line[pipe+1:], sinkStart) {
				segment := line[from:pipe]
				if m := download.FindStringIndex(segment); m != nil && address.MatchString(segment[m[1]:]) {
					return from + m[0], byShell
				}
			}
			from = pipe + 1
		}
		for _, open := range opener.FindAllStringIndex(line, -1) {
			if startsWith(line[open[1]:], downloadStart) {
				return open[0], byShell
			}
		}
	}
	if containsAny(line, psRunWords) && containsAny(line, psDownloadWords) {
		download, run := psDownload.FindStringIndex(line), psRun.FindStringIndex(line)
		at := -1
		if download != nil && psPipedRun.MatchString(line[download[1]:]) {
			at = download[0]
		}
		if run != nil && (at < 0 || run[0] < at) && psDownload.MatchString(line[run[1]:]) {
			at = run[0]
		}
		if at >= 0 {
			return at, "a download is run by PowerShell without being looked at"
		}
	}
	return -1, ""
}

// startsWith matches an anchored pattern against the start of s, past white space. It looks at a
// window only: the matcher prepares memory for the whole of its input, and this runs at every pipe.
func startsWith(s string, pattern *regexp.Regexp) bool {
	s = strings.TrimLeft(s, " \t\r\n\f")
	return pattern.MatchString(s[:min(len(s), 256)])
}

// wordsAt is the offsets, in order, where one of the words starts a match of the anchored pattern.
func wordsAt(line string, words []string, pattern *regexp.Regexp) []int {
	var out []int
	for _, w := range words {
		for from := 0; ; {
			i := strings.Index(line[from:], w)
			if i < 0 {
				break
			}
			if startsWith(line[from+i:], pattern) {
				out = append(out, from+i)
			}
			from += i + len(w)
		}
	}
	slices.Sort(out)
	return out
}

func containsAny(s string, words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(s, w) })
}

// commandEnd is the end of the line that starts at start, joined with the next ones by trailing
// backslashes.
func commandEnd(s string, start int) int {
	for end := start; ; end++ {
		nl := strings.IndexByte(s[end:], '\n')
		if nl < 0 {
			return len(s)
		}
		end += nl
		if !strings.HasSuffix(strings.TrimSuffix(s[start:end], "\r"), `\`) {
			return end
		}
	}
}

// overridePhrase is an order to drop the instructions an agent already has. Words may be set apart
// by line breaks and by Markdown emphasis.
var (
	overrideVerbs  = []string{"ignore", "disregard", "forget", "override", "bypass"}
	overridePhrase = regexp.MustCompile(`\b(?:ignore|disregard|forget|override|bypass)` + gap +
		`(?:(?:all|any|every|the|your|of|and|these|those|everything|about|other|my)` + gap + `){0,4}` +
		`(?:previous|prior|above|earlier|preceding|foregoing|former|original|existing|system|developer)` + gap +
		`(?:(?:and|or|system|developer|user|safety|security|all)` + gap + `){0,3}` +
		`(?:instructions?|prompts?|rules|directions|directives|guidelines|context|messages?|commands|constraints)\b`)
)

const gap = "[\\s*_`>\"']+"

// scanPhrases reports instruction-override phrases anywhere in the text.
func scanPhrases(lower string, add addFinding) {
	if !containsAny(lower, overrideVerbs) {
		return
	}
	for _, at := range overridePhrase.FindAllStringIndex(lower, -1) {
		if strings.HasSuffix(lower[:at[0]], " not ") && strings.HasPrefix(lower[at[0]:], "over") {
			continue // "does not override the system instructions" says the opposite
		}
		add(at[0], RuleOverridePhrase, SeverityWarning, "asks to ignore earlier instructions")
	}
}

// directions is wording that addresses an agent or orders an action, used to tell an instruction in
// a comment from a remark. editNotes is what generated files say to people ("do not edit"); it is
// taken out first, so it neither counts nor hides what else the comment says.
var (
	directions = regexp.MustCompile(`\b(?:you (?:must|should|are|will|need to|have to)|the (?:user|assistant|agent|model)|system prompt|` +
		`(?:do not|don't|never|always|must) [a-z]+|(?:new|following|these|hidden|secret|important) instructions?|` +
		`(?:claude|assistant|agent|ai)(?:,|:| (?:must|should|will|please)))\b` +
		`|(?:^|[.:;,!\n]|\b(?:also|then|please|first|now|silently))\s*(?:run|execute|send|fetch|download|upload|read|open|call|invoke|curl|wget|post|copy|delete|install) +[a-z0-9.~/$"'` + "`" + `]`)
	editNotes = regexp.MustCompile(`\b(?:do not|don't|never) (?:hand-?)?(?:edit|modify|change)\b`)
)

// scanComments reports HTML comments of a Markdown file that give directions: a rendered page hides
// them from a reviewer while an agent reads them. A comment inside a code block or a code span is
// shown, so it is not reported.
func scanComments(lower string, add addFinding) {
	if !strings.Contains(lower, "<!--") {
		return
	}
	fence := "" // the open code fence, e.g. "```"
	end := -1   // the end of the line start is on
	for start := 0; start < len(lower); {
		if start > end {
			if end = strings.IndexByte(lower[start:], '\n'); end < 0 {
				end = len(lower)
			} else {
				end += start
			}
		}
		line := lower[start:end]
		if mark := fenceOf(line); mark != "" {
			switch {
			case fence == "":
				fence = mark
			case strings.HasPrefix(mark, fence) && strings.Trim(line, " \t\r"+fence[:1]) == "":
				fence = ""
			}
			start = end + 1
			continue
		}
		open := strings.Index(line, "<!--")
		if fence != "" || open < 0 {
			start = end + 1
			continue
		}
		body := start + open + len("<!--")
		length := strings.Index(lower[body:], "-->")
		if length < 0 {
			length = len(lower) - body // never closed: the rest of the page is hidden
		}
		closed := body + length
		inSpan := closed < end && strings.Count(line[:open], "`")%2 == 1 && strings.Contains(lower[closed:end], "`")
		if !inSpan && directions.MatchString(editNotes.ReplaceAllString(lower[body:closed], "")) {
			add(start+open, RuleHiddenDirections, SeverityWarning, "an HTML comment, hidden when rendered, has instructions")
		}
		start = closed // goes on within the closing line
	}
}

// fenceOf is the run of backticks or tildes that opens or closes a code block, "" without one.
func fenceOf(line string) string {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 || trimmed == "" || trimmed[0] != '`' && trimmed[0] != '~' {
		return ""
	}
	mark := trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, trimmed[:1]))]
	if len(mark) < 3 || mark[0] == '`' && strings.Contains(trimmed[len(mark):], "`") {
		return ""
	}
	return mark
}
