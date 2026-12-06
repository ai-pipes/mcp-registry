// Command mcp-registry is the MCP registry gateway, the core edition (MIT).
package main

import "github.com/ai-pipes/mcp-registry/cmd/internal/entry"

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	entry.Main(entry.Edition{Name: "core", Version: version})
}
