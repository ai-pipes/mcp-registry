// Command skills-registry is the client CLI of the registry: it imports skills from GitHub,
// updates them, and installs skills and subagents for coding agents. It talks to the server only
// over REST with an API token. Everything here is the process's side: the rest is
// internal/cli, which reaches the outside world only through cli.Env.
package main

import (
	"context"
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
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	env := &cli.Env{
		Stdout:     os.Stdout,
		Stderr:     os.Stderr,
		ReadSecret: readSecret,
		Getenv:     os.Getenv,
		Home:       home,
		Cwd:        cwd,
		GOOS:       runtime.GOOS,
		HTTP: &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   30 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
		}},
		Version: version,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, os.Args[1:], env)
	stop()
	os.Exit(code)
}

// readSecret prompts on stderr, then reads without echo from a terminal, else all of stdin.
func readSecret(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	fd := int(os.Stdin.Fd()) //nolint:gosec // G115: a descriptor is a small non-negative number
	if term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	b, err := io.ReadAll(os.Stdin)
	return string(b), err
}
