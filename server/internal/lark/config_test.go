package lark

import (
	"testing"

	"github.com/nwverse/persona/server/internal/extwire"
)

// extwire is a contract and may not import this package, so it keeps its own copy of the account limit for the avatar
// links it checks (#11793). The two must stay equal: a larger account here would get links the hub refuses.
func TestMaxAccountMatchesTheContract(t *testing.T) {
	if MaxAccount != extwire.LarkMaxAccount {
		t.Errorf("lark.MaxAccount = %d, extwire.LarkMaxAccount = %d: change both together", MaxAccount, extwire.LarkMaxAccount)
	}
}

func TestLarkPreferValidated(t *testing.T) {
	for prefer, ok := range map[string]bool{"": true, "web-gateway": true, "cli": true, "lark-cli": false, "Web Gateway": false} {
		if err := (Config{Prefer: prefer}).Validate(); (err == nil) != ok {
			t.Errorf("prefer %q: %v", prefer, err)
		}
	}
	if (Config{CLI: &CLIConfig{}}).LegacyGatewayConfigured() || !(Config{Container: "lark-gateway"}).LegacyGatewayConfigured() {
		t.Error("LegacyGatewayConfigured reads token / container only")
	}
}
