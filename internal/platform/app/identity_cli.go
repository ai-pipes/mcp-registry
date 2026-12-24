package app

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// commands are the operator commands of the identity module. The usage entries are USAGE of
// v1.0.1:apps/server/src/platform/cli-commands.ts; create-user follows the decided deviation create-user-keeps-role.
func (w identityWiring) commands() []CLICommand {
	return []CLICommand{
		{Name: "create-user", Usage: `  create-user --sub <sub> --name <name> [--admin | --member] [--group <local:name> ...]
      Create (or update) a person as their first SSO login would: member, or admin with
      --admin. Idempotent by sub. An existing person keeps their role unless --admin (promote)
      or --member (demote) is given. Each --group adds the person to that local group
      (created when missing; other memberships stay). For the smoke test and emergency access.
`, Guard: GuardWarn, Run: w.createUser},
		{Name: "rekey-user", Usage: `  rekey-user --from <sub> --to <sub>
      Change an existing person's sub from <from> to <to>, keeping their sessions, tokens,
      connections and groups. For a person created under one subject whose identity provider
      now sends another (OIDC_SUBJECT_CLAIM, SCIM externalId). A <to> already in use, a service
      account and an unknown <from> are errors.
`, Guard: GuardWarn, Run: w.rekeyUser},
		{Name: "unlink-user", Usage: `  unlink-user <sub>
      Take a person back from the identity provider (SCIM): the gateway manages them from now
      on, as they are (an enabled person stays enabled, a disabled one disabled). The identity
      provider links them again when it provisions them again.
`, Guard: GuardWarn, Run: w.unlinkUser},
		{Name: "create-token", Usage: `  create-token <sub> --name <name> [--days <days>]
      Create an API token for <sub>; prints the token and the claude mcp add command.
      The token expires after <days> days (default and maximum: API_TOKEN_MAX_DAYS).
`, Guard: GuardWarn, Run: w.createToken},
		{Name: "rotate-token", Usage: `  rotate-token <sub> --name <name> [--days <days>] [--grace-hours <hours>]
      Replace <sub>'s live tokens named <name> by a new one with the same name; prints only the
      new token. The earlier ones keep working for <hours> hours (default 24, 0 to 720), never
      past their own expiry. Fails when no live token has that name (use create-token).
`, Guard: GuardWarn, Run: w.rotateToken},
		{Name: "login-link", Usage: `  login-link <sub>
      Print a one-time sign-in link (valid 15 minutes) for an existing, enabled person. For a
      server without OIDC_*, or emergency access.
`, Guard: GuardWarn, Run: w.loginLink},
		{Name: "create-service-account", Usage: `  create-service-account --name <name> [--group <group> ...]
      Create a service account (a bot or CI job that never signs in) with exactly the given
      groups; prints its sub (svc-<name>), for create-token <sub>. A taken name is an error.
`, Guard: GuardWarn, Run: w.createServiceAccount},
		{Name: "resource-public-key", Usage: `  resource-public-key
      Print the public key of CALL_TOKEN_RESOURCE_KEY_FILE as a JWK, to register this gateway's
      resource in the agents registry; its thumbprint (kid) goes to stderr.
`, Guard: GuardNone, Run: w.resourcePublicKey},
	}
}

func out(cio CLIIO, line string) { _, _ = io.WriteString(cio.Stdout, line+"\n") }

// createUser is `create-user --sub <sub> --name <name> [--admin | --member] [--group <local:name>
// ...]`. The checks come in the reference's order: the parser, the argument count, --sub, --name;
// then the combination of the role flags and the names of --group (a usage error, before anything
// is written).
func (w identityWiring) createUser(ctx context.Context, cio CLIIO, args []string) error {
	p, err := argSpec{Strings: []string{"sub", "name"}, Bools: []string{"admin", "member"}, Lists: []string{"group"}}.parse(args)
	if err != nil {
		return err
	}
	if err := p.expectPositionals(0); err != nil {
		return err
	}
	sub, err := p.required("sub")
	if err != nil {
		return err
	}
	name, err := p.required("name")
	if err != nil {
		return err
	}
	role := idapp.RoleKeep
	switch {
	case p.flags["admin"] && p.flags["member"]:
		return UsageError("--admin and --member cannot be used together")
	case p.flags["admin"]:
		role = idapp.RoleAdmin
	case p.flags["member"]:
		role = idapp.RoleMember
	}
	for _, g := range p.lists["group"] {
		if _, derr := domain.LocalGroupName(g); derr != nil {
			return UsageError("--group must be local:<lowercase-words-with-dashes>")
		}
	}
	r, err := idapp.ProvisionUser(ctx, w.deps, idapp.ProvisionInput{Sub: sub, Name: name, Role: role, LocalGroups: p.lists["group"]})
	if err != nil {
		return err
	}
	verb := "updated"
	if r.Created {
		verb = "created"
	}
	out(cio, fmt.Sprintf("%s %s \"%s\" (sub %s, id %s)", verb, r.Role, kernel.JSTrim(name), kernel.JSTrim(sub), r.ID))
	return nil
}

// rekeyUser is `rekey-user --from <sub> --to <sub>`: the usage checks (flags, a blank value, equal
// values) come before anything is read.
func (w identityWiring) rekeyUser(ctx context.Context, cio CLIIO, args []string) error {
	p, err := argSpec{Strings: []string{"from", "to"}}.parse(args)
	if err != nil {
		return err
	}
	if err := p.expectPositionals(0); err != nil {
		return err
	}
	from, err := p.required("from")
	if err != nil {
		return err
	}
	to, err := p.required("to")
	if err != nil {
		return err
	}
	from, to = kernel.JSTrim(from), kernel.JSTrim(to)
	if from == "" || to == "" {
		return UsageError("--from and --to must not be blank")
	}
	if from == to {
		return UsageError("--from and --to must differ")
	}
	if err := idapp.RekeyUser(ctx, w.deps, from, to); err != nil {
		return err
	}
	out(cio, fmt.Sprintf("rekeyed %s -> %s", from, to))
	return nil
}

// unlinkUser is `unlink-user <sub>`: an unknown sub and a person the directory does not keep are
// not_found (exit 1).
func (w identityWiring) unlinkUser(ctx context.Context, cio CLIIO, args []string) error {
	p, err := argSpec{}.parse(args)
	if err != nil {
		return err
	}
	if err := p.expectPositionals(1); err != nil {
		return err
	}
	sub := kernel.JSTrim(p.positionals[0])
	if err := idapp.UnlinkDirectoryPersonBySub(ctx, w.deps, sub); err != nil {
		return err
	}
	out(cio, "unlinked "+sub)
	return nil
}

// createToken is `create-token <sub> --name <name> [--days <days>]`: the token is printed once,
// then the command that connects Claude Code. The audit actor is the token's owner. --days is
// checked (an integer within the domain's range) before the person is looked up.
func (w identityWiring) createToken(ctx context.Context, cio CLIIO, args []string) error {
	p, err := argSpec{Strings: []string{"name", "days"}}.parse(args)
	if err != nil {
		return err
	}
	if err := p.expectPositionals(1); err != nil {
		return err
	}
	name, err := p.required("name")
	if err != nil {
		return err
	}
	days, err := w.tokenDays(p)
	if err != nil {
		return err
	}
	principal, err := idapp.ActAs(ctx, w.deps, p.positionals[0])
	if err != nil {
		return err
	}
	// The warning is decided before the token is created: once it is stored, nothing may fail
	// before it is printed (a stored token nobody saw is a live credential no one holds).
	warning, err := w.suspensionWarning(ctx, principal.UserID, p.positionals[0])
	if err != nil {
		return err
	}
	t, err := idapp.CreateToken(ctx, w.deps, principal, idapp.CreateTokenInput{Name: name, Days: days})
	if err != nil {
		return err
	}
	// The command's output is the token itself: the one place it is shown, by an explicit Reveal.
	token := t.Token.Reveal()
	out(cio, token)
	out(cio, fmt.Sprintf(`claude mcp add --transport http mcp-registry %s --header "Authorization: Bearer %s"`,
		resolveURL(w.rt.Config.PublicURL, "/mcp"), token))
	_, _ = io.WriteString(cio.Stderr, warning)
	_, _ = io.WriteString(cio.Stderr, "The token is shown only once; store it now.\n")
	return nil
}

// suspensionWarning is the warning: line create-token and rotate-token print for a person whose
// access is suspended by a refused sign-in, or "". ActAs is permissive for such a person (the
// operator is trusted); the token is still refused until they sign in again, which the operator
// is told.
func (w identityWiring) suspensionWarning(ctx context.Context, userID, sub string) (string, error) {
	suspended, err := idapp.IsAccessSuspended(ctx, w.deps, userID)
	if err != nil || !suspended {
		return "", err
	}
	return "warning: " + sub + "'s access is suspended by a refused sign-in: this token is refused until they sign in again\n", nil
}

// rotateToken is `rotate-token <sub> --name <name> [--days <days>] [--grace-hours <hours>]`: stdout
// is the new token alone (a script redirects it into a secret file); stderr says when the replaced
// tokens stop working. The audit actor is the token's owner, as for create-token.
func (w identityWiring) rotateToken(ctx context.Context, cio CLIIO, args []string) error {
	p, err := argSpec{Strings: []string{"name", "days", "grace-hours"}}.parse(args)
	if err != nil {
		return err
	}
	if err := p.expectPositionals(1); err != nil {
		return err
	}
	name, err := p.required("name")
	if err != nil {
		return err
	}
	days, err := w.tokenDays(p)
	if err != nil {
		return err
	}
	grace := domain.DefaultRotationGrace
	if v, given := p.values["grace-hours"]; given {
		lo, hi := domain.RotationGraceHoursRange()
		n, err := strconv.Atoi(v)
		if err != nil || n < lo || n > hi {
			return UsageError(fmt.Sprintf("--grace-hours must be an integer from %d to %d", lo, hi))
		}
		grace = time.Duration(n) * time.Hour
	}
	principal, err := idapp.ActAs(ctx, w.deps, p.positionals[0])
	if err != nil {
		return err
	}
	// The warning is decided before the rotation: once it has committed, nothing may fail before
	// the new token is printed (the old ones are already cut).
	warning, err := w.suspensionWarning(ctx, principal.UserID, p.positionals[0])
	if err != nil {
		return err
	}
	t, err := idapp.RotateTokenByName(ctx, w.deps, principal, idapp.RotateTokenInput{Name: name, Days: days, Grace: grace})
	if err != nil {
		return err
	}
	// The command's output is the token itself: the one place it is shown, by an explicit Reveal.
	out(cio, t.Token.Reveal())
	_, _ = io.WriteString(cio.Stderr, warning)
	_, _ = fmt.Fprintf(cio.Stderr, "The earlier token(s) named \"%s\" stop working at %s.\n",
		name, t.OldUntil.UTC().Format("2006-01-02T15:04:05.000Z"))
	return nil
}

// tokenDays is the --days option: absent is 0 (the use case's default, API_TOKEN_MAX_DAYS); a given
// value must be a decimal integer within domain.TokenDaysRange, else a usage error (exit 2).
func (w identityWiring) tokenDays(p parsedArgs) (int, error) {
	v, given := p.values["days"]
	if !given {
		return 0, nil
	}
	lo, hi := domain.TokenDaysRange(w.deps.TokenMaxDays)
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, UsageError(fmt.Sprintf("--days must be an integer from %d to %d", lo, hi))
	}
	return n, nil
}

// createServiceAccount is `create-service-account --name <name> [--group <group> ...]`: exactly one
// line on stdout, the new account's sub. Created from the CLI it has no owner.
func (w identityWiring) createServiceAccount(ctx context.Context, cio CLIIO, args []string) error {
	p, err := argSpec{Strings: []string{"name"}, Lists: []string{"group"}}.parse(args)
	if err != nil {
		return err
	}
	if err := p.expectPositionals(0); err != nil {
		return err
	}
	name, err := p.required("name")
	if err != nil {
		return err
	}
	u, err := idapp.CreateServiceAccount(ctx, w.deps, idapp.CreateServiceAccountInput{Name: name, Groups: p.lists["group"]})
	if err != nil {
		return err
	}
	out(cio, u.OIDCSub)
	return nil
}

// loginLink is `login-link <sub>`: exactly one line on stdout, the link.
func (w identityWiring) loginLink(ctx context.Context, cio CLIIO, args []string) error {
	p, err := argSpec{}.parse(args)
	if err != nil {
		return err
	}
	if err := p.expectPositionals(1); err != nil {
		return err
	}
	if w.deps.LinksDisabled { // before the person is looked up
		return CommandError("login links are disabled (LOGIN_LINKS=off)")
	}
	l, err := idapp.IssueLoginLink(ctx, w.deps, idapp.IssueLoginLinkInput{Sub: p.positionals[0]})
	if err != nil {
		return err
	}
	out(cio, domain.LoginLinkURL(w.rt.Config.PublicURL, l.Code.Reveal()))
	return nil
}

// resourcePublicKey is `resource-public-key`: exactly one line on stdout, the public JWK.
func (w identityWiring) resourcePublicKey(_ context.Context, cio CLIIO, args []string) error {
	p, err := argSpec{}.parse(args)
	if err != nil {
		return err
	}
	if err := p.expectPositionals(0); err != nil {
		return err
	}
	t := w.rt.Config.CallTokens
	if t == nil || !t.ResourceKey.IsSet() {
		return CommandError("CALL_TOKEN_RESOURCE_KEY_FILE is not set")
	}
	key, err := config.ParseResourceKey(t.ResourceKey)
	if err != nil {
		return err
	}
	jwk, kid, err := idinfra.PublicJWK(key)
	if err != nil {
		return err
	}
	out(cio, string(jwk))
	_, _ = io.WriteString(cio.Stderr, "kid: "+kid+"\n")
	return nil
}
