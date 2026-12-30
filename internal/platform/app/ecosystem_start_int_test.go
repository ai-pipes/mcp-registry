//go:build integration

package app

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// With the CALL_TOKEN_* variables the start stores their row; beside a link made with a link string
// it refuses, before the port opens, and the BeforeServing hooks never run.
func TestAStartBeforeServingRefusesEnvBesideALink(t *testing.T) {
	url, key := pgtest.StartURL(t), newKey(t)
	cfg := baseConfig(url, key)
	cfg.CallTokens = &config.CallTokenTrust{
		Issuer: "https://reg.example", Audience: "urn:uuid:0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01",
		JWKSURL: "https://reg.example/jwks", ResourceName: "mcp", RegistryURL: "https://reg.example",
	}
	in := startInstance(t, cfg, func(o *Options) { o.modules = func(rt Runtime) []Module { return modules(rt) } })
	in.stop("SIGTERM")

	pool := poolOf(t, url)
	links := idinfra.NewPg(pool, kernel.SystemClock{}).EcosystemLinks
	ctx := context.Background()
	row, err := links.Get(ctx)
	if err != nil || row == nil || row.Source != idapp.EcosystemSourceEnv || row.State != domain.LinkLinked {
		t.Fatalf("row = %+v, %v", row, err)
	}
	l := *row
	l.Generation, _, err = links.BeginLink(ctx, l)
	if err != nil {
		t.Fatal(err)
	}
	if err := links.CompleteLink(ctx, l, nil, nil); err != nil {
		t.Fatal(err)
	}

	logs := &logBuf{}
	// A start that is not refused serves until the deadline, so the test fails instead of hanging.
	ctx, cancel := context.WithTimeout(ctx, waitLimit)
	defer cancel()
	code := Run(ctx, Options{Config: cfg, Version: "9.9.9-test", WebRoot: t.TempDir(), Logger: logging.New("info", logs)})
	const refusal = "CALL_TOKEN_ISSUER is set but the gateway is linked to an agents registry: unset CALL_TOKEN_* or run mcp-registry ecosystem unlink"
	if code != 1 || len(logs.find(t, refusal)) != 1 || len(logs.find(t, "listening")) != 0 {
		t.Fatalf("exit %d\n%s", code, logs.String())
	}
}
