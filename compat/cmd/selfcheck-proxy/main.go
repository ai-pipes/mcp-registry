//go:build compat

// Command selfcheck-proxy is the reverse proxy of the compat suite's self-check image
// (compat/selfcheck/Dockerfile). It replaced the Node proxy (proxy.mjs) when the reference became the
// Go image 2.0.0, which has no Node; it applies the same distortions and keeps the same exit codes.
//
// It listens on SELFCHECK_LISTEN_PORT and forwards every request to the application on
// SELFCHECK_TARGET_PORT (127.0.0.1), streaming bodies and keeping the status, the headers (repeats
// included; names are canonicalised and their order is not kept, which no scenario judges) and the
// Host, except for the one distortion selected by BREAK (names below). BREAK=passthrough runs the
// proxy with no distortion. When BREAK is unset entrypoint.sh does not start the proxy at all: the
// app listens on the public port itself.
//
// One connection per request (Connection: close), and the answer is read WHILE the request body is
// written: an application that answers early (413 to an upload it does not read) is relayed even
// when the rest of the upload then hits a closed connection, and once it has answered the rest of
// the upload is not forwarded. Nothing is added to the request: no User-Agent, no Accept-Encoding,
// no X-Forwarded-*; nothing is added to the answer either (no sniffed Content-Type).
//
// Exit codes: 2 for a bad configuration (an unknown BREAK, BREAK=origin without PUBLIC_URL, a port
// that is not a number), 1 when the listener fails. Only the standard library: the self-check
// image builds it alone (compat/selfcheck/Dockerfile), outside the module.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

func main() {
	cfg, err := configFrom(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "selfcheck proxy: "+err.Error())
		os.Exit(2)
	}
	srv := &http.Server{
		Addr:    "0.0.0.0:" + strconv.Itoa(cfg.listenPort),
		Handler: &proxy{cfg: cfg, logf: func(format string, args ...any) { fmt.Fprintf(os.Stderr, "selfcheck proxy: "+format+"\n", args...) }},
		// The app's own limits decide how long a request may take, not the proxy; the header bound
		// only keeps a silent client from holding a connection forever.
		ReadHeaderTimeout: time.Minute,
	}
	if err := srv.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, "selfcheck proxy: "+err.Error())
		os.Exit(1)
	}
}

// config is the proxy's environment.
type config struct {
	mode         string // BREAK: "" or "passthrough" for none
	listenPort   int
	targetPort   int
	publicOrigin string // the origin of PUBLIC_URL, "" when unset
}

// modes are the BREAK values the proxy knows.
var modes = []string{"audit-drop", "csp", "extra-field", "mcp-desc", "origin", "passthrough", "status", "token-in-list", "www-auth"}

func configFrom(getenv func(string) string) (config, error) {
	c := config{mode: getenv("BREAK")}
	if c.mode != "" && !slices.Contains(modes, c.mode) {
		return c, fmt.Errorf("unknown BREAK %q; known: %s", c.mode, strings.Join(modes, ", "))
	}
	if raw := getenv("PUBLIC_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return c, fmt.Errorf("PUBLIC_URL %q is not an absolute URL", raw)
		}
		c.publicOrigin = u.Scheme + "://" + u.Host
	}
	if c.mode == "origin" && c.publicOrigin == "" {
		return c, errors.New("BREAK=origin needs PUBLIC_URL")
	}
	var errL, errT error
	c.listenPort, errL = strconv.Atoi(getenv("SELFCHECK_LISTEN_PORT"))
	c.targetPort, errT = strconv.Atoi(getenv("SELFCHECK_TARGET_PORT"))
	if errL != nil || errT != nil {
		return c, errors.New("SELFCHECK_LISTEN_PORT and SELFCHECK_TARGET_PORT are required")
	}
	return c, nil
}

// hopByHop are the headers that describe one hop, not the message (the same set as proxy.mjs).
var hopByHop = []string{"Connection", "Keep-Alive", "Proxy-Connection"}

// cspFrameAncestors is what the csp distortion removes from the policy.
var cspFrameAncestors = regexp.MustCompile(`;?\s*frame-ancestors 'none'`)

// bearer is the token the token-in-list distortion shows in the token list.
var bearer = "sk_" + strings.Repeat("A", 43)

type proxy struct {
	cfg  config
	logf func(format string, args ...any)
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	out := p.outgoing(r)
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(p.cfg.targetPort), 5*time.Second)
	if err != nil {
		// The app is not listening yet while it starts: that is expected and stays silent.
		if !errors.Is(err, syscall.ECONNREFUSED) {
			p.logf("%s %s: %v", r.Method, r.URL.Path, err)
		}
		badGateway(w)
		return
	}
	defer func() { _ = conn.Close() }()
	// The client went away: stop the upstream exchange too.
	stop := context.AfterFunc(r.Context(), func() { _ = conn.Close() })
	defer stop()

	// The request is written in the background while the answer is read here.
	var answered atomic.Bool
	out.Body = io.NopCloser(&untilAnswered{r: r.Body, answered: &answered})
	if r.ContentLength == 0 {
		out.Body = nil
	}
	written := make(chan struct{})
	go func() {
		defer close(written)
		_ = out.Write(conn) // an early answer makes the rest of the write fail on purpose
	}()
	defer func() {
		_ = conn.Close() // unblocks a write the app no longer reads
		select {
		case <-written:
		case <-time.After(time.Second): // blocked on a slow client's upload: the server ends it
		}
	}()

	answer, err := http.ReadResponse(bufio.NewReader(conn), out)
	if err != nil {
		p.logf("%s %s: %v", r.Method, r.URL.Path, err)
		badGateway(w)
		return
	}
	answered.Store(true)
	defer func() { _ = answer.Body.Close() }()
	p.relay(w, r, answer)
}

// outgoing is the request to the app: method, request target, Host and headers as received,
// without hop-by-hop headers, with the request distortion applied.
func (p *proxy) outgoing(r *http.Request) *http.Request {
	out := &http.Request{
		Method:        r.Method,
		URL:           &url.URL{Opaque: r.RequestURI},
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        r.Header.Clone(),
		Host:          r.Host,
		ContentLength: r.ContentLength,
		Close:         true, // one connection per request
	}
	if out.Header == nil {
		out.Header = http.Header{}
	}
	for _, h := range hopByHop {
		out.Header.Del(h)
	}
	// Request.Write adds a User-Agent of its own unless the key is present: keep "none" as none.
	if _, ok := out.Header["User-Agent"]; !ok {
		out.Header["User-Agent"] = nil
	}
	if p.cfg.mode == "origin" {
		// Every request claims to come from the page of the gateway itself, so the CSRF check passes.
		out.Header.Set("Origin", p.cfg.publicOrigin)
	}
	return out
}

// relay writes the app's answer to the client with the status, header and body distortions.
func (p *proxy) relay(w http.ResponseWriter, r *http.Request, answer *http.Response) {
	status := distortStatus(p.cfg.mode, answer.StatusCode)
	header := distortHeader(p.cfg.mode, answer.Header.Clone(), r.URL.Path, answer.StatusCode)
	for _, h := range hopByHop {
		header.Del(h)
	}
	rewrite := bodyDistortion(p.cfg.mode, r.Method, r.URL.Path, answer.StatusCode, answer.Header.Get("Content-Type"))
	if rewrite != nil && answer.Header.Get("Content-Encoding") != "" {
		p.logf("%s %s: BREAK=%s not applied, the response is %s-encoded", r.Method, r.URL.Path, p.cfg.mode, answer.Header.Get("Content-Encoding"))
		rewrite = nil
	}
	var body []byte
	if rewrite != nil {
		raw, err := io.ReadAll(answer.Body)
		if err == nil {
			body, err = rewrite(raw)
		}
		if err != nil {
			p.logf("cannot distort %s %s: %v", r.Method, r.URL.Path, err)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		header.Del("Transfer-Encoding")
		header.Set("Content-Length", strconv.Itoa(len(body)))
	}
	dst := w.Header()
	for name, values := range header {
		dst[name] = values
	}
	if _, ok := header["Content-Type"]; !ok {
		dst["Content-Type"] = nil // no sniffed Content-Type the app did not send
	}
	w.WriteHeader(status)
	if rewrite != nil {
		_, _ = w.Write(body)
		return
	}
	stream(w, answer.Body)
}

// stream copies an answer body as it arrives (event streams included).
func stream(w http.ResponseWriter, body io.Reader) {
	flush := http.NewResponseController(w)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			_ = flush.Flush()
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				// A broken answer: end the client's connection rather than a short body that looks complete.
				panic(http.ErrAbortHandler)
			}
			return
		}
	}
}

func badGateway(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusBadGateway)
	_, _ = w.Write([]byte("bad gateway"))
}

// untilAnswered reads the client's upload until the app has answered; from then on the rest of
// the upload is not forwarded.
type untilAnswered struct {
	r        io.Reader
	answered *atomic.Bool
}

func (u *untilAnswered) Read(b []byte) (int, error) {
	if u.answered.Load() {
		return 0, errors.New("the application has answered")
	}
	return u.r.Read(b)
}

// distortStatus is the status distortion: a 409 becomes a 200.
func distortStatus(mode string, status int) int {
	if mode == "status" && status == http.StatusConflict {
		return http.StatusOK
	}
	return status
}

// distortHeader is the header distortion of the answer.
func distortHeader(mode string, h http.Header, path string, status int) http.Header {
	switch mode {
	case "csp":
		if values, ok := h["Content-Security-Policy"]; ok {
			for i, v := range values {
				values[i] = cspFrameAncestors.ReplaceAllString(v, "")
			}
		}
	case "www-auth":
		if status == http.StatusUnauthorized && path == "/mcp" {
			h.Del("WWW-Authenticate")
		}
	}
	return h
}

// bodyDistortion returns the rewrite of the answer body, or nil when the answer streams unchanged.
func bodyDistortion(mode, method, path string, status int, contentType string) func([]byte) ([]byte, error) {
	if status != http.StatusOK {
		return nil
	}
	switch {
	case mode == "extra-field" && method == http.MethodGet && path == "/api/servers":
		return eachObject(func(o *object) { o.set("secret", "leaked-by-the-self-check") })
	case mode == "token-in-list" && method == http.MethodGet && path == "/api/tokens":
		return eachObject(func(o *object) { o.set("token", bearer) })
	case mode == "audit-drop" && method == http.MethodGet && path == "/api/audit":
		return mapJSON(func(v any) any {
			rows, _ := v.([]any)
			kept := []any{}
			for _, row := range rows {
				if o, ok := row.(*object); ok {
					if action, _ := o.get("action").(string); strings.HasPrefix(action, "connection.") {
						continue
					}
				}
				kept = append(kept, row)
			}
			return kept
		})
	case mode == "mcp-desc" && method == http.MethodPost && path == "/mcp":
		return func(b []byte) ([]byte, error) { return distortMCPBody(b, contentType) }
	}
	return nil
}

// eachObject applies f to every object of a JSON array.
func eachObject(f func(*object)) func([]byte) ([]byte, error) {
	return mapJSON(func(v any) any {
		rows, _ := v.([]any)
		for _, row := range rows {
			if o, ok := row.(*object); ok {
				f(o)
			}
		}
		return v
	})
}

func mapJSON(f func(any) any) func([]byte) ([]byte, error) {
	return func(b []byte) ([]byte, error) {
		v, err := decodeJSON(b)
		if err != nil {
			return nil, err
		}
		return encodeJSON(f(v))
	}
}

// distortToolsList adds a suffix to the description of search_tools in every tools/list result of
// one JSON-RPC message (or batch).
func distortToolsList(message any) any {
	list, ok := message.([]any)
	if !ok {
		list = []any{message}
	}
	for _, m := range list {
		mo, _ := m.(*object)
		if mo == nil {
			continue
		}
		result, _ := mo.get("result").(*object)
		if result == nil {
			continue
		}
		tools, _ := result.get("tools").([]any)
		for _, tool := range tools {
			to, _ := tool.(*object)
			if to == nil || to.get("name") != "search_tools" {
				continue
			}
			desc, _ := to.get("description").(string)
			to.set("description", desc+" (distorted)")
		}
	}
	return message
}

// distortMCPBody distorts the answer to one /mcp POST: one JSON message or a short event stream.
func distortMCPBody(b []byte, contentType string) ([]byte, error) {
	if !strings.Contains(contentType, "text/event-stream") {
		return mapJSON(distortToolsList)(b)
	}
	lines := strings.Split(string(b), "\n")
	for i, line := range lines {
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if !strings.HasPrefix(data, "{") && !strings.HasPrefix(data, "[") {
			continue
		}
		out, err := mapJSON(distortToolsList)([]byte(data))
		if err != nil {
			return nil, err
		}
		lines[i] = "data: " + string(out)
	}
	return []byte(strings.Join(lines, "\n")), nil
}

// object is a JSON object that keeps the order of its keys, so that a distortion changes only what
// it means to change.
type object struct {
	keys   []string
	values map[string]any
}

func (o *object) get(key string) any { return o.values[key] }

// set replaces the value of key in place, or appends key (as a spread in JavaScript does).
func (o *object) set(key string, v any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = v
}

// decodeJSON decodes one JSON value; objects become *object, numbers json.Number.
func decodeJSON(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	v, err := decodeValue(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after the JSON value")
	}
	return v, nil
}

func decodeValue(d *json.Decoder) (any, error) {
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := &object{values: map[string]any{}}
			for d.More() {
				kt, err := d.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string)
				v, err := decodeValue(d)
				if err != nil {
					return nil, err
				}
				o.set(key, v) // a duplicate key keeps its first place and its last value, as JSON.parse
			}
			_, err := d.Token() // '}'
			return o, err
		case '[':
			list := []any{}
			for d.More() {
				v, err := decodeValue(d)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := d.Token() // ']'
			return list, err
		}
		return nil, fmt.Errorf("unexpected %v", t)
	default:
		return tok, nil // string, json.Number, bool, nil
	}
}

func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := encodeValue(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeValue(buf *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case *object:
		buf.WriteByte('{')
		for i, k := range t.keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := encodeString(buf, k); err != nil {
				return err
			}
			buf.WriteByte(':')
			if err := encodeValue(buf, t.values[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := encodeValue(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case string:
		return encodeString(buf, t)
	case json.Number:
		buf.WriteString(t.String())
	case bool:
		buf.WriteString(strconv.FormatBool(t))
	case nil:
		buf.WriteString("null")
	default:
		return fmt.Errorf("cannot encode %T", v)
	}
	return nil
}

// encodeString writes s as JSON.stringify does for the characters that matter here (no HTML escaping).
func encodeString(buf *bytes.Buffer, s string) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	buf.Write(bytes.TrimSuffix(tmp.Bytes(), []byte("\n")))
	return nil
}
