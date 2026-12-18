// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/platform/license"
	"github.com/ai-pipes/mcp-registry/ee/platform/license/licensetest"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestLicensetestKeysParse(t *testing.T) {
	iat := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	want := licensetest.Claims{
		Customer: "Acme", Seats: 5, Features: []string{"code_mode"},
		IssuedAt: iat, ExpiresAt: iat.AddDate(1, 0, 0), Trial: true,
	}
	got, err := license.Parse(kernel.NewSecret(licensetest.Sign(t, want)), licensetest.Keys(t))
	if err != nil {
		t.Fatal(err)
	}
	if got.KeyID != licensetest.KeyID || got.Customer != want.Customer || got.Seats != want.Seats ||
		!slices.Equal(got.Features, want.Features) || !got.IssuedAt.Equal(want.IssuedAt) ||
		!got.ExpiresAt.Equal(want.ExpiresAt) || got.Trial != want.Trial {
		t.Fatalf("claims = %+v, want %+v", got, want)
	}
	if _, ok := license.Keys()[licensetest.KeyID]; ok {
		t.Fatal("the test key id is among the issuer's keys")
	}
}
