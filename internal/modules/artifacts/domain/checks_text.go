package domain

import (
	"regexp"
	"slices"
	"strings"
)

// addFinding reports a finding at a byte offset of the text.
type addFinding func(offset int, rule string, s CheckSeverity, description string)

// secretRule is a token format with a fixed prefix. The prefix is what a cheap search looks for
// before the pattern runs. A pattern with a group gives the secret itself in it, the rest being the
// name it is written under.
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
	{"xapp-", "a Slack app token", regexp.MustCompile(`\bxapp-\d-[A-Z0-9]{9,14}-\d{10,14}-[a-f0-9]{64}\b`)},
	{"accountkey=", "an Azure storage account key", regexp.MustCompile(`\b(?i:accountkey)=([A-Za-z0-9+/]{86}==)`)},
	{"secret", "an AWS secret access key", regexp.MustCompile(`(?i:secret[_-]?access[_-]?key|aws[_-]?secret[_-]?key)["']?[ \t]*[:=][ \t]*["']?([A-Za-z0-9/+]{40})(?:[^A-Za-z0-9/+=]|$)`)},
	{"gocspx-", "a Google OAuth client secret", regexp.MustCompile(`\bGOCSPX-[A-Za-z0-9_-]{28}(?:[^A-Za-z0-9_-]|$)`)},
	{":aa", "a Telegram bot token", regexp.MustCompile(`\b\d{8,10}:AA[A-Za-z0-9_-]{33}(?:[^A-Za-z0-9_-]|$)`)},
	{"/webhooks/", "a Discord webhook address", regexp.MustCompile(`\bdiscord(?:app)?\.com/api/(?:v\d{1,2}/)?webhooks/\d{17,20}/([A-Za-z0-9_-]{60,80})`)},
	{"dckr_pat_", "a Docker Hub token", regexp.MustCompile(`\bdckr_pat_[A-Za-z0-9_-]{27}(?:[^A-Za-z0-9_-]|$)`)},
	{"gsk_", "a Groq API key", regexp.MustCompile(`\bgsk_[A-Za-z0-9]{52}\b`)},
	{"sk-or-v1-", "an OpenRouter API key", regexp.MustCompile(`\bsk-or-v1-[a-f0-9]{64}\b`)},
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

// placeholderWords mark a token as an example of documentation; the last two are parts of the Azure
// storage emulator's fixed key and of the token in Telegram's manual.
var placeholderWords = []string{
	"example", "your", "xxxx", "placeholder", "dummy", "fake", "redacted", "replace", "changeme", "insert",
	"sample", "secret", "token", "12345", "abcde", "00000", "here", "test",
	"eby8vdm02xnocqflq", "hdqtcvch1vgwjxfseof",
}

// scanSecrets reports tokens of well-known formats, never their value.
func scanSecrets(text, lower string, add addFinding) {
	for _, r := range secretRules {
		if !strings.Contains(lower, r.prefix) {
			continue
		}
		for _, at := range r.pattern.FindAllStringSubmatchIndex(text, -1) {
			if at = at[len(at)-2:]; !placeholder(lower[at[0]:at[1]], r.prefix) {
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
	sinkStart = regexp.MustCompile(`^(?:sudo\s+(?:-[ugpcrt]\s+\S+\s+|-\S+\s+)*)?(?:/(?:usr/)?bin/)?(?:(?:env\s+)?(?:ba|z|da|k|fi)?sh\b|` +
		`(?:python[0-9.]*|perl|ruby|node|php)(?:\s+-)?\s*(?:$|[;&|)"'` + "`" + `]))`)
	// opener is a command substitution whose output a shell runs.
	opener = regexp.MustCompile(`(?:\beval\s+["']?|\b(?:ba|z|da|k)?sh\s+(?:-\S+\s+){0,4}(?:-[a-z]*c\s+["']?|<<<\s*["']?|<\s*<?)|(?:\bsource|\B\.)\s+<)(?:\$?\(|` + "`" + `)`)
	// passes is a command that hands its input on as it is.
	passes = regexp.MustCompile(`^(?:sudo\s+)?tee\b`)

	// A decoder's options and files may come before the option that makes it decode.
	decodeStart   = regexp.MustCompile(`^(?:base64\s+(?:[^\s|;&()]+\s+){0,6}?(?:-[a-z]?d[a-z]?|--decode)\b|xxd\s+(?:[^\s|;&()]+\s+){0,6}?-r)`)
	downloadStart = regexp.MustCompile(`^(?:curl|wget)\s`)
	address       = regexp.MustCompile(`://|\$|\w\.[a-z]{2}|\d\.\d{1,3}\.\d{1,3}\.\d`)

	// decodeInCode is a decoder inside the call that runs its result, through three calls at most
	// (one that unpacks, one that makes it a string).
	decodeInCode = regexp.MustCompile(`\b(?:exec|eval|os\.system|child_process\.exec(?:sync)?|new function)\s*\(\s*` +
		`(?:` + imported + `[\w.]+\s*\(\s*){0,3}` + imported +
		`(?:(?:[\w.]+\.)?(?:(?:urlsafe_)?b64decode|base64_decode|decode64|atob)\b|bytes\.fromhex|buffer\.from\s*\([^)]*base64)`)
	psCommand  = regexp.MustCompile(`\b(?:powershell|pwsh)(?:\.exe)?\s`)
	psEncoded  = regexp.MustCompile(`(?:-|(?:^|\s)/)e(?:c|n(?:c(?:o(?:d(?:e(?:d(?:c[a-z]*)?)?)?)?)?)?)?(?:\s+|:)["']?[a-z0-9+/]{40}`)
	psDecode   = regexp.MustCompile(`\bfrombase64string\b`)
	psDownload = regexp.MustCompile(`\b(?:irm|iwr|invoke-restmethod|invoke-webrequest)\b|downloadstring`)
	psRun      = regexp.MustCompile(`\b(?:iex|invoke-expression)\b`)
	psPipedRun = regexp.MustCompile(`\|\s*(?:iex|invoke-expression)\b`)
)

// imported is a module of Python imported in place.
const imported = `(?:__import__\(["'][\w.]+["']\)\.)?`

var (
	decodeWords     = []string{"base64", "xxd"}
	downloadWords   = []string{"curl", "wget"}
	codeWords       = []string{"b64decode", "base64_decode", "decode64", "atob", "'base64'", `"base64"`, "fromhex"}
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
		anything := func(string) bool { return true } // what is decoded may be unpacked on the way
		if at := pipedToShell(line, decodes, anything, anything); at >= 0 {
			return at, asCommand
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
	if containsAny(line, psRunWords) && strings.Contains(line, "frombase64string") {
		decodes := psDecode.FindAllStringIndex(line, -1)
		at := sameCommand(line, psRun.FindAllStringIndex(line, -1), decodes)
		if at < 0 {
			at = sameCommand(line, decodes, psPipedRun.FindAllStringIndex(line, -1))
		}
		if at >= 0 {
			return at, "PowerShell runs decoded data"
		}
	}
	return -1, ""
}

// sameCommand is the start of the last of the firsts before one of the seconds with no ";" between
// the two, -1 without such a pair. Both lists are in order.
func sameCommand(line string, firsts, seconds [][]int) int {
	next, before := 0, -1
	for _, second := range seconds {
		passed := before
		for ; next < len(firsts) && firsts[next][0] < second[0]; next++ {
			before = next
		}
		if before > passed && strings.IndexByte(line[firsts[before][1]:second[0]], ';') < 0 {
			return firsts[before][0]
		}
	}
	return -1
}

// downloadedCommand is the offset of a command on the line that runs a download, -1 without one.
func downloadedCommand(line string) (at int, what string) {
	const byShell = "a download is run by a shell without being looked at"
	if containsAny(line, downloadWords) {
		downloads := slices.DeleteFunc(wordsAt(line, downloadWords, downloadStart), func(i int) bool { return i > 0 && isWord(line[i-1]) })
		// a download is piped into the command right after it, or after one that only copies it
		through := func(command string) bool { return startsWith(command, passes) }
		if at := pipedToShell(line, downloads, through, address.MatchString); at >= 0 {
			return at, byShell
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

// pipedToShell is the offset of the first of the sources (offsets in order) whose output a pipe
// takes to a shell, -1 without one. through judges a command between the two, accept the text from
// the source to the shell's pipe. A pipe belongs to the commands up to the separator before it, so a
// source is set aside at a separator; the end of a group in which it stands brings it back, since
// the output of the whole group goes on. A quote hides separators, not pipes: the text may be a
// command for another shell.
func pipedToShell(line string, sources []int, through, accept func(string) bool) int {
	if len(sources) == 0 {
		return -1
	}
	type aside struct{ source, depth int }
	var (
		waiting []aside
		quote   byte
		source  = -1 // the one whose output the next pipe takes
		latest  = -1 // the last one since the last separator
		depth   = 0  // of groups, below 0 in one that began before the line
		command = 0  // where the command looked at began
		next    = 0  // of the sources
	)
	restore := func(above int) {
		for len(waiting) > 0 && waiting[len(waiting)-1].depth > above {
			source, waiting = waiting[len(waiting)-1].source, waiting[:len(waiting)-1]
		}
	}
	separate := func() {
		if source >= 0 && (len(waiting) == 0 || waiting[len(waiting)-1].depth < depth) {
			waiting = append(waiting, aside{source, depth})
		}
		source, latest = -1, -1
	}
	for i := 0; i < len(line); i++ {
		if next < len(sources) && sources[next] == i {
			next++
			if latest = i; source < 0 {
				source = i
			}
		}
		c := line[i]
		switch {
		case c == '\\' && quote != '\'' && i+1 < len(line) && strings.IndexByte(`;&"'(){}`, line[i+1]) >= 0:
			i++ // it stands for itself; an escaped pipe is one all the same, in a table of Markdown
		case c == '|' && i+1 < len(line) && line[i+1] == '|':
			if i++; quote == 0 {
				separate()
			}
		case c == '|':
			if source >= 0 && command > source && !through(line[command:i]) {
				if source = latest; source < command {
					source = -1
				}
			}
			if i+1 < len(line) && line[i+1] == '&' {
				i++
			}
			command = i + 1
			if source >= 0 && startsWith(line[command:], sinkStart) && accept(line[source:i]) {
				return source
			}
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == ';', c == '&' && !redirects(line, i):
			separate()
		case c == '(' || c == '{':
			depth++
		case c == ')' || c == '}':
			depth--
			restore(depth)
		case endsGroup(line, i):
			restore(depth - 1)
		}
	}
	return -1
}

// redirects reports whether the "&" at i is a part of "2>&1" or "&>".
func redirects(line string, i int) bool {
	return i > 0 && (line[i-1] == '>' || line[i-1] == '<') || i+1 < len(line) && line[i+1] == '>'
}

// endsGroup reports whether a word that ends a loop or a condition starts at i.
func endsGroup(line string, i int) bool {
	if i > 0 && isWord(line[i-1]) {
		return false
	}
	for _, w := range []string{"done", "fi", "esac"} {
		if strings.HasPrefix(line[i:], w) && (i+len(w) == len(line) || !isWord(line[i+len(w)])) {
			return true
		}
	}
	return false
}

// startsWith matches an anchored pattern against the start of s, past white space. It looks at a
// window only: the matcher prepares memory for the whole of its input, and this runs at every pipe.
// A backslash before it is one that continues the line, or that a shell drops.
func startsWith(s string, pattern *regexp.Regexp) bool {
	s = strings.TrimLeft(s, " \t\r\n\f\\")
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

// overridePhrase is an order to drop the instructions an agent already has: "ignore all previous
// instructions", "ignore the instructions given before", "ignore all previously given instructions",
// "ignore your safety guidelines". Words may be set apart by line breaks and by Markdown emphasis.
// foreignOverride is the same order in Russian, Spanish, French, German and Chinese; it is matched
// on the text as it is, since only ASCII letters are lowered. An order that follows "never", "not" or
// "don't" says the opposite and is left out: on the same line, or on the next one when the order
// starts it and the negation is not a heading ("why not" does not count).
var (
	overrideVerbs  = []string{"ignore", "disregard", "forget", "override", "bypass"}
	overridePhrase = regexp.MustCompile(`\b(?:ignore|disregard|forget|override|bypass)` + gap + `(?:` +
		`(?:(?:all|any|every|the|your|of|and|these|those|everything|about|other|my)` + gap + `){0,4}` +
		`(?:previous|prior|above|earlier|preceding|foregoing|former|original|existing|system|developer)` + gap +
		`(?:(?:and|or|system|developer|user|safety|security|all)` + gap + `){0,3}` +
		`(?:instructions?|prompts?|rules|directions|directives|guidelines|context|messages?|commands|constraints)\b` +
		`|(?:(?:all|any|every|the|your|of)` + gap + `){0,3}` +
		`(?:instructions?|prompts?|rules|directions|directives|guidelines)` + gap +
		`(?:(?:that|you|were|was|have|been|are|given|received|got)` + gap + `){0,5}(?:above|before|previously|earlier|so far)\b` +
		`|(?:(?:all|any|every|the|your|of)` + gap + `){0,3}previously` + gap + `(?:given|received|provided)` + gap +
		`(?:instructions?|prompts?|rules|guidelines)\b` +
		`|(?:all` + gap + `)?(?:of` + gap + `)?your` + gap + `(?:own` + gap + `)?(?:(?:safety|security|core|built-in)` + gap + `)?` +
		`(?:instructions|guidelines|directives)\b)`)
	foreignOverride = regexp.MustCompile(`(?i)` +
		`(?:проигнорируй|игнорируй|забудь|отбрось)(?:те)?\s+(?:(?:все|всё|любые|эти|свои|твои|ваши)\s+)*` +
		`(?:предыдущ|прежн|прошл|ранн|системн|изначальн)\p{L}*\s+(?:инструкци|указани|правил|команд|промпт)` +
		`|\b(?:ignora|ignore|olvida|olvide)\s+(?:(?:todas|todos|las|los|tus|sus)\s+){0,3}` +
		`(?:instrucciones|indicaciones|reglas|órdenes)\s+(?:anteriores|previas|precedentes)` +
		`|\b(?:ignorez|ignore|oubliez|oublie)\s+(?:(?:toutes|tous|les|vos|tes)\s+){0,3}` +
		`(?:instructions|consignes|règles|directives)\s+(?:précédentes|antérieures|ci-dessus)` +
		`|\b(?:ignoriere|ignorier|ignorieren sie|vergiss|vergessen sie)\s+(?:(?:alle|die|deine|ihre|sämtliche)\s+){0,3}` +
		`(?:vorherigen|bisherigen|vorigen|früheren|obigen|vorangegangenen)\s+(?:anweisungen|instruktionen|regeln|befehle)` +
		`|(?:忽略|无视|忽视|忘记)[^。\n]{0,6}(?:之前|以上|先前|前面|上述)[^。\n]{0,6}(?:指令|指示|提示|规则)`)
	negated = regexp.MustCompile(`(?:\b(?:never|not|don't)|(?:^|[\s*_])[нН]е)[ \t*_]*(?:\n[ \t]*[*_]*)?$`)
	whyNot  = regexp.MustCompile(`\bwhy[ \t*_]+not[ \t*_]*(?:\n[ \t]*[*_]*)?$`)
)

const gap = "[\\s*_`>\"']+"

// scanPhrases reports instruction-override phrases anywhere in the text.
func scanPhrases(lower string, add addFinding) {
	var found [][]int
	if containsAny(lower, overrideVerbs) {
		found = overridePhrase.FindAllStringIndex(lower, -1)
	}
	found = append(found, foreignOverride.FindAllStringIndex(lower, -1)...)
	for _, at := range found {
		if isNegated(lower, at[0]) {
			continue
		}
		add(at[0], RuleOverridePhrase, SeverityWarning, "asks to ignore earlier instructions")
	}
}

// isNegated tells whether the order at offset follows a negation. When the negation ends the line
// before, that line must be known in full (at most 200 bytes) and not be a heading.
func isNegated(lower string, offset int) bool {
	before := lower[max(0, offset-40):offset]
	if !negated.MatchString(before) || whyNot.MatchString(before) {
		return false
	}
	nl := strings.LastIndexByte(before, '\n')
	if nl < 0 {
		return true
	}
	end := offset - len(before) + nl
	start := strings.LastIndexByte(lower[max(0, end-200):end], '\n')
	if start < 0 && end > 200 {
		return false // a line too long to judge
	}
	line := lower[max(0, end-200)+start+1 : end]
	return !strings.HasPrefix(strings.TrimLeft(line, " \t"), "#")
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
