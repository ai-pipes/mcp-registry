//go:build integration

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

const (
	cliEcoRID  = "0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01"
	cliEcoCode = "rlc_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"
)

// stubRegistry is an agents registry as far as linking and unlinking reach it.
type stubRegistry struct {
	*httptest.Server
	mu         sync.Mutex
	calls      []string
	refuseCode bool
}

func newStubRegistry(t *testing.T) *stubRegistry {
	t.Helper()
	r := &stubRegistry{}
	r.Server = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.Close)
	return r
}

func (r *stubRegistry) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, req.Method+" "+req.URL.Path)
	answer := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch req.URL.Path {
	case "/.well-known/oauth-authorization-server":
		answer(200, map[string]any{
			"issuer": r.URL, "token_endpoint": r.URL + "/oauth/token", "jwks_uri": r.URL + "/jwks",
			"ecosystem": map[string]any{
				"contract_version": "1", "resource_link_endpoint": r.URL + "/api/v1/resource-links",
				"resource_sections_endpoint":  r.URL + "/api/v1/resource/sections",
				"resource_events_endpoint":    r.URL + "/api/v1/resource/events",
				"resource_link_self_endpoint": r.URL + "/api/v1/resource/link",
			},
		})
	case "/api/v1/resource-links":
		if r.refuseCode {
			answer(400, map[string]any{"type": r.URL + "/problems/invalid-link-code"})
			return
		}
		raw, _ := io.ReadAll(req.Body)
		var in struct {
			Code string          `json:"code"`
			JWK  json.RawMessage `json:"public_jwk"`
		}
		if json.Unmarshal(raw, &in) != nil || in.Code != cliEcoCode {
			answer(400, map[string]any{"type": r.URL + "/problems/validation-error"})
			return
		}
		sum := sha256.Sum256(in.JWK) // the gateway sends exactly the thumbprint's members, in order
		answer(201, map[string]any{
			"resource_id": cliEcoRID, "name": "mcp", "audience": "urn:uuid:" + cliEcoRID, "issuer": r.URL,
			"credential_thumbprint": base64.RawURLEncoding.EncodeToString(sum[:]),
		})
	case "/oauth/token":
		answer(200, map[string]any{"access_token": "resource-token", "token_type": "Bearer", "expires_in": 60})
	case "/api/v1/resource/link":
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
}

func (r *stubRegistry) link() string {
	return r.URL + "/.well-known/oauth-authorization-server#" + cliEcoCode
}

func (e *cliEnv) piped(stdin string, args ...string) cliRun {
	e.t.Helper()
	var out, errOut bytes.Buffer
	code := RunCLI(context.Background(), CLIOptions{
		Config: e.cfg, Version: "9.9.9-test", Args: args, Stdin: strings.NewReader(stdin),
		Stdout: &out, Stderr: &errOut, Env: map[string]string{},
	})
	return cliRun{code, out.String(), errOut.String()}
}

func noLinkSecrets(t *testing.T, r cliRun) {
	t.Helper()
	all := r.stdout + r.stderr
	if strings.Contains(all, "rlc_") || strings.Contains(all, "PRIVATE KEY") || strings.Contains(all, "resource-token") {
		t.Errorf("a secret in the output: %+v", r)
	}
}

const cliEcoNone = `{"source":null,"state":null,"issuer":null,"resourceId":null,"resourceName":null,"feed":{"enabled":false,"lastSuccessAt":null}}` + "\n"

func cliEcoStatus(issuer, state, enabled string) string {
	return `{"source":"link","state":"` + state + `","issuer":"` + issuer + `","resourceId":"` + cliEcoRID +
		`","resourceName":"mcp","feed":{"enabled":` + enabled + `,"lastSuccessAt":null}}` + "\n"
}

func TestCLIEcosystemLinkStatusUnlink(t *testing.T) {
	e, reg := newCLIEnv(t), newStubRegistry(t)
	want := func(r cliRun, stdout string) {
		t.Helper()
		noLinkSecrets(t, r)
		if r.code != 0 || r.stdout != stdout || r.stderr != "" {
			t.Fatalf("%+v, want stdout %s", r, stdout)
		}
	}
	want(e.run("ecosystem", "status"), cliEcoNone)
	want(e.piped(reg.link()+"\n", "ecosystem", "link"), cliEcoStatus(reg.URL, "linked", "true"))
	if n := e.count(`select count(*) from identity.ecosystem_link where source = 'link' and state = 'linked'
	    and key_sealed is not null and position('PRIVATE'::bytea in key_sealed) = 0`); n != 1 {
		t.Fatal("no sealed link")
	}
	if n := e.count(`select count(*) from platform.outbox where type = 'identity.ecosystem_linked'`); n != 1 {
		t.Fatalf("%d events", n)
	}
	audit := e.text(`select string_agg(meta::text, ' ') from platform.audit_log where action = 'ecosystem.linked'`)
	if !strings.Contains(audit, cliEcoRID) || strings.Contains(audit, "rlc_") {
		t.Fatalf("audit %s", audit)
	}
	r := e.piped(reg.link(), "ecosystem", "link")
	noLinkSecrets(t, r)
	if r.code != 1 || r.stdout != "" || !strings.HasSuffix(r.stderr, "error: already_linked: already linked\n") {
		t.Fatalf("%+v", r)
	}
	want(e.run("ecosystem", "status"), cliEcoStatus(reg.URL, "linked", "true"))

	// With the variables set beside the link the start refuses, and names this command.
	e.cfg.CallTokens = &config.CallTokenTrust{
		Issuer: "https://reg.example", Audience: "urn:uuid:" + cliEcoRID, JWKSURL: "https://reg.example/jwks",
		ResourceName: "mcp", RegistryURL: "https://reg.example",
	}
	r = e.run("ecosystem", "unlink")
	noLinkSecrets(t, r)
	if r.code != 0 || r.stdout != cliEcoStatus(reg.URL, "unlinked", "false") || strings.Contains(r.stderr, "warning") {
		t.Fatalf("%+v", r)
	}
	reg.mu.Lock()
	told := reg.calls[len(reg.calls)-1]
	reg.mu.Unlock()
	if told != "DELETE /api/v1/resource/link" {
		t.Fatalf("the registry was not told: %v", told)
	}
	r = e.piped(reg.link(), "ecosystem", "link")
	if r.code != 1 || !strings.HasSuffix(r.stderr, "error: configured_by_environment: configured by environment\n") {
		t.Fatalf("%+v", r)
	}
}

func TestCLIEcosystemUnlinkWithoutTheRegistry(t *testing.T) {
	e, reg := newCLIEnv(t), newStubRegistry(t)
	if r := e.piped(reg.link(), "ecosystem", "link"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	reg.Close()
	r := e.run("ecosystem", "unlink")
	noLinkSecrets(t, r)
	if r.code != 0 || !strings.Contains(r.stderr, "warning: the agents registry did not answer: the link is broken here only") ||
		!strings.Contains(r.stdout, `"state":"unlinked"`) {
		t.Fatalf("%+v", r)
	}
}

func TestCLIEcosystemRefusals(t *testing.T) {
	e, reg := newCLIEnv(t), newStubRegistry(t)
	for name, c := range map[string]struct {
		stdin string
		args  []string
	}{
		"not a link":       {"nonsense#" + cliEcoCode, []string{"link"}},
		"empty":            {"", []string{"link"}},
		"two lines":        {reg.link() + "\nmore\n", []string{"link"}},
		"too long":         {reg.link() + strings.Repeat(" ", 600), []string{"link"}},
		"as an argument":   {"", []string{"link", reg.link()}},
		"as a flag":        {"", []string{"link", "--link=" + reg.link()}},
		"as a subcommand":  {"", []string{reg.link()}},
		"no subcommand":    {"", nil},
		"status with more": {"", []string{"status", "x"}},
	} {
		r := e.piped(c.stdin, append([]string{"ecosystem"}, c.args...)...)
		noLinkSecrets(t, r)
		if r.code != 2 || r.stdout != "" || !strings.HasPrefix(r.stderr, "error: ") {
			t.Errorf("%s: %+v", name, r)
		}
	}
	reg.refuseCode = true
	r := e.piped(reg.link(), "ecosystem", "link")
	noLinkSecrets(t, r)
	if r.code != 1 || !strings.HasSuffix(r.stderr, "error: link_code_refused: the link code was refused\n") {
		t.Fatalf("%+v", r)
	}
	if n := e.count(`select count(*) from identity.ecosystem_link`); n != 0 {
		t.Fatalf("%d rows left", n)
	}
}

// link seals a key, so a SECRETS_KEY that does not match the data refuses it; the rest warns.
func TestCLIEcosystemLinkRefusesAMismatchedKey(t *testing.T) {
	e, reg := newKeysEnv(t), newStubRegistry(t)
	e.setCheck(e.oldBox)
	cli := &cliEnv{t: t, url: e.url, cfg: e.rotate}
	cli.cfg.SecretsKeyOld = config.SecretBytes{}
	r := cli.piped(reg.link(), "ecosystem", "link")
	if r.code != 1 || r.stderr != msgKeyMismatchRefusal+"\n" {
		t.Fatalf("%+v", r)
	}
	r = cli.run("ecosystem", "status")
	if r.code != 0 || r.stderr != msgKeyMismatchWarning+"\n" {
		t.Fatalf("%+v", r)
	}
}
