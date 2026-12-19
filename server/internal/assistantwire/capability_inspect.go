package assistantwire

import (
	"io/fs"
	"strings"

	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	CapabilityInspectPath  = "/api/v1/assistant/capabilities/inspect"
	RouteCapabilityInspect = "GET " + CapabilityInspectPath
)

func init() {
	Routes = append(Routes, RouteCapabilityInspect)
}

// CapabilityToolInspection is the full definition and loading policy for one Persona tool.
type CapabilityToolInspection struct {
	Kind            CapabilityUsageKind      `json:"kind"`
	Name            string                   `json:"name"`
	Source          string                   `json:"source"`
	LoadingScene    string                   `json:"loading_scene"`
	DefaultState    CapabilityLoadingState   `json:"default_state"`
	EffectiveState  CapabilityLoadingState   `json:"effective_state"`
	PinOverride     CapabilityPinMode        `json:"pin_override"`
	LoadingReason   CapabilityLoadingReason  `json:"loading_reason,omitempty"`
	SensitiveLocked bool                     `json:"sensitive_locked"`
	Description     string                   `json:"description"`
	InputSchema     string                   `json:"input_schema"`
	Breakdown       CapabilityToolBytes      `json:"breakdown"`
	Properties      []CapabilityToolProperty `json:"properties"`
}

type CapabilityToolBytes struct {
	TotalBytes               int `json:"total_bytes"`
	DescriptionBytes         int `json:"description_bytes"`
	SchemaBytes              int `json:"schema_bytes"`
	SchemaDescriptionBytes   int `json:"schema_description_bytes"`
	SchemaStructureBytes     int `json:"schema_structure_bytes"`
	DeclarationOverheadBytes int `json:"declaration_overhead_bytes,omitempty"`
}

// CapabilitySchemaType is a display label for a schema type or a union of types.
type CapabilitySchemaType string

type CapabilityToolProperty struct {
	Name        string               `json:"name"`
	Type        CapabilitySchemaType `json:"type"`
	Required    bool                 `json:"required"`
	Description string               `json:"description"`
	Bytes       int                  `json:"bytes"`
}

const (
	DeviceSkillInspect   = "skills.inspect"
	SkillInspectEntry    = "SKILL.md"
	SkillInspectRefs     = "references"
	skillInspectMaxDepth = 8 // components below references, including the file name
)

type SkillInspectScope string

const (
	SkillInspectShared SkillInspectScope = "shared"
	SkillInspectCLI    SkillInspectScope = "cli"
)

type SkillInspectSource string

const (
	SkillInspectBuiltin   SkillInspectSource = "builtin"
	SkillInspectExtension SkillInspectSource = "extension"
	SkillInspectUser      SkillInspectSource = "user"
	SkillInspectLocalCLI  SkillInspectSource = "cli"
)

type SkillInspectStatus string

const (
	SkillInspectReady       SkillInspectStatus = "ready"
	SkillInspectOffline     SkillInspectStatus = "offline"
	SkillInspectUnavailable SkillInspectStatus = "unavailable"
	SkillInspectNotFound    SkillInspectStatus = "not_found"
)

func (s SkillInspectStatus) Valid() bool {
	switch s {
	case SkillInspectReady, SkillInspectOffline, SkillInspectUnavailable, SkillInspectNotFound:
		return true
	}
	return false
}

// SkillInspectRequest is internal to the Manager and Node. Cwd and ConfigDir come from the Manager's catalog context.
type SkillInspectRequest struct {
	Name      string            `json:"name"`
	Scope     SkillInspectScope `json:"scope"`
	File      string            `json:"file"`
	Cwd       string            `json:"cwd"`
	Launcher  string            `json:"launcher,omitempty"`
	ConfigDir string            `json:"config_dir,omitempty"`
	Owner     string            `json:"skill_owner,omitempty"`
	Machine   wireids.MachineID `json:"machine_id,omitempty"`
}

type CapabilitySkillInspection struct {
	Kind  CapabilityUsageKind `json:"kind"`
	Name  string              `json:"name"`
	Scope SkillInspectScope   `json:"scope"`
	SkillInspection
	StatusText string `json:"status_text,omitempty"`
}

type SkillInspection struct {
	Source       SkillInspectSource `json:"source,omitempty"`
	Status       SkillInspectStatus `json:"status"`
	TotalBytes   int64              `json:"total_bytes"`
	Files        []SkillInspectFile `json:"files"`
	ActiveFile   string             `json:"active_file"`
	Content      string             `json:"content"`
	ContentBytes int64              `json:"content_bytes"`
	Truncated    bool               `json:"truncated"`
}

type SkillInspectFile struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
}

// ValidSkillInspectFile accepts slash-separated, visible paths in the skill's inspection surface.
func ValidSkillInspectFile(file string) bool {
	if file == SkillInspectEntry {
		return true
	}
	rel, ok := strings.CutPrefix(file, SkillInspectRefs+"/")
	if !ok || !fs.ValidPath(file) || strings.ContainsAny(file, "\\:\x00") || strings.Count(rel, "/") >= skillInspectMaxDepth {
		return false
	}
	for part := range strings.SplitSeq(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}
