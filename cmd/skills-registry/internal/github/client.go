package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Client talks to the GitHub REST API (GITHUB_API_URL), anonymous or with GITHUB_TOKEN.
type Client struct {
	apiURL, token, userAgent string
	// tempDir is where a downloaded tarball is kept while it is read ("" = os.TempDir; the CLI
	// always sets it from cli.Env.TempDir).
	tempDir string
	hc      *http.Client
}

// maxRedirects is net/http's own default.
const maxRedirects = 10

// NewClient is a client of the API at apiURL (trailing slashes dropped). It copies hc without a
// cookie jar and with a CheckRedirect that follows redirects (the tarball route answers with
// codeload) but drops Authorization whenever the target is not on the API URL's scheme, host and
// port: the token goes to the API only.
func NewClient(apiURL, token, userAgent string, hc *http.Client) *Client {
	apiURL = strings.TrimRight(apiURL, "/")
	api, _ := url.Parse(apiURL) // an unparsable URL fails on the first request
	c := *hc
	c.Jar = nil
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if api == nil || req.URL.Scheme != api.Scheme || !strings.EqualFold(req.URL.Host, api.Host) {
			req.Header.Del("Authorization")
		}
		return nil
	}
	return &Client{apiURL: apiURL, token: token, userAgent: userAgent, hc: &c}
}

// WithTempDir makes c keep downloaded tarballs in dir; it returns c.
func (c *Client) WithTempDir(dir string) *Client {
	c.tempDir = dir
	return c
}

// get makes one GET of path; any answer outside 2xx is an error naming what (the repository, or
// repo@ref). The caller closes the body.
func (c *Client) get(ctx context.Context, path, what, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiURL+path, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("cannot reach GitHub: %w", err)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("cannot reach GitHub: %w", err)
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	_ = res.Body.Close() // the refusal's body is not read
	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("repository or ref not found: %s", what)
	case (res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests) &&
		res.Header.Get("X-RateLimit-Remaining") == "0":
		return nil, errors.New("GitHub rate limit; set GITHUB_TOKEN")
	case res.StatusCode == http.StatusUnauthorized:
		return nil, errors.New("GitHub rejected GITHUB_TOKEN")
	}
	return nil, fmt.Errorf("GitHub answered HTTP %d for %s", res.StatusCode, what)
}

// maxAnswer bounds what is read of the repository and commit answers.
const maxAnswer = 1 << 20

// readSmall is the body of res, closed, at most maxAnswer bytes; ok is false past that.
func readSmall(res *http.Response) ([]byte, bool) {
	defer func() { _ = res.Body.Close() }() // read whole or abandoned
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	return b, err == nil && len(b) <= maxAnswer
}

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// escapeRef escapes each "/"-separated segment of a ref for the URL path.
func escapeRef(ref string) string {
	segs := strings.Split(ref, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// ResolveCommit is the commit SHA of ref; nil is the repository's default branch.
func (c *Client) ResolveCommit(ctx context.Context, repo string, ref *string) (string, error) {
	var name string
	if ref != nil {
		name = *ref
	} else {
		res, err := c.get(ctx, "/repos/"+repo, repo, "application/vnd.github+json")
		if err != nil {
			return "", err
		}
		var info struct {
			DefaultBranch string `json:"default_branch"`
		}
		b, ok := readSmall(res)
		if !ok || json.Unmarshal(b, &info) != nil || info.DefaultBranch == "" {
			return "", fmt.Errorf("unexpected GitHub answer for %s", repo)
		}
		name = info.DefaultBranch
	}
	what := repo + "@" + name
	res, err := c.get(ctx, "/repos/"+repo+"/commits/"+escapeRef(name), what, "application/vnd.github.sha")
	if err != nil {
		return "", err
	}
	b, ok := readSmall(res)
	sha := strings.TrimSpace(string(b))
	if !ok || !commitSHA.MatchString(sha) {
		return "", fmt.Errorf("unexpected GitHub answer for %s", what)
	}
	return sha, nil
}

// tarball is the gzip tarball of the commit (GitHub redirects to codeload; the redirect is
// followed without the token). The caller closes it.
func (c *Client) tarball(ctx context.Context, repo, sha string) (io.ReadCloser, error) {
	res, err := c.get(ctx, "/repos/"+repo+"/tarball/"+sha, repo+"@"+sha, "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}
