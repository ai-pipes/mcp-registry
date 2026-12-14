package main

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

func TestReadSecretOnATerminalPromptsAndReadsOneLine(t *testing.T) {
	var stderr bytes.Buffer
	src := secretSource{
		terminal:     true,
		readPassword: func() ([]byte, error) { return []byte("sk_1"), nil },
		restore:      func() { t.Error("nothing to restore after a finished read") },
	}
	got, err := readSecretFrom(context.Background(), src, &stderr, "token: ")
	if err != nil || got != "sk_1" || stderr.String() != "token: \n" {
		t.Fatalf("got %q, %v, stderr %q", got, err, stderr.String())
	}
}

// Without a terminal nothing is prompted (TS main.ts): the secret is all of stdin.
func TestReadSecretFromAPipeReadsAllWithoutAPrompt(t *testing.T) {
	var stderr bytes.Buffer
	src := secretSource{readAll: func() ([]byte, error) { return []byte("sk_1\n"), nil }}
	got, err := readSecretFrom(context.Background(), src, &stderr, "token: ")
	if err != nil || got != "sk_1\n" || stderr.Len() != 0 {
		t.Fatalf("got %q, %v, stderr %q", got, err, stderr.String())
	}
}

// Ctrl-C while the prompt waits: the terminal state is restored and the read is abandoned.
func TestReadSecretIsAbortedByTheContext(t *testing.T) {
	for _, terminal := range []bool{true, false} {
		block := make(chan struct{})
		t.Cleanup(func() { close(block) })
		wait := func() ([]byte, error) { <-block; return nil, nil }
		restored := false
		src := secretSource{terminal: terminal, readPassword: wait, readAll: wait, restore: func() { restored = true }}
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(10*time.Millisecond, cancel)
		var stderr bytes.Buffer
		_, err := readSecretFrom(ctx, src, &stderr, "token: ")
		if !errors.Is(err, errInterrupted) {
			t.Fatalf("terminal=%v: err = %v", terminal, err)
		}
		if restored != terminal {
			t.Fatalf("terminal=%v: restored = %v", terminal, restored)
		}
	}
}

func TestReadSecretPassesTheReadError(t *testing.T) {
	boom := errors.New("boom")
	src := secretSource{readAll: func() ([]byte, error) { return nil, boom }}
	if _, err := readSecretFrom(context.Background(), src, &bytes.Buffer{}, ""); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
