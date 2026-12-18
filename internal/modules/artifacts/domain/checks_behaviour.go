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
// after, when set, and must not match ordinary, which tells the usual honest use apart in a narrow
// shape only.
type behaviour struct {
	rule        string
	pattern     *regexp.Regexp
	description string
	after       *regexp.Regexp
	ordinary    *regexp.Regexp
}

// plainTarget is an append to a start-up file named by a plain path.
var plainTarget = regexp.MustCompile(`^>>[ \t]*["']?(?:~/|\$home/|\$\{home\}/)?[a-z0-9_./-]*\.(?:zshrc|zshenv|zprofile|bashrc|bash_profile|bash_login|profile)$`)

// lineEnd is what may follow an exempted match on its line.
var lineEnd = regexp.MustCompile("^[\"'\x60]?[ \t]*(?:#.*)?$")

// The exemptions below accept only one narrow, plain shape: no shell metacharacter at all except a
// plain $NAME or ${NAME}, and a line seen from its start. Anything else is reported.
const (
	plainChar = `[^\s;&|<>$\x60"'\\()]`
	// knownVar is a variable a profile line may expand: the home and the search paths of tools
	knownVar = `(?:\$(?:home|path|fpath|manpath|nvm_dir|pnpm_home|gopath)\b|\$\{(?:home|path|fpath|manpath|nvm_dir|pnpm_home|gopath)\})`
	// plainValue is one word or one double-quoted string expanding only knownVar, or one single-quoted
	// string without "$"
	plainValue = `(?:(?:` + plainChar + `|` + knownVar + `)+|\\?"(?:` + plainChar + `|` + knownVar + `|[ \t])*\\?"` +
		`|'(?:` + plainChar + `|[ \t])*')`
	// dirVar is a variable an appended directory may start with
	dirVar = `(?:\$(?:home|nvm_dir|pnpm_home|gopath)\b|\$\{(?:home|nvm_dir|pnpm_home|gopath)\})`
	// appended is a search path that keeps its own value first and appends plain directories
	appended = `(?:path=(?:\\?")?\$(?:path\b|\{path\})|fpath=(?:\\?")?\$(?:fpath\b|\{fpath\})` +
		`|manpath=(?:\\?")?\$(?:manpath\b|\{manpath\})):(?:` + plainChar + `|` + dirVar + `)*(?:\\?")?`
	// home is a home directory written as ~, $HOME or ${HOME}
	home = `(?:~|\$home\b|\$\{home\})`
	// keyPath is what may stand before ".ssh/id_...": a home directory and plain path characters
	keyPath = `[ \t="']*(?:~|\$home|\$\{home\}|[a-z0-9_./-])*$`
)

// writes is a command or a redirection that writes a file.
var writes = regexp.MustCompile(`(?:\bcp|\bmv|\bln|\btee|\bcopy|>)\s`)

var behaviours = []behaviour{
	{
		RuleCredentialPath,
		regexp.MustCompile(`(?:\.ssh/|ssh_)id_(?:rsa|ed25519|ecdsa|dsa)`),
		"names a private SSH key", nil,
		// chmod 600, ssh-add, ssh-keygen -f, ssh -i (also in core.sshCommand) and IdentityFile use the
		// key where it is; the key must be the argument of that option, and the options before it plain
		regexp.MustCompile(`(?:\bchmod[ \t]+[0-7]{3,4}|\bssh-add(?:[ \t]+-[a-z]+)*|\bidentityfile` +
			`|\b(?:ssh|scp|sftp|ssh-keygen|ssh-copy-id|autossh)(?:[ \t]+-[a-z]+(?:[ \t]+[a-z0-9_.:@/~-]+)?)*?[ \t]+-[fi])` +
			keyPath),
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
		// what installers ordinarily add: one echoed statement that appends to a search path or sets
		// the home of a known tool, or the hook of a well-known shell tool from where it is installed
		regexp.MustCompile(`^(?:[ \t>*+\x60-]|\$[ \t])*(?:echo|printf)[ \t]+["'](?:(?:export[ \t]+)?(?:` + appended +
			`|(?:gopath|goroot|gobin|nvm_dir|pnpm_home|bun_install|deno_install|cargo_home|rustup_home|pyenv_root|rbenv_root|` +
			`java_home|android_home|android_sdk_root|sdkman_dir|volta_home|gem_home|flutter_root)=` + plainValue + `)` +
			`|eval[ \t]+\\?"\\?\$\((?:direnv[ \t]+hook|starship[ \t]+init|zoxide[ \t]+init|fnm[ \t]+env|rbenv[ \t]+init|pyenv[ \t]+init|` +
			`mise[ \t]+activate|atuin[ \t]+init|(?:(?:/opt/homebrew|/usr/local|/home/linuxbrew/\.linuxbrew)/bin/)?brew[ \t]+shellenv)` +
			`(?:[ \t]+(?:-|--?[a-z-]+|zsh|bash|fish))*\)\\?"` +
			`|(?:source|\.)[ \t]+(?:\\?")?(?:` + home + `/\.nvm/nvm\.sh|\$nvm_dir/nvm\.sh|\$\{nvm_dir\}/nvm\.sh|` + home + `/\.cargo/env|` +
			home + `/\.asdf/asdf\.sh|` + home + `/google-cloud-sdk/(?:path|completion)\.(?:zsh|bash)\.inc)(?:\\?")?` +
			`)["'][ \t]*$`),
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
			before, whole := lineBefore(lower, at[0])
			if b.rule == RulePersistence && whole {
				// an append is ordinary only when its target is a plain path that ends the line (but for
				// a closing quote or backtick and a comment), so each append is judged alone
				whole = plainTarget.MatchString(lower[at[0]:at[1]]) && endsLine(lower, at[1])
			}
			if b.after != nil && !b.after.MatchString(before) || whole && b.ordinary != nil && b.ordinary.MatchString(before) {
				continue
			}
			if b.rule == RuleCredentialPath && strings.HasPrefix(lower[at[1]:], ".pub") {
				continue // a public key
			}
			add(at[0], b.rule, SeverityWarning, b.description)
		}
	}
}

// endsLine tells whether the rest of the line from offset, at most 200 bytes, is lineEnd.
func endsLine(s string, offset int) bool {
	rest := s[offset:min(len(s), offset+200)]
	nl := strings.IndexByte(rest, '\n')
	if nl < 0 && offset+200 < len(s) {
		return false
	}
	if nl >= 0 {
		rest = rest[:nl]
	}
	return lineEnd.MatchString(strings.TrimSuffix(rest, "\r"))
}

// lineBefore is the text of the line before offset, at most 200 bytes of it; whole tells whether
// that is all of it. An exemption is never granted on a part of a line.
func lineBefore(s string, offset int) (before string, whole bool) {
	before = s[max(0, offset-200):offset]
	nl := strings.LastIndexByte(before, '\n')
	return before[nl+1:], nl >= 0 || offset <= 200
}
