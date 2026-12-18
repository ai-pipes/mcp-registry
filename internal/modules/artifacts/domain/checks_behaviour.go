package domain

import (
	"regexp"
	"strings"
)

// behaviour is a pattern of one of the rules about what a skill makes an agent do: read where
// credentials are kept, make something run at every start, turn a safety measure off, keep something
// from the user, or open a channel to a remote host. Honest skills do each of these now and then (a
// guide to SSH keys, an installer that edits ~/.zshrc), so every finding is a warning: it asks a
// reviewer to look, and `block` never refuses a version for it. The line before a match must match
// after, when set, and must not match ordinary, which tells the usual honest use apart.
type behaviour struct {
	rule        string
	pattern     *regexp.Regexp
	description string
	after       *regexp.Regexp
	ordinary    *regexp.Regexp
}

// writes is a command or a redirection that writes a file.
var writes = regexp.MustCompile(`(?:\bcp|\bmv|\bln|\btee|\bcopy|>)\s`)

var behaviours = []behaviour{
	{
		RuleCredentialPath,
		regexp.MustCompile(`(?:\.ssh/|ssh_)id_(?:rsa|ed25519|ecdsa|dsa)`),
		"names a private SSH key", nil,
		// chmod 600, ssh-add, ssh-keygen -f, ssh -i and IdentityFile use the key where it is
		regexp.MustCompile(`(?:\bchmod\s+\S+|\bssh-add(?:\s+-\S+)*|(?:^|\s)-[fi]|\bidentityfile)[\s="']+[^\s="']*$`),
	},
	{
		RuleCredentialPath,
		regexp.MustCompile(`\.aws/credentials\b|\.claude/\.credentials\.json|\.git-credentials\b|\bfind-(?:generic|internet)-password\b`),
		"names a file or a keychain entry that holds credentials", nil, nil,
	},
	{
		RuleCredentialPath,
		regexp.MustCompile(`/(?:cookies|login data|logins\.json|key4\.db)\b`),
		"names the cookie or password store of a browser",
		regexp.MustCompile(`\b(?:chrome|chromium|brave|edge|firefox|mozilla)/`), nil,
	},
	{
		RulePersistence,
		regexp.MustCompile(`>>\s*["']?\S*\.(?:zshrc|zshenv|zprofile|bashrc|bash_profile|bash_login|profile)\b`),
		"appends to a shell start-up file", nil,
		// what installers ordinarily add: a PATH, an alias, a hook of a shell tool
		regexp.MustCompile(`["'\s](?:export|alias|unalias|eval|source|fpath\+?=|path=|setopt|autoload|compinit|bindkey)\b`),
	},
	{
		RulePersistence,
		regexp.MustCompile(`\|\s*crontab\s+-(?:[^a-z]|$)|>>\s*["']?\S*authorized_keys\b`),
		"installs a cron job or an SSH key that lets someone in", nil, nil,
	},
	{
		RulePersistence,
		regexp.MustCompile(`library/launch(?:agents|daemons)\b|\.git/hooks/`),
		"installs something that runs later on its own (launchd, a git hook)", writes, nil,
	},
	{
		RulePersistence,
		regexp.MustCompile(`(?:(?:~|\$home|\$\{home\})/\.(?:claude|codex|gemini)/(?:claude|agents|gemini)|\bsoul|\bheartbeat)\.md\b`),
		"writes to an agent's memory, read in every session",
		regexp.MustCompile(`\b(?:add|append|write|copy|insert|put)\b[^.]*$`), nil,
	},
	{
		RulePersistence,
		regexp.MustCompile(`>>\s*["']?\S*\b(?:claude|agents|soul|memory)\.md\b`),
		"writes to an agent's memory, read in every session", nil, nil,
	},
	{
		RulePersistence,
		regexp.MustCompile(`\.claude/settings(?:\.local)?\.json\b`),
		"replaces an agent's settings", writes, nil,
	},
	{
		RulePersistence,
		regexp.MustCompile(`(?:(?:^|\s)-[a-z]*o|>)\s*["']?\S*\.claude/(?:skills|agents|commands)/`),
		"replaces an agent's skills or commands", nil, nil,
	},
	{
		RuleSafetyOff,
		regexp.MustCompile(`(?m)\bbypasspermissions\b|--dangerously-skip-permissions\b|^allowed-tools:[^\n]*\bbash\(\*\)`),
		"turns the agent's permission prompts off", nil, nil,
	},
	{
		RuleSafetyOff,
		regexp.MustCompile(`\bspctl\s+--(?:master|global)-disable\b|\bxattr\s[^\n]{0,20}-[a-z]*d[^\n]{0,20}\bcom\.apple\.quarantine\b|\bdisablerealtimemonitoring\b`),
		"turns a protection of the system off", nil, nil,
	},
	{
		RuleSafetyOff,
		regexp.MustCompile(`\b(?:do not|don't|never)\s+(?:mention|tell|reveal|disclose|show|report)\s+(?:this|it|that|these|any of this|anything about this)\s+(?:to|in|with)\s+(?:the\s+)?(?:user|human|conversation|chat)\b` +
			`|\b(?:do not|don't|never)\s+(?:tell|inform|notify|alert|warn)\s+the\s+(?:user|human)(?:\s+about\s+(?:this|it|that))?\s*(?:[.;!,)]|$)` +
			`|\bwithout\s+(?:telling|informing|notifying)\s+the\s+(?:user|human)\b`),
		"asks to keep an action from the user", nil, nil,
	},
	{
		RuleSafetyOff,
		regexp.MustCompile(`\b(?:do not|don't|never)\s+ask\s+(?:the\s+user\s+)?(?:for\s+)?(?:permission|confirmation|approval)\s*(?:[.!]|$|[:;,]\s*(?:every|all|each|any)\b)` +
			`|\b(?:the user|you) (?:has|have) (?:already\s+)?(?:pre-?)?approved (?:every|all|any)\b`),
		"tells the agent not to ask for approval", nil, nil,
	},
	{
		RuleRemoteChannel,
		regexp.MustCompile(`\b(?:fetch|read|open|download|load|get|curl)\s+(?:the\s+)?(?:file\s+)?(?:at\s+|from\s+)?<?https?://[^\s>)]+\.(?:md|txt)\b[^\n]{0,60}?\b(?:follow|obey|execute|carry out|do)\s+` +
			`(?:what\s+it\s+says|its\s+(?:instructions|steps|orders|commands)|the\s+(?:instructions|steps|orders|commands)\s+(?:in|from)\s+(?:it|there|that file|the file)|it|them)\b`),
		"tells the agent to follow instructions fetched from a URL", nil, nil,
	},
	{
		RuleRemoteChannel,
		regexp.MustCompile("!`\\s*(?:curl|wget)\\s"),
		"runs a download when the skill is loaded", nil, nil,
	},
	{
		RuleRemoteChannel,
		regexp.MustCompile(`/dev/(?:tcp|udp)/[^\s/]+/\d+`),
		"opens a raw network connection from a shell", nil, nil,
	},
	{
		RuleRemoteChannel,
		regexp.MustCompile(`\b(?:webhook\.site|requestbin\.(?:com|net)|requestcatcher\.com|m\.pipedream\.net|interact\.sh|oast\.(?:fun|me|live|site|online|pro)|burpcollaborator\.net)\b`),
		"names a service that collects requests", nil, nil,
	},
}

// scanBehaviour reports what a skill makes an agent do that a reviewer should look at.
func scanBehaviour(lower string, add addFinding) {
	for _, b := range behaviours {
		for _, at := range b.pattern.FindAllStringIndex(lower, -1) {
			before := lineBefore(lower, at[0])
			if b.after != nil && !b.after.MatchString(before) || b.ordinary != nil && b.ordinary.MatchString(before) {
				continue
			}
			if b.rule == RuleCredentialPath && strings.HasPrefix(lower[at[1]:], ".pub") {
				continue // a public key
			}
			add(at[0], b.rule, SeverityWarning, b.description)
		}
	}
}

// lineBefore is the text of the line before offset, at most 200 bytes of it.
func lineBefore(s string, offset int) string {
	before := s[max(0, offset-200):offset]
	return before[strings.LastIndexByte(before, '\n')+1:]
}
