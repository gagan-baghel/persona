package kbwire

import "time"

// Knowledge-graph relation kinds. A kind is directional unless its contract says that the same-kind overlap is
// symmetric; symmetric edges are stored with the lower reference first.
const (
	RelationOwns         = "owns"
	RelationReportsTo    = "reports_to"
	RelationDependsOn    = "depends_on"
	RelationConsumesFrom = "consumes_from"
	RelationOverlapsWith = "overlaps_with"
	RelationDecidesFor   = "decides_for"
)

// Relation origins. Human statements outrank agent statements and are never automatically evicted.
const (
	RelationOriginHuman = "human"
	RelationOriginAgent = "agent"
)

// Relation is one bounded knowledge-graph edge. From and To are entity references such as projects/atlas. Space is
// the conversation space that owns the statement; empty means the shared main knowledge base. Source optionally
// names the connector or archive source that supplied it.
type Relation struct {
	From   string    `json:"from"`
	Kind   string    `json:"kind"`
	To     string    `json:"to"`
	Weight int       `json:"weight,omitempty"`
	Basis  string    `json:"basis,omitempty"`
	Source string    `json:"source,omitempty"`
	Origin string    `json:"origin"`
	Space  string    `json:"space,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

// RelationKey identifies an edge independently of its provenance and weight.
type RelationKey struct {
	From string
	Kind string
	To   string
}

// Key returns the edge's identity.
func (r Relation) Key() RelationKey { return RelationKey{From: r.From, Kind: r.Kind, To: r.To} }

// RelationCaller carries relation visibility and write policy for the current assistant turn. SpaceDenyMainRead is a
// policy callback rather than serialized wire data.
type RelationCaller struct {
	Space             string
	Known             bool
	Guest             bool
	NoKBWrite         bool
	SpaceDenyMainRead func(space string) bool
}

// RelationTraverseOptions bounds a relation traversal.
type RelationTraverseOptions struct {
	FirstHop int
	PerNode  int
	Total    int
}

// RelationTraverseResult is a bounded, visibility-filtered graph slice.
type RelationTraverseResult struct {
	Root      string
	First     []Relation
	Second    []Relation
	Edges     []Relation
	Nodes     []string
	More      int
	Truncated bool
}
