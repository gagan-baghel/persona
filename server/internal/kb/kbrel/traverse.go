package kbrel

import (
	"sort"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// Options bounds a traversal. Zero values use the published defaults: 40 root edges, 8 second-hop edges per node and
// 100 selected edges overall.
type Options = kbwire.RelationTraverseOptions

// TraverseOptions is the descriptive name for Options.
type TraverseOptions = Options

// Result is a bounded, already-filtered graph slice. First contains root-incident edges; Second contains newly
// discovered second-hop edges and never returns to root. Nodes includes root and the endpoints of selected edges.
// More counts unique visible, resolvable edges omitted by the fan-out or total limits.
type Result = kbwire.RelationTraverseResult

// Traverse resolves and hides edges before sorting, counting or applying limits. It treats every edge as incident to
// both endpoints for discovery; the presentation layer distinguishes outgoing and incoming root edges.
func Traverse(
	edges []kbwire.Relation,
	root string,
	depth int,
	visible func(kbwire.Relation) bool,
	resolve func(ref string) (canon string, ok bool),
	opts ...Options,
) Result {
	if visible == nil {
		return Result{}
	}
	if resolve == nil {
		resolve = func(ref string) (string, bool) { return ref, ValidRef(ref) }
	}
	root, ok := resolve(root)
	if !ok || !ValidRef(root) {
		return Result{}
	}
	o := Options{FirstHop: DefaultFirstHop, PerNode: DefaultPerNode, Total: DefaultGraphEdges}
	if len(opts) > 0 {
		if opts[0].FirstHop > 0 {
			o.FirstHop = opts[0].FirstHop
		}
		if opts[0].PerNode > 0 {
			o.PerNode = opts[0].PerNode
		}
		if opts[0].Total > 0 {
			o.Total = opts[0].Total
		}
	}
	byKey := map[kbwire.RelationKey]kbwire.Relation{}
	for _, edge := range edges {
		if !visible(edge) {
			continue
		}
		from, ok := resolve(edge.From)
		if !ok || !ValidRef(from) {
			continue
		}
		to, ok := resolve(edge.To)
		if !ok || !ValidRef(to) || from == to {
			continue
		}
		edge.From, edge.To = from, to
		if edge.Kind == kbwire.RelationOverlapsWith && edge.From > edge.To {
			edge.From, edge.To = edge.To, edge.From
		}
		key := edge.Key()
		if old, exists := byKey[key]; !exists || Less(edge, old) {
			byKey[key] = edge
		}
	}
	ordered := make([]kbwire.Relation, 0, len(byKey))
	for _, edge := range byKey {
		ordered = append(ordered, edge)
	}
	sort.Slice(ordered, func(i, j int) bool { return Less(ordered[i], ordered[j]) })
	adjacency := map[string][]kbwire.Relation{}
	for _, edge := range ordered {
		adjacency[edge.From] = append(adjacency[edge.From], edge)
		adjacency[edge.To] = append(adjacency[edge.To], edge)
	}
	result := Result{Root: root}
	selected := map[kbwire.RelationKey]bool{}
	add := func(edge kbwire.Relation, second bool) bool {
		if len(result.Edges) >= o.Total || selected[edge.Key()] {
			return false
		}
		selected[edge.Key()] = true
		result.Edges = append(result.Edges, edge)
		if second {
			result.Second = append(result.Second, edge)
		} else {
			result.First = append(result.First, edge)
		}
		return true
	}
	direct := adjacency[root]
	for _, edge := range direct {
		if len(result.First) >= o.FirstHop {
			result.More++
			continue
		}
		if !add(edge, false) {
			if !selected[edge.Key()] {
				result.More++
			}
		}
	}
	if depth != 2 {
		finishNodes(&result)
		return result
	}
	frontierSet := map[string]bool{}
	for _, edge := range result.First {
		other := otherEndpoint(edge, root)
		if other != root {
			frontierSet[other] = true
		}
	}
	frontier := make([]string, 0, len(frontierSet))
	for ref := range frontierSet {
		frontier = append(frontier, ref)
	}
	sort.Strings(frontier)
	consideredSecond := map[kbwire.RelationKey]bool{}
	for _, node := range frontier {
		atNode := 0
		for _, edge := range adjacency[node] {
			if otherEndpoint(edge, node) == root {
				continue
			}
			key := edge.Key()
			if selected[key] || consideredSecond[key] {
				continue
			}
			consideredSecond[key] = true
			if atNode >= o.PerNode || !add(edge, true) {
				result.More++
				continue
			}
			atNode++
		}
	}
	finishNodes(&result)
	return result
}

func otherEndpoint(edge kbwire.Relation, ref string) string {
	if edge.From == ref {
		return edge.To
	}
	return edge.From
}

func finishNodes(r *Result) {
	root := r.Root
	set := map[string]bool{root: true}
	for _, edge := range r.Edges {
		set[edge.From] = true
		set[edge.To] = true
	}
	r.Nodes = make([]string, 0, len(set))
	for ref := range set {
		r.Nodes = append(r.Nodes, ref)
	}
	sort.Strings(r.Nodes)
	r.Truncated = r.More > 0
}
