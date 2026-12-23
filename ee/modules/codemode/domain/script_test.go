// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNewScriptErrorClipsToCodePoints(t *testing.T) {
	e := NewScriptError(ErrRuntime, strings.Repeat("é", 3000))
	if n := utf8.RuneCountInString(e.Message); n != MaxMessage {
		t.Fatalf("message has %d code points", n)
	}
	if !utf8.ValidString(e.Message) || e.Kind != ErrRuntime {
		t.Fatalf("%+v", e)
	}
	if short := NewScriptError(ErrSyntax, "bad"); short.Message != "bad" {
		t.Fatalf("%+v", short)
	}
}

func TestNewScriptErrorRefusesEmptyMessage(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()
	NewScriptError(ErrTool, "")
}

func TestOutcomeOf(t *testing.T) {
	if OutcomeOf(nil) != OutcomeOK || OutcomeOK != "ok" || OutcomeCancelled != "cancelled" {
		t.Fatal("ok/cancelled")
	}
	kinds := map[ErrorKind]string{
		ErrSyntax: "syntax", ErrType: "type", ErrRuntime: "runtime", ErrTool: "tool",
		ErrContract: "contract", ErrLimit: "limit", ErrUnavailable: "unavailable",
	}
	for k, want := range kinds {
		if got := OutcomeOf(&ScriptError{Kind: k, Message: "m"}); string(got) != want || string(k) != want {
			t.Errorf("%s: %s", k, got)
		}
	}
	for l, want := range map[LimitName]string{
		LimitRunTime: "run_time", LimitCPUTime: "cpu_time", LimitMemory: "memory", LimitCalls: "calls",
		LimitAnswerSize: "answer_size", LimitResultSize: "result_size", LimitRunsInProgress: "runs_in_progress",
	} {
		if string(l) != want {
			t.Errorf("%s != %s", l, want)
		}
	}
}

func TestScriptNames(t *testing.T) {
	got := ScriptNames("x = gitea_a(f'{gitea_b()}') # gitea_c")
	if want := []string{"f", "gitea_a", "gitea_b", "gitea_c", "x"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if got := ScriptNames("a a _b 9"); !reflect.DeepEqual(got, []string{"_b", "a"}) {
		t.Fatalf("got %v", got)
	}
	if got := ScriptNames(""); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
