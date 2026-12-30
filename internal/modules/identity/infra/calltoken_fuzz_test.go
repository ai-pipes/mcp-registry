package infra_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
)

func FuzzCallTokenVerify(f *testing.F) {
	k := newCTKey(f, "a")
	keys := jwksOf(k)
	// The key set is served from memory: a fuzz run must not exhaust the machine's ports.
	v := infra.NewCallTokenVerifier(infra.CallTokenConfig{
		Issuer: ctIssuer, Audience: ctAudience, JWKSURL: "http://jwks.test/keys", Clock: &ctClock{t: ctStart},
		HTTPClient: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(bytes.NewReader(keys)),
			}, nil
		})},
	})
	badTyp := ctHeader(k)
	badTyp["typ"] = "JWT"
	f.Add(ctToken(k))
	f.Add(signParts(k, badTyp, ctClaims(ctStart)))
	nested := ctClaims(ctStart)
	nested["sub_profile"], nested["act"] = "user", ctAct(ctAgent, ctAct(ctOtherAgent, nil))
	f.Add(signParts(k, ctHeader(k), nested))
	f.Add("a.b.c")
	f.Fuzz(func(t *testing.T, raw string) {
		_, err := v.Verify(context.Background(), raw)
		if err != nil && errors.Is(err, app.ErrCallTokenInvalid) == errors.Is(err, app.ErrCallTokenUnavailable) {
			t.Errorf("error = %v, want exactly one of the sentinels", err)
		}
	})
}
