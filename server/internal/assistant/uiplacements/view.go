package uiplacements

import (
	"slices"

	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Project evaluates one scope. The recommendation supplies current availability. Accepted group, variant and host
// applicability come from the baseline and explicit overrides.
func Project(layout Layout, recommendation Recommendation, scope Scope) (out outcome.Of[Sheet, Fail]) {
	layout.known()
	recommendation.known()
	scopes := scope.layers()
	if len(scopes) == 0 {
		return out.Err(bad("scope"))
	}
	seen := make(map[Key]bool)
	var projected []Bucket
	for _, sheet := range []Sheet{layout.baseline, layout.overrides} {
		for _, layer := range sheet.sheet {
			where := layer.location
			if seen[where.key] || !slices.Contains(scopes, where.scope) {
				continue
			}
			seen[where.key] = true
			where.scope = scope
			bucket := layout.effective(where)
			active := combine(where, recommendation.baseline.layers(where))
			bucket.entries = slices.DeleteFunc(bucket.entries, func(entry Entry) bool {
				return !visibilityOf(entry.presentation.visibility).editable() ||
					entry.binding.IsNone() || active.entry(entry.key).binding.IsNone()
			})
			for i, entry := range bucket.entries {
				binding := bindingOf(entry.binding)
				activeHosts := bindingOf(active.entry(entry.key).binding).hosts
				binding.hosts = slices.DeleteFunc(slices.Clone(binding.hosts), func(host Label) bool {
					return !slices.Contains(activeHosts, host)
				})
				bucket.entries[i].binding = opt.Some(binding)
			}
			projected = append(projected, bucket)
		}
	}
	return out.Ok(Sheet{sheet: projected})
}

func (l Layout) effective(where Location) Bucket {
	layers := append(l.baseline.layers(where), l.overrides.layers(where)...)
	return combine(where, layers)
}

// Apply membership and leaves in layer order. Applying order after all membership is known lets a global override
// refer to an entry also used in a narrower scope.
func combine(where Location, layers []Bucket) Bucket {
	result := Bucket{location: where}
	indices := make(map[Key]int)
	for _, layer := range layers {
		for _, entry := range layer.entries {
			i, found := indices[entry.key]
			if !found {
				i = len(result.entries)
				indices[entry.key] = i
				result.entries = append(result.entries, Entry{key: entry.key})
			}
			if !entry.binding.IsNone() {
				result.entries[i].binding = entry.binding
			}
			result.entries[i].presentation = result.entries[i].presentation.overlay(entry.presentation)
		}
		if !layer.style.limit.IsNone() {
			result.style.limit = layer.style.limit
		}
		if !layer.style.variant.IsNone() {
			result.style.variant = layer.style.variant
		}
		result.style.indent = result.style.indent.overlay(layer.style.indent)
	}
	for _, layer := range layers {
		for _, id := range layer.order {
			if _, found := indices[id]; !found {
				indices[id] = len(result.entries)
				result.entries = append(result.entries, Entry{key: id})
			}
		}
	}
	for _, layer := range layers {
		permute(result.entries, layer.order)
	}
	return result
}

// Permute only occupied positions of IDs named in order. Unnamed and dormant entries retain their order.
func permute(entries []Entry, order []Key) {
	if len(order) == 0 {
		return
	}
	byID := make(map[Key]Entry, len(entries))
	for _, entry := range entries {
		byID[entry.key] = entry
	}
	ranked := make(map[Key]bool, len(order))
	var ordered []Entry
	for _, id := range order {
		if entry, ok := byID[id]; ok {
			ranked[id] = true
			ordered = append(ordered, entry)
		}
	}
	for i, entry := range entries {
		if ranked[entry.key] {
			entries[i] = ordered[0]
			ordered = ordered[1:]
		}
	}
}
