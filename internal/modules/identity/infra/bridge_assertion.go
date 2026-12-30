package infra

import (
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

// registrationAssertion is the one-time JWS of a registration (typ registration+jwt) over body,
// signed with the bridge's key. jwk is the public key for a registry that does not know it yet; nil
// otherwise.
func registrationAssertion(c app.BridgeCredentials, key crypto.Signer, kid string, jwk, body []byte, now time.Time) (string, error) {
	head := map[string]any{"typ": "registration+jwt", "alg": "EdDSA", "kid": kid}
	if jwk != nil {
		head["jwk"] = json.RawMessage(jwk)
	}
	header, err := json.Marshal(head)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	claims, err := json.Marshal(map[string]any{
		"iss": c.AgentID, "sub": c.AgentID, "aud": c.Issuer + "/api/v1/register",
		"iat": now.Unix(), "exp": now.Add(assertionLifetime).Unix(), "jti": rand.Text(),
		"body_sha256": base64.RawURLEncoding.EncodeToString(sum[:]),
	})
	if err != nil {
		return "", err
	}
	signed := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	signature, err := sign(key, []byte(signed))
	if err != nil {
		return "", err
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// unverifiedJTI reads jti and exp of a token the registry has just issued to this process. The
// signature is not checked: the values only go to the call log and tell when to ask again, and the
// agent that is called verifies the token. The token is not logged.
func unverifiedJTI(token string) (jti string, exp time.Time, ok bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", time.Time{}, false
	}
	var claims struct {
		JTI string `json:"jti"`
		Exp int64  `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.JTI == "" || len(claims.JTI) > feedFieldMax || claims.Exp <= 0 {
		return "", time.Time{}, false
	}
	return claims.JTI, time.Unix(claims.Exp, 0).UTC(), true
}
