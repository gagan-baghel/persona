package assistantwire

// CapabilityFeatureChannels: GET /api/v1/assistant carries the manager's feature channel and what it decides for each
// feature (FeatureChannels), and PUT /api/v1/assistant takes a FeatureEdit (docs/architecture/feature-channels.md).
// The hub lists the feature_channels feature only while the default manager names it; clients show a channel only
// then.
const CapabilityFeatureChannels = "feature_channels"

// FeatureChannels is what GET /api/v1/assistant says about the manager's feature channel.
type FeatureChannels struct {
	// FeatureChannel is the channel in effect: "stable", "beta" or "dev".
	FeatureChannel string `json:"feature_channel"`
	// Features is every feature the manager decides, in spec/features.yaml's order. A feature scoped to a device is
	// decided up to the channel; the device applies its own choice over it.
	Features []FeatureDecision `json:"features"`
	// FeatureChannelChanges is, for each other channel, the features that would turn on and off on it.
	FeatureChannelChanges map[string]FeatureChannelChange `json:"feature_channel_changes"`
}

// FeatureDecision is one feature as the manager decides it.
type FeatureDecision struct {
	// Feature is the feature's id in spec/features.yaml.
	Feature string `json:"id"`
	// Stage is "dev", "beta", "stable" or "deprecated".
	Stage string `json:"stage"`
	// Effective says whether the feature is on.
	Effective bool `json:"effective"`
	// Source is the rule that decided it: "lock", "dependency", "override", "file_default", "kept_previous" or
	// "channel".
	Source string `json:"source"`
	// Cost is "model" when turning the feature on makes model calls, else "none" (also when the registry says
	// nothing). A manager from before it sends none; clients read that as "none".
	Cost string `json:"cost"`
	// DisplayPlacement is where a feature with a Labs discovery window is presented for the projected day: "labs"
	// while the window is open and "advanced" once it has ended. It is empty for a feature with no window, and it is
	// independent of Stage and Effective. Older clients ignore it.
	DisplayPlacement string `json:"display_placement,omitempty"`
	// SettingsTarget is the named advanced settings destination a windowed feature settles into (and is shown for
	// while still in Labs), a dotted id such as "agents.highlights". It is empty for a feature with no window. Older
	// clients ignore it; an older hub omits both fields and newer clients keep the previous Labs behavior.
	SettingsTarget string `json:"settings_target,omitempty"`
}

// FeatureChannelChange is what moving to one channel would change.
type FeatureChannelChange struct {
	On  []string `json:"on"`
	Off []string `json:"off"`
}

// FeatureEdit is what PUT /api/v1/assistant may change about features. Each expected value is a compare-and-write
// against what the manager stores: a stale one refuses the whole request with 409 configuration_conflict.
type FeatureEdit struct {
	// FeatureChannel is the channel to move to: "stable", "beta" or "dev".
	FeatureChannel *string `json:"feature_channel"`
	// ExpectedFeatureChannel is the channel the client last read.
	ExpectedFeatureChannel *string `json:"expected_feature_channel"`
	// FeatureOverrides is the owner's choice per feature id: true, false, or null to follow the channel again.
	FeatureOverrides map[string]*bool `json:"feature_overrides"`
	// ExpectedFeatureOverrides is each choice the client last read, null being no choice.
	ExpectedFeatureOverrides map[string]*bool `json:"expected_feature_overrides"`
}

// FeatureEditRejection is why the manager refused a FeatureEdit before writing anything: Code names the reason, and
// Removed says the edit names a feature that was removed (409 rather than 400).
type FeatureEditRejection struct {
	Code    string `json:"code"`
	Feature string `json:"id,omitempty"`
	Removed bool   `json:"removed,omitempty"`
}
