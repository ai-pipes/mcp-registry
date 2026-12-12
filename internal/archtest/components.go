package archtest

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// UnmatchedComponents reads root/.go-arch-lint.yml and returns, sorted, every component one of
// whose `in` globs matches no directory below root (relative to its workdir): a misspelt or stale
// path. go-arch-lint reports it too (allow.ignoreNotFoundComponents is off); this check keeps it so
// should the setting come back on.
func UnmatchedComponents(root string) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join(root, ".go-arch-lint.yml"))
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Workdir    string `yaml:"workdir"`
		Components map[string]struct {
			In yaml.Node `yaml:"in"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse .go-arch-lint.yml: %w", err)
	}
	var out []string
	for name, c := range cfg.Components {
		var globs []string
		if c.In.Kind == yaml.SequenceNode {
			if err := c.In.Decode(&globs); err != nil {
				return nil, fmt.Errorf("component %s: %w", name, err)
			}
		} else {
			globs = []string{c.In.Value}
		}
		for _, g := range globs {
			pattern := filepath.Join(root, cfg.Workdir, filepath.FromSlash(strings.TrimSuffix(g, "/**")))
			matches, err := filepath.Glob(pattern)
			if err != nil {
				return nil, fmt.Errorf("component %s: %w", name, err)
			}
			if !anyDir(matches) {
				out = append(out, name+": "+g)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

func anyDir(paths []string) bool {
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}
