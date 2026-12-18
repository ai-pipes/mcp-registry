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

// parseArgs parses a command's arguments strictly, as node:util parseArgs does (the TS CLI's
// parser): options may appear anywhere, `--` ends them, a lone `-` is a positional. A long option
// takes `--name=v` or `--name v`. A short group (`-ga x`, `-ax`) is read character by character:
// booleans are set, the first option with a value takes the rest of the group (`-ax` gives x),
// else the next argument; an unknown character is an unknown option (`-g=1` gives "-="). A value
// taken from the next argument may not look like an option (node's "argument is ambiguous"); an
// inline one may (`--dir=-x`, `-a-x`). Unknown options, a missing or unexpected option value and
// a positional count outside [min, max] (max < 0 = no limit) are usage errors.
func parseArgs(args []string, opts []opt, minArgs, maxArgs int) (parsed, error) {
	p := parsed{bools: map[string]bool{}, strings: map[string]string{}, multi: map[string][]string{}}
	// next takes the value of rawName's option from the argument after i.
	next := func(i *int, o *opt, rawName string) (string, error) {
		if *i+1 == len(args) {
			return "", usage.Errorf("option %q needs a value", rawName)
		}
		*i++
		v := args[*i]
		if len(v) > 1 && v[0] == '-' {
			example := "'" + rawName + "=-XYZ'"
			if !strings.HasPrefix(rawName, "--") {
				example = "'--" + o.name + "=-XYZ' or '" + rawName + "-XYZ'"
			}
			return "", usage.Errorf("Option '%s' argument is ambiguous.\nDid you forget to specify the option argument for '%s'?\nTo specify an option argument starting with a dash use %s.", rawName, rawName, example)
		}
		return v, nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			p.positionals = append(p.positionals, args[i+1:]...)
			i = len(args)
		case len(a) < 2 || a[0] != '-':
			p.positionals = append(p.positionals, a)
		case strings.HasPrefix(a, "--"):
			rawName, value, inline := strings.Cut(a, "=")
			o := findOpt(opts, func(o opt) bool { return "--"+o.name == rawName })
			if o == nil {
				return parsed{}, usage.Errorf("unknown option %q", rawName)
			}
			if o.kind == boolOpt {
				if inline {
					return parsed{}, usage.Errorf("option %q takes no value", rawName)
				}
				p.bools[o.name] = true
				continue
			}
			if !inline {
				v, err := next(&i, o, rawName)
				if err != nil {
					return parsed{}, err
				}
				value = v
			}
			p.set(o, value)
		default:
			group := a[1:]
			for j, r := range group {
				rawName := "-" + string(r)
				o := findOpt(opts, func(o opt) bool { return o.short != 0 && rune(o.short) == r })
				if o == nil {
					return parsed{}, usage.Errorf("unknown option %q", rawName)
				}
				if o.kind == boolOpt {
					p.bools[o.name] = true
					continue
				}
				value := group[j+len(rawName)-1:]
				if value == "" {
					v, err := next(&i, o, rawName)
					if err != nil {
						return parsed{}, err
					}
					value = v
				}
				p.set(o, value)
				break
			}
		}
	}
	if n := len(p.positionals); n < minArgs {
		return parsed{}, usage.Errorf("missing argument")
	} else if maxArgs >= 0 && n > maxArgs {
		return parsed{}, usage.Errorf("unexpected argument %q", p.positionals[maxArgs])
	}
	return p, nil
}

// set records the value of a string or multi option.
func (p *parsed) set(o *opt, value string) {
	if o.kind == stringOpt {
		p.strings[o.name] = value
	} else {
		p.multi[o.name] = append(p.multi[o.name], value)
	}
}

func findOpt(opts []opt, match func(opt) bool) *opt {
	for i := range opts {
		if match(opts[i]) {
			return &opts[i]
		}
	}
	return nil
}
