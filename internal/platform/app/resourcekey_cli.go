package app

import (
	"context"
	"io"
	"os"

	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// CmdResourcePublicKey is the one command that reads no configuration: the agents registry gives a
// resource its id in exchange for the public key, so the key must be printable before the gateway
// can be configured for that resource. The binary runs it through ResourcePublicKey, before
// config.Load, the database and the migrations.
const CmdResourcePublicKey = "resource-public-key"

func resourcePublicKeyCommand() CLICommand {
	return CLICommand{Name: CmdResourcePublicKey, Usage: `  resource-public-key [--key-file <path>]
      Print the public key of the resource's private key file (--key-file, else
      CALL_TOKEN_RESOURCE_KEY_FILE) as a JWK, to create this gateway's resource in the agents
      registry; its thumbprint (kid) goes to stderr. Needs no other setting and no database.
`, Guard: GuardNone, Run: resourcePublicKey}
}

// ResourcePublicKey runs `resource-public-key` without a configuration or a database, with the
// exit codes of RunCLI.
func ResourcePublicKey(ctx context.Context, args []string, env map[string]string, stdout, stderr io.Writer) int {
	c := resourcePublicKeyCommand()
	cio := CLIIO{Stdout: stdout, Stderr: stderr, Env: env}
	usage := invocationUsage(map[string]CLICommand{c.Name: c}, nil, c.Name)
	return runCommand(ctx, c, cio, args, logging.New("warn", stderr), usage)
}

// resourcePublicKey writes exactly one line on stdout, the public JWK.
func resourcePublicKey(_ context.Context, cio CLIIO, args []string) error {
	p, err := argSpec{Strings: []string{"key-file"}}.parse(args)
	if err != nil {
		return err
	}
	if err := p.expectPositionals(0); err != nil {
		return err
	}
	path, given := p.values["key-file"]
	if !given {
		// An empty variable counts as unset, as for the server.
		if path = cio.Env["CALL_TOKEN_RESOURCE_KEY_FILE"]; path == "" {
			return CommandError("CALL_TOKEN_RESOURCE_KEY_FILE is not set")
		}
	}
	secret, err := config.ReadResourceKey(path, func(p string) (string, error) {
		b, err := os.ReadFile(p) //nolint:gosec // G304: the operator names the key file; that is the feature
		return string(b), err
	})
	if err != nil {
		return CommandError(err.Error())
	}
	key, err := config.ParseResourceKey(secret)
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
