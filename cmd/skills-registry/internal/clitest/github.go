package clitest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// GitHub is a fake GitHub: the REST API (the embedded server: /repos/{o}/{r},
// /repos/{o}/{r}/commits/{ref} and /repos/{o}/{r}/tarball/{sha}) and codeload, another server the
// tarball route redirects to with 302, as GitHub does. Anything else is 404. Both servers record
// every request and are closed when the test ends.
type GitHub struct {
	*httptest.Server
	Codeload *httptest.Server

	mu       sync.Mutex
	repos    map[string]*fakeRepo
	api      []Request
	codeload []Request
	tarballs int
}

type fakeRepo struct {
	defaultBranch string
	refs          map[string]string // ref → commit
	tarballs      map[string][]byte // commit → gzip tarball
}

// NewGitHub starts a fake GitHub without repositories.
func NewGitHub(t *testing.T) *GitHub {
	t.Helper()
	g := &GitHub{repos: map[string]*fakeRepo{}}
	g.Codeload = httptest.NewServer(http.HandlerFunc(g.serveCodeload))
	t.Cleanup(g.Codeload.Close)
	g.Server = httptest.NewServer(http.HandlerFunc(g.serveAPI))
	t.Cleanup(g.Close)
	return g
}

// AddRepo adds the repository owner/name with its default branch.
func (g *GitHub) AddRepo(repo, defaultBranch string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.repos[repo] = &fakeRepo{defaultBranch: defaultBranch, refs: map[string]string{}, tarballs: map[string][]byte{}}
}

// AddCommit points ref of repo (added before) at the commit sha whose tarball is tarball. The sha
// itself resolves to that commit too.
func (g *GitHub) AddCommit(repo, ref, sha string, tarball []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := g.repos[repo]
	r.refs[ref] = sha
	r.tarballs[sha] = tarball
}

// TarballRequests is the number of tarball downloads asked of the API so far.
func (g *GitHub) TarballRequests() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tarballs
}

// Requests are the requests the API received so far, in order.
func (g *GitHub) Requests() []Request {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.api)
}

// CodeloadRequests are the requests codeload received so far, in order.
func (g *GitHub) CodeloadRequests() []Request {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.codeload)
}

func notFound(w http.ResponseWriter) {
	JSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}

func (g *GitHub) serveAPI(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.api = append(g.api, Request{Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Header: r.Header.Clone()})
	rest, ok := strings.CutPrefix(r.URL.Path, "/repos/")
	parts := strings.SplitN(rest, "/", 4)
	if !ok || len(parts) < 2 || r.Method != http.MethodGet {
		notFound(w)
		return
	}
	name := parts[0] + "/" + parts[1]
	repo := g.repos[name]
	switch {
	case repo == nil:
		notFound(w)
	case len(parts) == 2:
		JSON(w, http.StatusOK, map[string]string{"default_branch": repo.defaultBranch})
	case len(parts) == 4 && parts[2] == "commits":
		sha, ok := repo.refs[parts[3]]
		if _, isCommit := repo.tarballs[parts[3]]; !ok && isCommit {
			sha, ok = parts[3], true
		}
		if !ok {
			notFound(w)
		} else if r.Header.Get("Accept") == "application/vnd.github.sha" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(sha)) //nolint:gosec // G705: a commit SHA sent as text/plain by a test fake, never HTML
		} else {
			JSON(w, http.StatusOK, map[string]string{"sha": sha})
		}
	case len(parts) == 4 && parts[2] == "tarball":
		g.tarballs++
		if _, ok := repo.tarballs[parts[3]]; !ok {
			notFound(w)
			return
		}
		http.Redirect(w, r, g.Codeload.URL+"/"+name+"/legacy.tar.gz/"+parts[3], http.StatusFound) //nolint:gosec // G710: a test fake sends the client to its own codeload server
	default:
		notFound(w)
	}
}

func (g *GitHub) serveCodeload(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.codeload = append(g.codeload, Request{Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Header: r.Header.Clone()})
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) != 4 || parts[2] != "legacy.tar.gz" || g.repos[parts[0]+"/"+parts[1]] == nil {
		notFound(w)
		return
	}
	tarball, ok := g.repos[parts[0]+"/"+parts[1]].tarballs[parts[3]]
	if !ok {
		notFound(w)
		return
	}
	w.Header().Set("Content-Type", "application/x-gzip")
	_, _ = w.Write(tarball)
}

// Tarball is a gzip tarball shaped like GitHub's: a pax global header with a comment, the root
// directory, then each file (sorted by path) under root + "/". The extra headers follow as given
// (their names are not put under root), each with Size zero bytes of data.
func Tarball(t *testing.T, root string, files map[string]string, extra ...*tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	write := func(h *tar.Header, data []byte) {
		t.Helper()
		if err := tw.WriteHeader(h); err != nil {
			t.Fatalf("clitest: tar header %q: %v", h.Name, err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatalf("clitest: tar data %q: %v", h.Name, err)
		}
	}
	write(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": strings.Repeat("a", 40)}, Format: tar.FormatPAX}, nil)
	write(&tar.Header{Typeflag: tar.TypeDir, Name: root + "/", Mode: 0o755}, nil)
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		write(&tar.Header{Typeflag: tar.TypeReg, Name: root + "/" + p, Mode: 0o644, Size: int64(len(files[p]))}, []byte(files[p]))
	}
	for _, h := range extra {
		write(h, make([]byte, h.Size))
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("clitest: tar: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("clitest: gzip: %v", err)
	}
	return buf.Bytes()
}
