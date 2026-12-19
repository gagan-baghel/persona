package autonomy_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/assistant/settings"
)

// The direct prompt profile exists only under autonomous, where an unset value is on and a stored false wins; under
// guided (and a retired model_led, which reads as guided) it is off whatever is stored.
func TestPromptDirectSetting(t *testing.T) {
	on, off := true, false
	for _, tc := range []struct {
		policy string
		saved  *bool
		want   bool
		status string
	}{
		{settings.OrchestrationAutonomous, nil, true, "true (effective: true, source: orchestration_policy=autonomous, stored: unset)"},
		{settings.OrchestrationAutonomous, &on, true, "true (effective: true, source: setting, stored: true)"},
		{settings.OrchestrationAutonomous, &off, false, "false (effective: false, source: setting, stored: false)"},
		{settings.OrchestrationGuided, nil, false, "false (effective: false, source: orchestration_policy=guided, stored: unset)"},
		{settings.OrchestrationGuided, &on, false, "false (effective: false, source: orchestration_policy=guided, stored: true)"},
		{"", &on, false, "false (effective: false, source: orchestration_policy=guided, stored: true)"},
		{settings.LegacyOrchestrationModelLed, nil, false, "false (effective: false, source: orchestration_policy=guided, stored: unset)"},
	} {
		if got := autonomy.PromptDirectSetting(tc.policy, tc.saved); got != tc.want {
			t.Errorf("PromptDirectSetting(%q, %v) = %v", tc.policy, tc.saved, got)
		}
		if got := autonomy.PromptDirectStatus(tc.policy, tc.saved); got != tc.status {
			t.Errorf("PromptDirectStatus(%q, %v) = %q", tc.policy, tc.saved, got)
		}
	}
}
