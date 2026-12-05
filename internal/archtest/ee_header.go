package archtest

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// EEHeader is the first line of every .go and .sql file under ee/ (owner decision 5 of 2.5.0),
// after the comment marker of the language (`// ` or `-- `).
const EEHeader = "Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE)."

// eeHeaderLines are the exact first lines, by file extension.
var eeHeaderLines = map[string]string{".go": "// " + EEHeader, ".sql": "-- " + EEHeader}

// EEFilesWithoutHeader returns, sorted and relative to root, every .go and .sql file below
// root/ee whose first line is not the licence header. A root without ee/ has none.
func EEFilesWithoutHeader(root string) ([]string, error) {
	var out []string
	dir := filepath.Join(root, "ee")
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path == dir {
			return filepath.SkipDir
		}
		if err != nil || d.IsDir() {
			return err
		}
		want, ok := eeHeaderLines[filepath.Ext(path)]
		if !ok {
			return nil
		}
		first, err := firstLine(path)
		if err != nil {
			return err
		}
		if first != want {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", dir, err)
	}
	sort.Strings(out)
	return out, nil
}

func firstLine(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }() // read-only
	sc := bufio.NewScanner(f)
	if sc.Scan() {
		return strings.TrimSuffix(sc.Text(), "\r"), nil
	}
	return "", sc.Err()
}
