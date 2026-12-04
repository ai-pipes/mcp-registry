package config_test

import (
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func TestSessionLifetimes(t *testing.T) {
	c, err := config.Load(baseEnv(t), noFiles)
	if err != nil || c.SessionIdleHours != 12 || c.SessionMaxDays != 30 {
		t.Fatalf("defaults: %d %d %v", c.SessionIdleHours, c.SessionMaxDays, err)
	}
	c, err = config.Load(baseEnv(t).with("SESSION_IDLE_HOURS", "720").with("SESSION_MAX_DAYS", "365"), noFiles)
	if err != nil || c.SessionIdleHours != 720 || c.SessionMaxDays != 365 {
		t.Fatalf("set: %d %d %v", c.SessionIdleHours, c.SessionMaxDays, err)
	}
	for _, tc := range []struct{ name, value, msg string }{
		{"SESSION_IDLE_HOURS", "0", "must be an integer from 1 to 720"},
		{"SESSION_IDLE_HOURS", "721", "must be an integer from 1 to 720"},
		{"SESSION_MAX_DAYS", "0", "must be an integer from 1 to 365"},
		{"SESSION_MAX_DAYS", "366", "must be an integer from 1 to 365"},
		{"SESSION_MAX_DAYS", "x", "must be an integer from 1 to 365"},
	} {
		_, err := config.Load(baseEnv(t).with(tc.name, tc.value), noFiles)
		issues := issueOf(err)
		if len(issues) != 1 || issues[0].Name != tc.name || issues[0].Message != tc.msg {
			t.Errorf("%s=%s: %v", tc.name, tc.value, err)
		}
	}
	_, err = config.Load(baseEnv(t).with("SESSION_IDLE_HOURS", "49").with("SESSION_MAX_DAYS", "2"), noFiles)
	issues := issueOf(err)
	if len(issues) != 1 || issues[0].Name != "SESSION_IDLE_HOURS" || !strings.Contains(issues[0].Message, "SESSION_MAX_DAYS") {
		t.Errorf("idle over max: %v", err)
	}
	if _, err = config.Load(baseEnv(t).with("SESSION_IDLE_HOURS", "48").with("SESSION_MAX_DAYS", "2"), noFiles); err != nil {
		t.Errorf("idle equal to max: %v", err)
	}
}
