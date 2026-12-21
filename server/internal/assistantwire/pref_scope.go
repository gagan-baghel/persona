package assistantwire

import "github.com/nwverse/persona/server/internal/devicewire"

const (
	RouteSettingsPrefScopeResolve = "POST /api/v1/assistant/settings/pref-scope/resolve"
	RouteSettingsPrefScopeDrift   = "POST /api/v1/assistant/settings/pref-scope/drift"
	CapabilityPrefScope           = "pref_scope_v1"
	PrefScopeBodyMax              = 64 << 10
	PrefScopeMaxPreferences       = 64
)

func init() { Routes = append(Routes, RouteSettingsPrefScopeResolve, RouteSettingsPrefScopeDrift) }

// PrefScopePolicy selects which snapshot supplies the effective value. An empty policy in an older snapshot means
// device-only; an unrecognized non-empty policy is not valid and must not be treated as a real policy.
type PrefScopePolicy string

const (
	PrefScopePolicyAccountOnly   PrefScopePolicy = "account-only"
	PrefScopePolicyDeviceOnly    PrefScopePolicy = "device-only"
	PrefScopePolicyFollowAccount PrefScopePolicy = "follow-account"
)

// Valid reports whether p is a declared preference scope policy.
func (p PrefScopePolicy) Valid() bool {
	switch p {
	case PrefScopePolicyAccountOnly, PrefScopePolicyDeviceOnly, PrefScopePolicyFollowAccount:
		return true
	default:
		return false
	}
}

// PrefScopeSource identifies the snapshot that supplied an effective value. None means no value was available.
type PrefScopeSource string

const (
	PrefScopeSourceAccount PrefScopeSource = "account"
	PrefScopeSourceDevice  PrefScopeSource = "device"
	PrefScopeSourceDefault PrefScopeSource = "default"
	PrefScopeSourceNone    PrefScopeSource = "none"
)

// Valid reports whether s is a declared preference value source.
func (s PrefScopeSource) Valid() bool {
	switch s {
	case PrefScopeSourceAccount, PrefScopeSourceDevice, PrefScopeSourceDefault, PrefScopeSourceNone:
		return true
	default:
		return false
	}
}

// PrefScopeReason explains a resolution without requiring a client to infer policy or fallback behavior.
type PrefScopeReason string

const (
	PrefScopeReasonDisabled              PrefScopeReason = "pref_scope_disabled"
	PrefScopeReasonAccountOnly           PrefScopeReason = "account_only"
	PrefScopeReasonAccountOnlyDefault    PrefScopeReason = "account_only_default"
	PrefScopeReasonDeviceOnly            PrefScopeReason = "device_only"
	PrefScopeReasonDeviceOnlyDefault     PrefScopeReason = "device_only_default"
	PrefScopeReasonFollowAccount         PrefScopeReason = "follow_account"
	PrefScopeReasonFollowAccountDevice   PrefScopeReason = "follow_account_device_fallback"
	PrefScopeReasonFollowAccountDefault  PrefScopeReason = "follow_account_default"
	PrefScopeReasonAccountDeviceConflict PrefScopeReason = "account_device_conflict"
	PrefScopeReasonNoValue               PrefScopeReason = "no_value"
)

// Valid reports whether r is a declared preference resolution reason.
func (r PrefScopeReason) Valid() bool {
	switch r {
	case PrefScopeReasonDisabled,
		PrefScopeReasonAccountOnly,
		PrefScopeReasonAccountOnlyDefault,
		PrefScopeReasonDeviceOnly,
		PrefScopeReasonDeviceOnlyDefault,
		PrefScopeReasonFollowAccount,
		PrefScopeReasonFollowAccountDevice,
		PrefScopeReasonFollowAccountDefault,
		PrefScopeReasonAccountDeviceConflict,
		PrefScopeReasonNoValue:
		return true
	default:
		return false
	}
}

// PrefScopePreference is one immutable snapshot. Empty values are absent; the resolver never populates or changes them.
type PrefScopePreference struct {
	Key          devicewire.DevicePrefKey   `json:"key"`
	Policy       PrefScopePolicy            `json:"policy,omitempty"`
	AccountValue devicewire.DevicePrefValue `json:"account_value,omitempty"`
	DeviceValue  devicewire.DevicePrefValue `json:"device_value,omitempty"`
	DefaultValue devicewire.DevicePrefValue `json:"default_value,omitempty"`
}

// PrefScopeResolution always carries the effective value, its source and the reason, including when the value is empty.
type PrefScopeResolution struct {
	Key            devicewire.DevicePrefKey   `json:"key"`
	EffectiveValue devicewire.DevicePrefValue `json:"effective_value"`
	Source         PrefScopeSource            `json:"source"`
	Reason         PrefScopeReason            `json:"reason"`
}

// PrefScopeDriftEntry reports differing account and device values together with the value selected by policy.
type PrefScopeDriftEntry struct {
	PrefScopeResolution
	AccountValue devicewire.DevicePrefValue `json:"account_value"`
	DeviceValue  devicewire.DevicePrefValue `json:"device_value"`
}

// PrefScopeRequest supplies immutable snapshots to either read-only endpoint.
type PrefScopeRequest struct {
	Preferences []PrefScopePreference `json:"preferences"`
}

// PrefScopeResolveResponse returns resolutions in request order.
type PrefScopeResolveResponse struct {
	Items []PrefScopeResolution `json:"items"`
}

// PrefScopeDriftResponse returns only differing account and device snapshots, in request order.
type PrefScopeDriftResponse struct {
	Items []PrefScopeDriftEntry `json:"items"`
}
