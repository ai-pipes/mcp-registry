// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"fmt"
	"strconv"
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
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, fmt.Errorf("empty item")
		}
		prefix, days, ok := strings.Cut(item, "=")
		prefix = strings.TrimSpace(prefix)
		if !ok || prefix == "" {
			return nil, fmt.Errorf("%s: want <action prefix>=<days>", item)
		}
		n, err := strconv.Atoi(strings.TrimSpace(days))
		if err != nil || n < MinRetentionDays || n > MaxRetentionDays {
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
