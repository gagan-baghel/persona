package nodegraphwire

import (
	"time"
)

// Named identifier and version primitives (contract-bare-id compliant).
type (
	SignalID string
	// SignalKind names what a Signal asks its receiver to do. The set is open: the queue delivers any well-formed
	// name to the workers that claim it. The kinds Persona's own components use are in vocab.go.
	SignalKind      string
	SignalState     string
	IdempotencyKey  string
	CorrelationID   string
	LeaseOwner      string
	CommitID        string
	ClaimGeneration int64
	Epoch           int64
)

// Valid reports whether k is a well-formed kind name.
func (k SignalKind) Valid() bool { return ValidName(string(k)) }

// The delivery states of a Signal. Unlike the kinds, this set is closed: it is the queue's own state machine, and the
// nodegraph_signals table holds the same six values as a CHECK.
const (
	SignalPending   SignalState = "pending"
	SignalLeased    SignalState = "leased"
	SignalDelivered SignalState = "delivered"
	SignalFenced    SignalState = "fenced"
	SignalDead      SignalState = "dead"
	SignalCancelled SignalState = "cancelled"
)

// SignalFailureCode classifies the last delivery failure recorded on a Signal.
type SignalFailureCode string

const (
	SignalFailureNone    SignalFailureCode = ""
	SignalFailureRetry   SignalFailureCode = "retry"
	SignalFailureDiscard SignalFailureCode = "discard"
	SignalFailureHandler SignalFailureCode = "handler"
)

// Valid reports whether c is a known failure code.
func (c SignalFailureCode) Valid() bool {
	switch c {
	case SignalFailureNone, SignalFailureRetry, SignalFailureDiscard, SignalFailureHandler:
		return true
	default:
		return false
	}
}

// SignalFailure records the last delivery failure on a Signal.
type SignalFailure struct {
	Code    SignalFailureCode `json:"code,omitzero"`
	Message string            `json:"message,omitzero"`
}

// GrantHop identifies one directed Connection and its expected Epoch along an Authority chain.
type GrantHop struct {
	Edge  ConnectionID `json:"edge"`
	Epoch Epoch        `json:"epoch,omitempty"`
}

// Authority records the ordered delegation chain and monotonic permission bounds backing a Signal or action.
type Authority struct {
	Principal NodeID     `json:"principal,omitempty"`
	Target    NodeID     `json:"target,omitempty"`
	Action    Action     `json:"action,omitempty"`
	Chain     []GrantHop `json:"chain,omitempty"`
	Perms     []Perm     `json:"perms,omitempty"`
	ExpiresAt time.Time  `json:"expires_at,omitzero"`
}

// Signal is the persistent, time-scheduled, idempotent delivery unit flowing along the Node & Connection graph: an
// open kind, the Node it is for, when it is due, and a payload that belongs to its sender.
type Signal struct {
	ID             SignalID        `json:"id"`
	Kind           SignalKind      `json:"kind"`
	Src            NodeID          `json:"src,omitempty"`
	Dst            NodeID          `json:"dst"`
	DeliverAt      time.Time       `json:"deliver_at"`
	IdempotencyKey IdempotencyKey  `json:"idempotency_key"`
	CorrelationID  CorrelationID   `json:"correlation_id,omitempty"`
	Authority      Authority       `json:"authority,omitempty"`
	Epoch          Epoch           `json:"epoch,omitempty"`
	LeaseEdge      ConnectionID    `json:"lease_edge,omitempty"`
	State          SignalState     `json:"state"`
	Payload        OpaqueJSON      `json:"payload,omitempty"`
	Attempts       int             `json:"attempts,omitempty"`
	MaxAttempts    int             `json:"max_attempts,omitempty"`
	Generation     ClaimGeneration `json:"generation,omitempty"`
	LeaseOwner     LeaseOwner      `json:"lease_owner,omitempty"`
	LeaseUntil     time.Time       `json:"lease_until,omitzero"`
	LastError      SignalFailure   `json:"last_error,omitzero"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	DeliveredAt    time.Time       `json:"delivered_at,omitzero"`
}

// Claim identifies a leased Signal delivery attempt with its fencing generation.
type Claim struct {
	SignalID   SignalID        `json:"signal_id"`
	Generation ClaimGeneration `json:"generation"`
}

// Delivery pairs a claimed Signal with its Claim token and lease deadline.
type Delivery struct {
	Signal     Signal    `json:"signal"`
	Claim      Claim     `json:"claim"`
	LeaseUntil time.Time `json:"lease_until"`
}

// SignalFilter selects signals matching non-zero fields.
type SignalFilter struct {
	Dst            *NodeID        `json:"dst,omitempty"`
	Kind           SignalKind     `json:"kind,omitempty"`
	State          SignalState    `json:"state,omitempty"`
	IdempotencyKey IdempotencyKey `json:"idempotency_key,omitempty"`
	DueBefore      time.Time      `json:"due_before,omitzero"`
	Limit          int            `json:"limit,omitempty"`
}
