package kit

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// The write policy for everything the CLI puts on the user's disk, the TypeScript CLI's: a file is
// written to a new temporary file in its own directory and renamed into place (never half-written,
// and a looser mode of an existing file is not kept), and the kernel applies the umask, so files
// get FileMode and directories DirMode less the umask (node's writeFile and mkdir defaults). Only
// the config (the token) is private: PrivateFileMode and PrivateDirMode, set exactly.
const (
	FileMode        fs.FileMode = 0o666
	DirMode         fs.FileMode = 0o777
	PrivateFileMode fs.FileMode = 0o600
	PrivateDirMode  fs.FileMode = 0o700
)

// MkdirAll creates dir and its missing parents with DirMode less the umask.
func MkdirAll(dir string) error {
	return os.MkdirAll(dir, DirMode) //nolint:gosec // G301: a skills or agents directory, readable like the project around it, as node's mkdir made it (the umask applies)
}

// WriteFile writes b to path through a temporary file in path's directory renamed into place, with
// FileMode less the umask; the directory must exist. The temporary file is removed when anything
// fails.
func WriteFile(path string, b []byte) error {
	return writeFile(path, b, FileMode, false)
}

// WritePrivateFile is WriteFile with exactly PrivateFileMode, whatever the umask: the config file,
// which holds the token.
func WritePrivateFile(path string, b []byte) error {
	return writeFile(path, b, PrivateFileMode, true)
}

func writeFile(path string, b []byte, mode fs.FileMode, exact bool) (err error) {
	dir, name := filepath.Split(path)
	f, err := create(dir, name, mode)
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp) // our own temporary file
		}
	}()
	if exact {
		err = f.Chmod(mode)
	}
	if err == nil {
		_, err = f.Write(b)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// MkdirTemp creates a new directory .<name>.<random>.tmp in parent with DirMode less the umask
// (os.MkdirTemp makes 0700, which would make a skill directory private where node's mkdir did
// not); the caller fills it and renames it into place.
func MkdirTemp(parent, name string) (string, error) {
	for range 100 {
		p := filepath.Join(parent, "."+name+"."+random()+".tmp")
		err := os.Mkdir(p, DirMode) //nolint:gosec // G301: see MkdirAll
		if !errors.Is(err, fs.ErrExist) {
			return p, err
		}
	}
	return "", fmt.Errorf("cannot create a temporary directory in %s", parent)
}

// create makes a new file .<name>.<random>.tmp in dir with mode less the umask (os.CreateTemp
// makes 0600).
func create(dir, name string, mode fs.FileMode) (*os.File, error) {
	if dir == "" {
		dir = "."
	}
	for range 100 {
		p := filepath.Join(dir, "."+name+"."+random()+".tmp")
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) //nolint:gosec // G302/G304: a skill, subagent or service file in a checked directory (the umask applies), or the 0600 config
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
	}
	return nil, fmt.Errorf("cannot create a temporary file in %s", dir)
}

func random() string {
	var r [8]byte
	_, _ = rand.Read(r[:]) // never fails (crypto/rand)
	return hex.EncodeToString(r[:])
}
