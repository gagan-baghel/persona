package assistantwire

import (
	"encoding/json"
	"fmt"
	"time"
)

const (
	CapabilityUsagePath    = "/api/v1/assistant/capabilities/usage"
	CapabilityPinningPath  = "/api/v1/assistant/capabilities/pinning"
	RouteCapabilityUsage   = "GET " + CapabilityUsagePath
	RouteCapabilityPins    = "GET " + CapabilityPinningPath
	RouteSetCapabilityPins = "PUT " + CapabilityPinningPath
)

func init() {
	Routes = append(Routes, RouteCapabilityUsage, RouteCapabilityPins, RouteSetCapabilityPins)
}

// CapabilityUsageKind identifies the unit counted or configured by the Manager.
type CapabilityUsageKind string

const (
	CapabilityTool      CapabilityUsageKind = "tool"
	CapabilityMCPServer CapabilityUsageKind = "mcp_server"
	CapabilitySkill     CapabilityUsageKind = "skill"
	CapabilityCLITool   CapabilityUsageKind = "cli_tool"
)

// Valid reports whether k is a supported capability kind.
func (k CapabilityUsageKind) Valid() bool {
	switch k {
	case CapabilityTool, CapabilityMCPServer, CapabilitySkill, CapabilityCLITool:
		return true
	default:
		return false
	}
}

// CapabilityPinMode is the owner's explicit loading choice. Default removes an override.
type CapabilityPinMode string

const (
	CapabilityPinDefault CapabilityPinMode = "default"
	CapabilityPinned     CapabilityPinMode = "pinned"
	CapabilityFolded     CapabilityPinMode = "folded"
)

type CapabilityPin struct {
	Kind  CapabilityUsageKind `json:"kind"`
	Name  string              `json:"name"`
	Scene string              `json:"scene,omitempty"` // omitted or * applies to all supported entry scenes
	Mode  CapabilityPinMode   `json:"mode"`
}

// CapabilityPinUpdate accepts a single override, a batch in Updates, or ResetAll.
type CapabilityPinUpdate struct {
	CapabilityPin
	Updates  []CapabilityPin `json:"updates,omitempty"`
	ResetAll bool            `json:"reset_all,omitempty"`
}

type CapabilityPinning struct {
	Overrides []CapabilityPin `json:"overrides"`
}

type CapabilityLoadingState string

const (
	CapabilityStateEager    CapabilityLoadingState = "eager"
	CapabilityStateFolded   CapabilityLoadingState = "folded"
	CapabilityStateExcluded CapabilityLoadingState = "excluded"
	// CapabilityStateAggregate marks a cross-scene report entry that has no single loading state.
	CapabilityStateAggregate CapabilityLoadingState = "aggregate"
)

// CapabilityVisibility is the owner's role visibility decision. The zero value is unknown.
type CapabilityVisibility string

const (
	CapabilityVisibilityAllowed  CapabilityVisibility = "allowed"
	CapabilityVisibilityDisabled CapabilityVisibility = "disabled"
)

// Valid reports whether v is a known visibility decision.
func (v CapabilityVisibility) Valid() bool {
	return v == CapabilityVisibilityAllowed || v == CapabilityVisibilityDisabled
}

type CapabilityRecommendation string

const (
	CapabilityRecommendPin  CapabilityRecommendation = "pin"
	CapabilityRecommendFold CapabilityRecommendation = "fold"
	CapabilityRecommendNone CapabilityRecommendation = "none"
)

type CapabilityUsageCounts struct {
	CallsTotal      int64     `json:"calls_total"`
	CallsDirect     int64     `json:"calls_direct"`
	CallsFolded     int64     `json:"calls_folded"`
	CallsError      int64     `json:"calls_error"`
	CallsDiscovered int64     `json:"calls_discovered,omitempty"`
	FoldRate        float64   `json:"fold_rate"`
	ErrorRate       float64   `json:"error_rate"`
	AvgDurationMS   float64   `json:"avg_duration_ms"`
	LastUsedAt      time.Time `json:"last_used_at,omitzero"`
}

type CapabilityUsageEntry struct {
	Name   string              `json:"name"`
	Kind   CapabilityUsageKind `json:"kind"`
	Source string              `json:"source"`
	CapabilityUsageCounts
	SchemaBytes     int                      `json:"schema_bytes"`
	EffectiveState  CapabilityLoadingState   `json:"effective_state"`
	DefaultState    CapabilityLoadingState   `json:"default_state"` // loading policy before owner pinning
	PinOverride     CapabilityPinMode        `json:"pin_override"`
	SensitiveLocked bool                     `json:"sensitive_locked"`
	Recommendation  CapabilityRecommendation `json:"recommendation"`
	LoadingReason   CapabilityLoadingReason  `json:"loading_reason,omitempty"`

	// Description comes from the current Persona tool definition, shortened for the report.
	Description string `json:"description,omitempty"`
	// Visibility is the owner's role visibility decision for the loading scene, when known.
	Visibility CapabilityVisibility `json:"visibility,omitempty"`
}

// MarshalJSON keeps the legacy flag during rolling upgrades, including false.
func (e CapabilityUsageEntry) MarshalJSON() ([]byte, error) {
	type entry CapabilityUsageEntry
	if e.Visibility == "" {
		return json.Marshal(entry(e))
	}
	if !e.Visibility.Valid() {
		return nil, fmt.Errorf("unknown capability visibility %q", e.Visibility)
	}
	return json.Marshal(struct {
		entry
		VisibilityDisabled bool `json:"visibility_disabled"`
	}{entry(e), e.Visibility == CapabilityVisibilityDisabled})
}

// UnmarshalJSON prefers the new key by presence, not by its truth value.
func (e *CapabilityUsageEntry) UnmarshalJSON(data []byte) error {
	type entry CapabilityUsageEntry
	var decoded entry
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if _, present := fields["visibility"]; present {
		if decoded.Visibility != "" && !decoded.Visibility.Valid() {
			return fmt.Errorf("unknown capability visibility %q", decoded.Visibility)
		}
	} else if legacy, present := fields["visibility_disabled"]; present && string(legacy) != "null" {
		var disabled bool
		if err := json.Unmarshal(legacy, &disabled); err != nil {
			return err
		}
		decoded.Visibility = CapabilityVisibilityAllowed
		if disabled {
			decoded.Visibility = CapabilityVisibilityDisabled
		}
	}
	*e = CapabilityUsageEntry(decoded)
	return nil
}

// CapabilityUsage covers inclusive UTC calendar days. A concrete scene reports that scene's loading
// states, bytes and budget. For scene=all the report is a read-only cross-scene aggregate: counters
// cover every recorded scene, LoadingScene is "all", EagerContextBytes and RecommendedBudgetBytes
// stay zero, BudgetProjection is omitted, entries carry CapabilityStateAggregate, and no pin or fold
// recommendation is produced. The fields stay present so older clients can read the reply.
type CapabilityUsage struct {
	Window                 string                      `json:"window"`
	StartDay               string                      `json:"start_day"`
	EndDay                 string                      `json:"end_day"`
	Scene                  string                      `json:"scene"`
	LoadingScene           string                      `json:"loading_scene"`
	EagerContextBytes      int                         `json:"eager_context_bytes"`
	RecommendedBudgetBytes int                         `json:"recommended_budget_bytes"`
	BudgetProjection       *CapabilityBudgetProjection `json:"budget_projection,omitempty"`
	Totals                 CapabilityUsageCounts       `json:"totals"`
	Items                  []CapabilityUsageEntry      `json:"items"`
}

// CapabilityBudgetProjection describes the startup list at a negotiated or reference client budget.
type CapabilityBudgetProjection struct {
	Source   CapabilityBudgetSource    `json:"source"`
	Unit     CapabilityBudgetUnit      `json:"unit"`
	Profiles []CapabilityBudgetProfile `json:"profiles"`
}

type CapabilityBudgetProfile struct {
	Client               CapabilityBudgetClient         `json:"client"`
	StartupBudgetBytes   int                            `json:"startup_budget_bytes"`
	DiscoveryBudgetBytes int                            `json:"discovery_budget_bytes"`
	EagerContextBytes    int                            `json:"eager_context_bytes"`
	DiscoverySpareBytes  int                            `json:"discovery_spare_bytes"`
	LastAdvertised       *CapabilityBudgetAdvertisement `json:"last_advertised,omitempty"`
}

// CapabilityBudgetAdvertisement shows the recent observed client list, which may include promotions.
type CapabilityBudgetAdvertisement struct {
	Revision       string `json:"revision"`
	UsedBytes      int    `json:"used_bytes"`
	PromotedCount  int    `json:"promoted_count"`
	RemainingBytes int    `json:"remaining_bytes"`
}

type CapabilityLoadingReason string

const (
	CapabilityLoadingDefault    CapabilityLoadingReason = "default"
	CapabilityLoadingRequired   CapabilityLoadingReason = "required"
	CapabilityLoadingPinned     CapabilityLoadingReason = "pinned"
	CapabilityLoadingFolded     CapabilityLoadingReason = "folded"
	CapabilityLoadingBudget     CapabilityLoadingReason = "budget"
	CapabilityLoadingLocked     CapabilityLoadingReason = "locked"
	CapabilityLoadingVisibility CapabilityLoadingReason = "visibility"
)

func (r CapabilityLoadingReason) Valid() bool {
	switch r {
	case CapabilityLoadingDefault, CapabilityLoadingRequired, CapabilityLoadingPinned, CapabilityLoadingFolded, CapabilityLoadingBudget, CapabilityLoadingLocked, CapabilityLoadingVisibility:
		return true
	default:
		return false
	}
}

type CapabilityBudgetSource string

const (
	CapabilityBudgetReference CapabilityBudgetSource = "reference"
	CapabilityBudgetSession   CapabilityBudgetSource = "session"
)

func (s CapabilityBudgetSource) Valid() bool {
	return s == CapabilityBudgetReference || s == CapabilityBudgetSession
}

type CapabilityBudgetUnit string

const CapabilityWeightedBytes CapabilityBudgetUnit = "weighted_bytes"

func (u CapabilityBudgetUnit) Valid() bool { return u == CapabilityWeightedBytes }

type CapabilityBudgetClient string

const (
	CapabilityBudgetAntigravity CapabilityBudgetClient = "antigravity"
	CapabilityBudgetClaudeCode  CapabilityBudgetClient = "claude_code"
	CapabilityBudgetCodex       CapabilityBudgetClient = "codex"
	CapabilityBudgetUnknown     CapabilityBudgetClient = "unknown"
)

func (c CapabilityBudgetClient) Valid() bool {
	switch c {
	case CapabilityBudgetAntigravity, CapabilityBudgetClaudeCode, CapabilityBudgetCodex, CapabilityBudgetUnknown:
		return true
	default:
		return false
	}
}
