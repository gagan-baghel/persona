package nodegraphwire

import "time"

// NodeCheck asserts an expected Node existence and/or revision before a Commit applies.
type NodeCheck struct {
	ID               NodeID `json:"id"`
	MustExist        bool   `json:"must_exist,omitempty"`
	ExpectedRevision *int64 `json:"expected_revision,omitempty"`
}

// EdgeCheck asserts an expected Connection existence, revision, and/or Epoch before a Commit applies.
type EdgeCheck struct {
	ID               ConnectionID   `json:"id,omitempty"`
	Src              NodeID         `json:"src,omitempty"`
	Dst              NodeID         `json:"dst,omitempty"`
	Kind             ConnectionKind `json:"kind,omitempty"`
	MustExist        bool           `json:"must_exist,omitempty"`
	ExpectedRevision *int64         `json:"expected_revision,omitempty"`
	ExpectedEpoch    *Epoch         `json:"expected_epoch,omitempty"`
}

// CommitRequest describes an atomic state transition over Nodes, Connections, and outbox Signals.
type CommitRequest struct {
	ID          CommitID       `json:"id,omitempty"`
	CheckNodes  []NodeCheck    `json:"check_nodes,omitempty"`
	CheckEdges  []EdgeCheck    `json:"check_edges,omitempty"`
	PutNodes    []Node         `json:"put_nodes,omitempty"`
	PutEdges    []Connection   `json:"put_edges,omitempty"`
	BumpEpoch   []ConnectionID `json:"bump_epoch,omitempty"`
	RemoveEdges []ConnectionID `json:"remove_edges,omitempty"`
	Signals     []Signal       `json:"signals,omitempty"`
	Ack         *Claim         `json:"ack,omitempty"`
	Events      []Event        `json:"events,omitempty"`
}

// CommitReceipt reports the authoritative timestamp and resulting versions of a committed transition.
type CommitReceipt struct {
	ID          CommitID    `json:"id,omitempty"`
	CommittedAt time.Time   `json:"committed_at"`
	Nodes       []NodeCheck `json:"nodes,omitempty"`
	Edges       []EdgeCheck `json:"edges,omitempty"`
	Signals     []SignalID  `json:"signals,omitempty"`
}
