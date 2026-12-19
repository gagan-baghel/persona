// Package nodegraphwire defines the pure wire and contract types for Persona's L0 Node & Connection graph.
//
// The graph has three primitives and gives none of them a business meaning: a Node is a vertex, a Connection is a
// directed edge between two Nodes that carries permissions, and a Signal is a scheduled delivery to a Node.
//
// What a Node, Connection or Signal is (its kind), where a Node stands (its state), who made a Connection (its source)
// and what a Connection grants (its permissions) are open vocabularies: the graph stores, filters and delivers any
// well-formed name (ValidName) and keeps no list of the names it knows, so a component adds a kind by naming it, with
// no change here and no migration. vocab.go holds the names Persona's own components write today; it is a
// convenience, not the set.
//
// Only what the graph itself runs is closed: a Signal's delivery state (SignalState) and the four events the graph
// emits about its own writes.
//
//persona:layer contract
package nodegraphwire
