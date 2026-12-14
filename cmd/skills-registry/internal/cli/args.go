package cli

import (
	"strings"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

type optKind int

const (
	boolOpt   optKind = iota // --name: true when given
	stringOpt                // --name <v> or --name=<v>: the last one wins
	multiOpt                 // --name <v>, repeatable: every value in order
)

// opt is one option of a command: --name, and -<short> when short is not 0.
type opt struct {
	name  string
	short byte
	kind  optKind
}

// parsed is the result of parseArgs, keyed by the options' long names.
type parsed struct {
	bools       map[string]bool
	strings     map[string]string
	multi       map[string][]string
	positionals []string
}

// parseArgs parses a command's arguments strictly: options may appear anywhere, `--` ends them,
// a lone `-` is a positional, a short option takes its value from the next argument (-a x).
// Unknown options, a missing or unexpected option value and a positional count outside
// [min, max] (max < 0 = no limit) are usage errors.
func parseArgs(args []string, opts []opt, minArgs, maxArgs int) (parsed, error) {
	p := parsed{bools: map[string]bool{}, strings: map[string]string{}, multi: map[string][]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			p.positionals = append(p.positionals, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			p.positionals = append(p.positionals, a)
			continue
		}
		spelled, value, hasValue := a, "", false
		var o *opt
		if strings.HasPrefix(a, "--") {
			spelled, value, hasValue = strings.Cut(a, "=")
			o = findOpt(opts, func(o opt) bool { return "--"+o.name == spelled })
		} else if len(a) == 2 {
			o = findOpt(opts, func(o opt) bool { return o.short != 0 && o.short == a[1] })
		}
		if o == nil {
			return parsed{}, usage.Errorf("unknown option %q", spelled)
		}
		if o.kind == boolOpt {
			if hasValue {
				return parsed{}, usage.Errorf("option %q takes no value", spelled)
			}
			p.bools[o.name] = true
			continue
		}
		if !hasValue {
			if i+1 == len(args) {
				return parsed{}, usage.Errorf("option %q needs a value", spelled)
			}
			i++
			value = args[i]
		}
		if o.kind == stringOpt {
			p.strings[o.name] = value
		} else {
			p.multi[o.name] = append(p.multi[o.name], value)
		}
	}
	if n := len(p.positionals); n < minArgs {
		return parsed{}, usage.Errorf("missing argument")
	} else if maxArgs >= 0 && n > maxArgs {
		return parsed{}, usage.Errorf("unexpected argument %q", p.positionals[maxArgs])
	}
	return p, nil
}

func findOpt(opts []opt, match func(opt) bool) *opt {
	for i := range opts {
		if match(opts[i]) {
			return &opts[i]
		}
	}
	return nil
}
