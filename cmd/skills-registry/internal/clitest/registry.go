// Package clitest is test support for the client CLI's unit tests: a fake registry that records
// every request, answer helpers and the contract-checked response fixtures of testdata/ (each one
// is validated against compat/schemas by internal/platform/httpx/schematest). It is never linked
// into the binary (internal/archtest TestNoBinaryLinksTestSupport).
package clitest

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Request is one request the fake registry received. A multipart body is parsed: its text parts
// are Fields, its file parts Files (with their file names in FileNames), all keyed by form name.
type Request struct {
	Method, Path, RawQuery string
	Header                 http.Header
	Fields                 map[string]string
	Files                  map[string][]byte
	FileNames              map[string]string
}

// Registry is a fake registry server that records each request before its handler answers.
type Registry struct {
	*httptest.Server
	mu       sync.Mutex
	requests []Request
}

// NewRegistry starts a fake registry that records each request (a multipart body parsed), then
// calls h. It is closed when the test ends.
func NewRegistry(t *testing.T, h http.HandlerFunc) *Registry {
	t.Helper()
	reg := &Registry{}
	reg.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec, err := record(r)
		if err != nil {
			t.Errorf("clitest: cannot read the request %s %s: %v", r.Method, r.URL.Path, err)
			http.Error(w, "unreadable request", http.StatusBadRequest)
			return
		}
		reg.mu.Lock()
		reg.requests = append(reg.requests, rec)
		reg.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(reg.Close)
	return reg
}

// AnyHostClient is an HTTP client that sends every request to the fake whatever its URL's scheme
// and host, so that a test may log in to https://r.example and print that URL.
func (r *Registry) AnyHostClient() *http.Client {
	target, _ := url.Parse(r.URL) // httptest's own URL
	base := r.Client().Transport
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		req.URL.Scheme, req.URL.Host = target.Scheme, target.Host
		return base.RoundTrip(req)
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Requests are the requests received so far, in order.
func (r *Registry) Requests() []Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Request(nil), r.requests...)
}

func record(r *http.Request) (Request, error) {
	rec := Request{Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Header: r.Header.Clone()}
	mediaType, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if !strings.HasPrefix(mediaType, "multipart/") {
		return rec, nil
	}
	rec.Fields, rec.Files, rec.FileNames = map[string]string{}, map[string][]byte{}, map[string]string{}
	mr := multipart.NewReader(r.Body, params["boundary"])
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return rec, nil
		}
		if err != nil {
			return rec, err
		}
		b, err := io.ReadAll(part)
		if err != nil {
			return rec, err
		}
		if part.FileName() != "" {
			rec.Files[part.FormName()] = b
			rec.FileNames[part.FormName()] = part.FileName()
		} else {
			rec.Fields[part.FormName()] = string(b)
		}
	}
}

// JSON answers status with v encoded as JSON.
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // a test answer: the client sees what it gets
}

// Fail answers status with the registry's error body {"error":{"code","message"}}.
func Fail(w http.ResponseWriter, status int, code, message string) {
	JSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

// Fixture is testdata/<name>.json, a JSON object, as a fresh copy the test may change.
func Fixture(t *testing.T, name string) map[string]any {
	t.Helper()
	var v map[string]any
	readFixture(t, name, &v)
	return v
}

// FixtureList is testdata/<name>.json, a JSON array of objects, as a fresh copy.
func FixtureList(t *testing.T, name string) []map[string]any {
	t.Helper()
	var v []map[string]any
	readFixture(t, name, &v)
	return v
}

// Items are the artifacts of an ArtifactList fixture; changing one changes the page.
func Items(t *testing.T, page map[string]any) []map[string]any {
	t.Helper()
	list, _ := page["artifacts"].([]any)
	out := make([]map[string]any, 0, len(list))
	for _, v := range list {
		item, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("clitest: artifacts is not a list of objects: %v", list)
		}
		out = append(out, item)
	}
	return out
}

// dir is the directory of the fixtures.
func dir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "testdata")
}

func readFixture(t *testing.T, name string, v any) {
	t.Helper()
	if name == "" || strings.ContainsAny(name, `/\`) {
		t.Fatalf("clitest: invalid fixture name %q", name)
	}
	b, err := os.ReadFile(filepath.Join(dir(), name+".json")) //nolint:gosec // G304: the name is checked above and the directory is fixed
	if err != nil {
		t.Fatalf("clitest: fixture %s: %v", name, err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("clitest: fixture %s: %v", name, err)
	}
}
