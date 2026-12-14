package cli

import (
	"io"
	"net/http"
)

// Env is everything a command may touch of the outside world. main builds it from the process;
// tests build it from temporary directories and fakes (newTestEnv).
type Env struct {
	Stdout, Stderr io.Writer
	// ReadSecret prompts on stderr and reads a secret: without echo from a terminal, else all of
	// stdin.
	ReadSecret func(prompt string) (string, error)
	Getenv     func(key string) string
	Home, Cwd  string
	GOOS       string
	// HTTP is the client for the registry and GitHub (tests: httptest fakes).
	HTTP    *http.Client
	Version string
}
