package assistantwire

const (
	ModulesPath     = "/api/v1/assistant/modules"
	RouteGetModules = "GET " + ModulesPath
	RoutePutModules = "PUT " + ModulesPath
)

func init() { Routes = append(Routes, RouteGetModules, RoutePutModules) }

// ModuleSwitchState is the requested state of one built-in module.
type ModuleSwitchState string

const (
	ModuleSwitchStateEnabled  ModuleSwitchState = "enabled"
	ModuleSwitchStateDisabled ModuleSwitchState = "disabled"
)

// Valid reports whether s names a supported switch state.
func (s ModuleSwitchState) Valid() bool {
	return s == ModuleSwitchStateEnabled || s == ModuleSwitchStateDisabled
}

// ModuleSwitchUpdate sets one module's saved switch. State is required.
type ModuleSwitchUpdate struct {
	Module string            `json:"module"`
	State  ModuleSwitchState `json:"state"`
}

// ModuleSwitchView is the saved switch and the built-in modules in the running manager.
type ModuleSwitchView struct {
	Enabled         []string `json:"enabled"`
	Disabled        []string `json:"disabled"`
	OptIn           []string `json:"opt_in"`
	Loaded          []string `json:"loaded"`
	RestartRequired bool     `json:"restart_required"`
	HotReload       []string `json:"hot_reload,omitempty"` // compiled modules that can apply their saved choice live
	// Unavailable lists installations with no trustworthy switch value. They
	// are absent from the choice, runtime and live switch lists above.
	Unavailable map[CapabilityModuleID]CapabilityReasonCode `json:"unavailable,omitempty"`
}
