package config_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// SecretVar reads NAME or, with the rule of SECRETS_KEY_FILE, NAME_FILE: the file's content
// trimmed. An empty value counts as unset; neither set is the zero (unset) secret.
func TestSecretVarReadsTheFileTwin(t *testing.T) {
	read := files(map[string]string{"/run/lic": "\n  ZZ-licence-from-file-01 \n"})
	s, err := config.SecretVar(env{"LICENSE_KEY_FILE": "/run/lic"}, "LICENSE_KEY", read)
	if err != nil || !s.IsSet() || s.Reveal() != "ZZ-licence-from-file-01" {
		t.Fatalf("file: set %v (%v)", s.IsSet(), err)
	}
	s, err = config.SecretVar(env{"LICENSE_KEY": "ZZ-licence-from-env-002"}, "LICENSE_KEY", read)
	if err != nil || s.Reveal() != "ZZ-licence-from-env-002" {
		t.Fatalf("variable: set %v (%v)", s.IsSet(), err)
	}
	for _, e := range []env{nil, {}, {"LICENSE_KEY": ""}, {"LICENSE_KEY_FILE": ""}, {"LICENSE_KEY": "", "LICENSE_KEY_FILE": ""}} {
		if s, err := config.SecretVar(e, "LICENSE_KEY", read); err != nil || s.IsSet() {
			t.Fatalf("%v: set %v (%v)", e, s.IsSet(), err)
		}
	}
	// An empty variable beside its file twin is unset: the file wins without a conflict.
	if s, err := config.SecretVar(env{"LICENSE_KEY": "", "LICENSE_KEY_FILE": "/run/lic"}, "LICENSE_KEY", read); err != nil || s.Reveal() != "ZZ-licence-from-file-01" {
		t.Fatalf("empty variable and file: %v", err)
	}
}

// The refusals are those of SECRETS_KEY_FILE, with the same texts: both set, an unreadable or an
// empty file. The issue names the _FILE variable and the path, never a value.
func TestSecretVarRefusesBoth(t *testing.T) {
	read := files(map[string]string{"/k": "ZZ-licence-in-the-file", "/empty": " \n\t"})
	cases := []struct {
		name string
		e    env
		msg  string
	}{
		{"both", env{"LICENSE_KEY": "ZZ-licence-in-the-env", "LICENSE_KEY_FILE": "/k"}, "LICENSE_KEY and LICENSE_KEY_FILE are mutually exclusive; set only one (the file /k)"},
		{"unreadable", env{"LICENSE_KEY_FILE": "/missing"}, "cannot read the file /missing"},
		{"empty", env{"LICENSE_KEY_FILE": "/empty"}, "the file /empty is empty"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := config.SecretVar(c.e, "LICENSE_KEY", read)
			if s.IsSet() {
				t.Fatal("a refused variable is set")
			}
			var is config.Issue
			if !errors.As(err, &is) || is.Name != "LICENSE_KEY_FILE" || is.Message != c.msg {
				t.Fatalf("err %#v", err)
			}
			if err.Error() != "LICENSE_KEY_FILE: "+c.msg {
				t.Fatalf("text %q", err.Error())
			}
			if strings.Contains(err.Error(), "ZZ-") {
				t.Fatalf("a value in %q", err.Error())
			}
		})
	}
	// The same texts as SECRETS_KEY_FILE's in Load.
	_, err := config.Load(baseEnv(t).with("SECRETS_KEY_FILE", "/k"), read)
	if err == nil || !strings.Contains(err.Error(), "SECRETS_KEY_FILE: SECRETS_KEY and SECRETS_KEY_FILE are mutually exclusive; set only one (the file /k)") {
		t.Fatalf("Load: %v", err)
	}
}
