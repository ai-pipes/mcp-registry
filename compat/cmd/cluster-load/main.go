//go:build compat

// Command cluster-load is the load of scripts/helm-cluster-smoke.sh: it calls /mcp through the
// Service from inside the cluster until the stop file appears, and reports every request that did
// not succeed. Fast workers alternate tools/list and call_tool of <server>.echo, half of them on
// kept connections and half on a new one per request; slow workers call <server>.wait, which
// answers after the given seconds.
//
// Usage: SMOKE_TOKEN=sk_... cluster-load [-fast 6] [-slow 2] [-wait 20] [-stop /tmp/stop] <base-url> <server>
// Output: `failure <time> <what> <reason> <kept|new>` per failed request (whether it went out on a
// kept connection or a new one) and `pause <time> <how long>` when this process itself stood still for
// more than a second (the machine was too busy to judge by), then `total requests=N failures=N
// slow=N slow_failures=N`. Exit codes: 0 (the script judges the numbers), 2 usage. The token is
// never printed; a reason is a status, a JSON-RPC code or the kind of a network error.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

// pause is between two requests of one fast worker.
const pause = 100 * time.Millisecond

func main() {
	os.Exit(run(os.Args[1:], os.Getenv("SMOKE_TOKEN"), os.Stdout, os.Stderr))
}

func run(args []string, token string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cluster-load", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fast := fs.Int("fast", 6, "fast workers")
	slow := fs.Int("slow", 2, "slow workers")
	wait := fs.Int("wait", 20, "seconds of a slow call")
	stop := fs.String("stop", "/tmp/stop", "the file that ends the load")
	if fs.Parse(args) != nil || fs.NArg() != 2 || token == "" {
		_, _ = fmt.Fprintln(stderr, "Usage: SMOKE_TOKEN=... cluster-load [options] <base-url> <server>")
		return 2
	}
	l := &load{url: strings.TrimSuffix(fs.Arg(0), "/") + "/mcp", token: token, out: stdout}
	server := fs.Arg(1)
	stopped := func() bool { _, err := os.Stat(*stop); return err == nil }
	var wg sync.WaitGroup
	for i := range *fast {
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: i%2 == 1}, Timeout: 15 * time.Second}
		wg.Go(func() {
			for n := 0; !stopped(); n++ {
				if n%2 == 0 {
					l.do(client, "tools/list", map[string]any{}, `"call_tool"`, false)
				} else {
					l.do(client, "tools/call", callOf(server+".echo", map[string]any{"text": "cluster-load"}), "cluster-load", false)
				}
				time.Sleep(pause)
			}
		})
	}
	for range *slow {
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: time.Duration(*wait+15) * time.Second}
		wg.Go(func() {
			for !stopped() {
				l.do(client, "tools/call", callOf(server+".wait", map[string]any{"seconds": *wait}), "seconds", true)
			}
		})
	}
	done := make(chan struct{})
	go l.watchPauses(done, 200*time.Millisecond, time.Second)
	wg.Wait()
	close(done)
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(stdout, "total requests=%d failures=%d slow=%d slow_failures=%d\n", l.requests, l.failures, l.slow, l.slowFailures)
	return 0
}

// callOf is the params of a call_tool.
func callOf(tool string, args map[string]any) map[string]any {
	return map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": tool, "arguments": args}}
}

type load struct {
	url, token string
	out        io.Writer

	mu                                     sync.Mutex
	requests, failures, slow, slowFailures int
}

// watchPauses reports every time the process did not run for longer than limit.
func (l *load) watchPauses(done <-chan struct{}, every, limit time.Duration) {
	last := time.Now()
	for {
		select {
		case <-done:
			return
		case <-time.After(every):
		}
		if late := time.Since(last) - every; late > limit {
			l.mu.Lock()
			_, _ = fmt.Fprintf(l.out, "pause %s %s\n", time.Now().UTC().Format(time.RFC3339), late.Round(time.Millisecond))
			l.mu.Unlock()
		}
		last = time.Now()
	}
}

// do sends one request and counts it. want is a text every good answer has.
func (l *load) do(client *http.Client, method string, params map[string]any, want string, slow bool) {
	reason, conn := l.send(client, method, params, want)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requests++
	what := method
	if slow {
		l.slow++
		what = "wait"
	}
	if reason == "" {
		return
	}
	l.failures++
	if slow {
		l.slowFailures++
	}
	_, _ = fmt.Fprintf(l.out, "failure %s %s %s %s\n", time.Now().UTC().Format(time.RFC3339), what, reason, conn)
}

// send is the reason a request failed, "" when it did not, and the kind of its connection.
func (l *load) send(client *http.Client, method string, params map[string]any, want string) (reason, conn string) {
	conn = "new"
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{GotConn: func(c httptrace.GotConnInfo) {
		if c.Reused {
			conn = "kept"
		}
	}})
	return l.answer(ctx, client, method, params, want), conn
}

func (l *load) answer(ctx context.Context, client *http.Client, method string, params map[string]any, want string) string {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return "encode"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.url, bytes.NewReader(body))
	if err != nil {
		return "address"
	}
	req.Header.Set("Authorization", "Bearer "+l.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		return kindOf(err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	switch {
	case err != nil:
		return "body:" + kindOf(err)
	case resp.StatusCode != http.StatusOK:
		return fmt.Sprintf("status:%d", resp.StatusCode)
	case bytes.Contains(answer, []byte(`"isError":true`)):
		return "tool_error"
	case !bytes.Contains(answer, []byte(want)):
		return "unexpected_answer"
	}
	return ""
}

func kindOf(err error) string {
	var timeout net.Error
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		strings.Contains(err.Error(), "server closed idle connection"): // net/http does not export this one
		return "cut_off"
	case errors.As(err, &timeout) && timeout.Timeout():
		return "timeout"
	default:
		return "network"
	}
}
