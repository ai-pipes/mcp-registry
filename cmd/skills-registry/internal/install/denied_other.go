//go:build !windows

package install

import (
	"errors"
	"io/fs"
)

// denied reports an OS refusal to make a symlink (EPERM, EACCES): the link becomes a copy.
func denied(err error) bool { return errors.Is(err, fs.ErrPermission) }
