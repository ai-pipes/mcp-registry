package infra

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

// GenerateResourceKey makes the resource's key of a new link (app.Deps.NewResourceKey): Ed25519,
// the private half as PKCS#8 PEM, which the caller seals and wipes. No error keeps its cause.
func GenerateResourceKey() (app.NewResourceKey, error) {
	failed := errors.New("resource key generation failed")
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return app.NewResourceKey{}, failed
	}
	defer clear(private)
	jwk, thumbprint, err := PublicJWK(private)
	if err != nil {
		return app.NewResourceKey{}, failed
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return app.NewResourceKey{}, failed
	}
	defer clear(der)
	return app.NewResourceKey{
		PEM: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), PublicJWK: jwk, Thumbprint: thumbprint,
	}, nil
}
