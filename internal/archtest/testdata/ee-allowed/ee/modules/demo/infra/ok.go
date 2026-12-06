// Fixture: an enterprise infra implements its app's ports on the leaves and pgx.
package infra

import (
	_ "github.com/ai-pipes/mcp-registry/ee/modules/demo/app"
	_ "github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	_ "github.com/ai-pipes/mcp-registry/internal/platform/db"
	_ "github.com/jackc/pgx/v5"
)
