package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

var listOpts = []opt{{name: "folder", kind: stringOpt}}

// listCmd is `list [--folder <slug>]`: the active skills.
func listCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, listOpts, 0, 0)
	if err != nil {
		return 0, err
	}
	return listSkills(ctx, env, registry.ListQuery{Folder: p.strings["folder"]})
}

// searchCmd is `search <query>... [--folder <slug>]`: the active skills ranked by the registry's
// search; the words are joined with spaces.
func searchCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, listOpts, 1, -1)
	if err != nil {
		return 0, err
	}
	q := strings.TrimSpace(strings.Join(p.positionals, " "))
	if q == "" {
		return 0, usage.Errorf("missing search query")
	}
	return listSkills(ctx, env, registry.ListQuery{Folder: p.strings["folder"], Q: q})
}

func listSkills(ctx context.Context, env *Env, q registry.ListQuery) (int, error) {
	c, err := requireConnection(env)
	if err != nil {
		return 0, err
	}
	skills, err := env.client(c).List(ctx, registry.KindSkill, q)
	if err != nil {
		return 0, err
	}
	printSummaries(env, skills)
	return 0, nil
}

// printSummaries prints one artifact per line: <slug>\tv<version>\t<folder>\t<description>, with
// "-" in place of v<version> while nothing is published; control characters become '?'.
func printSummaries(env *Env, list []registry.Summary) {
	for _, s := range list {
		version := "-"
		if s.Version != nil {
			version = "v" + strconv.Itoa(*s.Version)
		}
		_, _ = fmt.Fprintf(env.Stdout, "%s\t%s\t%s\t%s\n", safe(s.Slug), version, safe(s.Folder.Slug), safe(s.Description))
	}
}
