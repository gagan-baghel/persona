package attentiondecaypolicy

import (
	"errors"
	"math"

	"github.com/nwverse/persona/server/internal/assistant/attentiondecay"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/managerconf"
)

// ErrInvalidSettings is a mode or delivery the policy does not know.
var ErrInvalidSettings = errors.New("attention decay settings are invalid")

// The manager.json keys this policy owns. The apply switch is the user's
// opt-in; recording is the content-free outcome prerequisite and turns on with
// it, so one switch is enough to make the policy work.
const (
	RecordingSetting = "assistant.attention_decay"
	ApplySetting     = "assistant.attention_decay_apply"
	ModeSetting      = "assistant.attention_decay_mode"
	DeliverySetting  = "assistant.attention_decay_delivery"

	// AuditSettingPrefix holds one recorded downgrade per key, and
	// RestoreSettingPrefix one durable category restore.
	AuditSettingPrefix   = "assistant.attention_decay_policy.audit."
	RestoreSettingPrefix = "assistant.attention_decay_policy.restore."
)

// RestoreKey is the setting that keeps category source/kind at baseline after a
// one-step restore. A notice of that category is never downgraded again.
func RestoreKey(source assistantwire.AttentionDecaySourceKey, kind assistantwire.NotificationKind) string {
	return RestoreSettingPrefix + string(source) + "." + string(kind)
}

// Settings is the persisted switch and its delivery choice. Recording is the
// outcome-recording prerequisite; Enabled is the decay switch itself. Its fields
// are private so a status read cannot be mistaken for the policy's decision.
type Settings struct {
	recording bool
	enabled   bool
	mode      assistantwire.AttentionDecayPolicyMode
	delivery  assistantwire.AttentionDecayPolicyAction
}

// Recording reports whether outcome recording is on.
func (s Settings) Recording() bool { return s.recording }

// Enabled reports whether the decay policy is on.
func (s Settings) Enabled() bool { return s.enabled }

// Mode is suggest or apply.
func (s Settings) Mode() assistantwire.AttentionDecayPolicyMode { return s.mode }

// Delivery is what apply mode does: held or silent.
func (s Settings) Delivery() assistantwire.AttentionDecayPolicyAction { return s.delivery }

// WithRecording returns s with outcome recording set.
func (s Settings) WithRecording(recording bool) Settings {
	s.recording = recording
	return s
}

// WithEnabled returns s with the decay switch set.
func (s Settings) WithEnabled(enabled bool) Settings {
	s.enabled = enabled
	return s
}

// WithMode returns s with its mode set.
func (s Settings) WithMode(mode assistantwire.AttentionDecayPolicyMode) Settings {
	s.mode = mode
	return s
}

// WithDelivery returns s with its apply-mode delivery set.
func (s Settings) WithDelivery(delivery assistantwire.AttentionDecayPolicyAction) Settings {
	s.delivery = delivery
	return s
}

// ReadSettings reads the switch and the recording prerequisite. Missing keys
// are off, mode suggest and delivery held, exactly as Open reads them.
func ReadSettings(configFile string) (Settings, error) {
	recording, err := attentiondecay.Enabled(configFile)
	if err != nil {
		return Settings{}, err
	}
	p, err := readPolicy(configFile)
	if err != nil {
		return Settings{}, err
	}
	return Settings{recording: recording, enabled: p.enabled, mode: p.mode, delivery: p.delivery}, nil
}

// WriteSettings stores the switch, turning recording on whenever the policy is
// enabled. Empty mode and delivery take the defaults. It writes the nested
// assistant object, which both this package and attentiondecay read.
func WriteSettings(configFile string, s Settings) error {
	if s.mode == "" {
		s.mode = assistantwire.AttentionDecayPolicyModeSuggest
	}
	if s.delivery == "" {
		s.delivery = assistantwire.AttentionDecayPolicyHeld
	}
	if !s.mode.Valid() {
		return ErrInvalidSettings
	}
	if s.delivery != assistantwire.AttentionDecayPolicyHeld && s.delivery != assistantwire.AttentionDecayPolicySilent {
		return ErrInvalidSettings
	}
	if s.enabled {
		s.recording = true
	}
	return managerconf.Edit(configFile, func(o *managerconf.Object) error {
		assistant, err := o.Object("assistant")
		if err != nil {
			return err
		}
		if err := assistant.Set("attention_decay", s.recording); err != nil {
			return err
		}
		if err := assistant.Set("attention_decay_apply", s.enabled); err != nil {
			return err
		}
		if err := assistant.Set("attention_decay_mode", s.mode); err != nil {
			return err
		}
		if err := assistant.Set("attention_decay_delivery", s.delivery); err != nil {
			return err
		}
		o.SetObject("assistant", assistant)
		// A dotted top-level copy is an older hand edit; the nested object wins.
		for _, key := range []string{RecordingSetting, ApplySetting, ModeSetting, DeliverySetting} {
			o.Del(key)
		}
		return nil
	})
}

// Action is what these settings do to one category's statistics: none when the
// switch is off, the category is too new or too often acted on, or the category
// is advice-only; otherwise suggest, or the delivery in apply mode. It is the
// same threshold decide uses, so a status read and a delivery decision agree.
func (s Settings) Action(stat assistantwire.AttentionDecayStats) assistantwire.AttentionDecayPolicyAction {
	if !s.enabled || stat.IgnoreRate == nil {
		return assistantwire.AttentionDecayPolicyNone
	}
	rate := *stat.IgnoreRate
	resolved := stat.Acted + stat.Dismissed + stat.Timeout
	if resolved < DefaultMinResolved || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < DefaultIgnoreThreshold || rate > 1 {
		return assistantwire.AttentionDecayPolicyNone
	}
	if s.mode == assistantwire.AttentionDecayPolicyModeSuggest {
		return assistantwire.AttentionDecayPolicyActionSuggest
	}
	return s.delivery
}
