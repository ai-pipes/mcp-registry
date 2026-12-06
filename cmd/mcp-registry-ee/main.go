// Command mcp-registry-ee is the MCP registry gateway, the enterprise edition: the core's program
// (cmd/internal/entry) with the edition of ee/platform/eeapp. What it links from ee/ is under the
// enterprise licence (ee/LICENSE); this file, like the rest outside ee/, is MIT.
package main

import (
	"github.com/ai-pipes/mcp-registry/cmd/internal/entry"
	"github.com/ai-pipes/mcp-registry/ee/platform/eeapp"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ed := eeapp.Edition()
	ed.Version = version
	entry.Main(ed)
}
