package cli

import (
	"errors"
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
	// Home and Cwd are empty when the process cannot tell them: read them through homeDir and
	// workDir, so that only a command that needs one fails (--version and help never do).
	Home, Cwd string
	// GOOS and GOARCH name the platform (self-update picks the binary for it).
	GOOS, GOARCH string
	// TempDir is where temporary files go (main: os.TempDir, i.e. TMPDIR; tests: t.TempDir).
	TempDir string
	// HTTP is the client for the registry and GitHub (tests: httptest fakes).
	HTTP    *http.Client
	Version string
	// Executable is the path of the running binary (main: os.Executable; self-update replaces it).
	Executable func() (string, error)
}

// homeDir is Home, or an error when the process could not tell it.
func (e *Env) homeDir() (string, error) {
	if e.Home == "" {
		return "", errors.New("cannot find the home directory (set HOME)")
	}
	return e.Home, nil
}

// workDir is Cwd, or an error when the process could not tell it.
func (e *Env) workDir() (string, error) {
	if e.Cwd == "" {
		return "", errors.New("cannot find the current directory")
	}
	return e.Cwd, nil
}
