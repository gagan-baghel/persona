package proto

import "time"

// DiscoveredOptInEntry is one persisted opt-in rule under execution.discovered_opt_in.
type DiscoveredOptInEntry struct {
	Key               string    `json:"key,omitempty"`
	Machine           string    `json:"machine"`
	Source            string    `json:"source,omitempty"`
	Launcher          string    `json:"launcher,omitempty"`
	Enabled           bool      `json:"enabled"`
	AutoGrandfathered bool      `json:"auto_grandfathered,omitempty"`
	Reason            string    `json:"reason,omitempty"`
	UpdatedAt         time.Time `json:"updated_at,omitzero"`
}

// DiscoveredSourceKind is how an auto-scanned external tool was found: a runtime's socket, the shell (PATH or zshrc)
// or a desktop app. A value from a newer manager is not Valid here.
type DiscoveredSourceKind string

const (
	DiscoveredSourceRuntimeSocket DiscoveredSourceKind = "runtime_socket"
	DiscoveredSourceShellPath     DiscoveredSourceKind = "shell_path"
	DiscoveredSourceDesktopApp    DiscoveredSourceKind = "desktop_app"
)

// Valid reports whether k is one of the three kinds.
func (k DiscoveredSourceKind) Valid() bool {
	return k == DiscoveredSourceRuntimeSocket || k == DiscoveredSourceShellPath || k == DiscoveredSourceDesktopApp
}

// DiscoveredToolView is one auto-scanned external local tool reported by GET /api/v1/execution/discovered.
type DiscoveredToolView struct {
	Key               string               `json:"key"`
	Machine           string               `json:"machine"`
	MachineName       string               `json:"machine_name,omitempty"`
	Online            bool                 `json:"online"`
	Launcher          string               `json:"launcher"`
	DisplayName       string               `json:"display_name,omitempty"`
	Agent             string               `json:"agent,omitempty"`
	Source            string               `json:"source"`
	SourceKind        DiscoveredSourceKind `json:"source_kind"`
	Enabled           bool                 `json:"enabled"`
	Hidden            bool                 `json:"hidden,omitempty"`
	AutoGrandfathered bool                 `json:"auto_grandfathered,omitempty"`
	Reason            string               `json:"reason,omitempty"`
	References        []string             `json:"references,omitempty"`
	UpdatedAt         time.Time            `json:"updated_at,omitzero"`
}

// DiscoveredMachineView groups discovered external tools for one computer.
type DiscoveredMachineView struct {
	Machine string               `json:"machine"`
	Name    string               `json:"name,omitempty"`
	Online  bool                 `json:"online"`
	Tools   []DiscoveredToolView `json:"tools"`
}

// DiscoveredToolsResponse is the payload returned by GET and PUT /api/v1/execution/discovered.
type DiscoveredToolsResponse struct {
	OK       bool                    `json:"ok,omitempty"`
	Version  int                     `json:"version"`
	Tools    []DiscoveredToolView    `json:"tools"`
	Machines []DiscoveredMachineView `json:"machines"`
	Entries  []DiscoveredOptInEntry  `json:"entries"`
}
