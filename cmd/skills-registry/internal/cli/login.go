package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

// loginCmd is `login <url>`: reads the token (no echo on a terminal), checks it with
// GET /api/folders (the token routes have no "who am I") and saves the connection. Only API tokens
// (sk_...) are accepted: the registry exempts only those from its same-origin check.
func loginCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, nil, 1, 1)
	if err != nil {
		return 0, err
	}
	server, err := normalizeServerURL(p.positionals[0])
	if err != nil {
		return 0, err
	}
	secret, err := env.ReadSecret("Token: ")
	if err != nil {
		return 0, err
	}
	token := strings.TrimSpace(secret)
	if token == "" {
		return 0, usage.Errorf("no token given")
	}
	if !strings.HasPrefix(token, "sk_") {
		return 0, usage.Errorf("expected an API token (sk_...) from the My agents page")
	}
	c := Connection{URL: server, Token: token}
	if _, err := env.client(c).ListFolders(ctx, "active"); err != nil {
		return 0, err
	}
	if err := saveConnection(env, c); err != nil {
		return 0, err
	}
	_, _ = fmt.Fprintf(env.Stdout, "logged in to %s\n", safe(server))
	return 0, nil
}

// logoutCmd is `logout`: removes the saved connection (the environment variables are not affected).
func logoutCmd(_ context.Context, args []string, env *Env) (int, error) {
	if _, err := parseArgs(args, nil, 0, 0); err != nil {
		return 0, err
	}
	deleted, err := deleteConnection(env)
	if err != nil {
		return 0, err
	}
	msg := "not logged in"
	if deleted {
		msg = "logged out"
	}
	_, _ = fmt.Fprintln(env.Stdout, msg)
	return 0, nil
}
