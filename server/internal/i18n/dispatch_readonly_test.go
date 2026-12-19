package i18n

import (
	"strings"
	"testing"
)

func TestReadonlyGateGuidance(t *testing.T) {
	for _, lang := range []Lang{"en", "zh-Hans", "ja"} {
		msg := T(lang, "node-dispatch-readonly.deny_gate_not_readonly", Args{"subject": "example"})
		if !strings.Contains(msg, "example") || strings.Count(msg, "report_to_supervisor") != 1 {
			t.Errorf("%s: %s", lang, msg)
		}
		if lang == "en" && strings.Count(msg, "request a writable") != 1 {
			t.Errorf("expected one request: %s", msg)
		}
	}
}

func TestCDChainGuidanceRendersInAllLanguages(t *testing.T) {
	for _, lang := range []Lang{"en", "zh-Hans", "ja"} {
		msg := T(lang, "node-dispatch-readonly.deny_cd_chain", Args{"subject": "cd"})
		if msg == "node-dispatch-readonly.deny_cd_chain" || !strings.Contains(msg, "cd") {
			t.Errorf("%s: deny_cd_chain did not render: %q", lang, msg)
		}
		if strings.Count(msg, "report_to_supervisor") != 1 {
			t.Errorf("%s: expected exactly one report_to_supervisor guidance: %s", lang, msg)
		}
	}
}
