package app

import (
	"log/slog"
	"net/url"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/tracing"
)

// tracingOptions is the configuration in the form the tracing package takes. instance is the
// process's holder name, so that a trace can be matched to a replica's log.
func tracingOptions(c config.Tracing, version, instance string, logger *slog.Logger) tracing.Options {
	o := tracing.Options{
		Endpoint: c.Endpoint, ServiceName: c.ServiceName, Version: version, Instance: instance,
		Sampler: c.Sampler, SamplerRatio: c.SamplerRatio, Logger: logger,
		Attributes: map[string]string{},
	}
	for _, h := range c.Headers {
		o.Headers = append(o.Headers, tracing.Header{Name: h.Name, Value: h.Value})
	}
	for _, a := range c.Attributes {
		o.Attributes[a.Name] = a.Value
	}
	return o
}

// endpointHost is what the log names of the collector: its path and query may carry a credential.
func endpointHost(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return u.Host
}
