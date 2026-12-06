package archtest

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestEveryEEFileCarriesTheLicenceHeader: every .go and .sql file under ee/ begins with the header
// of the enterprise licence (owner decision 5 of 2.5.0), so a file copied out of ee/ names its
// licence.
func TestEveryEEFileCarriesTheLicenceHeader(t *testing.T) {
	v, err := EEFilesWithoutHeader(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range v {
		t.Errorf("%s does not begin with %q", f, EEHeader)
	}
}

// TestTheEEHeaderNamesTheLicence pins the header's text (owner decision 5): the commercial licence
// text may change, the header does not.
func TestTheEEHeaderNamesTheLicence(t *testing.T) {
	if EEHeader != "Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE)." {
		t.Fatalf("EEHeader = %q", EEHeader)
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "ee", "LICENSE")); errors.Is(err, fs.ErrNotExist) {
		t.Fatal("ee/LICENSE, which the header names, does not exist")
	}
}

func TestEEFilesWithoutHeaderNamesThem(t *testing.T) {
	v, err := EEFilesWithoutHeader("testdata/ee-file-without-header")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"ee/migrations/ee_0001_x.sql": true, "ee/platform/eeapp/eeapp.go": true}
	if len(v) != len(want) || !want[v[0]] || !want[v[1]] {
		t.Fatalf("got %v, want %v", v, want)
	}
}
