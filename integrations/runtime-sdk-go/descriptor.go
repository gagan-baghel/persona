package runtimesdk

import (
	"encoding/json"
	"maps"
	"slices"
)

// DescriptorVersion is the current additive wire schema version for DriverDescriptor.
const DescriptorVersion = 1

// DriverDescriptor is the strongly typed wire capability descriptor for an
// agent driver, aligned field-by-field with server/internal/proto.DriverDescriptorWire.
//
// Compatibility: every field is optional and additive. Unknown JSON keys are
// ignored, and unknown tokens in closed enum vocabularies decode to their
// explicit *Unknown value so newer peers degrade cleanly.
type DriverDescriptor struct {
	Version   int             `json:"version,omitempty"`
	Family    DriverFamily    `json:"family,omitempty"`
	Protocol  DriverProtocol  `json:"protocol,omitempty"`
	ExtID     DriverExtID     `json:"ext_id,omitempty"`
	RuntimeID DriverRuntimeID `json:"runtime_id,omitempty"`

	DisplayName string       `json:"display_name,omitempty"`
	Aliases     []string     `json:"aliases,omitempty"`
	Icon        *DriverIcon  `json:"icon,omitempty"`
	Brand       *DriverBrand `json:"brand,omitempty"`
	SearchTerms []string     `json:"search_terms,omitempty"`

	PermissionModes             []DriverPermissionMode `json:"permission_modes,omitempty"`
	RefusesStartPermissionModes bool                   `json:"refuses_start_permission_modes,omitempty"`
	ChatPermissionModes         []DriverPermissionMode `json:"chat_permission_modes,omitempty"`
	InboxPermissionModes        []DriverPermissionMode `json:"inbox_permission_modes,omitempty"`
	EffortLevels                []DriverEffortLevel    `json:"effort_levels,omitempty"`
	DefaultEffort               DriverEffortLevel      `json:"default_effort,omitempty"`
	AllowAutoEffort             bool                   `json:"allow_auto_effort,omitempty"`
	ModeMapping                 *DriverModeMapping     `json:"mode_mapping,omitempty"`

	Uses      *DriverUses      `json:"uses,omitempty"`
	Dispatch  *DriverDispatch  `json:"dispatch,omitempty"`
	Runtime   *DriverRuntime   `json:"runtime,omitempty"`
	Behaviors *DriverBehaviors `json:"behaviors,omitempty"`

	Takeover          *DriverTakeover `json:"takeover,omitempty"`
	OriginAttestation *DriverOrigin   `json:"origin_attestation,omitempty"`
	GuestIsolation    bool            `json:"guest_isolation,omitempty"`
	Package           *DriverPackage  `json:"package,omitempty"`
}

// Clone returns a deep copy of d so callers cannot alias or mutate shared state.
func (d DriverDescriptor) Clone() DriverDescriptor {
	c := d
	c.Aliases = slices.Clone(d.Aliases)
	c.SearchTerms = slices.Clone(d.SearchTerms)
	if d.Icon != nil {
		v := *d.Icon
		c.Icon = &v
	}
	if d.Brand != nil {
		v := *d.Brand
		c.Brand = &v
	}
	c.PermissionModes = slices.Clone(d.PermissionModes)
	c.ChatPermissionModes = slices.Clone(d.ChatPermissionModes)
	c.InboxPermissionModes = slices.Clone(d.InboxPermissionModes)
	c.EffortLevels = slices.Clone(d.EffortLevels)
	if d.ModeMapping != nil {
		mm := &DriverModeMapping{}
		if d.ModeMapping.Permission != nil {
			mm.Permission = maps.Clone(d.ModeMapping.Permission)
		}
		if d.ModeMapping.Effort != nil {
			mm.Effort = maps.Clone(d.ModeMapping.Effort)
		}
		c.ModeMapping = mm
	}
	if d.Uses != nil {
		v := *d.Uses
		c.Uses = &v
	}
	if d.Dispatch != nil {
		v := *d.Dispatch
		c.Dispatch = &v
	}
	if d.Runtime != nil {
		v := *d.Runtime
		v.WireProtocols = slices.Clone(d.Runtime.WireProtocols)
		v.LiveSwitch = slices.Clone(d.Runtime.LiveSwitch)
		v.ModelFamilies = slices.Clone(d.Runtime.ModelFamilies)
		c.Runtime = &v
	}
	if d.Behaviors != nil {
		v := *d.Behaviors
		v.TranscriptKinds = slices.Clone(d.Behaviors.TranscriptKinds)
		c.Behaviors = &v
	}
	if d.Takeover != nil {
		v := *d.Takeover
		c.Takeover = &v
	}
	if d.OriginAttestation != nil {
		v := *d.OriginAttestation
		c.OriginAttestation = &v
	}
	if d.Package != nil {
		v := *d.Package
		c.Package = &v
	}
	return c
}

// DriverFamily is the closed set of canonical core driver families carried on the descriptor wire.
type DriverFamily string

const (
	DriverFamilyUnknown DriverFamily = ""
	DriverFamilyClaude  DriverFamily = "claude"
	DriverFamilyCodex   DriverFamily = "codex"
	DriverFamilyAGY     DriverFamily = "agy"
	DriverFamilyTraex   DriverFamily = "traex"
)

// ParseDriverFamily maps a wire family id to its closed enum value.
func ParseDriverFamily(id string) DriverFamily {
	switch DriverFamily(id) {
	case DriverFamilyClaude, DriverFamilyCodex, DriverFamilyAGY, DriverFamilyTraex:
		return DriverFamily(id)
	default:
		return DriverFamilyUnknown
	}
}

// Known reports whether f is a canonical family recognized by this SDK build.
func (f DriverFamily) Known() bool { return f != DriverFamilyUnknown }

// UnmarshalJSON collapses an unrecognized family token to DriverFamilyUnknown.
func (f *DriverFamily) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*f = ParseDriverFamily(s)
	return nil
}

// DriverProtocol is the closed set of driver mechanisms.
type DriverProtocol string

const (
	DriverProtocolUnknown   DriverProtocol = ""
	DriverProtocolCLI       DriverProtocol = "cli"
	DriverProtocolAppServer DriverProtocol = "app-server"
	DriverProtocolACP       DriverProtocol = "acp"
)

// ParseDriverProtocol maps a wire protocol id to its closed enum value.
func ParseDriverProtocol(id string) DriverProtocol {
	switch DriverProtocol(id) {
	case DriverProtocolCLI, DriverProtocolAppServer, DriverProtocolACP:
		return DriverProtocol(id)
	default:
		return DriverProtocolUnknown
	}
}

// UnmarshalJSON collapses an unrecognized protocol token to DriverProtocolUnknown.
func (p *DriverProtocol) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*p = ParseDriverProtocol(s)
	return nil
}

// DriverPermissionMode is the closed Persona permission-mode vocabulary.
type DriverPermissionMode string

const (
	DriverPermissionModeUnknown     DriverPermissionMode = ""
	DriverPermissionModeDefault     DriverPermissionMode = "default"
	DriverPermissionModeAcceptEdits DriverPermissionMode = "acceptEdits"
	DriverPermissionModePlan        DriverPermissionMode = "plan"
	DriverPermissionModeAuto        DriverPermissionMode = "auto"
	DriverPermissionModeBypass      DriverPermissionMode = "bypassPermissions"
)

// ParseDriverPermissionMode maps a wire permission mode id to its closed enum value.
func ParseDriverPermissionMode(id string) DriverPermissionMode {
	switch DriverPermissionMode(id) {
	case DriverPermissionModeDefault, DriverPermissionModeAcceptEdits,
		DriverPermissionModePlan, DriverPermissionModeAuto, DriverPermissionModeBypass:
		return DriverPermissionMode(id)
	default:
		return DriverPermissionModeUnknown
	}
}

// UnmarshalJSON collapses an unrecognized permission mode token to DriverPermissionModeUnknown.
func (m *DriverPermissionMode) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*m = ParseDriverPermissionMode(s)
	return nil
}

// UnmarshalText supports decoding closed enum keys in DriverModeMapping maps.
func (m *DriverPermissionMode) UnmarshalText(text []byte) error {
	*m = ParseDriverPermissionMode(string(text))
	return nil
}

// DriverEffortLevel is the closed Persona reasoning-effort vocabulary.
type DriverEffortLevel string

const (
	DriverEffortLevelUnknown DriverEffortLevel = ""
	DriverEffortMinimal      DriverEffortLevel = "minimal"
	DriverEffortLow          DriverEffortLevel = "low"
	DriverEffortMedium       DriverEffortLevel = "medium"
	DriverEffortHigh         DriverEffortLevel = "high"
	DriverEffortXHigh        DriverEffortLevel = "xhigh"
	DriverEffortMax          DriverEffortLevel = "max"
	DriverEffortUltra        DriverEffortLevel = "ultra"
)

// ParseDriverEffortLevel maps a wire effort id to its closed enum value.
func ParseDriverEffortLevel(id string) DriverEffortLevel {
	switch DriverEffortLevel(id) {
	case DriverEffortMinimal, DriverEffortLow, DriverEffortMedium, DriverEffortHigh,
		DriverEffortXHigh, DriverEffortMax, DriverEffortUltra:
		return DriverEffortLevel(id)
	default:
		return DriverEffortLevelUnknown
	}
}

// UnmarshalJSON collapses an unrecognized effort token to DriverEffortLevelUnknown.
func (e *DriverEffortLevel) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*e = ParseDriverEffortLevel(s)
	return nil
}

// UnmarshalText supports decoding closed enum keys in DriverModeMapping maps.
func (e *DriverEffortLevel) UnmarshalText(text []byte) error {
	*e = ParseDriverEffortLevel(string(text))
	return nil
}

// WireProtocol identifies an LLM wire protocol a runtime speaks.
type WireProtocol string

const (
	WireProtocolAnthropicMessages WireProtocol = "anthropic_messages"
	WireProtocolOpenAIResponses   WireProtocol = "openai_responses"
	WireProtocolOpenAIChat        WireProtocol = "openai_chat"
	WireProtocolGeminiNative      WireProtocol = "gemini_native"
	WireProtocolACPNative         WireProtocol = "acp_native"
)

// EffortVia identifies how a runtime passes reasoning effort.
type EffortVia string

const (
	EffortViaCLIFlag     EffortVia = "cli_flag"
	EffortViaEnv         EffortVia = "env"
	EffortViaACPConfig   EffortVia = "acp_config"
	EffortViaModelSuffix EffortVia = "model_suffix"
	EffortViaNone        EffortVia = "none"
)

// DriverExtID identifies the extension contributing an external driver.
type DriverExtID string

// DriverRuntimeID identifies the connected runtime peer for a bridged descriptor.
type DriverRuntimeID string

// DriverIconKind selects how a DriverIcon resolves.
type DriverIconKind string

const (
	DriverIconKindBuiltin   DriverIconKind = "builtin"
	DriverIconKindExtension DriverIconKind = "extension"
	DriverIconKindURL       DriverIconKind = "url"
)

// DriverIcon points at a built-in key, extension asset, or signed URL.
type DriverIcon struct {
	Kind DriverIconKind `json:"kind,omitempty"`
	Key  string         `json:"key,omitempty"`
	Path string         `json:"path,omitempty"`
}

// DriverBrand carries optional color and glyph tokens.
type DriverBrand struct {
	Accent string `json:"accent,omitempty"`
	Glyph  string `json:"glyph,omitempty"`
}

// DriverModeMapping maps canonical Persona ids to native driver values.
type DriverModeMapping struct {
	Permission map[DriverPermissionMode]string `json:"permission,omitempty"`
	Effort     map[DriverEffortLevel]string    `json:"effort,omitempty"`
}

// DriverUses is the entry-point affordance matrix.
type DriverUses struct {
	InteractiveSession bool `json:"interactive_session,omitempty"`
	HostedAssistant    bool `json:"hosted_assistant,omitempty"`
	ModelInvocation    bool `json:"model_invocation,omitempty"`
	ModelDiscovery     bool `json:"model_discovery,omitempty"`
	HealthProbe        bool `json:"health_probe,omitempty"`
	TerminalPane       bool `json:"terminal_pane,omitempty"`
	ResumeSession      bool `json:"resume_session,omitempty"`
}

// DriverDispatch is the inbox/review/headless matrix.
type DriverDispatch struct {
	NativeInbox           bool `json:"native_inbox,omitempty"`
	NativeReview          bool `json:"native_review,omitempty"`
	Companion             bool `json:"companion,omitempty"`
	Headless              bool `json:"headless,omitempty"`
	NeedsAssistantBackend bool `json:"needs_assistant_backend,omitempty"`
	ChatModes             bool `json:"chat_modes,omitempty"`
}

// DriverRuntime is the execution-spec declaration subset.
type DriverRuntime struct {
	WireProtocols       []WireProtocol `json:"wire_protocols,omitempty"`
	EffortVia           EffortVia      `json:"effort_via,omitempty"`
	LiveSwitch          []string       `json:"live_switch,omitempty"`
	ResumeAcrossChannel bool           `json:"resume_across_channel,omitempty"`
	ModelFamilies       []string       `json:"model_families,omitempty"`
	Managed             bool           `json:"managed,omitempty"`
}

// DriverTranscriptKind identifies a driver's transcript store.
type DriverTranscriptKind string

const (
	DriverTranscriptClaudeJSONL  DriverTranscriptKind = "claude-jsonl"
	DriverTranscriptCodexRollout DriverTranscriptKind = "codex-rollout"
	DriverTranscriptCodexSQLite  DriverTranscriptKind = "codex-sqlite"
	DriverTranscriptAgyJSON      DriverTranscriptKind = "agy-json"
	DriverTranscriptRuntimeItems DriverTranscriptKind = "runtime-items"
	DriverTranscriptNone         DriverTranscriptKind = "none"
)

// DriverBehaviors is the client-rendered session behavior subset.
type DriverBehaviors struct {
	FirstMessageDirectStart bool                   `json:"first_message_direct_start,omitempty"`
	Rewind                  bool                   `json:"rewind,omitempty"`
	Fork                    bool                   `json:"fork,omitempty"`
	RunHere                 bool                   `json:"run_here,omitempty"`
	TerminalClaim           bool                   `json:"terminal_claim,omitempty"`
	TranscriptKinds         []DriverTranscriptKind `json:"transcript_kinds,omitempty"`
	History                 bool                   `json:"history,omitempty"`
	Checkpoint              bool                   `json:"checkpoint,omitempty"`
	Assistant               bool                   `json:"assistant,omitempty"`
	ModelRun                bool                   `json:"model_run,omitempty"`
	ModelCatalog            bool                   `json:"model_catalog,omitempty"`
	UsageReader             bool                   `json:"usage_reader,omitempty"`
	HookInstall             bool                   `json:"hook_install,omitempty"`
}

// DriverTakeoverKind identifies the unified takeover mechanism.
type DriverTakeoverKind string

const (
	DriverTakeoverClaude DriverTakeoverKind = "claude"
	DriverTakeoverCodex  DriverTakeoverKind = "codex"
	DriverTakeoverDriver DriverTakeoverKind = "driver"
)

// DriverTakeover is the strongly typed driver-level takeover affordance.
type DriverTakeover struct {
	Supported bool               `json:"supported,omitempty"`
	Kind      DriverTakeoverKind `json:"kind,omitempty"`
}

// DriverAttestation identifies the origin/policy verification mechanism.
type DriverAttestation string

const (
	DriverAttestationNone              DriverAttestation = "none"
	DriverAttestationPIDLineage        DriverAttestation = "pid-lineage"
	DriverAttestationVerifiedCompanion DriverAttestation = "verified-companion"
	DriverAttestationSandboxRelay      DriverAttestation = "sandbox-relay"
)

// DriverOrigin is the security/policy attestation block.
type DriverOrigin struct {
	InboxPolicy bool              `json:"inbox_policy,omitempty"`
	Attestation DriverAttestation `json:"attestation,omitempty"`
}

// DriverPackageKind selects a package reference source.
type DriverPackageKind string

const (
	DriverPackageBuiltin   DriverPackageKind = "builtin"
	DriverPackageExtension DriverPackageKind = "extension"
)

// DriverPackage mirrors the runtime hello package identity.
type DriverPackage struct {
	Kind    DriverPackageKind `json:"kind,omitempty"`
	Name    string            `json:"name,omitempty"`
	Version string            `json:"version,omitempty"`
	Path    string            `json:"path,omitempty"`
}
