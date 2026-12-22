// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/platform/license/licensetest"
)

// keysgen prints what make code-runner-keys commits: the production keys, and with -test the test
// pair alone (the kid "test") with the production grace period.
func TestKeysgen(t *testing.T) {
	for _, c := range []struct {
		args []string
		file string
	}{
		{nil, "../../../../code-runner/licence-keys.json"},
		{[]string{"-test"}, "../../../../code-runner/licence-keys.test.json"},
	} {
		var out, errs bytes.Buffer
		if code := run(c.args, &out, &errs); code != 0 {
			t.Fatalf("keysgen %v: exit %d: %s", c.args, code, errs.String())
		}
		raw, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		// The committed file is keysgen's output as the repository's formatter lays it out: the
		// JSON is compared, not the bytes (TestKeysgenTest checks the bytes keysgen prints).
		var got, want any
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("keysgen %v printed no JSON: %v", c.args, err)
		}
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("keysgen %v printed %s, %s holds %s: run make code-runner-keys", c.args, out.String(), c.file, raw)
		}
	}
}

func TestKeysgenTest(t *testing.T) {
	var out, errs bytes.Buffer
	if code := run([]string{"-test"}, &out, &errs); code != 0 {
		t.Fatalf("keysgen -test: exit %d: %s", code, errs.String())
	}
	pub := base64.StdEncoding.EncodeToString(licensetest.Keys(t)[licensetest.KeyID])
	want := `{"keys":{"test":"` + pub + `"},"gracePeriodMs":1209600000}` + "\n"
	if out.String() != want {
		t.Errorf("keysgen -test printed %q, want %q", out.String(), want)
	}
}

func TestKeysgenRefusesOtherArguments(t *testing.T) {
	var out, errs bytes.Buffer
	if code := run([]string{"-other"}, &out, &errs); code != 2 {
		t.Errorf("keysgen -other: exit %d, want 2", code)
	}
	if out.Len() != 0 {
		t.Errorf("keysgen -other printed %q", out.String())
	}
}
