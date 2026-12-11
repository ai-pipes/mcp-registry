package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/crypto"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/migrations"
)

// usageOrder is the fixed order of the commands in the usage text (the order of USAGE in
// v1.0.1:apps/server/src/platform/cli-commands.ts, with rotate-token of 2.2 after create-token and
// create-service-account of 2.2 after login-link); registered commands not listed follow by name.
var usageOrder = []string{
	"create-user", "rekey-user", "unlink-user", "create-token", "rotate-token", "login-link", "create-service-account", "create-server", "sync", "reindex",
	"rotate-secrets-key", "reset-key-check",
}

// usageFor is the usage text of the registered commands: a header, then each command's Usage entry
// in usageOrder. With no command at all it is the text of the server before the operator commands
// arrived.
func usageFor(cmds map[string]CLICommand) string { return usageOrdered(cmds, nil) }

// usageOrdered is usageFor where the commands outside usageOrder (an extension's) follow in the
// order they were registered (the assembled list), or by name when that order is not given.
func usageOrdered(cmds map[string]CLICommand, registered []string) string {
	if len(cmds) == 0 {
		return "Usage: mcp-registry\n       mcp-registry --version\n" +
			"  Without a command the server starts. Operator commands arrive in a later release.\n"
	}
	var b strings.Builder
	b.WriteString("Usage: mcp-registry <command>\n       mcp-registry --version\n       mcp-registry help (this text; also --help, -h)\n       mcp-registry (the server starts)\n" +
		"       mcp-registry healthcheck (no configuration needed: exit 0 when GET /healthz on 127.0.0.1:$PORT answers 200)\n\n")
	for _, n := range usageOrder {
		if c, ok := cmds[n]; ok {
			b.WriteString(c.Usage)
		}
	}
	var rest []string
	if registered != nil {
		for _, n := range registered {
			if !slices.Contains(usageOrder, n) {
				rest = append(rest, n)
			}
		}
	} else {
		for n := range cmds {
			if !slices.Contains(usageOrder, n) {
				rest = append(rest, n)
			}
		}
		slices.Sort(rest)
	}
	for _, n := range rest {
		b.WriteString(cmds[n].Usage)
	}
	return b.String()
}

// msgEveryCommandHint ends the usage of one command: how to see the usage of every command (an
// unknown command prints it).
const msgEveryCommandHint = `Run "mcp-registry help" to see every command.`

// invocationUsage is the usage printed after a bad invocation of the command name: a known
// command's own usage and msgEveryCommandHint (decided cli-own-usage); for an unknown command or
// none, the usage of every command. The one place that chooses which usage a refusal prints.
func invocationUsage(cmds map[string]CLICommand, registered []string, name string) string {
	c, ok := cmds[name]
	if !ok {
		return usageOrdered(cmds, registered)
	}
	return "Usage: mcp-registry\n" + c.Usage + msgEveryCommandHint + "\n"
}

// helpEnv is the placeholder configuration HelpUsage builds the modules with: the three required
// variables, no real database, address or key (the key is 32 zero bytes, never used).
var helpEnv = map[string]string{
	"DATABASE_URL": "postgres://help/help",
	"PUBLIC_URL":   "http://localhost:3000",
	"SECRETS_KEY":  "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
}

// HelpUsage is the usage of every command of a binary (the core's and its extensions'), for `help`,
// `--help` and `-h` (decided cli-own-usage). It needs neither the configuration nor the database:
// the commands are registered by module constructors, which do no I/O, so they are built here from
// the Runtime of placeholder settings (helpEnv, every other setting at its default) and no pool, only
// to read their names and usage texts; none of them runs, nothing is sealed or connected.
func HelpUsage(ext []Extension) (string, error) {
	cfg, err := config.Load(helpEnv, func(string) (string, error) { return "", errors.New("no file") })
	if err != nil {
		return "", err
	}
	rt, err := newRuntime(cfg, slog.New(slog.DiscardHandler), nil, "")
	if err != nil {
		return "", err
	}
	asm, err := assemble(modules(rt, ext...))
	if err != nil {
		return "", err
	}
	return usageOrdered(asm.commands, asm.commandOrder), nil
}

// UsageErr is a bad invocation: `error: <msg>`, the command's usage, exit 2.
type UsageErr struct{ Msg string }

func (e *UsageErr) Error() string { return e.Msg }

// UsageError is a UsageErr with msg.
func UsageError(msg string) error { return &UsageErr{Msg: msg} }

// CommandErr is an operation that failed for a reason the operator can fix: `error: <msg>`,
// exit 1, no usage.
type CommandErr struct{ Msg string }

func (e *CommandErr) Error() string { return e.Msg }

// CommandError is a CommandErr with msg.
func CommandError(msg string) error { return &CommandErr{Msg: msg} }

// exitFor maps what a command returned to what the operator sees and the exit code, mirroring
// runCli in v1.0.1:apps/server/src/platform/cli-commands.ts: a usage error is exit 2 with the usage (the command's own,
// invocationUsage), a command error and a domain
// error are exit 1. Any other error is `error: unexpected failure` and exit 1: the TypeScript CLI
// lets it escape as a stack trace, this one never prints the text of an unexpected error (it may
// quote values).
func exitFor(err error, stderr io.Writer, usage string, logger *slog.Logger) int {
	var usageErr *UsageErr
	var commandErr *CommandErr
	switch {
	case err == nil:
		return 0
	case errors.As(err, &usageErr):
		_, _ = io.WriteString(stderr, "error: "+usageErr.Msg+"\n"+usage)
		return 2
	case errors.As(err, &commandErr):
		_, _ = io.WriteString(stderr, "error: "+commandErr.Msg+"\n")
		return 1
	}
	if de, ok := kernel.AsDomainError(err); ok {
		_, _ = io.WriteString(stderr, "error: "+de.Code+": "+de.Message+"\n")
		return 1
	}
	// Type and neutral label only: the message may quote values.
	logger.Error("command failed", logging.ErrAttr(err))
	_, _ = io.WriteString(stderr, "error: unexpected failure\n")
	return 1
}

// runCommand runs a command and turns a panic into an error record with the call frames (never
// the value, which may carry a secret) and the unexpected-failure line, exit 1: an unrecovered
// panic would end the process with Go's exit code 2, the code of a bad invocation.
func runCommand(ctx context.Context, c CLICommand, cio CLIIO, args []string, logger *slog.Logger, usage string) (code int) {
	defer func() {
		if recover() != nil {
			logger.Error("command panicked", "stack", logging.PanicFrames())
			_, _ = io.WriteString(cio.Stderr, "error: unexpected failure\n")
			code = 1
		}
	}()
	return exitFor(c.Run(ctx, cio, args), cio.Stderr, usage, logger)
}

// msgKeyMismatchWarning is the one warning line printed before a command when the stored key
// check is not opened by the configured keys (guardKey in v1.0.1:apps/server/src/platform/cli-commands.ts).
const msgKeyMismatchWarning = `warning: SECRETS_KEY does not match the data in this database. See "Recovering from a key mismatch" in the README.`

// msgKeyMismatchRefusal is what a GuardRefuse command gets instead of running (create-server).
const msgKeyMismatchRefusal = `error: SECRETS_KEY does not match the data in this database; refusing to seal a new secret with it. See "Recovering from a key mismatch" in the README.`

// CLIOptions configures RunCLI.
type CLIOptions struct {
	Config  config.Config
	Version string
	// Args is the command and its arguments (never empty: no command starts the server).
	Args           []string
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Env            map[string]string // the process environment, for commands that read a variable

	// Extensions: see Options.Extensions.
	Extensions []Extension

	// MigrationSets: see Options.MigrationSets.
	MigrationSets []migrate.Set

	// Seam for tests in this package.
	modules func(Runtime) []Module // replaces modules (a stub module); nil means modules
}

// RunCLI runs one operator command and returns the exit code: 0 done, 1 the operation failed
// (database, migrations, the command), 2 bad invocation. The order is that of v1.0.1:apps/server/src/platform/cli.ts, with
// the enterprise guard added: the configuration (already loaded by the caller), the pool, the
// enterprise downgrade guard (core only; before any migration), the migrations, then the command is
// looked up (an unknown one is exit 2 with the usage of every command), the key guard (read-only; a mismatch is one
// `warning:` line on stderr and the command still runs), and the command. The CLI never starts the
// HTTP server, the outbox worker, the scheduler or FirstStart, and closes the pool before it
// returns. Logs go to stderr at warn and above, command output to stdout.
func RunCLI(ctx context.Context, o CLIOptions) int {
	// What a command audits says it came from the command line (Via cli).
	ctx = kernel.WithAuditVia(ctx, kernel.AuditViaCLI)
	name, args := "", []string(nil)
	if len(o.Args) > 0 {
		name, args = o.Args[0], o.Args[1:]
	}
	fail := func(msg string) int {
		_, _ = fmt.Fprintln(o.Stderr, "error: "+msg)
		return 1
	}

	cfg := o.Config
	openCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	pool, err := db.Open(openCtx, cfg.DatabaseURL.Reveal(), databasePassword(cfg), db.Options{MaxConns: cfg.DBPoolMax}) // no statement timeout: reindex and rotate-secrets-key are long on purpose
	cancel()
	if err != nil {
		return fail(err.Error()) // db.Open's text never quotes the address or a password
	}
	defer pool.Close()

	logger := logging.New(cliLogLevel(cfg.LogLevel), o.Stderr)
	switch v, err := eeGuardVerdict(ctx, pool, o.MigrationSets, cfg.AllowEEDowngrade); {
	case err != nil:
		return fail("cannot read the enterprise restrictions")
	case v == eeRefuse:
		return fail(msgEERestrictions)
	case v == eeWarn:
		logger.Warn(msgEEDowngradeAllowed)
	}

	if _, err := migrate.Run(ctx, pool, append([]migrate.Set{{Name: migrate.CoreSet, Files: migrations.FS}}, o.MigrationSets...)...); err != nil {
		var newer *migrate.NewerDatabaseError
		var failed *migrate.MigrationError
		var badSet *migrate.SetError
		if errors.As(err, &newer) || errors.As(err, &failed) || errors.As(err, &badSet) {
			return fail(err.Error()) // written for the operator, carries no data
		}
		return fail("migrations failed")
	}

	rt, err := newRuntime(cfg, logger, pool, o.Version)
	if err != nil {
		return fail("cannot build the runtime")
	}
	asm, err := assemble(modulesOf(o.modules, rt, o.Extensions))
	if err != nil {
		return fail(err.Error())
	}

	// What the modules built (the embedder's native session) is released when the command is
	// done, whatever it returned.
	defer closeModules(logger, asm.closers)

	command, ok := asm.commands[name]
	if !ok {
		reason := "no command given"
		if name != "" {
			// The name is printed raw between double quotes, as the TypeScript template string does.
			reason = `unknown command "` + name + `"`
		}
		_, _ = io.WriteString(o.Stderr, "error: "+reason+"\n"+invocationUsage(asm.commands, asm.commandOrder, name))
		return 2
	}

	if command.Guard != GuardNone {
		verdict, err := crypto.Inspect(ctx, pool, crypto.NewKeys(cfg.SecretsKey.Reveal(), cfg.SecretsKeyOld.Reveal()))
		if err != nil {
			return fail("secrets key check failed")
		}
		if verdict == crypto.KeyCheckMismatch {
			if command.Guard == GuardRefuse {
				_, _ = fmt.Fprintln(o.Stderr, msgKeyMismatchRefusal)
				return 1
			}
			_, _ = fmt.Fprintln(o.Stderr, msgKeyMismatchWarning)
		}
	}
	stdin := o.Stdin
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	cio := CLIIO{Stdin: stdin, Stdout: o.Stdout, Stderr: o.Stderr, Env: o.Env, Terminal: terminalOf(stdin)}
	return runCommand(ctx, command, cio, args, logger, invocationUsage(asm.commands, asm.commandOrder, name))
}

// closeModules runs the modules' closers after a command; a failure is logged and does not change
// the command's exit code (the work is done).
func closeModules(logger *slog.Logger, closers []func(context.Context) error) {
	if len(closers) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownLimit)
	defer cancel()
	if err := stopAllThenClose(ctx, nil, closers); err != nil {
		logger.Error("closing the modules failed", logging.ErrAttr(err))
	}
}

// cliLogLevel keeps the CLI quiet: the server's default info becomes warn (v1.0.1:apps/server/src/platform/cli.ts).
func cliLogLevel(level string) string {
	if level == "info" {
		return "warn"
	}
	return level
}
