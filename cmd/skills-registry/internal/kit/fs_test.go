package kit

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// entries are the names in dir.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(list))
	for i, e := range list {
		names[i] = e.Name()
	}
	return names
}

func TestWriteFileReplacesThroughATemporaryFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	for _, text := range []string{"one", "two"} {
		if err := WriteFile(p, []byte(text)); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(p); string(b) != text { //nolint:gosec // G304: a test file under t.TempDir
			t.Fatalf("content %q", b)
		}
	}
	if names := entries(t, dir); len(names) != 1 || names[0] != "a.json" {
		t.Fatalf("left behind: %q", names)
	}
}

func TestWriteFileFailuresLeaveNothing(t *testing.T) {
	dir := t.TempDir()
	if err := WriteFile(filepath.Join(dir, "missing", "a"), []byte("x")); err == nil {
		t.Fatal("wrote into a missing directory")
	}
	// The rename fails onto a non-empty directory: the temporary file is removed.
	target := filepath.Join(dir, "taken")
	if err := os.MkdirAll(filepath.Join(target, "inside"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(target, []byte("x")); err == nil {
		t.Fatal("renamed over a directory")
	}
	if err := WritePrivateFile(target, []byte("x")); err == nil {
		t.Fatal("renamed over a directory")
	}
	if names := entries(t, dir); len(names) != 1 || names[0] != "taken" {
		t.Fatalf("left behind: %q", names)
	}
}

func TestWriteFileInTheWorkingDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := WriteFile("a", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if names := entries(t, "."); len(names) != 1 || names[0] != "a" {
		t.Fatalf("entries %q", names)
	}
}

func TestMkdirTempAndMkdirAll(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "a", "b")
	if err := MkdirAll(parent); err != nil {
		t.Fatal(err)
	}
	tmp, err := MkdirTemp(parent, "pdf")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(tmp) != parent || filepath.Ext(tmp) != ".tmp" {
		t.Fatalf("temporary directory %s", tmp)
	}
	if st, err := os.Stat(tmp); err != nil || !st.IsDir() {
		t.Fatalf("stat %v %v", st, err)
	}
	if _, err := MkdirTemp(filepath.Join(parent, "missing"), "pdf"); err == nil {
		t.Fatal("made a directory in a missing parent")
	}
}

func TestWritePrivateFileIsExactly0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes")
	}
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil { //nolint:gosec // G306: a test file, looser on purpose
		t.Fatal(err)
	}
	if err := WritePrivateFile(p, []byte("token")); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
}
