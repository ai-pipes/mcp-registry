// Fixture: a licence key held as a kernel.Secret in ee/.
package license

import "github.com/ai-pipes/mcp-registry/internal/kernel"

type Config struct {
	LicenseKey kernel.Secret
}
