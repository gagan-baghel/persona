package kbrel

import (
	"context"
	"sort"
	"strings"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// Caller is the relation caller policy carried by a context.
type Caller = kbwire.RelationCaller

type callerContextKey struct{}

// WithCaller attaches the turn's relation visibility and write policy.
func WithCaller(ctx context.Context, caller Caller) context.Context {
	return context.WithValue(ctx, callerContextKey{}, caller)
}

// CallerFromContext returns the attached caller, or nil for an unrelated context.
func CallerFromContext(ctx context.Context) *Caller {
	if ctx == nil {
		return nil
	}
	c, ok := ctx.Value(callerContextKey{}).(Caller)
	if !ok {
		if p, ok := ctx.Value(callerContextKey{}).(*Caller); ok {
			return p
		}
		return nil
	}
	return &c
}

func asCaller(v any) *Caller {
	switch c := v.(type) {
	case nil:
		return nil
	case Caller:
		return &c
	case *Caller:
		return c
	default:
		return nil
	}
}

// Visible is the single relation visibility predicate. Without a caller only shared edges are visible. A known caller
// sees its own space; every other space requires the explicit non-denying callback, and absence of any required
// information fails closed.
func Visible(caller any) func(kbwire.Relation) bool {
	c := asCaller(caller)
	return func(edge kbwire.Relation) bool {
		if edge.Space == "" || c != nil && edge.Space == c.Space {
			return true
		}
		if c == nil || !c.Known || c.SpaceDenyMainRead == nil {
			return false
		}
		return !c.SpaceDenyMainRead(edge.Space)
	}
}

// CanWrite reports whether relation arguments may be written for caller. Guest handling belongs to tool admission;
// this predicate deliberately enforces presence, known space and the unconditional NoKBWrite rule.
func CanWrite(caller any) bool {
	c := asCaller(caller)
	return c != nil && c.Known && !c.NoKBWrite
}

// KeyPeople ranks project or topic members for kb_get: owners, decision makers, then one-hop managers of those
// direct people. At most limit distinct person ids are returned. Only visible edges participate.
func KeyPeople(edges []kbwire.Relation, target string, caller any, limit int) []string {
	if limit <= 0 {
		return nil
	}
	visible := Visible(caller)
	owners, deciders, reports := map[string]bool{}, map[string]bool{}, map[string]bool{}
	direct := map[string]bool{}
	for _, edge := range edges {
		if !visible(edge) || edge.To != target {
			continue
		}
		person, _, ok := SplitRef(edge.From)
		if !ok || person != "people" {
			continue
		}
		id := strings.TrimPrefix(edge.From, "people/")
		switch edge.Kind {
		case kbwire.RelationOwns:
			owners[id] = true
			direct[id] = true
		case kbwire.RelationDecidesFor:
			deciders[id] = true
			direct[id] = true
		}
	}
	if len(direct) > 0 {
		for _, edge := range edges {
			if !visible(edge) || edge.Kind != kbwire.RelationReportsTo {
				continue
			}
			if _, _, ok := SplitRef(edge.From); !ok || !direct[strings.TrimPrefix(edge.From, "people/")] {
				continue
			}
			if strings.HasPrefix(edge.To, "people/") && edge.To != edge.From {
				reports[strings.TrimPrefix(edge.To, "people/")] = true
			}
		}
	}
	out := make([]string, 0, min(limit, len(owners)+len(deciders)+len(reports)))
	seen := map[string]bool{}
	add := func(set map[string]bool) bool {
		ids := sortedSet(set)
		for _, id := range ids {
			if len(out) >= limit {
				return true
			}
			if !seen[id] {
				out = append(out, id)
				seen[id] = true
			}
		}
		return len(out) >= limit
	}
	if add(owners) {
		return out
	}
	if add(deciders) {
		return out
	}
	add(reports)
	return out
}

func sortedSet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
