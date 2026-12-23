// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package runner

// The measurement behind the README's memory rule: every worker's run holding close to its
// memoryBytes while the service parses its largest call step, and then its largest answer. Opt-in
// (CODE_RUNNER_MEASURE=1): it reads the container's cgroup memory.peak through a privileged
// helper container (--cgroupns=host), which not every Docker host allows.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The largest call step and answer a run makes: one argument of a list of small numbers, 2 MB of
// JSON, the longest a step line may be (2 MiB + 64 KiB) and under the 2 MiB answer ceiling.
const (
	measureItems = 1_000_000
	measureStubs = "def f(*, x: list[int]) -> list[int]: ...\n"
)

// cgroupMemory reads a memory file (memory.peak, memory.current) of a container's cgroup.
func cgroupMemory(t *testing.T, container, file string) int64 {
	t.Helper()
	id, err := docker(nil, "inspect", "-f", "{{.Id}}", container)
	if err != nil {
		t.Fatal(err)
	}
	out, err := docker(nil, "run", "--rm", "--privileged", "--cgroupns=host", "alpine",
		"cat", "/sys/fs/cgroup/docker/"+id+"/"+file)
	if err != nil {
		t.Skipf("the cgroup of the container cannot be read on this host: %v", err)
	}
	n, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		t.Fatalf("%s = %q", file, out)
	}
	return n
}

// measureCase is one measurement: the script's memoryBytes, a padding string it holds and the
// items of the list it sends as its call's argument and gets back as the answer.
type measureCase struct{ mib, padMiB, items int }

// measureCases are the cases of CODE_RUNNER_MEASURE_CASES ("mib:padMiB:items,..."), or the
// defaults.
func measureCases(t *testing.T) []measureCase {
	raw := os.Getenv("CODE_RUNNER_MEASURE_CASES")
	if raw == "" {
		raw = "64:40:1000,64:0:250000,256:0:1000000"
	}
	var out []measureCase
	for _, c := range strings.Split(raw, ",") {
		var m measureCase
		if _, err := fmt.Sscanf(c, "%d:%d:%d", &m.mib, &m.padMiB, &m.items); err != nil {
			t.Fatalf("case %q: %v", c, err)
		}
		out = append(out, m)
	}
	return out
}

func TestMeasureMemoryPerWorker(t *testing.T) {
	if os.Getenv("CODE_RUNNER_MEASURE") != "1" {
		t.Skip("set CODE_RUNNER_MEASURE=1 to measure the memory rule")
	}
	const workers = 4
	for _, m := range measureCases(t) {
		t.Run(fmt.Sprintf("%d MiB, pad %d MiB, %d items", m.mib, m.padMiB, m.items), func(t *testing.T) {
			f := newFixture(t, fmt.Sprintf("measure%d-%d-%d", m.mib, m.padMiB, m.items))
			// Room to spare: the measurement must not be cut by the container's own limit.
			memory := strconv.Itoa(workers*(m.mib+256)+256) + "m"
			r := f.runner(t, "measure", "code-runner", workers, sizing{memory: memory, pids: sized(workers).pids})
			c := f.client(t, "http://code-runner:8080", licenceKey(t))
			idle := cgroupMemory(t, r.name, "memory.current")

			l := DefaultLimits
			l.MemoryBytes = int64(m.mib) << 20
			script := fmt.Sprintf("pad = 'a' * %d\nr = f(x=[1] * %d)\nresult = len(r) + len(pad)\n", m.padMiB<<20, m.items)
			answer := json.RawMessage("[" + strings.TrimSuffix(strings.Repeat("1,", m.items), ",") + "]")

			ctx := context.Background()
			runs := make([]*Run, workers)
			var wg sync.WaitGroup
			errs := make([]error, workers)
			for i := range workers {
				wg.Go(func() {
					run, step, err := c.Start(ctx, startMessage(script, measureStubs, []string{"f"}, l))
					if err == nil && step.Type != "call" {
						err = fmt.Errorf("first step %+v", step)
					}
					runs[i], errs[i] = run, err
				})
			}
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					t.Fatalf("run %d: %v", i, err)
				}
			}
			paused := cgroupMemory(t, r.name, "memory.current")
			afterCalls := cgroupMemory(t, r.name, "memory.peak")
			for i := range workers {
				wg.Go(func() {
					step, err := runs[i].Resume(ctx, Resume{Seq: 1, Outcome: Outcome{OK: true, Value: answer}})
					if err == nil && step.Type != "done" {
						err = fmt.Errorf("last step %+v", step)
					}
					errs[i] = err
				})
			}
			wg.Wait()
			resumed := "done"
			for _, err := range errs {
				if err != nil {
					resumed = err.Error()
				}
			}
			peak := cgroupMemory(t, r.name, "memory.peak")
			mib := func(n int64) float64 { return float64(n) / (1 << 20) }
			t.Logf("memoryBytes %d MiB, pad %d MiB, %d items (call step %d bytes): idle %.1f MiB; paused %.1f MiB "+
				"(%.1f per run); peak through the calls %.1f MiB (%.1f per run); peak %.1f MiB (%.1f per run); resumes: %s",
				m.mib, m.padMiB, m.items, len(answer)+len(`{"x":}`), mib(idle), mib(paused), mib(paused-idle)/workers,
				mib(afterCalls), mib(afterCalls-idle)/workers, mib(peak), mib(peak-idle)/workers, resumed)
		})
	}
}
