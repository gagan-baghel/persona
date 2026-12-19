package assistantwire

import (
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// LaunchCatalogModel is one model entry projected inside a channel's launch capability view.
type LaunchCatalogModel struct {
	Canonical     string         `json:"id"`
	Name          string         `json:"name,omitempty"`
	Efforts       []string       `json:"efforts,omitempty"`
	DefaultEffort string         `json:"default_effort,omitempty"`
	Tier          proto.EdgeTier `json:"tier,omitempty"`
	Bridged       bool           `json:"bridged,omitempty"`
	BridgeNote    string         `json:"bridge_note,omitempty"`
	Recommended   bool           `json:"recommended"`
}

// LaunchCatalogChannel is one runnable channel under a runtime on an online computer.
// Models lists at most 16 models; MoreModels reports how many additional models exist on the channel.
type LaunchCatalogChannel struct {
	Channel    string                `json:"channel"`
	Name       string                `json:"name,omitempty"`
	Kind       proto.ChannelKind     `json:"kind"`
	Policy     proto.ModelPolicyMode `json:"policy"`
	Models     []LaunchCatalogModel  `json:"models,omitempty"`
	MoreModels int                   `json:"more_models,omitempty"`
	MoreNote   string                `json:"more_note,omitempty"`
}

// LaunchCatalogRuntime is one installed runtime and its runnable channels on an online computer.
type LaunchCatalogRuntime struct {
	Runtime  string                 `json:"runtime"`
	Channels []LaunchCatalogChannel `json:"channels,omitempty"`
}

// LaunchCatalogMachine is one online computer's runnable runtime x channel x model view,
// produced from the single launch.ProjectCatalog projection.
type LaunchCatalogMachine struct {
	Machine  wireids.MachineID      `json:"machine_id"`
	Name     string                 `json:"name,omitempty"`
	Runtimes []LaunchCatalogRuntime `json:"runtimes,omitempty"`
}

// LaunchFailureCode categorizes a structured launch resolution or model matching failure.
type LaunchFailureCode string

const (
	LaunchFailInvalid            LaunchFailureCode = "invalid"
	LaunchFailModelNotFound      LaunchFailureCode = "model_not_found"
	LaunchFailModelAmbiguous     LaunchFailureCode = "model_ambiguous"
	LaunchFailEffortConflict     LaunchFailureCode = "effort_conflict"
	LaunchFailEffortUnsupported  LaunchFailureCode = "effort_unsupported"
	LaunchFailMachineUnavailable LaunchFailureCode = "machine_unavailable"
	LaunchFailRuntimeUnavailable LaunchFailureCode = "runtime_unavailable"
	LaunchFailChannelUnavailable LaunchFailureCode = "channel_unavailable"
	LaunchFailCapabilityExceeded LaunchFailureCode = "capability_exceeded"
	LaunchFailSpeedUnsupported   LaunchFailureCode = "speed_unsupported"
	LaunchFailPresetUnknown      LaunchFailureCode = "preset_unknown"
	LaunchFailLauncherUnknown    LaunchFailureCode = "launcher_unknown"
)

// LaunchAlternative is one runnable (runtime, channel) pair suggested when a launch is refused.
type LaunchAlternative struct {
	Runtime string         `json:"runtime"`
	Channel string         `json:"channel"`
	Tier    proto.EdgeTier `json:"tier,omitempty"`
}

// LaunchFailureDetail is the contract view of a launch.Fail for consistent refusal rendering across dispatch entries.
type LaunchFailureDetail struct {
	Code             LaunchFailureCode    `json:"code"`
	Query            string               `json:"query,omitempty"`
	Candidates       []string             `json:"candidates,omitempty"`
	Available        []LaunchCatalogModel `json:"available,omitempty"`
	MoreModels       int                  `json:"more_models,omitempty"`
	Alternatives     []LaunchAlternative  `json:"alternatives,omitempty"`
	Machine          wireids.MachineID    `json:"machine_id,omitempty"`
	Runtime          string               `json:"runtime,omitempty"`
	Channel          string               `json:"channel,omitempty"`
	BlockReason      string               `json:"block_reason,omitempty"`
	RequestedCap     string               `json:"requested_capability,omitempty"`
	CeilingCap       string               `json:"ceiling_capability,omitempty"`
	RequestedEffort  string               `json:"requested_effort,omitempty"`
	SupportedEfforts []string             `json:"supported_efforts,omitempty"`
}
