package proto

import "encoding/json"

// DriverDescriptorWire is the optional wire projection of an agent driver's
// capability descriptor (server/internal/agentexec.DriverDescriptor). It is
// carried on a launcher as Launcher.Driver so New-Agent and model pickers can
// render brand, modes, efforts and affordances without a second round trip.
//
// Compatibility (docs/protocol/rolling-upgrade-compatibility.md): every field
// is optional and additive. An older node never sends the block and an older
// client ignores the unknown "driver" key. Unknown object keys are ignored. The
// canonical vocabularies (family, protocol, permission modes, effort levels and
// mode-mapping keys) are closed typed enums: a value this build does not know
// from a newer peer decodes to the matching explicit *Unknown case rather
// than being mistaken for a known value, so a future driver degrades to the
// generic driver presentation while its known fields (name, aliases, icons)
// still render. Extension identities stay open on the server contract; on this
// client-facing projection an unrecognized family is the unknown case and the
// separate ext_id carries the extension identity.

// DriverDescriptorWire is one driver family's client-relevant descriptor.
type DriverDescriptorWire struct {
	Version   int             `json:"version,omitempty"`
	Family    DriverFamily    `json:"family,omitempty"`
	Protocol  DriverProtocol  `json:"protocol,omitempty"`
	ExtID     DriverExtID     `json:"ext_id,omitempty"`
	RuntimeID DriverRuntimeID `json:"runtime_id,omitempty"`

	DisplayName string           `json:"display_name,omitempty"`
	Aliases     []string         `json:"aliases,omitempty"`
	Icon        *DriverIconWire  `json:"icon,omitempty"`
	Brand       *DriverBrandWire `json:"brand,omitempty"`
	SearchTerms []string         `json:"search_terms,omitempty"`

	PermissionModes             []DriverPermissionMode `json:"permission_modes,omitempty"`
	RefusesStartPermissionModes bool                   `json:"refuses_start_permission_modes,omitempty"`
	ChatPermissionModes         []DriverPermissionMode `json:"chat_permission_modes,omitempty"`
	InboxPermissionModes        []DriverPermissionMode `json:"inbox_permission_modes,omitempty"`
	EffortLevels                []DriverEffortLevel    `json:"effort_levels,omitempty"`
	DefaultEffort               DriverEffortLevel      `json:"default_effort,omitempty"`
	AllowAutoEffort             bool                   `json:"allow_auto_effort,omitempty"`
	ModeMapping                 *DriverModeMappingWire `json:"mode_mapping,omitempty"`

	Uses      *DriverUsesWire      `json:"uses,omitempty"`
	Dispatch  *DriverDispatchWire  `json:"dispatch,omitempty"`
	Runtime   *DriverRuntimeWire   `json:"runtime,omitempty"`
	Behaviors *DriverBehaviorsWire `json:"behaviors,omitempty"`

	Takeover          *DriverTakeoverWire `json:"takeover,omitempty"`
	OriginAttestation *DriverOriginWire   `json:"origin_attestation,omitempty"`
	GuestIsolation    bool                `json:"guest_isolation,omitempty"`
	Package           *DriverPackageWire  `json:"package,omitempty"`
}

// DriverFamily is the closed set of canonical core driver families carried on
// the descriptor wire. A family from a newer peer or an extension this build
// does not know decodes to DriverFamilyUnknown, never to a real family.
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

// Known reports whether f is a family this build recognizes.
func (f DriverFamily) Known() bool { return f != DriverFamilyUnknown }

// UnmarshalJSON collapses an unknown newer-peer family to DriverFamilyUnknown.
func (f *DriverFamily) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*f = ParseDriverFamily(s)
	return nil
}

// DriverProtocol is the closed set of driver mechanisms (not the API wire
// protocol, which is DriverRuntimeWire.WireProtocols).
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

// UnmarshalJSON collapses an unknown newer-peer protocol to DriverProtocolUnknown.
func (p *DriverProtocol) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*p = ParseDriverProtocol(s)
	return nil
}

// DriverPermissionMode is the closed Persona permission-mode vocabulary on the
// descriptor wire. Unknown tokens decode to DriverPermissionModeUnknown.
type DriverPermissionMode string

const (
	DriverPermissionModeUnknown     DriverPermissionMode = ""
	DriverPermissionModeDefault     DriverPermissionMode = "default"
	DriverPermissionModeAcceptEdits DriverPermissionMode = "acceptEdits"
	DriverPermissionModePlan        DriverPermissionMode = "plan"
	DriverPermissionModeAuto        DriverPermissionMode = "auto"
	DriverPermissionModeBypass      DriverPermissionMode = "bypassPermissions"
)

// ParseDriverPermissionMode maps a wire mode id to its closed enum value.
func ParseDriverPermissionMode(id string) DriverPermissionMode {
	switch DriverPermissionMode(id) {
	case DriverPermissionModeDefault, DriverPermissionModeAcceptEdits,
		DriverPermissionModePlan, DriverPermissionModeAuto, DriverPermissionModeBypass:
		return DriverPermissionMode(id)
	default:
		return DriverPermissionModeUnknown
	}
}

// UnmarshalJSON collapses an unknown mode token to DriverPermissionModeUnknown.
func (m *DriverPermissionMode) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*m = ParseDriverPermissionMode(s)
	return nil
}

// UnmarshalText lets the type be used as a JSON object key: map keys decode via
// TextUnmarshaler and unknown keys collapse to DriverPermissionModeUnknown.
func (m *DriverPermissionMode) UnmarshalText(text []byte) error {
	*m = ParseDriverPermissionMode(string(text))
	return nil
}

// DriverEffortLevel is the closed union of effort ids the built-in drivers
// advertise (Claude's five plus Codex's minimal/ultra). Unknown tokens decode
// to DriverEffortLevelUnknown.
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

// UnmarshalJSON collapses an unknown effort token to DriverEffortLevelUnknown.
func (e *DriverEffortLevel) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*e = ParseDriverEffortLevel(s)
	return nil
}

// UnmarshalText lets the type be used as a JSON object key; unknown keys
// collapse to DriverEffortLevelUnknown.
func (e *DriverEffortLevel) UnmarshalText(text []byte) error {
	*e = ParseDriverEffortLevel(string(text))
	return nil
}

// DriverExtID is the extension that contributes an external driver.
type DriverExtID string

// DriverRuntimeID is the connected runtime peer id for a bridged descriptor.
type DriverRuntimeID string

// DriverIconKind selects an icon reference's resolution.
type DriverIconKind string

const (
	DriverIconKindBuiltin   DriverIconKind = "builtin"
	DriverIconKindExtension DriverIconKind = "extension"
	DriverIconKindURL       DriverIconKind = "url"
)

// DriverIconWire points at a built-in key, extension asset or signed URL.
type DriverIconWire struct {
	Kind DriverIconKind `json:"kind,omitempty"`
	Key  string         `json:"key,omitempty"`
	Path string         `json:"path,omitempty"`
}

// DriverBrandWire carries optional color/glyph token references.
type DriverBrandWire struct {
	Accent string `json:"accent,omitempty"`
	Glyph  string `json:"glyph,omitempty"`
}

// DriverModeMappingWire maps canonical Persona ids to native driver values.
// Keys are closed enum types so unknown newer-peer keys decode to the explicit
// unknown key rather than being accepted as canonical.
type DriverModeMappingWire struct {
	Permission map[DriverPermissionMode]string `json:"permission,omitempty"`
	Effort     map[DriverEffortLevel]string    `json:"effort,omitempty"`
}

// DriverUsesWire is the entry-point affordance matrix.
type DriverUsesWire struct {
	InteractiveSession bool `json:"interactive_session,omitempty"`
	HostedAssistant    bool `json:"hosted_assistant,omitempty"`
	ModelInvocation    bool `json:"model_invocation,omitempty"`
	ModelDiscovery     bool `json:"model_discovery,omitempty"`
	HealthProbe        bool `json:"health_probe,omitempty"`
	TerminalPane       bool `json:"terminal_pane,omitempty"`
	ResumeSession      bool `json:"resume_session,omitempty"`
}

// DriverDispatchWire is the inbox/review/headless matrix.
type DriverDispatchWire struct {
	NativeInbox           bool `json:"native_inbox,omitempty"`
	NativeReview          bool `json:"native_review,omitempty"`
	Companion             bool `json:"companion,omitempty"`
	Headless              bool `json:"headless,omitempty"`
	NeedsAssistantBackend bool `json:"needs_assistant_backend,omitempty"`
	ChatModes             bool `json:"chat_modes,omitempty"`
}

// DriverRuntimeWire is the execution-spec declaration subset.
type DriverRuntimeWire struct {
	WireProtocols       []WireProtocol `json:"wire_protocols,omitempty"`
	EffortVia           EffortVia      `json:"effort_via,omitempty"`
	LiveSwitch          []string       `json:"live_switch,omitempty"`
	ResumeAcrossChannel bool           `json:"resume_across_channel,omitempty"`
	ModelFamilies       []string       `json:"model_families,omitempty"`
	Managed             bool           `json:"managed,omitempty"`
}

// DriverTranscriptKind is a transcript store identifier.
type DriverTranscriptKind string

// DriverBehaviorsWire is the client-rendered session behavior subset.
type DriverBehaviorsWire struct {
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

// DriverTakeoverKind is the unified takeover mechanism.
type DriverTakeoverKind string

const (
	DriverTakeoverClaude DriverTakeoverKind = "claude"
	DriverTakeoverCodex  DriverTakeoverKind = "codex"
	DriverTakeoverDriver DriverTakeoverKind = "driver"
)

// DriverTakeoverWire is the strong-typed driver-level takeover affordance.
type DriverTakeoverWire struct {
	Supported bool               `json:"supported,omitempty"`
	Kind      DriverTakeoverKind `json:"kind,omitempty"`
}

// DriverAttestation is the origin/policy verification mechanism.
type DriverAttestation string

const (
	DriverAttestationNone              DriverAttestation = "none"
	DriverAttestationPIDLineage        DriverAttestation = "pid-lineage"
	DriverAttestationVerifiedCompanion DriverAttestation = "verified-companion"
	DriverAttestationSandboxRelay      DriverAttestation = "sandbox-relay"
)

// DriverOriginWire is the security/policy attestation block.
type DriverOriginWire struct {
	InboxPolicy bool              `json:"inbox_policy,omitempty"`
	Attestation DriverAttestation `json:"attestation,omitempty"`
}

// DriverPackageKind selects a package reference source.
type DriverPackageKind string

const (
	DriverPackageBuiltin   DriverPackageKind = "builtin"
	DriverPackageExtension DriverPackageKind = "extension"
)

// DriverPackageWire mirrors the runtime hello package identity.
type DriverPackageWire struct {
	Kind    DriverPackageKind `json:"kind,omitempty"`
	Name    string            `json:"name,omitempty"`
	Version string            `json:"version,omitempty"`
	Path    string            `json:"path,omitempty"`
}
