package app

import (
	"slices"
	"strings"
	"testing"
)

func usageTestCommands() (map[string]CLICommand, []string) {
	cmds := map[string]CLICommand{
		"create-user":  {Name: "create-user", Usage: "  create-user --sub <sub> --name <name>\n      Create a person.\n"},
		"create-token": {Name: "create-token", Usage: "  create-token <sub> --name <name>\n      Create a token.\n"},
		"license":      {Name: "license", Usage: "  license\n      Show the licence.\n"},
	}
	return cmds, []string{"create-user", "create-token", "license"}
}

// A known command given wrong arguments prints its own usage and one hint, not every command's.
func TestAKnownCommandsUsageIsItsOwn(t *testing.T) {
	cmds, order := usageTestCommands()
	got := invocationUsage(cmds, order, "create-user")
	want := "Usage: mcp-registry\n" + cmds["create-user"].Usage + msgEveryCommandHint + "\n"
	if got != want {
		t.Fatalf("usage:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "create-token") || strings.Contains(got, "license") {
		t.Fatalf("another command's usage is printed:\n%s", got)
	}
	// An extension's command gets its own usage too.
	if got := invocationUsage(cmds, order, "license"); strings.Contains(got, "create-user") || !strings.Contains(got, "Show the licence.") {
		t.Fatalf("extension usage:\n%s", got)
	}
}

// An unknown command and no command keep the usage of every command.
func TestAnUnknownOrMissingCommandGetsEveryCommandsUsage(t *testing.T) {
	cmds, order := usageTestCommands()
	full := usageOrdered(cmds, order)
	for _, name := range []string{"nope", ""} {
		got := invocationUsage(cmds, order, name)
		if got != full {
			t.Fatalf("%q: usage:\n%s\nwant:\n%s", name, got, full)
		}
		for _, c := range order {
			if !strings.Contains(got, c) {
				t.Fatalf("%q: the usage does not name %s", name, c)
			}
		}
	}
}

// HelpUsage is the usage of every command a binary has, assembled without a database or a
// configuration: the core's commands in their fixed order, then the extensions'.
func TestHelpUsageListsEveryCommandWithoutADatabase(t *testing.T) {
	ext := func(Runtime, Core) Module {
		return Module{Commands: []CLICommand{{Name: "license", Usage: "  license\n      Show the licence.\n"}}}
	}
	got, err := HelpUsage([]Extension{ext})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range append(slices.Clone(usageOrder), "license") {
		if !strings.Contains(got, "\n  "+c+" ") && !strings.Contains(got, "\n  "+c+"\n") {
			t.Errorf("the usage does not name %s:\n%s", c, got)
		}
	}
	if !strings.HasPrefix(got, "Usage: mcp-registry <command>\n") || strings.Index(got, "\n  license\n") < strings.Index(got, "\n  reset-key-check") {
		t.Errorf("usage:\n%s", got)
	}
}
