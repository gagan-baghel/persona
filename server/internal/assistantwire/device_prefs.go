package assistantwire

import "github.com/nwverse/persona/server/internal/devicewire"

const (
	// SettingsDevicePrefTargets lists the owner's connected browser and desktop instances.
	SettingsDevicePrefTargets = "settings.device_pref_targets"
	// SettingsDevicePref relays one live request to one of those instances.
	SettingsDevicePref = "settings.device_pref"
)

type DevicePrefTarget struct {
	ID   devicewire.DevicePrefTargetID   `json:"id"`
	Kind devicewire.DevicePrefClientKind `json:"kind"`
	Name string                          `json:"name,omitempty"`
}

type DevicePrefTargets struct {
	Targets []DevicePrefTarget `json:"targets"`
}

type DevicePrefCall struct {
	Target devicewire.DevicePrefTargetID `json:"target"`
	Query  devicewire.DevicePrefQuery    `json:"query"`
}

type DevicePrefReply struct {
	devicewire.DevicePrefResult
	Target DevicePrefTarget `json:"target"`
}
