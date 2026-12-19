package extension_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
)

func TestInboxGroupStateCapabilityAdvertised(t *testing.T) {
	if !slices.Contains(extension.HubCapabilities(), extension.HubInboxGroupState) {
		t.Fatalf("initialize capabilities %v", extension.HubCapabilities())
	}
}
