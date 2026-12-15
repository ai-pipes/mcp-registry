// Package registry is the client CLI's REST client of the registry: an API token as the only
// credential, the artifacts and folders routes, and the response shapes it reads. Every failure is
// an *Error.
package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Error is a failed registry call. Status is the HTTP status, 0 when the server was not reached;
// Code is the server's error code (or network_error, bad_response, http_<status>); Message is
// what the user is shown; URL is the client's base URL (the server the user logged in to).
type Error struct {
	Status        int
	Code, Message string
	URL           string
}

func (e *Error) Error() string { return e.Message }

// Client talks to one registry with one token. It follows no redirect: the token must not travel
// to another URL, and a POST must not turn into a GET.
type Client struct {
	base, token, userAgent string
	hc                     *http.Client
}

// New is a client of the registry at baseURL (trailing slashes dropped). It copies hc with
// CheckRedirect = http.ErrUseLastResponse and without a cookie jar: a request carries the bearer
// token and nothing else of the user's.
func New(baseURL, token, userAgent string, hc *http.Client) *Client {
	c := *hc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Jar = nil
	return &Client{base: strings.TrimRight(baseURL, "/"), token: token, userAgent: userAgent, hc: &c}
}

// ListFolders is GET /api/folders?status=<status>.
func (c *Client) ListFolders(ctx context.Context, status string) ([]Folder, error) {
	var out []Folder
	err := c.getJSON(ctx, "/api/folders?"+url.Values{"status": {status}}.Encode(), &out)
	return out, err
}

// ListQuery filters a list of artifacts; an empty field is not sent.
type ListQuery struct{ Folder, Q, Status string }

// listPageSize is the page List asks for: the most the registry gives at once.
const listPageSize = 500

// List is GET /api/artifacts/{kind}?status=&folder=&q=&limit=&cursor=: every artifact the query
// matches, whatever their number, following nextCursor to the last page. With Q it is a search,
// whose one page is the best hits. An answer that is not a page of artifacts, or a page that leads
// back to itself, is an error: a list is never cut short silently.
func (c *Client) List(ctx context.Context, kind Kind, q ListQuery) ([]Summary, error) {
	params := url.Values{}
	for k, v := range map[string]string{"folder": q.Folder, "q": q.Q, "status": q.Status} {
		if v != "" {
			params.Set(k, v)
		}
	}
	if q.Q == "" {
		params.Set("limit", strconv.Itoa(listPageSize))
	}
	all := []Summary{}
	for {
		var page struct {
			Artifacts  *[]Summary `json:"artifacts"`
			NextCursor string     `json:"nextCursor"`
		}
		if err := c.getJSON(ctx, "/api/artifacts/"+url.PathEscape(string(kind))+"?"+params.Encode(), &page); err != nil {
			return nil, err
		}
		if page.Artifacts == nil || page.NextCursor != "" && (len(*page.Artifacts) == 0 || page.NextCursor == params.Get("cursor")) {
			return nil, c.badResponse(http.StatusOK)
		}
		all = append(all, *page.Artifacts...)
		if page.NextCursor == "" {
			return all, nil
		}
		params.Set("cursor", page.NextCursor)
	}
}

// Get is GET /api/artifacts/{kind}/{slug}; nil, nil when there is no such artifact (404).
func (c *Client) Get(ctx context.Context, kind Kind, slug string) (*Artifact, error) {
	var out *Artifact
	err := c.getJSON(ctx, "/api/artifacts/"+url.PathEscape(string(kind))+"/"+url.PathEscape(slug), &out)
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusNotFound {
		return nil, nil
	}
	if err == nil && out == nil {
		return nil, c.badResponse(http.StatusOK)
	}
	return out, err
}

// SourceInput is the GitHub source of a created artifact; Ref nil is the default branch.
type SourceInput struct {
	Host, Repo, Path string
	Ref              *string
	Commit           string
}

// CreateInput is a new artifact. Folder "" is not sent (the registry uses general); Source nil
// sends no source fields.
type CreateInput struct {
	Slug, Folder, Message string
	Source                *SourceInput
	Files                 map[string][]byte
}

// PublishInput is a new version made from BaseVersion (0 when nothing is published). Files are
// the whole version (keep is always "[]"); SourceCommit "" is not sent.
type PublishInput struct {
	BaseVersion           int
	Message, SourceCommit string
	Files                 map[string][]byte
}

// VersionResponse is the answer to a create or a publish (ArtifactVersionResponse): the version
// is published, or pending in a folder that requires review. Checks is nil from a registry without
// content checks.
type VersionResponse struct {
	Kind    Kind    `json:"kind"`
	Slug    string  `json:"slug"`
	Version Version `json:"version"`
	Checks  *Checks `json:"checks"`
}

func artifactPath(kind Kind, slug string) string {
	return "/api/artifacts/" + url.PathEscape(string(kind)) + "/" + url.PathEscape(slug)
}

// Create is POST /api/artifacts/{kind}: a multipart form of the text fields and one part per file.
func (c *Client) Create(ctx context.Context, kind Kind, in CreateInput) (VersionResponse, error) {
	fields := [][2]string{{"slug", in.Slug}}
	if in.Folder != "" {
		fields = append(fields, [2]string{"folder", in.Folder})
	}
	fields = append(fields, [2]string{"message", in.Message})
	if s := in.Source; s != nil {
		fields = append(fields, [2]string{"sourceHost", s.Host}, [2]string{"sourceRepo", s.Repo}, [2]string{"sourcePath", s.Path})
		if s.Ref != nil {
			fields = append(fields, [2]string{"sourceRef", *s.Ref})
		}
		fields = append(fields, [2]string{"sourceCommit", s.Commit})
	}
	return c.upload(ctx, http.MethodPost, "/api/artifacts/"+url.PathEscape(string(kind)), fields, in.Files)
}

// Publish is PUT /api/artifacts/{kind}/{slug}: a new version of the whole file set.
func (c *Client) Publish(ctx context.Context, kind Kind, slug string, in PublishInput) (VersionResponse, error) {
	fields := [][2]string{{"baseVersion", strconv.Itoa(in.BaseVersion)}, {"message", in.Message}, {"keep", "[]"}}
	if in.SourceCommit != "" {
		fields = append(fields, [2]string{"sourceCommit", in.SourceCommit})
	}
	return c.upload(ctx, http.MethodPut, artifactPath(kind, slug), fields, in.Files)
}

// Version is GET /api/artifacts/{kind}/{slug}/versions/{n}; nil, nil when there is none (404).
func (c *Client) Version(ctx context.Context, kind Kind, slug string, n int) (*Version, error) {
	var out *Version
	err := c.getJSON(ctx, artifactPath(kind, slug)+"/versions/"+strconv.Itoa(n), &out)
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusNotFound {
		return nil, nil
	}
	if err == nil && out == nil {
		return nil, c.badResponse(http.StatusOK)
	}
	return out, err
}

// Checks is GET /api/artifacts/{kind}/{slug}/checks?version=<n>: the content checks of a published
// version; nil, nil from a registry without them (404).
func (c *Client) Checks(ctx context.Context, kind Kind, slug string, n int) (*Checks, error) {
	var out *Checks
	err := c.getJSON(ctx, artifactPath(kind, slug)+"/checks?version="+strconv.Itoa(n), &out)
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusNotFound {
		return nil, nil
	}
	if err == nil && out == nil {
		return nil, c.badResponse(http.StatusOK)
	}
	return out, err
}

// File is GET /api/artifacts/{kind}/{slug}/file?path=<path>&version=<version>: the file's bytes
// (at most maxBody). A missing file is an *Error like any other refusal.
func (c *Client) File(ctx context.Context, kind Kind, slug, path string, version int) ([]byte, error) {
	q := url.Values{"path": {path}, "version": {strconv.Itoa(version)}}
	res, err := c.send(ctx, http.MethodGet, artifactPath(kind, slug)+"/file?"+q.Encode())
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }() // read to the end or abandoned: nothing to report
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if len(raw) > maxBody {
		return nil, &Error{Status: res.StatusCode, Code: "bad_response", Message: fmt.Sprintf("the registry's answer exceeds %d bytes", maxBody), URL: c.base}
	}
	if err != nil {
		return nil, c.unreachable(err)
	}
	return raw, nil
}

// History is GET /api/artifacts/{kind}/{slug}/history: the versions the caller may see, newest
// first (a pending one without a number).
func (c *Client) History(ctx context.Context, kind Kind, slug string) ([]Version, error) {
	var out []Version
	err := c.getJSON(ctx, artifactPath(kind, slug)+"/history", &out)
	return out, err
}

// upload sends a multipart form: the fields in order, then each file (sorted by path) as a part
// named by its path with its base name as the file name.
func (c *Client) upload(ctx context.Context, method, route string, fields [][2]string, files map[string][]byte) (VersionResponse, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, f := range fields {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			return VersionResponse{}, err
		}
	}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		w, err := mw.CreateFormFile(p, path.Base(p))
		if err != nil {
			return VersionResponse{}, err
		}
		if _, err := w.Write(files[p]); err != nil {
			return VersionResponse{}, err
		}
	}
	if err := mw.Close(); err != nil {
		return VersionResponse{}, err
	}
	var out *VersionResponse
	res, err := c.do(ctx, method, route, &body, mw.FormDataContentType())
	if err != nil {
		return VersionResponse{}, err
	}
	if err := c.decode(res, &out); err != nil {
		return VersionResponse{}, err
	}
	if out == nil {
		return VersionResponse{}, c.badResponse(res.StatusCode)
	}
	return *out, nil
}

// getJSON GETs path and decodes the JSON answer into out.
func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	res, err := c.send(ctx, http.MethodGet, path)
	if err != nil {
		return err
	}
	return c.decode(res, out)
}

// decode reads a successful answer (closing it) and decodes its JSON into out.
func (c *Client) decode(res *http.Response, out any) error {
	defer func() { _ = res.Body.Close() }() // read to the end or abandoned: nothing to report
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if len(raw) > maxBody {
		return &Error{Status: res.StatusCode, Code: "bad_response", Message: fmt.Sprintf("the registry's answer exceeds %d bytes", maxBody), URL: c.base}
	}
	if err != nil || json.Unmarshal(raw, out) != nil {
		return c.badResponse(res.StatusCode)
	}
	return nil
}

// send makes one request without a body; any answer outside 2xx is an *Error (the body closed).
func (c *Client) send(ctx context.Context, method, path string) (*http.Response, error) {
	return c.do(ctx, method, path, http.NoBody, "")
}

// do makes one request with body (of contentType, "" for none); any answer outside 2xx is an
// *Error (the body closed).
func (c *Client) do(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, c.unreachable(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	res, err := c.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL is in the message already
		}
		return nil, c.unreachable(err)
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	defer func() { _ = res.Body.Close() }() // the error body is read whole or abandoned
	refusal := c.errorFrom(res)
	if err := ctx.Err(); err != nil {
		return nil, c.unreachable(err) // interrupted as the answer came: a refusal is no news then
	}
	return nil, refusal
}

func (c *Client) unreachable(err error) *Error {
	return &Error{Code: "network_error", Message: fmt.Sprintf("cannot reach %s: %v", c.base, err), URL: c.base}
}

func (c *Client) badResponse(status int) *Error {
	return &Error{Status: status, Code: "bad_response", Message: "unexpected response from the registry", URL: c.base}
}

// maxBody bounds what is read of a successful answer: far above any list or manifest the
// registry sends, it keeps a broken or hostile server from filling memory.
const maxBody = 16 << 20

// maxErrorBody bounds what is read of an error answer.
const maxErrorBody = 1 << 20

// errorFrom turns a refusal into an *Error: the server's {"error":{code,message}} as sent, else
// the status; a redirect names its target, the URL to log in with.
func (c *Client) errorFrom(res *http.Response) *Error {
	status := res.StatusCode
	if loc := res.Header.Get("Location"); status >= 300 && status < 400 && loc != "" {
		msg := fmt.Sprintf("the registry answered HTTP %d (redirect to %s); log in with that URL", status, loc)
		return &Error{Status: status, Code: fmt.Sprintf("http_%d", status), Message: msg, URL: c.base}
	}
	var body struct {
		Error *struct {
			Code    *string `json:"code"`
			Message *string `json:"message"`
		} `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBody)) // a cut body fails to decode below
	if json.Unmarshal(raw, &body) == nil && body.Error != nil && body.Error.Code != nil && body.Error.Message != nil {
		return &Error{Status: status, Code: *body.Error.Code, Message: *body.Error.Message, URL: c.base}
	}
	return &Error{Status: status, Code: fmt.Sprintf("http_%d", status), Message: fmt.Sprintf("the registry answered HTTP %d", status), URL: c.base}
}
