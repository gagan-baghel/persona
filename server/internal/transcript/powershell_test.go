package transcript

import (
	"encoding/json"
	"testing"
	"time"
)

func TestPowerShellActivityAndBackgroundKeepBashHistory(t *testing.T) {
	input := json.RawMessage(`{"command":"go test ./...","description":"run focused tests","run_in_background":true}`)
	for _, tool := range []string{"Bash", "PowerShell"} {
		if Activity(tool, input) != Activity("Bash", input) {
			t.Fatalf("lost activity for %s", tool)
		}
		m := &Meta{}
		m.trackBackground("tool1", tool, input, time.Unix(100, 0))
		m.backgroundStarted("tool1", "Command running in background with ID: shell1", false, time.Unix(101, 0), nil)
		if len(m.Background) != 1 || m.Background[0].Command != "go test ./..." || m.Background[0].Description != "run focused tests" {
			t.Fatalf("lost %s task: %+v", tool, m.Background)
		}
	}
}
