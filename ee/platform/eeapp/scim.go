// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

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

// scimExtension is the SCIM module, whatever SCIM says. With SCIM off it is the token commands
// only (they touch only ee_scim, through the module's own pool, which opens only when one runs):
// no route, no reserved path, no record, the directory mode off; an operator creates the token
// first and then turns SCIM on. With SCIM=on, whether lic keeps scim is judged once, while the
// modules are built (the start, and every CLI run):
//
//   - allowed: the routes of /scim/v2 (Users, Groups, discovery) behind the SCIM bearer guard and then the
//     licence check (an anonymous caller gets the plain 401, which the scim_auth limiter counts;
//     an authenticated identity provider the 403) (no session guard: a session or an sk_/oat_ token never opens them), /scim
//     kept from the web UI, the token commands, and identity's directory mode on. A paid licence
//     that lapses changes nothing (License.Keeps), after a restart either: a late payment must not
//     keep a dismissed person's access. A trial that ends makes every /scim/v2 request a 403,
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
		if !s.on {
			return m
		}
		clock := rt.Clock
		if !lic.Keeps(scimFeature, clock.Now()) {
			logger := rt.Logger
			m.BeforeServing = func(context.Context) { logger.Warn(msgSCIMNotLicensed) }
			return m
		}
		core.Identity.EnableDirectoryMode()
		allowed := func() bool { return lic.Keeps(scimFeature, clock.Now()) }
		m.Routes = slices.Concat(
			scimhttp.UserRoutes(d, rt.Config.PublicURL, rt.Logger),
			scimhttp.GroupRoutes(d, rt.Config.PublicURL, rt.Logger),
			scimhttp.DiscoveryRoutes(rt.Config.PublicURL),
		)
		m.Prefixes = []httpx.Prefix{{Path: scimPrefix, Middleware: []httpx.Middleware{
			scimhttp.RequireSCIMToken(d, rt.Logger), scimhttp.RequireFeature(allowed),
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
			name, err := app.NameOption(args)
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
			if err := app.NoArguments(args); err != nil {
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
			name, err := app.NameOption(args)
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
