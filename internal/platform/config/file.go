package config

import "github.com/ai-pipes/mcp-registry/internal/kernel"

// fromFile supports NAME_FILE: the value of NAME is read from the file the variable points to and
// trimmed. It returns ok=false when NAME_FILE is unset (no issue) or when it is unusable (an issue
// named after NAME_FILE with the path, never the contents).
func fromFile(env map[string]string, name string, readFile func(string) (string, error), c *issues) (value string, ok bool) {
	fileVar := name + "_FILE"
	path, set := env[fileVar]
	if !set {
		return "", false
	}
	if _, both := env[name]; both {
		c.add(fileVar, name+" and "+fileVar+" are mutually exclusive; set only one (the file "+path+")")
		return "", false
	}
	text, err := readFile(path)
	if err != nil {
		c.add(fileVar, "cannot read the file "+path)
		return "", false
	}
	value = kernel.JSTrim(text)
	if value == "" {
		c.add(fileVar, "the file "+path+" is empty")
		return "", false
	}
	return value, true
}

// SecretVar reads one secret variable outside Load (an edition's own setting, such as the
// enterprise edition's LICENSE_KEY) by Load's rules: an empty value counts as unset, NAME_FILE is
// read and trimmed as SECRETS_KEY_FILE is, and its refusals (NAME together with NAME_FILE, an
// unreadable or an empty file) are an Issue named after NAME_FILE with the same texts, never a
// value. Neither set is the zero (unset) Secret.
func SecretVar(env map[string]string, name string, readFile func(string) (string, error)) (kernel.Secret, error) {
	set := make(map[string]string, 2)
	for _, k := range []string{name, name + "_FILE"} {
		if v := env[k]; v != "" {
			set[k] = v
		}
	}
	var c issues
	if v, ok := fromFile(set, name, readFile, &c); ok {
		return NewSecret(v), nil
	}
	if len(c.list) > 0 {
		return kernel.Secret{}, c.list[0]
	}
	return NewSecret(set[name]), nil
}
