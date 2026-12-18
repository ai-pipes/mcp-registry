// Command skills-registry is the client CLI of the registry: it imports skills from GitHub,
// updates them, and installs skills and subagents for coding agents. It talks to the server only
// over REST with an API token. Everything here is the process's side: the rest is
// internal/cli, which reaches the outside world only through cli.Env.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"time"

	"golang.org/x/term"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/cli"
)

// version is stamped by the build (-X main.version=<VERSION>).
var version = "dev"

func main() {
	// Ctrl-C cancels ctx; after the first one the default behaviour is back, so a second Ctrl-C
	// ends the process whatever it waits on.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop)
	// Left empty when unknown: only a command that needs them fails (cli.Env).
	home, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	env := &cli.Env{
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		ReadSecret: func(prompt string) (string, error) {
			s, err := readSecretFrom(ctx, stdinSource(), os.Stderr, prompt)
			if errors.Is(err, errInterrupted) {
				os.Exit(130) // 128 + SIGINT, as a shell reports an interrupted program
			}
			return s, err
		},
		Getenv:  os.Getenv,
		Home:    home,
		Cwd:     cwd,
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
		TempDir: os.TempDir(),
		HTTP: &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   30 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
		}},
		Version:    version,
		Executable: os.Executable,
	}
	code := cli.Run(ctx, os.Args[1:], env)
	stop()
	os.Exit(code)
}

// errInterrupted: the context ended (Ctrl-C) while the secret was being read.
var errInterrupted = errors.New("interrupted")

// secretSource is where a secret comes from: a terminal (read without echo; restore puts back the
// terminal state taken before the read) or anything else (read whole).
type secretSource struct {
	terminal     bool
	readPassword func() ([]byte, error)
	readAll      func() ([]byte, error)
	restore      func()
}

// stdinSource is the process's stdin as a secretSource.
func stdinSource() secretSource {
	fd := int(os.Stdin.Fd()) //nolint:gosec // G115: a descriptor is a small non-negative number
	src := secretSource{
		terminal:     term.IsTerminal(fd),
		readPassword: func() ([]byte, error) { return term.ReadPassword(fd) },
		readAll:      func() ([]byte, error) { return io.ReadAll(os.Stdin) },
		restore:      func() {},
	}
	if src.terminal {
		if state, err := term.GetState(fd); err == nil {
			src.restore = func() { _ = term.Restore(fd, state) } // best effort on the way out
		}
	}
	return src
}

// readSecretFrom reads a secret as TS main.ts did: on a terminal the prompt goes to stderr, the
// line is read without echo and a newline follows it; otherwise all of the input, no prompt. When
// ctx ends first, the terminal state is restored and errInterrupted returned (the read itself is
// abandoned: the process is about to exit).
func readSecretFrom(ctx context.Context, src secretSource, stderr io.Writer, prompt string) (string, error) {
	read := src.readAll
	if src.terminal {
		_, _ = fmt.Fprint(stderr, prompt)
		read = src.readPassword
	}
	type result struct {
		b   []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		b, err := read()
		done <- result{b, err}
	}()
	select {
	case r := <-done:
		if src.terminal {
			_, _ = fmt.Fprintln(stderr)
		}
		return string(r.b), r.err
	case <-ctx.Done():
		if src.terminal {
			src.restore()
			_, _ = fmt.Fprintln(stderr)
		}
		return "", errInterrupted
	}
}
