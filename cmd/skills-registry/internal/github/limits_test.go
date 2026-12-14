package github

import (
	"errors"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

func TestLimitsFromEnv(t *testing.T) {
	env := func(vars map[string]string) func(string) string {
		return func(k string) string { return vars[k] }
	}
	l, err := LimitsFromEnv(env(nil))
	if err != nil || l != (Limits{CompressedBytes: 209715200, UnpackedBytes: 1073741824}) {
		t.Fatalf("defaults = %+v, %v", l, err)
	}
	l, err = LimitsFromEnv(env(map[string]string{"SKILLS_REGISTRY_MAX_TARBALL_BYTES": "10", "SKILLS_REGISTRY_MAX_UNPACKED_BYTES": "20"}))
	if err != nil || l != (Limits{CompressedBytes: 10, UnpackedBytes: 20}) {
		t.Fatalf("set = %+v, %v", l, err)
	}
	for _, key := range []string{"SKILLS_REGISTRY_MAX_TARBALL_BYTES", "SKILLS_REGISTRY_MAX_UNPACKED_BYTES"} {
		for _, v := range []string{"0", "-1", "1.5", "1e3", " 1", "x", "9007199254740992"} {
			_, err := LimitsFromEnv(env(map[string]string{key: v}))
			var u *usage.Error
			if !errors.As(err, &u) || u.Msg != key+" must be a positive integer" {
				t.Errorf("%s=%q: err = %v", key, v, err)
			}
		}
	}
	if l, err := LimitsFromEnv(env(map[string]string{"SKILLS_REGISTRY_MAX_TARBALL_BYTES": "9007199254740991"})); err != nil || l.CompressedBytes != 9007199254740991 {
		t.Fatalf("the largest safe integer = %+v, %v", l, err)
	}
}
