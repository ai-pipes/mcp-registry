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
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
)

// Edition is what a binary adds to the core: its name, the modules it adds and its migration sets.
type Edition struct {
	// Name is "core" or "ee"; the `starting` record carries it as `edition`.
	Name string
	// Version is the build's version (main's -X main.version), printed by --version.
	Version string
	// Extensions returns the modules the edition adds, read from the environment after the
	// configuration loaded; nil means none. An error is reported like a configuration error.
	Extensions func(env map[string]string) ([]app.Extension, error)
	// MigrationSets are applied after the core's, in this order.
	MigrationSets []migrate.Set
}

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
	// Like the TypeScript CLI, the configuration is read before the command is looked at.
	cfg, err := config.Load(env, readTextFile)
	if err != nil {
		// The text starts with "Invalid configuration:" and names variables, never values.
		_, _ = fmt.Fprintln(stderr, err.Error())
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
