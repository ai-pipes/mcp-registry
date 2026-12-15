package cli

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
)

// maxShownFindings is how many findings a command prints; the web UI has the rest.
const maxShownFindings = 10

// printChecks warns, on stderr, of what the registry's content checks found in a version; nothing
// when they found nothing or the registry has none. It never changes the exit code.
func printChecks(env *Env, slug string, c *registry.Checks) {
	if c == nil || len(c.Findings) == 0 {
		return
	}
	_, _ = fmt.Fprintf(env.Stderr, "warning: content checks of %s: %d high, %d warning(s); read the files before you use them\n", safe(slug), c.High, c.Warnings)
	for _, f := range c.Findings[:min(len(c.Findings), maxShownFindings)] {
		at := visible(f.Path)
		if f.Line != nil {
			at += fmt.Sprintf(":%d", *f.Line)
		}
		_, _ = fmt.Fprintf(env.Stderr, "  %s %s: %s (%s)\n", visible(f.Severity), at, visible(f.Description), visible(f.Rule))
	}
	if more := c.High + c.Warnings - maxShownFindings; more > 0 {
		_, _ = fmt.Fprintf(env.Stderr, "  and %d more\n", more)
	}
}

// warnChecks asks for the content checks of an installed version and prints them. The files are
// written already: checks that cannot be read are a warning, never a failure.
func warnChecks(ctx context.Context, env *Env, client *registry.Client, kind registry.Kind, slug string, version int) {
	c, err := client.Checks(ctx, kind, slug, version)
	if ctx.Err() != nil {
		return // Ctrl-C
	}
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "warning: cannot read the content checks of %s: %s\n", safe(slug), safe(err.Error()))
		return
	}
	printChecks(env, slug, c)
}

// visible is safe with the characters a terminal does not show spelled as code points ("[U+202E]").
func visible(s string) string {
	var b strings.Builder
	for _, r := range safe(s) {
		if unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point, unicode.Zl, unicode.Zp) {
			fmt.Fprintf(&b, "[U+%04X]", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
