// Package usage holds the error of a wrong invocation of the client CLI: cli.Run prints its
// message and the usage on stderr and exits with code 2.
package usage

import "fmt"

// Error is a wrong invocation (an unknown option, a missing argument...): exit code 2.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

// Errorf formats a usage error.
func Errorf(format string, args ...any) error {
	return &Error{Msg: fmt.Sprintf(format, args...)}
}
