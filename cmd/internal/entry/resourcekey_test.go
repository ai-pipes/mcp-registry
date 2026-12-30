package entry

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// resource-public-key is run before the resource exists in the agents registry, so it needs the
// key file alone: no configuration and no database.
func TestResourcePublicKeyNeedsOnlyTheKeyFile(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	good, bad, missing := filepath.Join(dir, "k.pem"), filepath.Join(dir, "bad.pem"), filepath.Join(dir, "none.pem")
	if err := os.WriteFile(good, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("SECRET-NOT-A-KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	jwk := fmt.Sprintf(`{"crv":"Ed25519","kty":"OKP","x":%q}`, base64.RawURLEncoding.EncodeToString(pub))
	sum := sha256.Sum256([]byte(jwk))
	kid := "kid: " + base64.RawURLEncoding.EncodeToString(sum[:]) + "\n"
	env := func(path string) map[string]string { return map[string]string{"CALL_TOKEN_RESOURCE_KEY_FILE": path} }

	for _, tc := range []struct {
		name           string
		args           []string
		env            map[string]string
		code           int
		stdout, stderr string
	}{
		{"the flag", []string{"--key-file", good}, nil, 0, jwk + "\n", kid},
		{"the flag with =", []string{"--key-file=" + good}, nil, 0, jwk + "\n", kid},
		{"the variable", nil, env(good), 0, jwk + "\n", kid},
		{"the flag wins", []string{"--key-file", good}, env(missing), 0, jwk + "\n", kid},
		{"no key", nil, nil, 1, "", "error: CALL_TOKEN_RESOURCE_KEY_FILE is not set\n"},
		{"an empty variable", nil, env(""), 1, "", "error: CALL_TOKEN_RESOURCE_KEY_FILE is not set\n"},
		{"unreadable", nil, env(missing), 1, "", "error: CALL_TOKEN_RESOURCE_KEY_FILE: cannot read the file " + missing + "\n"},
		{"not a key", []string{"--key-file", bad}, nil, 1, "", "error: CALL_TOKEN_RESOURCE_KEY_FILE: must be a PKCS#8 PEM Ed25519 or P-256 private key (the file " + bad + ")\n"},
	} {
		var out, errOut bytes.Buffer
		code := Run(context.Background(), core, append([]string{"resource-public-key"}, tc.args...), tc.env, strings.NewReader(""), &out, &errOut)
		if code != tc.code || out.String() != tc.stdout || errOut.String() != tc.stderr {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", tc.name, code, out.String(), errOut.String())
		}
	}

	var out, errOut bytes.Buffer
	code := Run(context.Background(), core, []string{"resource-public-key", "extra"}, env(good), strings.NewReader(""), &out, &errOut)
	if code != 2 || out.Len() != 0 || !strings.HasPrefix(errOut.String(), "error: expected 0 argument(s), got 1\nUsage: mcp-registry\n  resource-public-key [--key-file <path>]\n") {
		t.Fatalf("an argument: code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
}
