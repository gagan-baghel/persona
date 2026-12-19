package extwire

// ComponentNotifyPath accepts authenticated peer component alerts.
const ComponentNotifyPath = "/api/v1/notify"

// ComponentID identifies a peer component. It is the stable identity its authenticated component token carries, and
// the manager.hello id must match it. Opaque: callers compare it and hand it back, never parse it.
type ComponentID string

// ComponentDeclaration is a peer component's manager.hello payload and its discovery entry.
type ComponentDeclaration struct {
	ID           ComponentID        `json:"id"`
	Prefixes     []string           `json:"prefixes"`
	WSEvents     []string           `json:"ws_events"`
	Capabilities []string           `json:"capabilities"`
	UIEntries    []ComponentUIEntry `json:"ui_entries"`
}

// ComponentUIEntryID identifies one UI destination a component declares in its discovery entry. It is scoped to that
// component, so it is a different type from ComponentID even though both are strings on the wire.
type ComponentUIEntryID string

// ComponentUIEntry describes a destination declared by a peer component.
type ComponentUIEntry struct {
	ID    ComponentUIEntryID `json:"id"`
	Title string             `json:"title"`
	Path  string             `json:"path"`
	Icon  string             `json:"icon"`
	Order int                `json:"order"`
}

// ComponentNotify is the notification that a peer component can send to the user's devices.
type ComponentNotify struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Route string `json:"route,omitempty"`
}

// ComponentNotifyResult reports whether the Hub selected any recipients or held the notification.
type ComponentNotifyResult struct {
	Sent   bool   `json:"sent"`
	Held   bool   `json:"held,omitempty"`
	Reason string `json:"reason,omitempty"`
}
