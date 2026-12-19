package devicewire

// PersonaSessionFilter is a tri-state Persona-only session filter preference (unset, on, or off),
// used both for a computer's own setting and for the legacy manager-wide default override of
// machines[].persona_started_sessions_only (internal/devices persona_session_filter.go).
type PersonaSessionFilter string

const (
	PersonaSessionFilterDefault PersonaSessionFilter = ""
	PersonaSessionFilterOn      PersonaSessionFilter = "on"
	PersonaSessionFilterOff     PersonaSessionFilter = "off"
)

func PersonaSessionFilterOf(on bool) PersonaSessionFilter {
	if on {
		return PersonaSessionFilterOn
	}
	return PersonaSessionFilterOff
}

// PersonaSessionFilterSource identifies where a computer's effective Persona-only session filter came from.
type PersonaSessionFilterSource string

const (
	// PersonaSessionFilterSourceMachine means the computer has its own saved choice.
	PersonaSessionFilterSourceMachine PersonaSessionFilterSource = "machine"
	// PersonaSessionFilterSourceDefault means the computer inherits the legacy manager-wide default or its config file default.
	PersonaSessionFilterSourceDefault PersonaSessionFilterSource = "default"
)

// PersonaFilterCounts is the node's accounting of one sessions.list inventory under the Persona-only filter.
// Total is the full inventory before filtering, Shown the rows the filter keeps, and Hidden the rows it hides.
// A node from before this field omits it; the hub then leaves the hidden count unknown rather than reporting zero.
type PersonaFilterCounts struct {
	On     bool `json:"on"`
	Total  int  `json:"total"`
	Shown  int  `json:"shown"`
	Hidden int  `json:"hidden"`
}

// Persona-only session filter routes:
//   - MachinePersonaSessionFilterGetRoute / MachinePersonaSessionFilterPutRoute: per-computer switch ({on, source}),
//     relayed by the hub to the computer's owning manager by {mid} (#26244).
//   - PersonaSessionFilterGetRoute / PersonaSessionFilterPutRoute: legacy manager-wide default ({on, configured}),
//     kept for older clients; updates the inherited default for computers without a per-computer setting and is
//     relayed to the manager the request names, else the default one (#18480).
//
// PUT on both routes takes {on} from a device with full credentials.
const (
	PersonaSessionFilterGetRoute        = "GET /api/v1/machines/persona-session-filter"
	PersonaSessionFilterPutRoute        = "PUT /api/v1/machines/persona-session-filter"
	MachinePersonaSessionFilterGetRoute = "GET /api/v1/machines/{mid}/persona-session-filter"
	MachinePersonaSessionFilterPutRoute = "PUT /api/v1/machines/{mid}/persona-session-filter"
)

func init() {
	Routes = append(Routes,
		PersonaSessionFilterGetRoute,
		PersonaSessionFilterPutRoute,
		MachinePersonaSessionFilterGetRoute,
		MachinePersonaSessionFilterPutRoute,
	)
}
