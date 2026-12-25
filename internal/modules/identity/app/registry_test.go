package app_test

import (
	"errors"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

func TestRegistryErrorNamesItsReasonAndSentinel(t *testing.T) {
	var err error = &app.RegistryError{Err: app.ErrFeedRefused, Reason: "status_4xx"}
	if !errors.Is(err, app.ErrFeedRefused) || err.Error() != "the agents registry refused the resource: status_4xx" {
		t.Fatalf("err = %v", err)
	}
}
