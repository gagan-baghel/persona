package settings_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func TestCacheMonitorInstallationOwnsSwitch(t *testing.T) {
	const id = "cache-monitor"
	for _, saved := range []settings.ModuleSwitch{{}, {Enabled: []string{id}}, {Disabled: []string{id}}} {
		if !moduleswitch.Off(saved.Off(nil)...).On(id) {
			t.Fatalf("legacy switch hid the standard installation: %+v", saved)
		}
	}
}
