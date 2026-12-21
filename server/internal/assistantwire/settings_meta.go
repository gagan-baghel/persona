package assistantwire

// SettingsMetadataSchemaVersion selects the key and default fingerprint format.
const SettingsMetadataSchemaVersion = 1

type SettingKey string

type SettingScope string

const (
	SettingScopeAccount       SettingScope = "account"
	SettingScopeDevice        SettingScope = "device"
	SettingScopeFollowAccount SettingScope = "follow_account" // device may override the shared setting
)

type SettingExposure string

const (
	SettingExposureBasic        SettingExposure = "basic"
	SettingExposureAdvanced     SettingExposure = "advanced"
	SettingExposureExperimental SettingExposure = "experimental"
)

type SettingRisk string

const (
	SettingRiskLow    SettingRisk = "low"    // presentation or no write effect
	SettingRiskMedium SettingRisk = "medium" // changes behavior or resource use
	SettingRiskHigh   SettingRisk = "high"   // can affect privacy, authorization, retention or external work
)

// SettingDefaultID describes the shipped, unconfigured baseline, not a saved or effective value. The prefix
// distinguishes kinds (for example bool:false, int:0, choice:off, empty:list). A policy: ID identifies a named
// fallback rather than pretending there is a universal value. none means the setting has no default.
type SettingDefaultID string

type SettingMetadata struct {
	Key      SettingKey       `json:"key"`
	Scope    SettingScope     `json:"scope"`
	Exposure SettingExposure  `json:"exposure"`
	Default  SettingDefaultID `json:"default"`
	Impact   string           `json:"impact"` // existing catalog documentation, not localized UI copy
	Risk     SettingRisk      `json:"risk"`
}

// SettingsMetadataCatalog is a separate opt-in view; it is not added to any legacy response.
// Schema v1 hashes the bytes "1\n" followed by key, tab, default ID and newline for each entry, sorted by key
// in byte order. The hash is lowercase hex SHA-256. Display text and metadata annotations are not fingerprinted.
type SettingsMetadataCatalog struct {
	Schema      int               `json:"schema"`
	CatalogHash string            `json:"catalog_hash"`
	Entries     []SettingMetadata `json:"entries"`
}

type SettingsKeyDefault struct {
	Key     SettingKey       `json:"key"`
	Default SettingDefaultID `json:"default,omitempty"` // absent for a key-only report
}

// SettingsClientSchema is the client's key view, not its current preferences. Keys must be unique and nonempty.
type SettingsClientSchema struct {
	Schema int                  `json:"schema"`
	Keys   []SettingsKeyDefault `json:"keys"`
}

// SettingsDrift reports differences without echoing client defaults. Each list is sorted by key.
// UncheckedDefaults distinguishes a key-only match from verified default parity.
type SettingsDrift struct {
	CatalogHash       string       `json:"catalog_hash"`
	MissingKeys       []SettingKey `json:"missing_keys,omitempty"`
	ExtraKeys         []SettingKey `json:"extra_keys,omitempty"`
	DefaultDriftKeys  []SettingKey `json:"default_drift_keys,omitempty"`
	UncheckedDefaults []SettingKey `json:"unchecked_defaults,omitempty"`
}
