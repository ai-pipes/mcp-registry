package http_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
)

func TestCreateSkillMultipart(t *testing.T) {
	e := newEnv(t)
	got := e.upload("POST", "/api/artifacts/skill",
		part{name: "slug", value: "deploy"},
		part{name: "message", value: "m"},
		part{name: "SKILL.md", value: "---\nname: deploy\n---\n", file: true},
		part{name: "scripts/run.sh", value: "echo hi\n", file: true},
	)
	if got.Status != 201 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	valid(t, "ArtifactVersionResponse", got.Body)
	c := e.svc.create
	if c.Kind != artifacts.KindSkill || c.Slug != "deploy" || c.FolderSlug != "" || c.Message == nil || *c.Message != "m" || c.Source != nil {
		t.Fatalf("command %+v", c)
	}
	if c.UserID != member.UserID {
		t.Fatalf("principal %+v", c.Principal)
	}
	want := []artifacts.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: deploy\n---\n")}, {Path: "scripts/run.sh", Bytes: []byte("echo hi\n")}}
	if !reflect.DeepEqual(c.Files, want) {
		t.Fatalf("files %+v", c.Files)
	}
	if !strings.Contains(got.Body, `"kind":"skill","slug":"deploy"`) || !strings.Contains(got.Body, `"number":1`) {
		t.Fatalf("body %s", got.Body)
	}
}

func TestCreateWithSourceAndFolder(t *testing.T) {
	e := newEnv(t)
	commit := strings.Repeat("c", 40)
	got := e.upload("POST", "/api/artifacts/subagent",
		part{name: "slug", value: "reviewer"},
		part{name: "folder", value: "team-a"},
		part{name: "sourceHost", value: "github.com"},
		part{name: "sourceRepo", value: "o/r"},
		part{name: "sourcePath", value: ""},
		part{name: "sourceRef", value: "main"},
		part{name: "sourceCommit", value: commit},
		part{name: "SUBAGENT.md", value: "x", file: true},
	)
	if got.Status != 201 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	c := e.svc.create
	if c.Kind != artifacts.KindSubagent || c.FolderSlug != "team-a" || c.Source == nil || c.SourceCommit == nil || *c.SourceCommit != commit {
		t.Fatalf("command %+v", c)
	}
	if s := c.Source; s.Host != "github.com" || s.Repo != "o/r" || s.Path != "" || s.Ref == nil || *s.Ref != "main" {
		t.Fatalf("source %+v", s)
	}
}

func TestUploadRefusals(t *testing.T) {
	e := newEnv(t)
	t.Run("501 file parts", func(t *testing.T) {
		parts := []part{{name: "slug", value: "deploy"}}
		for i := range 501 {
			parts = append(parts, part{name: fmt.Sprintf("f%d.txt", i), value: "x", file: true})
		}
		wantCode(t, e.upload("POST", "/api/artifacts/skill", parts...), 413, "limit_exceeded")
	})
	t.Run("a part over 1 MiB", func(t *testing.T) {
		wantCode(t, e.upload("POST", "/api/artifacts/skill", part{name: "slug", value: "deploy"},
			part{name: "big.bin", value: strings.Repeat("x", 1_048_577), file: true}), 413, "limit_exceeded")
	})
	t.Run("a part of exactly 1 MiB", func(t *testing.T) {
		got := e.upload("POST", "/api/artifacts/skill", part{name: "slug", value: "deploy"},
			part{name: "big.bin", value: strings.Repeat("x", 1_048_576), file: true})
		if got.Status != 201 {
			t.Fatalf("got %d %s", got.Status, got.Body)
		}
	})
	t.Run("unknown text field", func(t *testing.T) {
		wantCode(t, e.upload("POST", "/api/artifacts/skill", part{name: "slug", value: "deploy"}, part{name: "x", value: "1"}), 422, "invalid_request")
	})
	t.Run("repeated text field", func(t *testing.T) {
		wantCode(t, e.upload("POST", "/api/artifacts/skill", part{name: "slug", value: "deploy"}, part{name: "slug", value: "other"}), 422, "invalid_request")
	})
	t.Run("JSON body", func(t *testing.T) {
		wantReply(t, e.do("POST", "/api/artifacts/skill", `{"slug":"deploy"}`, "Content-Type", "application/json"), 422,
			errBody("invalid_request", "expected multipart/form-data"))
	})
	t.Run("sourceRepo alone", func(t *testing.T) {
		got := e.upload("POST", "/api/artifacts/skill", part{name: "slug", value: "deploy"}, part{name: "sourceRepo", value: "o/r"})
		wantCode(t, got, 422, "invalid_request")
		if !strings.Contains(got.Body, "source fields must be given all together") {
			t.Fatalf("body %s", got.Body)
		}
	})
	t.Run("sourceRef without the others", func(t *testing.T) {
		wantCode(t, e.upload("POST", "/api/artifacts/skill", part{name: "slug", value: "deploy"}, part{name: "sourceRef", value: "main"}), 422, "invalid_request")
	})
	t.Run("missing slug", func(t *testing.T) {
		wantReply(t, e.upload("POST", "/api/artifacts/skill", part{name: "SKILL.md", value: "x", file: true}), 422,
			errBody("invalid_request", "slug: is required"))
	})
	t.Run("bad slug", func(t *testing.T) {
		wantCode(t, e.upload("POST", "/api/artifacts/skill", part{name: "slug", value: "Bad Slug"}), 422, "invalid_request")
	})
	t.Run("the body is not read past an oversized part", func(t *testing.T) {
		body, ct := multipartBody(t, part{name: "slug", value: "deploy"},
			part{name: "big.bin", value: strings.Repeat("x", 3*1_048_576), file: true},
			part{name: "after.txt", value: "never read", file: true})
		// The reader may take the part's first 1 MiB + 1 byte and what the multipart reader buffers
		// around it, never the rest of the 3 MiB part or the part after it.
		limit := bytes.Index(body, []byte("big.bin")) + 1_048_576 + 64*1024
		req := newRequest(t, "POST", "/api/artifacts/skill", nil, "Content-Type", ct)
		req.Body = io.NopCloser(&tripwire{t: t, r: bytes.NewReader(body), limit: limit})
		wantCode(t, e.send(req), 413, "limit_exceeded")
	})
	t.Run("a cut body", func(t *testing.T) {
		body, ct := multipartBody(t, part{name: "slug", value: "deploy"}, part{name: "a.txt", value: strings.Repeat("x", 4096), file: true})
		req := newRequest(t, "POST", "/api/artifacts/skill", body, "Content-Type", ct)
		req.Body = maxBytes(req.Body, 1024)
		wantReply(t, e.send(req), 413, errBody("limit_exceeded", "request body is too large"))
	})
	if len(e.svc.calls) != 1 {
		t.Fatalf("the service was reached by a refused upload: %v", e.svc.calls)
	}
}

func TestPublishVersionKeepAndStaleBase(t *testing.T) {
	e := newEnv(t)
	got := e.upload("PUT", "/api/artifacts/skill/deploy",
		part{name: "baseVersion", value: "1"},
		part{name: "keep", value: `["a.txt"]`},
		part{name: "SKILL.md", value: "x", file: true},
	)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	valid(t, "ArtifactVersionResponse", got.Body)
	s := e.svc.submit
	if s.Kind != artifacts.KindSkill || s.Slug != "deploy" || s.BaseVersion != 1 || !reflect.DeepEqual(s.Keep, []string{"a.txt"}) || len(s.Files) != 1 {
		t.Fatalf("command %+v", s)
	}

	t.Run("baseVersion 0 is valid", func(t *testing.T) {
		got := e.upload("PUT", "/api/artifacts/skill/deploy", part{name: "baseVersion", value: "0"}, part{name: "SKILL.md", value: "x", file: true})
		if got.Status != 200 || e.svc.submit.BaseVersion != 0 || e.svc.submit.Keep == nil || len(e.svc.submit.Keep) != 0 {
			t.Fatalf("got %d %s %+v", got.Status, got.Body, e.svc.submit)
		}
	})
	t.Run("stale base", func(t *testing.T) {
		e.svc.err = kernel.NewDomainError("version_conflict", "skill \"deploy\" changed: version 2 is current")
		got := e.upload("PUT", "/api/artifacts/skill/deploy", part{name: "baseVersion", value: "1"}, part{name: "SKILL.md", value: "x", file: true})
		e.svc.err = nil
		wantCode(t, got, 409, "version_conflict")
	})
	for _, keep := range []string{`"a.txt"`, `{"a":1}`, `null`, `[1]`, `[null]`, `not json`} {
		t.Run("keep "+keep, func(t *testing.T) {
			got := e.upload("PUT", "/api/artifacts/skill/deploy", part{name: "baseVersion", value: "1"}, part{name: "keep", value: keep})
			wantCode(t, got, 422, "invalid_request")
			if !strings.Contains(got.Body, "keep must be a JSON array of paths") {
				t.Fatalf("body %s", got.Body)
			}
		})
	}
	t.Run("missing baseVersion", func(t *testing.T) {
		wantReply(t, e.upload("PUT", "/api/artifacts/skill/deploy", part{name: "SKILL.md", value: "x", file: true}), 422,
			errBody("invalid_request", "baseVersion: is required"))
	})
	for _, base := range []string{"-1", "1.5", "x", "2147483648"} {
		t.Run("baseVersion "+base, func(t *testing.T) {
			wantCode(t, e.upload("PUT", "/api/artifacts/skill/deploy", part{name: "baseVersion", value: base}), 422, "invalid_request")
		})
	}
	t.Run("a create field is not a publish field", func(t *testing.T) {
		wantCode(t, e.upload("PUT", "/api/artifacts/skill/deploy", part{name: "baseVersion", value: "1"}, part{name: "slug", value: "x"}), 422, "invalid_request")
	})
}

func TestListWithQuery(t *testing.T) {
	e := newEnv(t)
	hit := sampleView()
	e.svc.result = artifacts.SearchResult{Hits: []artifacts.ArtifactHit{{Artifact: hit, Score: 0.75}}}
	got := e.do("GET", "/api/artifacts/skill?q=docker&folder=a", nil)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	valid(t, "ArtifactList", got.Body)
	if strings.Contains(got.Body, "nextCursor") {
		t.Fatalf("a search has one page: %s", got.Body)
	}
	q := e.svc.search
	if q.Kind != artifacts.KindSkill || q.Query != "docker" || q.Limit != 50 || !reflect.DeepEqual(q.FolderSlugs, []string{"a"}) || q.UserID != member.UserID {
		t.Fatalf("query %+v", q)
	}
	if !strings.Contains(got.Body, `"score":0.75`) || !strings.Contains(got.Body, `"folder":{"slug":"general","name":"General"}`) {
		t.Fatalf("body %s", got.Body)
	}

	t.Run("without a folder every visible folder is searched", func(t *testing.T) {
		e.do("GET", "/api/artifacts/skill?q=docker", nil)
		if e.svc.search.FolderSlugs != nil {
			t.Fatalf("folders %v", e.svc.search.FolderSlugs)
		}
	})
	t.Run("unknown folder", func(t *testing.T) {
		e.svc.result = artifacts.SearchResult{Hits: []artifacts.ArtifactHit{}, UnknownFolder: "a"}
		wantReply(t, e.do("GET", "/api/artifacts/skill?q=docker&folder=a", nil), 404, errBody("not_found", `folder "a" not found`))
		// an archived folder the caller sees is no unknown one (it lists): only active folders are
		// searched, so the answer is empty
		e.svc.result = artifacts.SearchResult{Hits: []artifacts.ArtifactHit{}, ArchivedFolder: "a"}
		wantReply(t, e.do("GET", "/api/artifacts/skill?q=docker&folder=a", nil), 200, `{"artifacts":[]}`)
	})
	t.Run("no hits is an empty list", func(t *testing.T) {
		e.svc.result = artifacts.SearchResult{Hits: []artifacts.ArtifactHit{}}
		wantReply(t, e.do("GET", "/api/artifacts/skill?q=docker", nil), 200, `{"artifacts":[]}`)
	})
	t.Run("the limit bounds the hits, 50 at most", func(t *testing.T) {
		for limit, want := range map[string]int{"5": 5, "500": 50} {
			if got := e.do("GET", "/api/artifacts/skill?q=docker&limit="+limit, nil); got.Status != 200 || e.svc.search.Limit != want {
				t.Fatalf("limit %s: %d, asked for %d", limit, got.Status, e.svc.search.Limit)
			}
		}
	})
	t.Run("a search takes no cursor", func(t *testing.T) {
		wantReply(t, e.do("GET", "/api/artifacts/skill?q=docker&cursor=ZGVwbG95", nil), 422, errBody("invalid_request", "cursor: cannot be combined with q"))
	})
	t.Run("bad query", func(t *testing.T) {
		wantCode(t, e.do("GET", "/api/artifacts/skill?q="+strings.Repeat("x", 501), nil), 422, "invalid_request")
		wantCode(t, e.do("GET", "/api/artifacts/skill?folder=A", nil), 422, "invalid_request")
		wantCode(t, e.do("GET", "/api/artifacts/skill?status=gone", nil), 422, "invalid_request")
	})
}

func TestListPage(t *testing.T) {
	e := newEnv(t)
	e.svc.list = artifacts.ArtifactPage{Next: "old", Artifacts: []artifacts.ArtifactSummary{
		{Kind: artifacts.KindSkill, Slug: "deploy", FolderSlug: "general", FolderName: "General", Name: "deploy", Description: "Deploys <x>", Status: artifacts.StatusActive, Version: 2, UpdatedAt: t0},
		{Kind: artifacts.KindSkill, Slug: "old", FolderSlug: "general", FolderName: "General", Status: artifacts.StatusArchived, HasPending: true, UpdatedAt: t0},
	}}
	got := e.do("GET", "/api/artifacts/skill", nil)
	wantReply(t, got, 200, `{"artifacts":[`+
		`{"kind":"skill","slug":"deploy","name":"deploy","description":"Deploys <x>","status":"active","folder":{"slug":"general","name":"General"},"version":2,"hasPending":false,"updatedAt":"2026-12-13T10:00:00.123Z"},`+
		`{"kind":"skill","slug":"old","name":"","description":"","status":"archived","folder":{"slug":"general","name":"General"},"version":null,"hasPending":true,"updatedAt":"2026-12-13T10:00:00.123Z"}`+
		`],"nextCursor":"b2xk"}`)
	valid(t, "ArtifactList", got.Body)
	if q := e.svc.listQuery; q.UserID != member.UserID || q.Kind != artifacts.KindSkill || q.FolderSlug != "" || q.Status != artifacts.StatusActive || q.After != "" || q.Limit != 100 {
		t.Fatalf("query %+v", q)
	}
	e.do("GET", "/api/artifacts/skill?folder=team-a&limit=500&cursor=b2xk&status=archived", nil)
	if q := e.svc.listQuery; q.FolderSlug != "team-a" || q.After != "old" || q.Limit != 500 || q.Status != artifacts.StatusArchived {
		t.Fatalf("query %+v", q)
	}
	e.do("GET", "/api/artifacts/skill?status=all&q=%20", nil)
	if q := e.svc.listQuery; q.Status != "" {
		t.Fatalf("query %+v", q)
	}
	e.svc.list = artifacts.ArtifactPage{}
	wantReply(t, e.do("GET", "/api/artifacts/subagent", nil), 200, `{"artifacts":[]}`)
}

func TestListRefusesABadLimitOrCursor(t *testing.T) {
	e := newEnv(t)
	for query, want := range map[string]string{
		"limit=0":   "limit: must be at least 1",
		"limit=501": "limit: must be at most 500",
		"limit=x":   "limit: must be a number",
		"limit=1.5": "limit: must be an integer",
		"cursor=":   "cursor: is not a cursor of this listing",
		// not base64url, a slug as it is, "Bad Slug", and 65 characters
		"cursor=%21":         "cursor: is not a cursor of this listing",
		"cursor=deploy-it":   "cursor: is not a cursor of this listing",
		"cursor=QmFkIFNsdWc": "cursor: is not a cursor of this listing",
		"cursor=" + base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("a", 65))): "cursor: is not a cursor of this listing",
	} {
		wantReply(t, e.do("GET", "/api/artifacts/skill?"+query, nil), 422, errBody("invalid_request", want))
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was asked: %v", e.svc.calls)
	}
}

func TestGetArtifactCarriesTheEntryFile(t *testing.T) {
	e := newEnv(t)
	e.svc.view = sampleView()
	e.svc.fileBytes = []byte("---\nname: deploy\n---\n")
	e.svc.fileEntry = artifacts.ManifestEntry{Path: "SKILL.md", SHA256: strings.Repeat("a", 64), Size: 21}
	got := e.do("GET", "/api/artifacts/skill/deploy", nil)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	valid(t, "ArtifactView", got.Body)
	if f := e.svc.file; f.path != "SKILL.md" || f.version != 1 || f.slug != "deploy" {
		t.Fatalf("entry read %+v", f)
	}
	if !strings.Contains(got.Body, `"entry":{"path":"SKILL.md","content":"---\nname: deploy\n---\n","sha256":"`+strings.Repeat("a", 64)+`"}`) {
		t.Fatalf("body %s", got.Body)
	}
	if !strings.Contains(got.Body, `"fields":{"n":3,"name":"deploy"}`) || !strings.Contains(got.Body, `"source":null`) || !strings.Contains(got.Body, `"pending":null`) {
		t.Fatalf("body %s", got.Body)
	}

	t.Run("nothing published", func(t *testing.T) {
		v := sampleView()
		pending := sampleVersion()
		pending.Number, pending.State, pending.PublishedAt, pending.Fields, pending.Files = 0, artifacts.StatePending, nil, nil, nil
		v.Current, v.Pending = nil, &pending
		ref := "main"
		v.Source = &artifacts.Source{SourceRef: artifacts.SourceRef{Host: "github.com", Repo: "o/r", Ref: &ref}, SyncedVersion: 0}
		e.svc.view, e.svc.calls = v, nil
		got := e.do("GET", "/api/artifacts/subagent/deploy", nil)
		if got.Status != 200 {
			t.Fatalf("got %d %s", got.Status, got.Body)
		}
		valid(t, "ArtifactView", got.Body)
		if !strings.Contains(got.Body, `"entry":null`) || !strings.Contains(got.Body, `"current":null`) || !strings.Contains(got.Body, `"number":null`) ||
			!strings.Contains(got.Body, `"fields":{}`) || !strings.Contains(got.Body, `"files":[]`) || !strings.Contains(got.Body, `"ref":"main"`) {
			t.Fatalf("body %s", got.Body)
		}
		if slices.Contains(e.svc.calls, "GetFile") {
			t.Fatalf("the entry was read without a current version")
		}
	})
}

func TestHistoryAndVersion(t *testing.T) {
	e := newEnv(t)
	v2 := sampleVersion()
	v2.Number = 2
	e.svc.history = []artifacts.VersionView{v2, sampleVersion()}
	got := e.do("GET", "/api/artifacts/skill/deploy/history", nil)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	validList(t, "VersionView", got.Body)
	if strings.Index(got.Body, `"number":2`) > strings.Index(got.Body, `"number":1`) {
		t.Fatalf("not newest first: %s", got.Body)
	}
	e.svc.history = nil
	wantReply(t, e.do("GET", "/api/artifacts/skill/deploy/history", nil), 200, `[]`)

	got = e.do("GET", "/api/artifacts/skill/deploy/versions/7", nil)
	if got.Status != 200 || e.svc.file.version != 7 {
		t.Fatalf("got %d %s (%d)", got.Status, got.Body, e.svc.file.version)
	}
	valid(t, "VersionView", got.Body)
	for _, n := range []string{"0", "-1", "x", "1.0", "01x", "2147483648"} {
		wantCode(t, e.do("GET", "/api/artifacts/skill/deploy/versions/"+n, nil), 404, "not_found")
	}
}

func TestGetFile(t *testing.T) {
	e := newEnv(t)
	sha := strings.Repeat("b", 64)
	t.Run("text", func(t *testing.T) {
		e.svc.fileBytes, e.svc.fileEntry = []byte("hello\n"), artifacts.ManifestEntry{Path: "docs/a.md", SHA256: sha, Size: 6}
		got := e.do("GET", "/api/artifacts/skill/deploy/file?path=docs/a.md", nil)
		if got.Status != 200 || got.Body != "hello\n" {
			t.Fatalf("got %d %q", got.Status, got.Body)
		}
		h := got.Header
		if h.Get("Content-Type") != "text/plain; charset=utf-8" || h.Get("ETag") != `"sha256-`+sha+`"` || h.Get("Cache-Control") != "private, no-cache" || h.Get("Content-Disposition") != "" ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "sandbox; default-src 'none'; frame-ancestors 'none'" {
			t.Fatalf("headers %v", h)
		}
		if f := e.svc.file; f.path != "docs/a.md" || f.version != 0 || f.kind != artifacts.KindSkill {
			t.Fatalf("asked %+v", f)
		}
	})
	t.Run("binary", func(t *testing.T) {
		e.svc.fileBytes, e.svc.fileEntry = []byte{0, 1, 2}, artifacts.ManifestEntry{Path: "img/logo.png", SHA256: sha, Size: 3, Binary: true}
		got := e.do("GET", "/api/artifacts/skill/deploy/file?path=img/logo.png&version=2", nil)
		h := got.Header
		if got.Status != 200 || h.Get("Content-Type") != "application/octet-stream" || h.Get("Content-Disposition") != `attachment; filename="logo.png"` ||
			h.Get("Content-Security-Policy") != "sandbox; default-src 'none'; frame-ancestors 'none'" {
			t.Fatalf("got %d %v", got.Status, h)
		}
		if e.svc.file.version != 2 {
			t.Fatalf("version %d", e.svc.file.version)
		}
	})
	t.Run("a quote in the name is escaped", func(t *testing.T) {
		e.svc.fileBytes, e.svc.fileEntry = []byte{0}, artifacts.ManifestEntry{Path: `a"b\\c.bin`, SHA256: sha, Size: 1, Binary: true}
		got := e.do("GET", "/api/artifacts/skill/deploy/file?path=x", nil)
		if cd := got.Header.Get("Content-Disposition"); cd != `attachment; filename="a\"b\\\\c.bin"` {
			t.Fatalf("disposition %q", cd)
		}
	})
	t.Run("binary with a non-ASCII name", func(t *testing.T) {
		e.svc.fileBytes, e.svc.fileEntry = []byte{0}, artifacts.ManifestEntry{Path: "файл.bin", SHA256: sha, Size: 1, Binary: true}
		got := e.do("GET", "/api/artifacts/skill/deploy/file?path=%D1%84%D0%B0%D0%B9%D0%BB.bin", nil)
		if cd := got.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, "filename*=UTF-8''%D1%84%D0%B0%D0%B9%D0%BB.bin") {
			t.Fatalf("disposition %q", cd)
		}
	})
	e.svc.calls = nil
	t.Run("a climbing path", func(t *testing.T) {
		wantCode(t, e.do("GET", "/api/artifacts/skill/deploy/file?path=../x", nil), 422, "invalid_path")
		wantCode(t, e.do("GET", "/api/artifacts/skill/deploy/file?path=a/%00b", nil), 422, "invalid_path")
	})
	t.Run("missing path", func(t *testing.T) {
		wantReply(t, e.do("GET", "/api/artifacts/skill/deploy/file", nil), 422, errBody("invalid_request", "path: is required"))
	})
	t.Run("bad version", func(t *testing.T) {
		wantCode(t, e.do("GET", "/api/artifacts/skill/deploy/file?path=a&version=0", nil), 422, "invalid_request")
		wantCode(t, e.do("GET", "/api/artifacts/skill/deploy/file?path=a&version=x", nil), 422, "invalid_request")
	})
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
	t.Run("the service's refusal", func(t *testing.T) {
		e.svc.err = kernel.NewDomainError("not_found", `file "a" not found`)
		wantReply(t, e.do("GET", "/api/artifacts/skill/deploy/file?path=a", nil), 404, errBody("not_found", `file "a" not found`))
	})
}

func TestDiffQuery(t *testing.T) {
	e := newEnv(t)
	patch := "@@ -1 +1 @@\n-a\n+b\n"
	e.svc.diffs = []artifacts.FileDiff{{Path: "a.txt", Status: "modified", Patch: &patch}, {Path: "big", Status: "modified", TooLarge: true}}
	got := e.do("GET", "/api/artifacts/skill/deploy/diff?from=1&to=pending", nil)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	validList(t, "FileDiff", got.Body)
	if q := e.svc.diff; q.From != 1 || !q.ToPending || q.To != 0 || q.Slug != "deploy" || q.Kind != artifacts.KindSkill || q.UserID != member.UserID {
		t.Fatalf("query %+v", q)
	}
	if !strings.Contains(got.Body, `{"path":"big","status":"modified","patch":null,"tooLarge":true}`) || strings.Count(got.Body, "tooLarge") != 1 {
		t.Fatalf("body %s", got.Body)
	}
	e.do("GET", "/api/artifacts/skill/deploy/diff?from=0&to=3", nil)
	if q := e.svc.diff; q.From != 0 || q.To != 3 || q.ToPending {
		t.Fatalf("query %+v", q)
	}
	e.do("GET", "/api/artifacts/skill/deploy/diff?from=0&to=rejected&id="+versionID, nil)
	if q := e.svc.diff; q.From != 0 || q.To != 0 || q.ToPending || q.RejectedID != versionID || q.UserID != member.UserID {
		t.Fatalf("query %+v", q)
	}
	e.do("GET", "/api/artifacts/skill/deploy/diff?from=0&to=3&id="+versionID, nil)
	if q := e.svc.diff; q.To != 3 || q.RejectedID != "" {
		t.Fatalf("an id without to=rejected: %+v", q)
	}
	e.svc.calls = nil
	for _, q := range []string{"from=0&to=rejected", "from=0&to=rejected&id="} {
		wantReply(t, e.do("GET", "/api/artifacts/skill/deploy/diff?"+q, nil), 422, errBody("invalid_request", "id: is required"))
	}
	for _, q := range []string{"to=rejected&id=" + versionID, "from=1&to=0", "to=1", "from=1", "from=-1&to=1", "from=1&to=x", "from=1&to=2147483648"} {
		wantCode(t, e.do("GET", "/api/artifacts/skill/deploy/diff?"+q, nil), 422, "invalid_request")
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
}

func TestContentChecks(t *testing.T) {
	e := newEnv(t)
	e.svc.report = artifacts.CheckReport{High: 1, Warnings: 2, Findings: []artifacts.CheckFinding{
		{Rule: "bidi-control", Severity: "high", Path: "SKILL.md", Line: 7, Description: "U+202E"},
		{Rule: "zero-width", Severity: "warning", Path: "a.txt", Description: "in the name"},
	}}
	got := e.do("GET", "/api/artifacts/skill/deploy/checks?version=3", nil)
	wantReply(t, got, 200, `{"high":1,"warnings":2,"findings":[`+
		`{"rule":"bidi-control","severity":"high","path":"SKILL.md","line":7,"description":"U+202E"},`+
		`{"rule":"zero-width","severity":"warning","path":"a.txt","line":null,"description":"in the name"}]}`)
	valid(t, "ContentChecks", got.Body)
	if q := e.svc.checksQuery; q.Version != 3 || q.Pending || q.Slug != "deploy" || q.Kind != artifacts.KindSkill || q.UserID != member.UserID {
		t.Fatalf("query %+v", q)
	}
	e.svc.report = artifacts.CheckReport{}
	wantReply(t, e.do("GET", "/api/artifacts/subagent/deploy/checks?version=pending", nil), 200, `{"high":0,"warnings":0,"findings":[]}`)
	if q := e.svc.checksQuery; !q.Pending || q.Version != 0 || q.Kind != artifacts.KindSubagent {
		t.Fatalf("query %+v", q)
	}
	e.svc.calls = nil
	for _, q := range []string{"", "?version=0", "?version=x", "?version=2147483648"} {
		wantCode(t, e.do("GET", "/api/artifacts/skill/deploy/checks"+q, nil), 422, "invalid_request")
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
}

func TestAPublishedVersionCarriesItsChecks(t *testing.T) {
	e := newEnv(t)
	send := func() string {
		body, ct := multipartBody(t, part{name: "baseVersion", value: "1"}, part{name: "SKILL.md", file: true, value: "x"})
		got := e.do("PUT", "/api/artifacts/skill/deploy", body, "Content-Type", ct)
		if got.Status != 200 {
			t.Fatalf("got %d %s", got.Status, got.Body)
		}
		valid(t, "ArtifactVersionResponse", got.Body)
		return got.Body
	}
	if body := send(); strings.Contains(body, `"checks"`) {
		t.Fatalf("checks nobody ran: %s", body)
	}
	e.svc.checks = &artifacts.CheckReport{}
	if body := send(); !strings.HasSuffix(body, `"checks":{"high":0,"warnings":0,"findings":[]}}`) {
		t.Fatalf("body %s", body)
	}
}

func TestArchiveMoveRestore(t *testing.T) {
	e := newEnv(t)
	send := func(method, path string, body any) reply {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		e.svc.onWrite = cancel // the client goes away while the write runs
		req := newRequest(t, method, path, body).WithContext(ctx)
		return e.send(req)
	}
	wantReply(t, send("POST", "/api/artifacts/skill/deploy/archive", nil), 204, "")
	if e.svc.writeCtxErr != nil || e.svc.target.Slug != "deploy" || e.svc.target.UserID != member.UserID {
		t.Fatalf("archive: ctx %v, %+v", e.svc.writeCtxErr, e.svc.target)
	}
	wantReply(t, send("POST", "/api/artifacts/subagent/deploy/unarchive", nil), 204, "")
	if e.svc.writeCtxErr != nil || e.svc.target.Kind != artifacts.KindSubagent {
		t.Fatalf("unarchive: ctx %v, %+v", e.svc.writeCtxErr, e.svc.target)
	}
	wantReply(t, send("POST", "/api/artifacts/skill/deploy/move", map[string]any{"folder": "team-a"}), 204, "")
	if e.svc.writeCtxErr != nil || e.svc.move.ToFolder != "team-a" || e.svc.move.Slug != "deploy" {
		t.Fatalf("move: ctx %v, %+v", e.svc.writeCtxErr, e.svc.move)
	}
	got := send("POST", "/api/artifacts/skill/deploy/restore", map[string]any{"version": 1, "baseVersion": 3})
	if got.Status != 200 || e.svc.writeCtxErr != nil {
		t.Fatalf("restore: %d %s, ctx %v", got.Status, got.Body, e.svc.writeCtxErr)
	}
	valid(t, "ArtifactVersionResponse", got.Body)
	if r := e.svc.restore; r.Version != 1 || r.BaseVersion != 3 || r.Slug != "deploy" {
		t.Fatalf("restore %+v", r)
	}
	t.Run("upload writes are detached too", func(t *testing.T) {
		body, ct := multipartBody(t, part{name: "slug", value: "deploy"}, part{name: "SKILL.md", value: "x", file: true})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		e.svc.onWrite = cancel
		e.send(newRequest(t, "POST", "/api/artifacts/skill", body, "Content-Type", ct).WithContext(ctx))
		if e.svc.writeCtxErr != nil {
			t.Fatalf("create: ctx %v", e.svc.writeCtxErr)
		}
	})
	e.svc.onWrite, e.svc.calls = nil, nil
	t.Run("bad bodies", func(t *testing.T) {
		wantReply(t, e.do("POST", "/api/artifacts/skill/deploy/move", map[string]any{}), 422, errBody("invalid_request", "folder: is required"))
		wantCode(t, e.do("POST", "/api/artifacts/skill/deploy/move", map[string]any{"folder": "../x"}), 422, "invalid_request")
		wantReply(t, e.do("POST", "/api/artifacts/skill/deploy/restore", map[string]any{"baseVersion": 1}), 422, errBody("invalid_request", "version: is required"))
		wantCode(t, e.do("POST", "/api/artifacts/skill/deploy/restore", map[string]any{"version": 0, "baseVersion": 1}), 422, "invalid_request")
		wantCode(t, e.do("POST", "/api/artifacts/skill/deploy/restore", map[string]any{"version": 1.5, "baseVersion": 1}), 422, "invalid_request")
		wantCode(t, e.do("POST", "/api/artifacts/skill/deploy/restore", `{bad`), 422, "invalid_request")
	})
	t.Run("a JSON body over 1 MiB", func(t *testing.T) {
		// The upload prefix's 11 MiB cap covers these routes too; their own JSON cap is 1 MiB.
		big := `{"folder":"x","version":1,"baseVersion":1,"versionId":"v","pad":"` + strings.Repeat("a", 1<<20) + `"}`
		for _, path := range []string{"move", "restore", "approve", "reject"} {
			wantReply(t, e.do("POST", "/api/artifacts/skill/deploy/"+path, big), 413, errBody("limit_exceeded", "request body is too large"))
		}
	})
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
	t.Run("a refused write", func(t *testing.T) {
		e.svc.err = kernel.NewDomainError("forbidden", "you may not publish in folder \"general\"")
		wantCode(t, e.do("POST", "/api/artifacts/skill/deploy/archive", nil), 403, "forbidden")
	})
}

// tripwire is a body that fails the test when it is read past limit bytes.
type tripwire struct {
	t     *testing.T
	r     *bytes.Reader
	read  int
	limit int
}

func (w *tripwire) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	w.read += n
	if w.read > w.limit {
		w.t.Errorf("the body was read to byte %d, past %d", w.read, w.limit)
		return n, errors.New("read past the limit")
	}
	return n, err
}

// The rejected version is part of one artifact's answer and of no list, whatever the use case gave.
func TestTheRejectedVersionIsInOneAnswerOnly(t *testing.T) {
	e := newEnv(t)
	note, reviewerID, name := "say what it needs", admin.UserID, "Rob"
	v := sampleVersion()
	v.ID, v.Number, v.State, v.PublishedAt, v.ReviewerID, v.ReviewNote = versionID, 0, artifacts.StateRejected, nil, &reviewerID, &note
	view := sampleView()
	view.Rejected = &artifacts.RejectedView{VersionView: v, ReviewerName: &name, RejectedAt: t0}
	e.svc.view = view
	got := e.do("GET", "/api/artifacts/skill/deploy", nil)
	valid(t, "ArtifactView", got.Body)
	var body struct {
		Rejected map[string]any `json:"rejected"`
	}
	if err := json.Unmarshal([]byte(got.Body), &body); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"id": versionID, "number": nil, "state": "rejected", "reviewNote": note, "reviewerId": reviewerID,
		"reviewerName": name, "rejectedAt": "2026-12-13T10:00:00.123Z",
	} {
		if got, ok := body.Rejected[key]; !ok || got != want {
			t.Errorf("%s = %v (%v), want %v", key, got, ok, want)
		}
	}

	view.Rejected.ReviewerName = nil
	got = e.do("GET", "/api/artifacts/skill/deploy", nil)
	valid(t, "ArtifactView", got.Body)
	if !strings.Contains(got.Body, `"reviewerName":null`) {
		t.Fatalf("an unknown reviewer: %s", got.Body)
	}

	e.svc.pendingItems = []artifacts.ReviewItem{{Artifact: view, Pending: sampleVersion()}}
	e.svc.result = artifacts.SearchResult{Hits: []artifacts.ArtifactHit{{Artifact: view, Score: 1}}}
	for _, path := range []string{"/api/reviews", "/api/artifacts/skill?q=deploy"} {
		got := e.do("GET", path, nil)
		if got.Status != 200 || !strings.Contains(got.Body, `"slug":"deploy"`) || strings.Contains(got.Body, "rejected") || strings.Contains(got.Body, note) {
			t.Errorf("%s: %d %s", path, got.Status, got.Body)
		}
	}

	e.svc.view.Rejected = nil
	if got := e.do("GET", "/api/artifacts/skill/deploy", nil); strings.Contains(got.Body, "rejected") {
		t.Fatalf("nothing rejected: %s", got.Body)
	}
}
