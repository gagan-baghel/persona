package dialogwire

// OSC7501Status is a terminal program's own report of its state (the Program Status Protocol, OSC 7501) as a terminal
// host relays it (herdr-core, Rex): when it says blocked, and on what kind of dialog, the node reads that Dialog off the
// screen (node/dialogstatus.go). It does not reach the clients: the Dialog does.
type OSC7501Status struct {
	App     string
	State   OSC7501State
	Kind    OSC7501Kind
	Message string
	// Authoritative means the host can attribute a usable state to the foreground agent.
	Authoritative bool
}

// OSC7501State is a state in the Program Status Protocol.
type OSC7501State string

const (
	OSC7501Unknown OSC7501State = ""
	OSC7501Idle    OSC7501State = "idle"
	OSC7501Working OSC7501State = "working"
	OSC7501Done    OSC7501State = "done"
	OSC7501Blocked OSC7501State = "blocked"
	OSC7501Error   OSC7501State = "error"
)

// OSC7501Kind is the reason a program reports that it is blocked.
type OSC7501Kind string

const (
	OSC7501KindUnknown OSC7501Kind = ""
	OSC7501Permission  OSC7501Kind = "permission"
	OSC7501Question    OSC7501Kind = "question"
	OSC7501Auth        OSC7501Kind = "auth"
)
