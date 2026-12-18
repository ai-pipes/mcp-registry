package infra

import (
	"crypto/rand"
	"fmt"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
)

type uuids struct{}

// NewUUIDs returns the app.IDs that makes random version 4 UUIDs (lowercase) from crypto/rand.
func NewUUIDs() app.IDs { return uuids{} }

func (uuids) New() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on supported platforms; an id cannot be made without it.
		panic(fmt.Sprintf("artifacts: random source failed: %v", err))
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
