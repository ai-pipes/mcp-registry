package archtest

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The rule "expand, then contract" (CONTRIBUTING.md, "Migrations"): during a rolling upgrade the
// previous version still serves on the schema the new one has migrated, so a migration may not take
// away what the previous version uses. BreakingMigrations refuses the statements that do. It is a
// coarse filter: it reads the text, not the data, and does not see, for example, a narrowed check.

// firstJudgedMigration is the first file number of each directory the rule applies to; the files
// before it shipped earlier and are never edited.
var firstJudgedMigration = []struct {
	dir   string
	name  *regexp.Regexp
	first int
}{
	{"migrations", regexp.MustCompile(`^(\d{4})_.+\.sql$`), 30},
	{"ee/migrations", regexp.MustCompile(`^ee_(\d{4})_.+\.sql$`), 5},
}

const sqlName = `(?:"[^"]+"|[a-z_][a-z0-9_$.]*)`

// breakingStatements are the refused forms, matched in lower-case text without comments and string
// values. DROP and ALTER of a column may leave out the word COLUMN.
var breakingStatements = []struct {
	what string
	re   *regexp.Regexp
}{
	{"DROP TABLE", regexp.MustCompile(`\bdrop\s+table\b`)},
	{"DROP SCHEMA", regexp.MustCompile(`\bdrop\s+schema\b`)},
	{"DROP COLUMN", regexp.MustCompile(`\bdrop\s+column\b`)},
	{"RENAME", regexp.MustCompile(`\brename\b`)},
	{"ALTER COLUMN ... TYPE", regexp.MustCompile(`\balter\s+(?:column\s+)?` + sqlName + `\s+(?:set\s+data\s+)?type\b`)},
	{"SET NOT NULL", regexp.MustCompile(`\bset\s+not\s+null\b`)},
}

// dropShort finds `alter table t drop x`, the short form of DROP COLUMN: a DROP that names none of
// the other things an ALTER TABLE or a statement drops.
var (
	alterTable = regexp.MustCompile(`\balter\s+table\b[^;]*`)
	dropWord   = regexp.MustCompile(`\bdrop\s+(?:if\s+exists\s+)?(` + sqlName + `)`)
	dropOther  = []string{"column", "constraint", "default", "not", "identity", "expression", "table", "schema"}
)

// breaksPrevious marks an agreed exception: a comment with a reason on the line before the
// statement's line (or at its end).
var breaksPrevious = regexp.MustCompile(`--\s*breaks-previous:\s*\S`)

// BreakingMigrations returns, as `<path>:<line>: <statement>` in file and line order, every
// statement of the judged migration files below root that the previous version could not run on. A
// directory that does not exist has none.
func BreakingMigrations(root string) ([]string, error) {
	var out []string
	for _, d := range firstJudgedMigration {
		dir := filepath.Join(root, filepath.FromSlash(d.dir))
		entries, err := os.ReadDir(dir) // sorted by name
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", dir, err)
		}
		for _, e := range entries {
			m := d.name.FindStringSubmatch(e.Name())
			if m == nil {
				continue
			}
			if n, err := strconv.Atoi(m[1]); err != nil || n < d.first {
				continue
			}
			text, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // G304: a file of the scanned repository tree
			if err != nil {
				return nil, fmt.Errorf("read migration: %w", err)
			}
			for _, f := range breakingIn(string(text)) {
				out = append(out, fmt.Sprintf("%s/%s:%d: %s", d.dir, e.Name(), f.line, f.what))
			}
		}
	}
	return out, nil
}

type breaking struct {
	line int
	what string
}

func breakingIn(text string) []breaking {
	code := strings.ToLower(sqlCode(text))
	lines := strings.Split(text, "\n")
	var found []breaking
	add := func(offset int, what string) {
		line := 1 + strings.Count(code[:offset], "\n")
		if breaksPrevious.MatchString(lines[line-1]) || (line > 1 && breaksPrevious.MatchString(lines[line-2])) {
			return
		}
		found = append(found, breaking{line, what})
	}
	for _, s := range breakingStatements {
		for _, at := range s.re.FindAllStringIndex(code, -1) {
			add(at[0], s.what)
		}
	}
	for _, stmt := range alterTable.FindAllStringIndex(code, -1) {
		for _, m := range dropWord.FindAllStringSubmatchIndex(code[stmt[0]:stmt[1]], -1) {
			if !slices.Contains(dropOther, code[stmt[0]+m[2]:stmt[0]+m[3]]) {
				add(stmt[0]+m[0], "DROP COLUMN")
			}
		}
	}
	slices.SortStableFunc(found, func(a, b breaking) int { return a.line - b.line })
	return found
}

// sqlCode is text with its comments and '...' values replaced by blanks of the same length, line
// breaks kept, so an offset names the same line. The body of a $$ block stays: it is code.
func sqlCode(text string) string {
	b := []byte(text)
	blank := func(from, to int) {
		for i := from; i < to; i++ {
			if b[i] != '\n' {
				b[i] = ' '
			}
		}
	}
	// end is the offset after the first `mark` from `from`, or the end of the text.
	end := func(from int, mark string) int {
		if i := strings.Index(text[from:], mark); i >= 0 {
			return from + i + len(mark)
		}
		return len(text)
	}
	for i := 0; i < len(text); {
		to := i + 1
		switch {
		case strings.HasPrefix(text[i:], "--"):
			to = end(i, "\n")
			blank(i, to)
		case strings.HasPrefix(text[i:], "/*"):
			to = end(i+2, "*/")
			blank(i, to)
		case text[i] == '\'':
			// A doubled quote inside the value ends it and starts the next one: both are blanked.
			to = end(i+1, "'")
			blank(i, to)
		case text[i] == '"':
			to = end(i+1, `"`)
		}
		i = to
	}
	return string(b)
}
