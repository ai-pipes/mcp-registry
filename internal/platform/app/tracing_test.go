package app

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func TestTracingOptionsAreTheConfiguration(t *testing.T) {
	logger := discardLogger()
	got := tracingOptions(config.Tracing{
		Endpoint:    "https://collector.example/v1/traces",
		Headers:     []config.TracingHeader{{Name: "authorization", Value: config.NewSecret("fake-token")}},
		ServiceName: "gateway",
		Attributes:  []config.TracingAttribute{{Name: "env", Value: "first"}, {Name: "env", Value: "last"}},
		Sampler:     "parentbased_traceidratio", SamplerRatio: 0.25,
	}, "1.2.3", "holder-1", logger)

	if got.Endpoint != "https://collector.example/v1/traces" || got.ServiceName != "gateway" || got.Version != "1.2.3" ||
		got.Instance != "holder-1" || got.Sampler != "parentbased_traceidratio" || got.SamplerRatio != 0.25 || got.Logger != logger {
		t.Errorf("options %+v", got)
	}
	if len(got.Attributes) != 1 || got.Attributes["env"] != "last" {
		t.Errorf("attributes %v", got.Attributes)
	}
	if len(got.Headers) != 1 || got.Headers[0].Name != "authorization" || !got.Headers[0].Value.IsSet() {
		t.Errorf("headers %v", got.Headers) // that the value arrives is the collector's to see
	}
}

func TestARuntimeTracesNothingUntilTheServerSaysSo(t *testing.T) {
	cfg := config.Config{SecretsKey: config.NewSecretBytes(make([]byte, 32))}
	rt, err := newRuntime(cfg, discardLogger(), nil, "")
	if err != nil || rt.Tracer != kernel.NoTracer {
		t.Fatalf("tracer %v, error %v", rt.Tracer, err)
	}
}
