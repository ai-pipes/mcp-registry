// Fixture: otel-outside-tracing, no module layer imports internal/platform/tracing (it gets kernel.Tracer)
package infra

import _ "github.com/ai-pipes/mcp-registry/internal/platform/tracing"
