//go:build windows

package install

import (
	"errors"
	"io/fs"
	"syscall"
)

// errPrivilegeNotHeld is ERROR_PRIVILEGE_NOT_HELD: symlinks need Developer Mode or an elevated
// shell on Windows.
const errPrivilegeNotHeld = syscall.Errno(1314)

// denied reports an OS refusal to make a symlink (access denied, or the symlink privilege not
// held): the link becomes a copy.
func denied(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, errPrivilegeNotHeld)
}
