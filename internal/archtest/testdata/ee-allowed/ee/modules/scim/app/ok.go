// Fixture: an enterprise app imports its domain and a core module's root.
package app

import (
	_ "github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	_ "github.com/ai-pipes/mcp-registry/internal/modules/identity"
)
