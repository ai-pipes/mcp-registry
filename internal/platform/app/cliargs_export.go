package app

import "strings"

// NameOption parses the arguments of a command that takes `--name <value>` and nothing else,
// with exactly the rules and texts of the core's parser (an extension's commands, such as the
// enterprise edition's token commands, must not diverge from it): an option-like value is
// ambiguous, an unknown option and any positional are refused, an empty name is missing. Every
// refusal is a UsageError (exit 2).
func NameOption(args []string) (string, error) {
	p, err := argSpec{Strings: []string{"name"}}.parse(args)
	if err != nil {
		return "", err
	}
	if err := p.expectPositionals(0); err != nil {
		return "", err
	}
	return p.required("name")
}

// NoArguments refuses every option and positional with the core parser's texts.
func NoArguments(args []string) error {
	p, err := argSpec{}.parse(args)
	if err != nil {
		return err
	}
	return p.expectPositionals(0)
}

// ListOption parses the arguments of a command that takes only `--<name> <value>`, any number of
// times (the core parser's list options, as `--group`), with the core parser's texts: every value
// in order (nil when absent); an empty or blank value, an unknown option and any positional are
// UsageErrors (exit 2).
func ListOption(args []string, name string) ([]string, error) {
	p, err := argSpec{Lists: []string{name}}.parse(args)
	if err != nil {
		return nil, err
	}
	if err := p.expectPositionals(0); err != nil {
		return nil, err
	}
	values := p.lists[name]
	for _, v := range values {
		if strings.TrimSpace(v) == "" {
			return nil, UsageError("--" + name + " must not be empty")
		}
	}
	return values, nil
}
