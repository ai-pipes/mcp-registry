// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The edition is named ee, applies its migration set and adds the licence module, the scim
// module (with SCIM off, only its token commands), audit export and code mode (with CODE_MODE off,
// empty).
func TestTheEditionIsEE(t *testing.T) {
	ed := Edition()
	if ed.Name != "ee" || len(ed.MigrationSets) != 1 || ed.MigrationSets[0].Name != "ee" {
		t.Fatalf("edition %+v", ed)
	}
	if ext, err := ed.Extensions(nil); err != nil || len(ext) != 4 {
		t.Fatalf("extensions %d (%v)", len(ext), err)
	}
}

// LICENSE_KEY and LICENSE_KEY_FILE follow the rule of SECRETS_KEY_FILE: the file is read, both
// together (or a file that cannot be read) is a configuration error naming the variable and the
// path, never the key. A key that does not verify is no configuration error: the server starts as
// the core and says so.
func TestTheLicenceKeyIsReadFromTheEnvironment(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "licence")
	if err := os.WriteFile(file, []byte("mrl1.ZZ-not-a-real-key.x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ed := Edition()
	for _, env := range []map[string]string{
		{"LICENSE_KEY": "mrl1.ZZ-not-a-real-key.x"},
		{"LICENSE_KEY_FILE": file},
	} {
		if ext, err := ed.Extensions(env); err != nil || len(ext) != 4 {
			t.Fatalf("%v: %d (%v)", env, len(ext), err)
		}
	}
	for env, want := range map[string]string{
		"both":       "LICENSE_KEY_FILE: LICENSE_KEY and LICENSE_KEY_FILE are mutually exclusive; set only one (the file " + file + ")",
		"unreadable": "LICENSE_KEY_FILE: cannot read the file " + filepath.Join(dir, "missing"),
	} {
		e := map[string]string{"LICENSE_KEY": "mrl1.ZZ-not-a-real-key.x", "LICENSE_KEY_FILE": file}
		if env == "unreadable" {
			e = map[string]string{"LICENSE_KEY_FILE": filepath.Join(dir, "missing")}
		}
		_, err := ed.Extensions(e)
		if err == nil || err.Error() != want || strings.Contains(err.Error(), "ZZ-") {
			t.Fatalf("%s: %v", env, err)
		}
	}
}
