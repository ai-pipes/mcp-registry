// Fixture: prometheus-outside-metrics, no module layer imports internal/platform/metrics (it gets kernel.Metrics)
package infra

import _ "github.com/ai-pipes/mcp-registry/internal/platform/metrics"
