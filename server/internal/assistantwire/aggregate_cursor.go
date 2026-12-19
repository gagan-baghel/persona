package assistantwire

// AggregateCursorPath is the optional cross-extension read endpoint. The extension manager registers it only when
// AggregateCursorFlag is enabled; adding this contract does not add a route by itself.
const (
	AggregateCursorPath           = "/api/v1/assistant/extensions/aggregate-cursor"
	AggregateCursorRoute          = "GET " + AggregateCursorPath
	AggregateCursorFlag           = "assistant.aggregate_cursor"
	AggregateCursorDefaultEnabled = false
	AggregateCursorMaxPageBytes   = 32 << 10
)

// AggregateCursorSourceID names one registered extension data source.
type AggregateCursorSourceID string

// AggregateCursorItemID names one item within its source.
type AggregateCursorItemID string

// AggregateCursorRevision is a source's opaque position after a change or batch.
type AggregateCursorRevision string

// AggregateCursorToken is the signed opaque cursor a client returns unchanged.
type AggregateCursorToken string

// AggregateCursorChangeKind is the mutation a source reported.
type AggregateCursorChangeKind string

const (
	AggregateCursorAdd    AggregateCursorChangeKind = "add"
	AggregateCursorUpdate AggregateCursorChangeKind = "update"
	AggregateCursorRemove AggregateCursorChangeKind = "remove"
)

// Valid reports whether k is a known aggregate change.
func (k AggregateCursorChangeKind) Valid() bool {
	return k == AggregateCursorAdd || k == AggregateCursorUpdate || k == AggregateCursorRemove
}

// AggregateCursorResetReason tells a client why it must replace its local projection before applying Changes.
type AggregateCursorResetReason string

const (
	AggregateCursorResetExpired   AggregateCursorResetReason = "expired"
	AggregateCursorResetRevision  AggregateCursorResetReason = "source_revision"
	AggregateCursorResetSourceSet AggregateCursorResetReason = "source_set"
)

// Valid reports whether r is a known reset reason.
func (r AggregateCursorResetReason) Valid() bool {
	return r == AggregateCursorResetExpired || r == AggregateCursorResetRevision || r == AggregateCursorResetSourceSet
}

// AggregateCursorReset marks a full fallback. Source is empty when the whole cursor expired or the registry changed.
type AggregateCursorReset struct {
	Reason AggregateCursorResetReason `json:"reason"`
	Source AggregateCursorSourceID    `json:"source,omitempty"`
}

// AggregateCursorChange is one public source change. Revision is the source position immediately after this change;
// Value is the source's public representation and is empty for a removal. Secrets and credentials are not part of this
// contract.
type AggregateCursorChange struct {
	Source   AggregateCursorSourceID   `json:"source"`
	ID       AggregateCursorItemID     `json:"id"`
	Kind     AggregateCursorChangeKind `json:"kind"`
	Revision AggregateCursorRevision   `json:"revision"`
	Value    string                    `json:"value,omitempty"`
}

// AggregateCursorSourceRequest asks one source for a bounded batch after AfterRevision. An empty AfterRevision asks
// for a full snapshot represented as add changes.
type AggregateCursorSourceRequest struct {
	AfterRevision AggregateCursorRevision `json:"after_revision,omitempty"`
	MaxChanges    int                     `json:"max_changes"`
}

// AggregateCursorSourceResponse is one source batch. Revision is the position after the complete response. More says
// the source has another batch. Invalidated asks the aggregator to discard its partial page and retry from a full
// snapshot; it is invalid together with changes or for an initially empty AfterRevision.
type AggregateCursorSourceResponse struct {
	Revision    AggregateCursorRevision `json:"revision"`
	Changes     []AggregateCursorChange `json:"changes"`
	More        bool                    `json:"more"`
	Invalidated bool                    `json:"invalidated,omitempty"`
}

// AggregateCursorPage is one bounded response. NextCursor is always present, including when More is false, so the next
// poll remains incremental. Reset, when present, applies before this page's changes.
type AggregateCursorPage struct {
	Changes    []AggregateCursorChange `json:"changes"`
	NextCursor AggregateCursorToken    `json:"next_cursor"`
	More       bool                    `json:"more"`
	Reset      *AggregateCursorReset   `json:"reset,omitempty"`
}

// AggregateCursorErrorCode is a stable, secret-free failure code.
type AggregateCursorErrorCode string

const (
	AggregateCursorErrorDisabled       AggregateCursorErrorCode = "aggregate_cursor_disabled"
	AggregateCursorErrorMethod         AggregateCursorErrorCode = "method_not_allowed"
	AggregateCursorErrorInvalid        AggregateCursorErrorCode = "invalid_cursor"
	AggregateCursorErrorSource         AggregateCursorErrorCode = "source_unavailable"
	AggregateCursorErrorCursorInternal AggregateCursorErrorCode = "cursor_unavailable"
)

// Valid reports whether c is a known aggregate cursor failure.
func (c AggregateCursorErrorCode) Valid() bool {
	switch c {
	case AggregateCursorErrorDisabled, AggregateCursorErrorMethod, AggregateCursorErrorInvalid,
		AggregateCursorErrorSource, AggregateCursorErrorCursorInternal:
		return true
	default:
		return false
	}
}

// AggregateCursorError carries no source error text, cursor bytes, key material or private source data.
type AggregateCursorError struct {
	Code    AggregateCursorErrorCode `json:"code"`
	Message string                   `json:"message"`
}

// AggregateCursorErrorResponse is the endpoint's typed failure envelope.
type AggregateCursorErrorResponse struct {
	Error AggregateCursorError `json:"error"`
}
