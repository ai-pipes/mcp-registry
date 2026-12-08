// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"fmt"
	"strings"
)

// Retention bounds, in days.
const (
	MinRetentionDays = 1
	MaxRetentionDays = 36500
)

// Rule keeps the records whose action starts with Prefix for Days.
type Rule struct {
	Prefix string
	Days   int
}

// ParseRetention reads "auth.=90,token.=365". An empty string is no rules. A prefix is
// non-empty and used once, days are 1..36500; the error names the offending item.
func ParseRetention(s string) ([]Rule, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var rules []Rule
	seen := map[string]bool{}
	for i, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, fmt.Errorf("item %d is empty", i+1)
		}
		prefix, days, ok := strings.Cut(item, "=")
		prefix = strings.TrimSpace(prefix)
		if !ok || prefix == "" {
			return nil, fmt.Errorf("%s: want <action prefix>=<days>", item)
		}
		n, ok := plainDays(strings.TrimSpace(days))
		if !ok || n < MinRetentionDays || n > MaxRetentionDays {
			return nil, fmt.Errorf("%s: days must be an integer from %d to %d", item, MinRetentionDays, MaxRetentionDays)
		}
		if seen[prefix] {
			return nil, fmt.Errorf("%s: prefix %q is given twice", item, prefix)
		}
		seen[prefix] = true
		rules = append(rules, Rule{Prefix: prefix, Days: n})
	}
	return rules, nil
}

// plainDays reads decimal digits without a sign or a leading zero.
func plainDays(s string) (int, bool) {
	if s == "" || len(s) > 6 || s[0] == '0' {
		return 0, false
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

// LongestRule is the rule with the longest prefix of action.
func LongestRule(rules []Rule, action string) (Rule, bool) {
	var best Rule
	found := false
	for _, r := range rules {
		if strings.HasPrefix(action, r.Prefix) && (!found || len(r.Prefix) > len(best.Prefix)) {
			best, found = r, true
		}
	}
	return best, found
}
