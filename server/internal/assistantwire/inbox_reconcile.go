package assistantwire

// InboxReconcileAction is the operation requested through inbox_reconcile.
type InboxReconcileAction string

const (
	InboxReconcileDone InboxReconcileAction = "done"
	InboxReconcileUndo InboxReconcileAction = "undo"
)

// Valid reports whether a is a supported InboxReconcileAction wire value.
func (a InboxReconcileAction) Valid() bool {
	return a == InboxReconcileDone || a == InboxReconcileUndo
}

// InboxReconcileID identifies a reconciliation chain entry for exact undo verification.
type InboxReconcileID string

// InboxReconcileRequest is the input payload for the controlled inbox_reconcile tool.
type InboxReconcileRequest struct {
	Action      InboxReconcileAction `json:"action,omitempty"`
	ItemID      ExternalInboxItemID  `json:"item_id"`
	Version     string               `json:"version,omitempty"`
	Reason      string               `json:"reason,omitempty"`
	EvidenceURL string               `json:"evidence_url,omitempty"`
	EvidenceRef string               `json:"evidence_ref,omitempty"`
	ResolvedAt  string               `json:"resolved_at,omitempty"`
	ReconcileID InboxReconcileID     `json:"reconcile_id,omitempty"`
}

// InboxReconcileUndoHandle carries the exact parameters needed to reverse a reconciliation.
type InboxReconcileUndoHandle struct {
	Action      InboxReconcileAction `json:"action"`
	ItemID      ExternalInboxItemID  `json:"item_id"`
	ReconcileID InboxReconcileID     `json:"reconcile_id"`
}

// InboxReconcileResult is the structured JSON result returned by inbox_reconcile.
type InboxReconcileResult struct {
	Action      InboxReconcileAction      `json:"action"`
	ItemID      ExternalInboxItemID       `json:"item_id"`
	Changed     bool                      `json:"changed"`
	Done        bool                      `json:"done"`
	DoneBy      string                    `json:"done_by,omitempty"`
	Version     string                    `json:"version,omitempty"`
	ReconcileID InboxReconcileID          `json:"reconcile_id,omitempty"`
	Reason      string                    `json:"reason,omitempty"`
	Evidence    string                    `json:"evidence,omitempty"`
	Undo        *InboxReconcileUndoHandle `json:"undo,omitempty"`
}
