package nodegraphwire

import (
	"bytes"
	"fmt"
	"strings"
	"time"
)

// OpaqueJSON carries an open-schema JSON value verbatim across the L0 kernel boundary.
type OpaqueJSON []byte

// MarshalJSON writes the stored JSON verbatim; an empty value marshals as null.
func (j OpaqueJSON) MarshalJSON() ([]byte, error) {
	if len(j) == 0 {
		return []byte("null"), nil
	}
	return j, nil
}

// UnmarshalJSON keeps a JSON value verbatim; null clears it to nil.
func (j *OpaqueJSON) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*j = nil
		return nil
	}
	*j = append((*j)[:0], b...)
	return nil
}

// maxNameLen bounds a name in one of the graph's open vocabularies.
const maxNameLen = 64

// ValidName reports whether s is a well-formed name in one of the graph's open vocabularies (a node, connection or
// signal kind, a node state, an edge source, a permission): 1–64 bytes of a–z, 0–9, '_', '.' or '-', starting with a
// letter. It says nothing about whether any build knows the name: there is no allow-list.
//
// The grammar gives every name one spelling and keeps out ':' and '|', which the canonical NodeID
// ("<kind>:<scope>:<entity>") and the default ConnectionID ("<src>|<kind>|<dst>") use as separators. The nodes,
// connections and nodegraph_signals tables hold the same grammar as a CHECK.
func ValidName(s string) bool {
	if len(s) == 0 || len(s) > maxNameLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case i > 0 && (c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// NodeKind names what a graph Node is. The set is open: any well-formed name is a kind, and the graph gives none of
// them a meaning. The kinds Persona's own components use are in vocab.go.
type NodeKind string

// Valid reports whether k is a well-formed kind name.
func (k NodeKind) Valid() bool { return ValidName(string(k)) }

// ScopeID identifies a node's scope (e.g. a canonical machine ID for a session node).
type ScopeID string

// EntityID identifies an entity within its kind and scope.
type EntityID string

// ConnectionID uniquely identifies a directed Connection edge in the graph.
type ConnectionID string

// EventID uniquely identifies an emitted graph Event.
type EventID string

// NodeID is the canonical, comparable identifier of any Node in the graph.
type NodeID struct {
	Kind   NodeKind `json:"kind"`
	Scope  ScopeID  `json:"scope,omitempty"`
	Entity EntityID `json:"entity"`
}

// NewNodeID constructs a NodeID from its kind, scope, and entity identifier. It is how a component names a node of a
// kind of its own.
func NewNodeID(kind NodeKind, scope ScopeID, entity EntityID) NodeID {
	return NodeID{Kind: kind, Scope: scope, Entity: entity}
}

// IsZero reports whether the NodeID has no kind or entity.
func (id NodeID) IsZero() bool {
	return id.Kind == "" && id.Scope == "" && id.Entity == ""
}

// String formats id as "<kind>:<scope>:<entity>".
func (id NodeID) String() string {
	return string(id.Kind) + ":" + string(id.Scope) + ":" + string(id.Entity)
}

// ParseNodeID parses a canonical "<kind>:<scope>:<entity>" NodeID string. The kind is any well-formed name.
func ParseNodeID(raw string) (NodeID, error) {
	kindStr, rest, ok := strings.Cut(raw, ":")
	if !ok || !ValidName(kindStr) {
		return NodeID{}, fmt.Errorf("invalid node id %q", raw)
	}
	scopeStr, entityStr, ok := strings.Cut(rest, ":")
	if !ok || entityStr == "" {
		return NodeID{}, fmt.Errorf("invalid node id %q", raw)
	}
	return NodeID{
		Kind:   NodeKind(kindStr),
		Scope:  ScopeID(scopeStr),
		Entity: EntityID(entityStr),
	}, nil
}

// NodeState names where a graph Node stands in its owner's lifecycle. The set is open: the graph stores it, tells
// subscribers when it changes and never reads it. The states Persona's own components use are in vocab.go.
type NodeState string

// Valid reports whether s is a well-formed state name.
func (s NodeState) Valid() bool { return ValidName(string(s)) }

// ConnectionKind names what a directed Connection between two Nodes is. The set is open: any well-formed name is a
// kind. The kinds Persona's own components use are in vocab.go.
type ConnectionKind string

// Valid reports whether k is a well-formed kind name.
func (k ConnectionKind) Valid() bool { return ValidName(string(k)) }

// Perm names a permission carried on a Connection edge. The set is open: a Connection carries any well-formed name,
// and an Authority chain is bounded by the names its edges carry. Verify grants an Action only through the
// permissions below.
type Perm string

// Valid reports whether p is a well-formed permission name.
func (p Perm) Valid() bool { return ValidName(string(p)) }

const (
	PermRead     Perm = "read"
	PermWrite    Perm = "write"
	PermMessage  Perm = "message"
	PermManage   Perm = "manage"
	PermOutbound Perm = "outbound"
)

// EdgeSource names what authority created or locked a Connection edge. The set is open: any well-formed name is a
// source. The sources Persona's own components use are in vocab.go.
type EdgeSource string

// Valid reports whether s is a well-formed source name.
func (s EdgeSource) Valid() bool { return ValidName(string(s)) }

// Action names a graph authorization action evaluated by Port.Can. A PolicyHook may declare any action; Verify knows
// the ones below.
type Action string

const (
	ActionRead           Action = "read"
	ActionMessage        Action = "message"
	ActionSpawn          Action = "spawn"
	ActionReport         Action = "report"
	ActionWorkspaceWrite Action = "workspace_write"
	ActionOutboundWrite  Action = "outbound_write"
	ActionManage         Action = "manage"
)

// EventKind names an Event. The set is open: components emit kinds of their own through Writer.Emit (Persona's are in
// vocab.go). The graph itself emits only the four below, about its own writes.
type EventKind string

const (
	NodeUpserted      EventKind = "node_upserted"
	NodeStateChanged  EventKind = "node_state_changed"
	ConnectionPut     EventKind = "connection_put"
	ConnectionRemoved EventKind = "connection_removed"
)

// Node is a vertex in the L0 graph: an identity, an open kind and state, labels the graph can filter by, and a
// payload (Meta) that belongs to the node's owner and that the graph stores without reading.
//
// ID.Kind is part of the node's identity and never changes. Kind is how the node is classified and filtered; a writer
// that leaves it empty gets ID.Kind.
type Node struct {
	ID        NodeID            `json:"id"`
	Kind      NodeKind          `json:"kind"`
	State     NodeState         `json:"state"`
	Labels    map[string]string `json:"labels,omitempty"`
	Meta      OpaqueJSON        `json:"meta,omitempty"`
	Revision  int64             `json:"revision,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// Connection is a directed edge in the L0 graph from Src to Dst: an open kind, the permissions it grants, and a
// payload (Meta) that belongs to the edge's owner. There is at most one Connection of a kind between two Nodes.
type Connection struct {
	ID        ConnectionID   `json:"id"`
	Src       NodeID         `json:"src"`
	Dst       NodeID         `json:"dst"`
	Kind      ConnectionKind `json:"kind"`
	Perms     []Perm         `json:"perms,omitempty"`
	Source    EdgeSource     `json:"source"`
	Locked    bool           `json:"locked,omitempty"`
	Meta      OpaqueJSON     `json:"meta,omitempty"`
	Revision  int64          `json:"revision"`
	Epoch     int64          `json:"epoch,omitempty"`
	ExpiresAt time.Time      `json:"expires_at,omitzero"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// Decision is the result of a graph Can(src, dst, action) or Verify(authority) evaluation.
type Decision struct {
	Allowed   bool       `json:"allowed"`
	Reason    string     `json:"reason,omitempty"`
	Blocker   *NodeID    `json:"blocker,omitempty"`
	Code      string     `json:"code,omitempty"`
	Authority *Authority `json:"authority,omitempty"`
}

// Event is an immutable graph mutation or domain notification emitted by Writer.Emit or mutations.
type Event struct {
	ID        EventID     `json:"id"`
	Kind      EventKind   `json:"kind"`
	Seq       int64       `json:"seq"`
	Timestamp time.Time   `json:"timestamp"`
	NodeID    NodeID      `json:"node_id,omitempty"`
	Conn      *Connection `json:"conn,omitempty"`
	Payload   OpaqueJSON  `json:"payload,omitempty"`
}

// NodeFilter selects nodes matching non-zero fields.
type NodeFilter struct {
	Kind   NodeKind          `json:"kind,omitempty"`
	Scope  ScopeID           `json:"scope,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
}

// ConnFilter selects connections matching non-zero fields.
type ConnFilter struct {
	Src            *NodeID        `json:"src,omitempty"`
	Dst            *NodeID        `json:"dst,omitempty"`
	Kind           ConnectionKind `json:"kind,omitempty"`
	IncludeExpired bool           `json:"include_expired,omitempty"`
	MinEpoch       int64          `json:"min_epoch,omitempty"`
}

// NodeDecoration is a typed component-contributed annotation attached to a Node via NodeDecorator.
type NodeDecoration struct {
	Key     string     `json:"key"`
	Payload OpaqueJSON `json:"payload,omitempty"`
}
