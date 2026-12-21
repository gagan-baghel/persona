package extwire

import (
	"bytes"
	"encoding/json"

	"github.com/nwverse/persona/sdk/go/wire"
)

// PageActionContract holds the sealed action names. The current producer sends
// an array for plain allowlists. The object form also records confirmation
// and destructive actions.
type PageActionContract struct {
	actions []string
	object  map[string][]string
	present bool
}

func NewPageActionContract(actions []string) PageActionContract {
	return PageActionContract{actions: append([]string{}, actions...), present: true}
}

func (c PageActionContract) WithMetadata(metadata map[string]wire.WebBundleActionMetadata) PageActionContract {
	if len(metadata) == 0 {
		return c
	}
	c.object = map[string][]string{"allowed_actions": c.actions}
	for _, action := range c.actions {
		m := metadata[action]
		if m.Confirm {
			c.object["confirm_actions"] = append(c.object["confirm_actions"], action)
		}
		if m.Destructive {
			c.object["destructive_actions"] = append(c.object["destructive_actions"], action)
		}
		switch m.Verify {
		case wire.WebBundleVerificationBiometric:
			c.object["biometric_actions"] = append(c.object["biometric_actions"], action)
		case wire.WebBundleVerificationBiometricOrConfirm:
			c.object["biometric_or_confirm_actions"] = append(c.object["biometric_or_confirm_actions"], action)
		}
	}
	return c
}

func (c PageActionContract) MarshalJSON() ([]byte, error) {
	if c.object != nil {
		return json.Marshal(c.object)
	}
	return json.Marshal(c.actions)
}

func (c *PageActionContract) UnmarshalJSON(data []byte) error {
	decoded := PageActionContract{present: true}
	var err error
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		err = json.Unmarshal(data, &decoded.object)
	} else {
		err = json.Unmarshal(data, &decoded.actions)
	}
	if err == nil {
		*c = decoded
	}
	return err
}

func (c PageActionContract) validFor(tier WebBundleTier) bool {
	return c.present && (c.actions != nil || c.object != nil || tier == WebBundleStatic)
}
