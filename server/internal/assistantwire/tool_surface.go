package assistantwire

const (
	ToolSurfacePath     = "/api/v1/assistant/capabilities/tool-surface"
	RouteToolSurface    = "GET " + ToolSurfacePath
	RouteSetToolSurface = "PUT " + ToolSurfacePath
)

func init() { Routes = append(Routes, RouteToolSurface, RouteSetToolSurface) }

type ToolSurfaceMode string

const (
	ToolSurfaceLegacy  ToolSurfaceMode = "legacy"
	ToolSurfaceCompact ToolSurfaceMode = "compact"
)

func (m ToolSurfaceMode) Valid() bool { return m == ToolSurfaceLegacy || m == ToolSurfaceCompact }

type ToolSurfaceSource string

const (
	ToolSurfaceDefault  ToolSurfaceSource = "default"
	ToolSurfaceSettings ToolSurfaceSource = "settings"
	ToolSurfaceFile     ToolSurfaceSource = "manager_file"
	ToolSurfaceLoadAll  ToolSurfaceSource = "load_all_tools"
)

func (s ToolSurfaceSource) Valid() bool {
	switch s {
	case ToolSurfaceDefault, ToolSurfaceSettings, ToolSurfaceFile, ToolSurfaceLoadAll:
		return true
	default:
		return false
	}
}

type ToolSurfaceStatus struct {
	ConfiguredMode ToolSurfaceMode   `json:"configured_mode"`
	EffectiveMode  ToolSurfaceMode   `json:"effective_mode"`
	Source         ToolSurfaceSource `json:"source"`
	FileMode       ToolSurfaceMode   `json:"file_mode,omitempty"`
	// IncludesDirections announces direction-chat support. Older managers apply the setting to main chat only.
	IncludesDirections bool `json:"includes_directions,omitempty"`
}

type ToolSurfaceUpdate struct {
	Mode         ToolSurfaceMode `json:"mode"`
	ExpectedMode ToolSurfaceMode `json:"expected_mode"`
}

func (u ToolSurfaceUpdate) Valid() bool { return u.Mode.Valid() && u.ExpectedMode.Valid() }
