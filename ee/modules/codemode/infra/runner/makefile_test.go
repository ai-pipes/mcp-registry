// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The checks of `make code-runner-image` against a fake docker on PATH: each refuses an image it
// should, with its own message, and a container that does not start is reported without a docker
// stop. The image's files are a directory the fake docker exports as a tar.

// makeRoot is the repository root, where the Makefile is.
const makeRoot = "../../../../.."

// fakeDocker logs every call, answers image inspect with FAKE_USER, exports FAKE_ROOT, prints
// FAKE_KEYS for `licence-keys` and fails `run -d` with nothing on stdout, as docker does when a
// container cannot be created.
const fakeDocker = `#!/bin/sh
echo "$*" >> "$DOCKER_LOG"
case "$1" in
  image) echo "$FAKE_USER" ;;
  create) echo fake-container ;;
  export) tar -cf - -C "$FAKE_ROOT" . ;;
  cp) [ -n "$FAKE_CP_FAILS" ] && { echo "Error: no such container" >&2; exit 1; }; tar -cf - -C "$FAKE_ROOT" app ;;
  run)
    case "$*" in
      *licence-keys*) cat "$FAKE_KEYS" ;;
      "run -d"*) echo "docker: cannot create the container" >&2; exit 125 ;;
    esac ;;
  stop|exec|port) exit 1 ;;
esac
exit 0
`

func TestMakeCodeRunnerImageRefuses(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make")
	}
	keys, err := filepath.Abs(filepath.Join(makeRoot, "ee/code-runner/licence-keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	testKeys := strings.TrimSuffix(keys, ".json") + ".test.json"
	for _, c := range []struct {
		name    string
		user    string
		files   map[string]string
		keys    string
		cpFails bool
		want    string
	}{
		{name: "another user", user: "0:0", want: "code-runner-image: the image runs as '0:0', not 1000:1000"},
		{name: "a shell", files: map[string]string{"bin/sh": "#!"}, want: "code-runner-image: the image holds a package manager or a shell"},
		{name: "dpkg", files: map[string]string{"usr/bin/dpkg": "x"}, want: "code-runner-image: the image holds a package manager or a shell"},
		{name: "probes", files: map[string]string{"app/code-runner-run": "x--probe\x00"}, want: "code-runner-image: its binaries were built with feature probes"},
		{name: "no copy of /app", cpFails: true, want: "code-runner-image: cannot copy /app out of the image"},
		{name: "test keys", keys: testKeys, want: "code-runner-image: its licence keys are not ee/code-runner/licence-keys.json"},
		{name: "no container", want: "code-runner-image: the container did not start"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			bin, root, log := filepath.Join(dir, "bin"), filepath.Join(dir, "root"), filepath.Join(dir, "docker.log")
			files := map[string]string{"app/code-runner": "serve health licence-keys", "app/code-runner-run": "run"}
			for name, data := range c.files {
				files[name] = data
			}
			for name, data := range files {
				write(t, filepath.Join(root, name), data, 0o644)
			}
			write(t, filepath.Join(bin, "docker"), fakeDocker, 0o755)
			user, keyFile := c.user, c.keys
			if user == "" {
				user = "1000:1000"
			}
			if keyFile == "" {
				keyFile = keys
			}
			cmd := exec.Command("make", "-s", "code-runner-image")
			cmd.Dir = makeRoot
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"DOCKER_LOG="+log, "FAKE_USER="+user, "FAKE_ROOT="+root, "FAKE_KEYS="+keyFile)
			if c.cpFails {
				cmd.Env = append(cmd.Env, "FAKE_CP_FAILS=1")
			}
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("make passed:\n%s", out)
			}
			if !strings.Contains(string(out), c.want) {
				t.Fatalf("make says:\n%s\nwant %q", out, c.want)
			}
			if c.name != "no container" {
				return
			}
			data, err := os.ReadFile(log) //nolint:gosec // G304: the test's own log
			if err != nil {
				t.Fatal(err)
			}
			starts := 0
			for _, call := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if strings.HasPrefix(call, "run -d") {
					starts++
				}
				if strings.HasPrefix(call, "stop") || strings.HasPrefix(call, "port") {
					t.Errorf("a call after the container did not start: %q", call)
				}
			}
			if starts != 1 {
				t.Errorf("%d calls of docker run -d, want 1", starts)
			}
		})
	}
}

func write(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}
