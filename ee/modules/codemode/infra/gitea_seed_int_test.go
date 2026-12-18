// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package infra_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The images the shipped contract is verified against, pinned by the digest of their multi-arch
// index (`docker buildx imagetools inspect <image>:<tag>`). gitea-mcp is the version the contract
// names; Gitea is the release current when it was verified. Dependabot does not watch a Go
// constant: bump them by hand, with the contract's version.
const (
	giteaImage    = "docker.gitea.com/gitea:28.5.0@sha256:619803f3608fee9d3689e7747343f09ca341230a0c32122740802609b097fa3d"
	giteaMCPImage = "docker.gitea.com/gitea-mcp-server:1.13.0@sha256:2daf12dfa853bfc21f6f4754bca2612957c2acbc4288b03ddcce81e37f18ea18"
)

// Synthetic seed data: two users, one organisation and its repositories.
const (
	seedAdmin    = "admin1"
	seedReviewer = "user2"
	seedOrg      = "org1"
	seedPassword = "contract-test-password-1"
	// seedBulk is how many items the lists meant to run past one page get: more than the contract's
	// maxSize (50), so a page of maxSize+1 shows the server's cap.
	seedBulk = 51
)

// seeded is what the seed made, for the calls of the test.
type seeded struct {
	// pulls in repo-a by role
	labelled, plain, closed, merged, manyFiles, deletedFork int64
	pullCount                                               int // every pull request of repo-a
	issueCount                                              int // issues and pull requests of repo-a
	commitCount                                             int // commits on repo-a's main
	orgRepoCount                                            int
}

// giteaStack is a Gitea and a gitea-mcp in front of it, on their own network.
type giteaStack struct {
	api      *giteaAPI // as the admin
	reviewer *giteaAPI // as the reviewer
	mcpURL   string
}

// startGiteaStack starts the two containers with the docker CLI, as the compatibility suite does
// (compat/harness): this layer does not use Testcontainers. They are removed when the test ends.
func startGiteaStack(t *testing.T) *giteaStack {
	t.Helper()
	name := fmt.Sprintf("gitea-contract-%d-%d", os.Getpid(), time.Now().UnixNano())
	label := []string{"--label", "mcp-registry.test=gitea-contract"}

	if _, err := docker(nil, append([]string{"network", "create"}, append(label, name)...)...); err != nil {
		t.Fatalf("%v (is Docker running?)", err)
	}
	t.Cleanup(func() { _, _ = docker(nil, "network", "rm", name) })

	gitea := runContainer(t, name+"-gitea", nil, append(label,
		"--network", name, "--network-alias", "gitea", "-p", "127.0.0.1::3000",
		"-e", "GITEA__security__INSTALL_LOCK=true",
		"-e", "GITEA__server__ROOT_URL=http://gitea:3000/",
		"-e", "GITEA__database__DB_TYPE=sqlite3",
		"-e", "GITEA__service__DISABLE_REGISTRATION=true",
		"-e", "GITEA__log__LEVEL=Warn",
		giteaImage)...)
	base := "http://" + hostPort(t, gitea, "3000/tcp")
	awaitHTTP(t, gitea, base+"/api/healthz", 3*time.Minute)
	if out, err := docker(nil, "exec", "-u", "git", gitea,
		"gitea", "admin", "user", "create", "--username", seedAdmin, "--password", seedPassword,
		"--email", seedAdmin+"@example.com", "--admin", "--must-change-password=false"); err != nil {
		t.Fatalf("create the admin: %v: %s", err, out)
	}
	admin := &giteaAPI{t: t, base: base + "/api/v1"}
	admin.token = admin.createToken(seedAdmin)
	admin.do("POST", "/admin/users", map[string]any{
		"username": seedReviewer, "email": seedReviewer + "@example.com", "password": seedPassword,
		"must_change_password": false,
	}, nil)
	reviewer := &giteaAPI{t: t, base: admin.base}
	reviewer.token = reviewer.createToken(seedReviewer)

	// The token goes through the docker CLI's environment, not its arguments.
	mcp := runContainer(t, name+"-mcp", []string{"GITEA_ACCESS_TOKEN=" + admin.token}, append(label,
		"--network", name, "-p", "127.0.0.1::8080",
		"-e", "GITEA_HOST=http://gitea:3000", "-e", "GITEA_ACCESS_TOKEN",
		giteaMCPImage, "/app/gitea-mcp", "-t", "http", "-p", "8080", "-r")...)
	mcpBase := "http://" + hostPort(t, mcp, "8080/tcp")
	awaitHTTP(t, mcp, mcpBase+"/healthz", time.Minute)
	return &giteaStack{api: admin, reviewer: reviewer, mcpURL: mcpBase + "/mcp"}
}

// docker runs the docker CLI with env added to this process's environment and returns its output.
func docker(env []string, args ...string) (string, error) {
	cmd := exec.Command("docker", args...) //nolint:gosec // G204: the test's own docker commands, with constants and generated names
	cmd.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return strings.TrimSpace(errb.String()), fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// runContainer starts a detached container named name (pulling its image if needed) and removes it
// when the test ends, printing its last log lines if the test failed. The removal is registered
// before the start, so a container created but not started is removed too.
func runContainer(t *testing.T, name string, env []string, args ...string) string {
	t.Helper()
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command("docker", "logs", "--tail", "50", name).CombinedOutput() //nolint:gosec // G204: a container this test named
			t.Logf("last log lines of %s:\n%s", name, logs)
		}
		_, _ = docker(nil, "rm", "-f", "-v", name)
	})
	if _, err := docker(env, append([]string{"run", "-d", "--name", name}, args...)...); err != nil {
		t.Fatal(err)
	}
	return name
}

// hostPort is the loopback address docker published the container's port on.
func hostPort(t *testing.T, id, port string) string {
	t.Helper()
	out, err := docker(nil, "port", id, port)
	if err != nil {
		t.Fatal(err)
	}
	// One line per address family; the first is the IPv4 one that -p 127.0.0.1:: asked for.
	return strings.TrimSpace(strings.Split(out, "\n")[0])
}

// awaitHTTP polls url until it answers 200, failing when limit passes or the container stops.
func awaitHTTP(t *testing.T, id, url string, limit time.Duration) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		res, err := http.Get(url) //nolint:gosec // G107: the loopback address of the test's own container
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return
			}
		}
		if running, _ := docker(nil, "inspect", "-f", "{{.State.Running}}", id); running != "true" {
			t.Fatalf("container %s stopped before %s answered", id, url)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not answer 200 within %s", url, limit)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// seed fills Gitea with what the contract's variants need: every conditional field present and
// absent, and every paged list longer than one page.
//
//	org1/repo-a  topics; seedBulk+1 commits on main; issues with and without labels, assignees,
//	             milestone, ref and due date; pull requests open (labelled, assigned, with a
//	             milestone and reviews, one with an inline comment), plain, closed, merged, one
//	             with seedBulk files, one whose head fork was deleted, and seedBulk more
//	org1/repo-b  no pull requests, no topics
//	org1/bulk-NN seedBulk more repositories (empty)
func (s *giteaStack) seed() seeded {
	a, r := s.api, s.reviewer
	var out seeded

	a.do("POST", "/orgs", map[string]any{"username": seedOrg}, nil)
	for _, name := range []string{"repo-a", "repo-b"} {
		a.do("POST", "/orgs/"+seedOrg+"/repos", map[string]any{
			"name": name, "auto_init": true, "readme": "Default", "default_branch": "main",
			"description": "Synthetic repository " + name,
		}, nil)
	}
	for i := 1; i <= seedBulk; i++ {
		a.do("POST", "/orgs/"+seedOrg+"/repos", map[string]any{"name": fmt.Sprintf("bulk-%02d", i)}, nil)
	}
	out.orgRepoCount = 2 + seedBulk
	const repo = "/repos/" + seedOrg + "/repo-a"
	a.do("PUT", repo+"/topics", map[string]any{"topics": []string{"demo"}}, nil)
	a.do("PUT", repo+"/collaborators/"+seedReviewer, map[string]any{"permission": "write"}, nil)

	var label, milestone struct {
		ID int64 `json:"id"`
	}
	a.do("POST", repo+"/labels", map[string]any{"name": "bug", "color": "#ee0701"}, &label)
	a.do("POST", repo+"/milestones", map[string]any{"title": "v1"}, &milestone)

	// Commits on main: the initial one and seedBulk more.
	for i := 1; i <= seedBulk; i++ {
		a.createFile(repo, fmt.Sprintf("notes/note-%02d.txt", i), "main", "")
	}
	out.commitCount = 1 + seedBulk

	// Issues.
	a.do("POST", repo+"/issues", map[string]any{
		"title": "Issue with every field", "body": "Synthetic issue.", "assignees": []string{seedAdmin},
		"labels": []int64{label.ID}, "milestone": milestone.ID, "ref": "main",
		"due_date": "2030-01-31T00:00:00Z",
	}, nil)
	a.do("POST", repo+"/issues", map[string]any{"title": "Plain issue"}, nil)
	out.issueCount = 2

	pull := func(api *giteaAPI, head, title string, extra map[string]any) int64 {
		body := map[string]any{"head": head, "base": "main", "title": title, "body": "Synthetic pull request."}
		for k, v := range extra {
			body[k] = v
		}
		var pr struct {
			Number int64 `json:"number"`
		}
		api.do("POST", repo+"/pulls", body, &pr)
		out.pullCount++
		out.issueCount++
		return pr.Number
	}

	a.createFile(repo, "feature/labelled.txt", "main", "feat-labelled")
	out.labelled = pull(a, "feat-labelled", "Labelled pull request", map[string]any{
		"labels": []int64{label.ID}, "assignees": []string{seedAdmin}, "milestone": milestone.ID,
	})
	a.createFile(repo, "feature/plain.txt", "main", "feat-plain")
	out.plain = pull(a, "feat-plain", "Plain pull request", nil)
	a.createFile(repo, "feature/closed.txt", "main", "feat-closed")
	out.closed = pull(a, "feat-closed", "Closed pull request", nil)
	a.do("PATCH", fmt.Sprintf("%s/pulls/%d", repo, out.closed), map[string]any{"state": "closed"}, nil)
	a.createFile(repo, "feature/merged.txt", "main", "feat-merged")
	out.merged = pull(a, "feat-merged", "Merged pull request", nil)
	a.merge(fmt.Sprintf("%s/pulls/%d/merge", repo, out.merged))
	out.commitCount += 2 // the head commit and the merge commit

	files := make([]map[string]any, 0, seedBulk)
	for i := 1; i <= seedBulk; i++ {
		files = append(files, map[string]any{
			"operation": "create", "path": fmt.Sprintf("many/file-%02d.txt", i),
			"content": base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("file %d\n", i))),
		})
	}
	a.do("POST", repo+"/contents", map[string]any{
		"files": files, "message": "Add many files", "branch": "main", "new_branch": "feat-many-files",
	}, nil)
	out.manyFiles = pull(a, "feat-many-files", "Pull request with many files", nil)

	// A pull request from a fork that is deleted afterwards: its head has no repository.
	r.do("POST", repo+"/forks", map[string]any{}, nil)
	r.createFile("/repos/"+seedReviewer+"/repo-a", "fork/change.txt", "main", "fork-change")
	out.deletedFork = pull(r, seedReviewer+":fork-change", "Pull request from a deleted fork", nil)
	r.do("DELETE", "/repos/"+seedReviewer+"/repo-a", nil, nil)

	// Reviews on the labelled pull request: one with an inline comment, then enough for two pages.
	r.do("POST", fmt.Sprintf("%s/pulls/%d/reviews", repo, out.labelled), map[string]any{
		"event": "COMMENT", "body": "Review with an inline comment.",
		"comments": []map[string]any{{"path": "feature/labelled.txt", "body": "Inline comment.", "new_position": 1}},
	}, nil)
	for i := 2; i <= seedBulk; i++ {
		r.do("POST", fmt.Sprintf("%s/pulls/%d/reviews", repo, out.labelled), map[string]any{
			"event": "COMMENT", "body": fmt.Sprintf("Review %d.", i),
		}, nil)
	}

	// Enough pull requests for two pages: branches of one commit, one pull request each.
	a.createFile(repo, "bulk/base.txt", "main", "bulk-base")
	for i := 1; i <= seedBulk; i++ {
		branch := fmt.Sprintf("bulk-%02d", i)
		a.do("POST", repo+"/branches", map[string]any{"new_branch_name": branch, "old_branch_name": "bulk-base"}, nil)
		pull(a, branch, fmt.Sprintf("Bulk pull request %d", i), nil)
	}
	return out
}

// giteaAPI calls Gitea's REST API as one user.
type giteaAPI struct {
	t     *testing.T
	base  string
	token string
}

func (g *giteaAPI) createToken(user string) string {
	g.t.Helper()
	var tok struct {
		SHA1 string `json:"sha1"`
	}
	g.send("POST", "/users/"+user+"/tokens", map[string]any{"name": "contract", "scopes": []string{"all"}}, &tok,
		func(req *http.Request) { req.SetBasicAuth(user, seedPassword) })
	return tok.SHA1
}

// createFile commits a new file to branch, or to a new branch newBranch made from it.
func (g *giteaAPI) createFile(repo, path, branch, newBranch string) {
	g.t.Helper()
	body := map[string]any{
		"content": base64.StdEncoding.EncodeToString([]byte(path + "\n")),
		"message": "Add " + path, "branch": branch,
	}
	if newBranch != "" {
		body["new_branch"] = newBranch
	}
	g.do("POST", repo+"/contents/"+path, body, nil)
}

// merge merges a pull request, waiting for Gitea's mergeability check to finish.
func (g *giteaAPI) merge(path string) {
	g.t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		status, text := g.try("POST", path, map[string]any{"Do": "merge"}, nil)
		if status == http.StatusOK {
			return
		}
		if time.Now().After(deadline) {
			g.t.Fatalf("merge %s: %d %s", path, status, text)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (g *giteaAPI) do(method, path string, body, out any) {
	g.t.Helper()
	g.send(method, path, body, out, nil)
}

func (g *giteaAPI) send(method, path string, body, out any, auth func(*http.Request)) {
	g.t.Helper()
	status, text := g.request(method, path, body, out, auth)
	if status < 200 || status > 299 {
		g.t.Fatalf("%s %s: %d %s", method, path, status, text)
	}
}

func (g *giteaAPI) try(method, path string, body, out any) (int, string) {
	g.t.Helper()
	return g.request(method, path, body, out, nil)
}

func (g *giteaAPI) request(method, path string, body, out any, auth func(*http.Request)) (int, string) {
	g.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			g.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, g.base+path, reader)
	if err != nil {
		g.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != nil {
		auth(req)
	} else {
		req.Header.Set("Authorization", "token "+g.token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		g.t.Fatal(err)
	}
	if out != nil && res.StatusCode >= 200 && res.StatusCode <= 299 {
		if err := json.Unmarshal(raw, out); err != nil {
			g.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return res.StatusCode, strings.TrimSpace(string(raw))
}
