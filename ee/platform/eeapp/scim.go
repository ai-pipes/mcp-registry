// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	scimapp "github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	scimdomain "github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	scimhttp "github.com/ai-pipes/mcp-registry/ee/modules/scim/http"
	"github.com/ai-pipes/mcp-registry/ee/platform/license"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// scimFeature is the licence feature SCIM provisioning needs.
const scimFeature = "scim"

// msgSCIMNotLicensed is the warn record of SCIM=on with a licence that does not allow scim at
// the start.
const msgSCIMNotLicensed = "scim: the licence does not include scim; /scim/v2 is off"

// scimPrefix is where the module's routes live; scimReserved is kept from the web UI with them.
const (
	scimPrefix   = "/scim/v2"
	scimReserved = "/scim"
)

// scimSettings are SCIM (on or off, default off) and SCIM_GROUP_NAME (displayName, the default,
// or externalId: which attribute of a Group names it in its members' groups).
type scimSettings struct {
	on        bool
	groupName string
}

// scimSettingsOf reads the settings exactly (empty is the default); another value is a
// configuration error naming the variable, never its value.
func scimSettingsOf(env map[string]string) (scimSettings, error) {
	s := scimSettings{groupName: scimdomain.GroupNameDisplayName}
	switch env["SCIM"] {
	case "", "off":
	case "on":
		s.on = true
	default:
		return scimSettings{}, config.Issue{Name: "SCIM", Message: "must be on or off"}
	}
	switch v := env["SCIM_GROUP_NAME"]; v {
	case "":
	case scimdomain.GroupNameDisplayName, scimdomain.GroupNameExternalID:
		s.groupName = v
	default:
		return scimSettings{}, config.Issue{Name: "SCIM_GROUP_NAME", Message: "must be displayName or externalId"}
	}
	return s, nil
}

// scimExtension is the SCIM module (SCIM=on). Whether lic allows scim is judged once, while the
// modules are built (the start, and every CLI run):
//
//   - allowed: the routes of /scim/v2 (Users, Groups, discovery) behind the licence check and the
//     SCIM bearer guard (no session guard: a session or an sk_/oat_ token never opens them), /scim
//     kept from the web UI, the token commands, and identity's directory mode on. A licence that
//     stops allowing scim later (expired past its grace) makes every /scim/v2 request a 403,
//     judged on rt.Clock per request; the directory mode stays on until a restart.
//   - not allowed: the token commands only (an operator may prepare a token before the licence
//     arrives; they touch only ee_scim) and one warn record before serving; no route, no
//     reserved path, the directory mode off.
//
// The module's own pool (scimPool) opens on first use and is closed as the module's Closer, on the
// server and in the CLI.
func scimExtension(s scimSettings, lic *license.License) app.Extension {
	return func(rt app.Runtime, core app.Core) app.Module {
		pool := newSCIMPool(rt.Config)
		d := scimDeps(rt, pool)
		d.People = core.Identity
		d.GroupName = s.groupName
		m := app.Module{Commands: scimCommands(d), Closers: []func(context.Context) error{pool.Close}}
		clock := rt.Clock
		if !lic.Allows(scimFeature, clock.Now()) {
			logger := rt.Logger
			m.BeforeServing = func(context.Context) { logger.Warn(msgSCIMNotLicensed) }
			return m
		}
		core.Identity.EnableDirectoryMode()
		allowed := func() bool { return lic.Allows(scimFeature, clock.Now()) }
		m.Routes = slices.Concat(
			scimhttp.UserRoutes(d, rt.Config.PublicURL, rt.Logger),
			scimhttp.GroupRoutes(d, rt.Config.PublicURL, rt.Logger),
			scimhttp.DiscoveryRoutes(rt.Config.PublicURL),
		)
		m.Prefixes = []httpx.Prefix{{Path: scimPrefix, Middleware: []httpx.Middleware{
			scimhttp.RequireFeature(allowed), scimhttp.RequireSCIMToken(d, rt.Logger),
		}}}
		m.Reserved = []string{scimReserved}
		return m
	}
}

// scimCommands are the SCIM token commands (GuardWarn: they seal nothing). Their audit records
// carry via cli from RunCLI's context.
func scimCommands(d scimapp.Deps) []app.CLICommand {
	return []app.CLICommand{
		{Name: "create-scim-token", Usage: `  create-scim-token --name <name>
      Create a bearer token for an identity provider's SCIM client (/scim/v2) and print it as the
      only line of stdout. It is shown once; only its SHA-256 is kept.
`, Run: func(ctx context.Context, cio app.CLIIO, args []string) error {
			name, err := nameOption(args)
			if err != nil {
				return err
			}
			token, err := scimapp.CreateToken(ctx, d, name)
			if err != nil {
				return err
			}
			_, err = io.WriteString(cio.Stdout, token.Reveal()+"\n")
			return err
		}},
		{Name: "list-scim-tokens", Usage: `  list-scim-tokens
      List the SCIM tokens, live and revoked, one per line: name, created, last used, state.
`, Run: func(ctx context.Context, cio app.CLIIO, args []string) error {
			if err := noArguments(args); err != nil {
				return err
			}
			tokens, err := scimapp.ListTokens(ctx, d)
			if err != nil {
				return err
			}
			var b strings.Builder
			for _, t := range tokens {
				fmt.Fprintf(&b, "%s\tcreated %s\tlast used %s\t%s\n", t.Name, stamp(&t.CreatedAt), stampOr(t.LastUsedAt, "never"), stateOf(t))
			}
			_, err = io.WriteString(cio.Stdout, b.String())
			return err
		}},
		{Name: "revoke-scim-token", Usage: `  revoke-scim-token --name <name>
      Revoke the live SCIM token of that name at once; the name may then be used again.
`, Run: func(ctx context.Context, cio app.CLIIO, args []string) error {
			name, err := nameOption(args)
			if err != nil {
				return err
			}
			if err := scimapp.RevokeToken(ctx, d, name); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cio.Stdout, "revoked the SCIM token %q\n", strings.TrimSpace(name))
			return err
		}},
	}
}

func stamp(t *time.Time) string { return t.UTC().Format(time.RFC3339) }

func stampOr(t *time.Time, none string) string {
	if t == nil {
		return none
	}
	return stamp(t)
}

func stateOf(t scimapp.TokenSummary) string {
	if t.RevokedAt != nil {
		return "revoked " + stamp(t.RevokedAt)
	}
	return "live"
}

// nameOption reads `--name <value>` or `--name=<value>` and nothing else, with the core CLI's
// texts for the refusals (usage errors, exit 2).
func nameOption(args []string) (string, error) {
	var name string
	var positionals int
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			positionals += len(args) - i - 1
			i = len(args)
		case arg == "--name" || strings.HasPrefix(arg, "--name="):
			v, hasValue := strings.CutPrefix(arg, "--name=")
			if !hasValue {
				if i+1 == len(args) {
					return "", app.UsageError("Option '--name <value>' argument missing")
				}
				i++
				v = args[i]
			}
			name = v
		case isOptionLike(arg):
			return "", unknownOption(arg)
		default:
			positionals++
		}
	}
	if positionals > 0 {
		return "", expected0(positionals)
	}
	if name == "" {
		return "", app.UsageError("--name is required")
	}
	return name, nil
}

// noArguments refuses any argument.
func noArguments(args []string) error {
	positionals := 0
	for i, arg := range args {
		if arg == "--" {
			positionals += len(args) - i - 1
			break
		}
		if isOptionLike(arg) {
			return unknownOption(arg)
		}
		positionals++
	}
	if positionals > 0 {
		return expected0(positionals)
	}
	return nil
}

func expected0(n int) error {
	return app.UsageError("expected 0 argument(s), got " + strconv.Itoa(n))
}

func isOptionLike(arg string) bool { return len(arg) > 1 && strings.HasPrefix(arg, "-") }

// unknownOption is the core CLI's refusal of an unknown option: it names only the option.
func unknownOption(arg string) error {
	name := arg
	if strings.HasPrefix(arg, "--") {
		name, _, _ = strings.Cut(arg, "=")
	} else {
		_, size := utf8.DecodeRuneInString(arg[1:])
		name = arg[:1+size]
	}
	return app.UsageError("Unknown option '" + name + "'. To specify a positional argument starting with a '-', " +
		"place it at the end of the command after '--', as in '-- \"" + name + "\"")
}
