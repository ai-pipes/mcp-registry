// Package entry is the program both binaries run: cmd/mcp-registry (the core edition) and
// cmd/mcp-registry-ee (the enterprise edition) differ only in the Edition they hand to Main.
// It belongs to the composition level: it may import the platform, never ee/** (core-imports-ee).
package entry

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// Edition is what a binary adds to the core: its name, version, extensions and migration sets
// (app.Edition, defined in the composition so that ee/platform/eeapp can build one).
type Edition = app.Edition

func readTextFile(path string) (string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: the operator names the file (SECRETS_KEY_FILE, PGPASSWORD_FILE); that is the feature
	return string(b), err
}

// Run is the whole program except the process: no os.Exit, no signals, no global state. ctx stops
// the server (cancelled with an app.Signal cause on SIGTERM or SIGINT); env is the environment as
// a map. Exit codes: 0 stopped cleanly, 1 operation failed (configuration, start, shutdown),
// 2 bad invocation.
func Run(ctx context.Context, ed Edition, args []string, env map[string]string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "--version" {
		_, _ = fmt.Fprintln(stdout, ed.Version)
		return 0
	}
	// The image's HEALTHCHECK: before the configuration, reads only PORT (see healthcheck).
	if len(args) > 0 && args[0] == "healthcheck" {
		return healthcheck(ctx, args[1:], env, stderr)
	}
	// help, --help and -h: the usage of every command, before the configuration like --version
	// (decided cli-own-usage). The edition's commands are listed too; its extensions are built from an
	// empty environment, so a licence variable cannot refuse the help.
	if len(args) > 0 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
		return help(ed, stdout, stderr)
	}
	// Before the configuration too: the key is needed to create the resource whose id the
	// configuration then names (see app.CmdResourcePublicKey).
	if len(args) > 0 && args[0] == app.CmdResourcePublicKey {
		return app.ResourcePublicKey(ctx, args[1:], env, stdout, stderr)
	}
	// Like the TypeScript CLI, the configuration is read before the command is looked at.
	cfg, err := config.Load(env, readTextFile)
	if err != nil {
		// The text starts with "Invalid configuration:" and names variables, never values.
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if refusal := unexpectedEdition(cfg.ExpectEdition, ed.Name); refusal != "" {
		_, _ = fmt.Fprintln(stderr, "Invalid configuration:\n  "+refusal)
		return 1
	}
	var extensions []app.Extension
	if ed.Extensions != nil {
		if extensions, err = ed.Extensions(env); err != nil {
			// Reported as the configuration's errors are: the edition's settings are configuration.
			_, _ = fmt.Fprintln(stderr, "Invalid configuration:\n  "+err.Error())
			return 1
		}
	}
	if len(args) == 0 {
		return app.Run(ctx, app.Options{
			Config:        cfg,
			Version:       ed.Version,
			Edition:       ed.Name,
			Logger:        logging.New(cfg.LogLevel, stdout),
			Extensions:    extensions,
			MigrationSets: ed.MigrationSets,
		})
	}
	// The operator commands (v1.0.1:apps/server/src/platform/cli.ts): pool, migrations, key guard, then the command; see app.RunCLI.
	return app.RunCLI(ctx, app.CLIOptions{
		Config:        cfg,
		Version:       ed.Version,
		Args:          args,
		Stdin:         stdin,
		Env:           env,
		Stdout:        stdout,
		Stderr:        stderr,
		Extensions:    extensions,
		MigrationSets: ed.MigrationSets,
	})
}

// unexpectedEdition judges EXPECT_EDITION: a deployment that needs one edition's features refuses the
// other image before anything touches the database. Empty means the edition is as expected.
func unexpectedEdition(expected, name string) string {
	if expected == "" || expected == name {
		return ""
	}
	return fmt.Sprintf("EXPECT_EDITION: %s is expected, but this is the %s edition: check the image name", expected, name)
}

// help prints the usage of every command on stdout, exit 0; a failure to assemble it (a bug) is
// exit 1 with its text, which names commands, never values.
func help(ed Edition, stdout, stderr io.Writer) int {
	var extensions []app.Extension
	if ed.Extensions != nil {
		var err error
		if extensions, err = ed.Extensions(map[string]string{}); err != nil {
			_, _ = fmt.Fprintln(stderr, "error: "+err.Error())
			return 1
		}
	}
	usage, err := app.HelpUsage(extensions)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error: "+err.Error())
		return 1
	}
	_, _ = io.WriteString(stdout, usage)
	return 0
}

// Main runs the program for the process: the environment, the standard streams, the signals and
// the exit code.
func Main(ed Edition) {
	ctx, cancel := context.WithCancelCause(context.Background())
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	go watchSignals(sigs, cancel)
	os.Exit(Run(ctx, ed, os.Args[1:], environ(os.Environ()), os.Stdin, os.Stdout, os.Stderr))
}

func environ(pairs []string) map[string]string {
	env := make(map[string]string, len(pairs))
	for _, p := range pairs {
		if k, v, ok := strings.Cut(p, "="); ok {
			env[k] = v
		}
	}
	return env
}

// signalName is the name the `shutting down` record carries.
func signalName(s os.Signal) string {
	if s == syscall.SIGTERM {
		return "SIGTERM"
	}
	return "SIGINT"
}

// watchSignals cancels the context with the first signal and swallows the rest: a second signal
// during the shutdown does not start another one and does not kill the process (the shutdown has
// its own limit).
func watchSignals(sigs <-chan os.Signal, cancel context.CancelCauseFunc) {
	for s := range sigs {
		cancel(app.Signal(signalName(s))) // only the first cause is kept
	}
}
