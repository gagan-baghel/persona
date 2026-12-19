package assistantwire

import "time"

// The status layers (docs/assistant/manager-handover.md §11, "Status layers schema"): the hub's own update state, each
// manager's switch object and each computer's deploy state, merged into one status by internal/updatelayers. The hub
// sends RedactedUpdateLayers in GET /api/v1/hub/update and its WebSocket event, RedactedSwitchStatus in the managers'
// roster, one UpdateLayer (with titles and refs) from the authorized GET /api/v1/hub/update/layers/{id}, and keeps
// UpdateLayerSummary in the update history. A from, to or target version is a SwitchVersion, a blocker a SwitchBlock.

// UpdateLayerID is an item's id: "hub" for the hub's own layer, a manager's id or a computer's machine id.
type UpdateLayerID string

// UpdateLayerError says why an item has no usable state. Message is for the authorized detail; the wire keeps the code.
type UpdateLayerError struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

// UpdateLayer is one layer's entry: the hub, one manager or one node. A zero Deadline is none, and is left out.
type UpdateLayer struct {
	Layer    string            `json:"layer"`
	ID       UpdateLayerID     `json:"id"`
	Name     string            `json:"name,omitempty"`
	State    SwitchState       `json:"state"`
	From     SwitchVersion     `json:"from"`
	To       SwitchVersion     `json:"to"`
	Since    time.Time         `json:"since"`
	Deadline time.Time         `json:"deadline,omitzero"`
	Degraded []string          `json:"degraded,omitempty"`
	Blockers []SwitchBlock     `json:"blockers,omitempty"`
	Error    *UpdateLayerError `json:"error,omitempty"`
}

// UpdateLayers is the merged status: what the hub reports for the whole fleet at one revision, titles and refs
// included. Only RedactedUpdateLayers leaves the hub whole.
type UpdateLayers struct {
	Epoch       string        `json:"epoch"`
	Revision    int           `json:"revision"`
	GeneratedAt time.Time     `json:"generated_at"`
	Target      SwitchVersion `json:"target"`
	Overall     SwitchState   `json:"overall"`
	Items       []UpdateLayer `json:"items"`
}

// RedactedSwitchBlock is a blocker with its code and count only.
type RedactedSwitchBlock struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

// RedactedUpdateLayerError is an error with its code only.
type RedactedUpdateLayerError struct {
	Code string `json:"code"`
}

// RedactedUpdateLayer is UpdateLayer without titles, refs or messages: the form the WebSocket event and the list carry.
type RedactedUpdateLayer struct {
	Layer    string                    `json:"layer"`
	ID       UpdateLayerID             `json:"id"`
	Name     string                    `json:"name,omitempty"`
	State    SwitchState               `json:"state"`
	From     SwitchVersion             `json:"from"`
	To       SwitchVersion             `json:"to"`
	Since    time.Time                 `json:"since"`
	Deadline time.Time                 `json:"deadline,omitzero"`
	Degraded []string                  `json:"degraded,omitempty"`
	Blockers []RedactedSwitchBlock     `json:"blockers,omitempty"`
	Error    *RedactedUpdateLayerError `json:"error,omitempty"`
}

// RedactedUpdateLayers is UpdateLayers in the redacted projection. It has no field a title or ref could travel in.
type RedactedUpdateLayers struct {
	Epoch       string                `json:"epoch"`
	Revision    int                   `json:"revision"`
	GeneratedAt time.Time             `json:"generated_at"`
	Target      SwitchVersion         `json:"target"`
	Overall     SwitchState           `json:"overall"`
	Items       []RedactedUpdateLayer `json:"items"`
}

// RedactedSwitchStatus is a manager's switch object with codes and counts only, as the roster carries it.
type RedactedSwitchStatus struct {
	State    SwitchState           `json:"state"`
	Since    time.Time             `json:"since"`
	Deadline time.Time             `json:"deadline,omitzero"`
	Target   SwitchVersion         `json:"target"`
	Degraded []string              `json:"degraded,omitempty"`
	Blockers []RedactedSwitchBlock `json:"blockers,omitempty"`
}

// UpdateLayerSummary is one layer's result as a history record keeps it: its state and degradations, nothing more.
type UpdateLayerSummary struct {
	Layer    string        `json:"layer"`
	ID       UpdateLayerID `json:"id"`
	State    SwitchState   `json:"state"`
	Degraded []string      `json:"degraded,omitempty"`
}
