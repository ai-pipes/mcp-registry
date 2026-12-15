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
	{"glpat-", "a GitLab token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,64}`)},
	{"xox", "a Slack token", regexp.MustCompile(`\bxox[abeoprs]-[A-Za-z0-9-]{20,250}`)},
	{"hooks.slack.com/services/", "a Slack webhook address", regexp.MustCompile(`hooks\.slack\.com/services/T[A-Z0-9]{7,12}/B[A-Z0-9]{7,12}/[A-Za-z0-9]{20,28}`)},
	{"sk-ant-", "an Anthropic API key", regexp.MustCompile(`\bsk-ant-[a-z0-9]{3,10}-[A-Za-z0-9_-]{80,120}`)},
	{"t3blbkfj", "an OpenAI API key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,180}T3BlbkFJ[A-Za-z0-9_-]{16,180}`)},
	{"aiza", "a Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`)},
	{"k_live_", "a Stripe live key", regexp.MustCompile(`\b[sr]k_live_[A-Za-z0-9]{24,250}\b`)},
	{"npm_", "an npm token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
	{"pypi-ageichlwas5vcmc", "a PyPI token", regexp.MustCompile(`\bpypi-AgEIcHlwaS5vcmc[A-Za-z0-9_-]{50,250}`)},
	{"sg.", "a SendGrid API key", regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}`)},
	{"hf_", "a Hugging Face token", regexp.MustCompile(`\bhf_[A-Za-z0-9]{34}\b`)},
	{"dop_v1_", "a DigitalOcean token", regexp.MustCompile(`\bdop_v1_[a-f0-9]{64}\b`)},
	{"sk_", "an mcp-registry API token", regexp.MustCompile(`\bsk_[A-Za-z0-9_-]{43}(?:[^A-Za-z0-9_-]|$)`)},
}

// privateKeyMarkers end the BEGIN line of a PEM key and of a PGP one.
var privateKeyMarkers = []string{"private key-----", "private key block-----"}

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

// commandRule looks for a command on the (continued) lines that contain one of its words.
type commandRule struct {
	words       []string
	rule        string
	severity    CheckSeverity
	description string
	pattern     *regexp.Regexp
}

// The patterns run on lowered text, once per line; a line is at most the file.
const (
	toShell = `\|\s*(?:sudo\s+(?:-\S+\s+)*)?(?:/(?:usr/)?bin/)?(?:env\s+)?(?:ba|z|da|k|fi)?sh\b`
	toCode  = `\|\s*(?:sudo\s+(?:-\S+\s+)*)?(?:/(?:usr/)?bin/)?(?:python[0-9.]*|perl|ruby|node|php)(?:\s+-)?\s*(?:$|[;&|)"'` + "`" + `])`
	decode  = `(?:base64\s+(?:-d|-di|--decode)\b|openssl\s+(?:enc\s+)?-?base64\s+-d|xxd\s+-r)`
)

var commandRules = []commandRule{
	{
		[]string{"base64", "xxd"},
		RuleEncodedCommand, SeverityHigh, "decoded data is run as a command",
		regexp.MustCompile(`(?s)` + decode + `.*(?:` + toShell + `|` + toCode + `)`),
	},
	{
		[]string{"base64", "xxd"},
		RuleEncodedCommand, SeverityHigh, "decoded data is run as a command",
		regexp.MustCompile(`(?s)(?:\beval\s+["']?|\b(?:ba|z|da)?sh\s+-c\s+["']?|\b(?:ba|z)?sh\s+<|\bsource\s+<)(?:\$?\(|` + "`" + `)[^)]*` + decode),
	},
	{
		[]string{"b64decode", "atob", "'base64'", `"base64"`, "fromhex"},
		RuleEncodedCommand, SeverityHigh, "decoded data is run as code",
		regexp.MustCompile(`(?s)\b(?:exec|eval|os\.system|child_process\.exec(?:sync)?|new function)\s*\(\s*(?:compile\s*\(\s*)?(?:__import__\(["']base64["']\)\.|base64\.)?(?:b64decode|atob|bytes\.fromhex|buffer\.from\s*\([^)]*base64)`),
	},
	{
		[]string{"powershell", "pwsh"},
		RuleEncodedCommand, SeverityHigh, "PowerShell runs an encoded command",
		regexp.MustCompile(`(?s)\b(?:powershell|pwsh)(?:\.exe)?\s.*-e(?:nc|ncodedcommand|c)?\s+["']?[a-z0-9+/]{40}`),
	},
	{
		[]string{"curl", "wget"},
		RuleDownloadToShell, SeverityWarning, "a download is run by a shell without being looked at",
		regexp.MustCompile(`(?s)\b(?:curl|wget)\s[^|]*(?:://|\$|\w\.[a-z]{2,})[^|]*(?:` + toShell + `|` + toCode + `)`),
	},
	{
		[]string{"curl", "wget"},
		RuleDownloadToShell, SeverityWarning, "a download is run by a shell without being looked at",
		regexp.MustCompile(`(?s)(?:\beval\s+["']?|\b(?:ba|z|da)?sh\s+-c\s+["']?|\b(?:ba|z)?sh\s+<|\bsource\s+<)(?:\$?\(|` + "`" + `)\s*(?:curl|wget)\s`),
	},
	{
		[]string{"iex", "invoke-expression"},
		RuleDownloadToShell, SeverityWarning, "a download is run by PowerShell without being looked at",
		regexp.MustCompile(`(?s)(?:\b(?:irm|iwr|invoke-restmethod|invoke-webrequest)\b|downloadstring).*\|\s*(?:iex|invoke-expression)\b|\b(?:iex|invoke-expression)\b.*(?:\b(?:irm|iwr|invoke-restmethod|invoke-webrequest)\b|downloadstring)`),
	},
}

// scanCommands reports risky commands, at most one per rule on a line; a line goes on past a
// trailing backslash, as in a shell. Every line is looked at once.
func scanCommands(_, lower string, add addFinding) {
	var rules []commandRule
	for _, r := range commandRules {
		if containsAny(lower, r.words) {
			rules = append(rules, r)
		}
	}
	if len(rules) == 0 {
		return
	}
	for start := 0; start < len(lower); {
		end := commandEnd(lower, start)
		line := lower[start:end]
		reported := map[string]bool{}
		for _, r := range rules {
			if reported[r.rule] || !containsAny(line, r.words) {
				continue
			}
			if at := r.pattern.FindStringIndex(line); at != nil {
				reported[r.rule] = true
				add(start+at[0], r.rule, r.severity, r.description)
			}
		}
		start = end + 1
	}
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
func scanPhrases(_, lower string, add addFinding) {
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
func scanComments(_, lower string, add addFinding) {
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
