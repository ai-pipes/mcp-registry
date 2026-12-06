// Fixture: an enterprise module's root exposes its app.
package demo

import (
	_ "github.com/ai-pipes/mcp-registry/ee/modules/demo/app"
	_ "github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)
