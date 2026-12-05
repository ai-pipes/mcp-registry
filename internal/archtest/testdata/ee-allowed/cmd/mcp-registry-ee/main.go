// Fixture: the enterprise binary runs the entry program with the edition of ee/platform.
package main

import (
	_ "github.com/ai-pipes/mcp-registry/cmd/internal/entry"
	_ "github.com/ai-pipes/mcp-registry/ee/platform/eeapp"
)
