package inboxview

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

// EntityIndex narrows terminal reconciliation to possible siblings and waits in
// one locked batch. It retains IDs only in its buckets. Callers re-read the
// current rows and apply PlanEntityStateReconciliation before any mutation.
type EntityIndex[T any] struct {
	rows         map[string]T
	refs         func(T) ([]assistantwire.ExternalRef, *assistantwire.InboxFollow)
	concrete     map[assistantwire.ExternalRef][]string
	shorthand    map[string][]string
	unclassified []string
}

// NewEntityIndex defers the scan until the first terminal event. The index
// must be discarded before unlocking or replacing the collection.
func NewEntityIndex[T any](rows map[string]T, refs func(T) ([]assistantwire.ExternalRef, *assistantwire.InboxFollow)) *EntityIndex[T] {
	return &EntityIndex[T]{rows: rows, refs: refs}
}

// Note includes a new or moved row in subsequent lookups. A stale bucket can
// only over-select. Closed and still-unadmitted rows cannot become candidates.
func (x *EntityIndex[T]) Note(id string) {
	if x == nil || x.concrete == nil {
		return
	}
	if row, ok := x.rows[id]; ok {
		x.file(id, row)
	}
}

func (x *EntityIndex[T]) file(id string, row T) {
	path, follow := x.refs(row)
	if len(path) > 0 {
		x.addConcrete(id, path[0])
	}
	if follow == nil || follow.TargetKind != assistantwire.FollowTargetExternalEntity {
		return
	}
	raw := strings.TrimSpace(string(follow.ExternalRef))
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		// URL interpretation depends on the target provider, not the row's own source.
		thing := connector.InboxThing{URL: raw}
		gh := x.addConcrete(id, GitHubRef(thing))
		gl := x.addConcrete(id, GitLabRef(thing))
		if !gh && !gl {
			x.unclassified = append(x.unclassified, id)
		}
		return
	}
	_, rest, ok := strings.Cut(raw, ":")
	rest = strings.TrimSpace(rest)
	if !ok || rest == "" {
		x.unclassified = append(x.unclassified, id)
		return
	}
	// Only the target tells us whether the first segment is a kind prefix
	// or part of the repository path. The matcher checks the provider and host.
	x.addShort(id, rest)
	if _, tail, ok := strings.Cut(rest, "/"); ok {
		x.addShort(id, tail)
	}
}

func (x *EntityIndex[T]) addShort(id, rest string) {
	if x.shorthand == nil {
		x.shorthand = make(map[string][]string)
	}
	key := strings.ToLower(rest)
	x.shorthand[key] = append(x.shorthand[key], id)
}

func (x *EntityIndex[T]) addConcrete(id string, ref assistantwire.ExternalRef) bool {
	norm := normalizeEntityRef(ref)
	if norm.Provider == "" || norm.Item.ID == "" {
		return false
	}
	key := entityIndexKey(norm)
	x.concrete[key] = append(x.concrete[key], id)
	return true
}

// Candidates unions the buckets by ID. A row waiting on its own entity must
// only be woken once, even when it was also updated earlier in this batch.
func (x *EntityIndex[T]) Candidates(target assistantwire.ExternalRef) map[string]T {
	if x.concrete == nil {
		x.concrete = make(map[assistantwire.ExternalRef][]string)
		for id, row := range x.rows {
			x.file(id, row)
		}
	}
	var found map[string]T
	include := func(ids []string) {
		for _, id := range ids {
			if row, ok := x.rows[id]; ok {
				if found == nil {
					found = make(map[string]T)
				}
				found[id] = row
			}
		}
	}
	norm := normalizeEntityRef(target)
	include(x.concrete[entityIndexKey(norm)])
	if len(x.shorthand) != 0 {
		for _, key := range entityShorthands(norm) {
			include(x.shorthand[key])
		}
	}
	include(x.unclassified)
	return found
}

// Mirror sameConcreteEntity. CanonicalEntityKey is a persisted event key and
// uses ToLower, which misses EqualFold cycles such as s/S/ſ.
func entityIndexKey(ref assistantwire.ExternalRef) assistantwire.ExternalRef {
	ref.Item.Kind = canonicalEntityItemKind(ref.Provider, ref.Item.Kind)
	ref.Channel = assistantwire.ExternalChannelID(strings.Map(entityFold, string(ref.Channel)))
	ref.Container.ID = assistantwire.ExternalRefID(strings.Map(entityFold, string(ref.Container.ID)))
	ref.Item.ID = assistantwire.ExternalRefID(strings.Map(entityFold, string(ref.Item.ID)))
	return ref
}

func entityFold(r rune) rune {
	if r < utf8.RuneSelf {
		if r >= 'a' && r <= 'z' {
			return r - ('a' - 'A')
		}
		return r
	}
	// SimpleFold walks each equivalence class in increasing order, wrapping at the end.
	for {
		next := unicode.SimpleFold(r)
		if next <= r {
			return next
		}
		r = next
	}
}
