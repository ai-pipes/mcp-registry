// Fixture: the edition's composition uses the core's composition, its migration set and its modules.
package eeapp

import (
	_ "github.com/ai-pipes/mcp-registry/ee/migrations"
	_ "github.com/ai-pipes/mcp-registry/ee/modules/scim"
	_ "github.com/ai-pipes/mcp-registry/internal/platform/app"
	_ "github.com/ai-pipes/mcp-registry/internal/platform/migrate"
)
