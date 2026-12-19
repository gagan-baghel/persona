package models

import (
	"testing"
)

func TestExternalUnavailableCodesAreSanitized(t *testing.T) {
	for _, suffix := range []string{"config_conflict", "credentials_missing", "runtime_unsupported", "platform_unsupported", "revision_mismatch", "timeout"} {
		requireExternalError(t, externalUnavailableError("adapter_"+suffix), suffix)
	}
	requireExternalError(t, externalUnavailableError("private diagnostic: https://example.invalid/token"), "target_not_found")
}
