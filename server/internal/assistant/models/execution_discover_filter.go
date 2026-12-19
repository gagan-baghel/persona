package models

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// Discovery keeps what a person can use of what an upstream lists, and fills what it left unsaid
// (docs/assistant/execution-spec.md "Model discovery"):
//
//   - A gateway often lists one id per channel it resells ("vendor/model", "model-region"), far more than anyone
//     picks from. Include / Exclude name patterns keep the list to the ones wanted; the patterns are matched against
//     the whole id, vendor prefix included.
//   - An upstream that lists hundreds of ids exceeds the channel's limit. Discovery keeps what fits instead of
//     failing, keeping the ones the owner added by hand and the ones still listed, and reports what it left out.
//   - Few gateways say which thinking levels a model takes. One that says nothing takes the built-in catalog's
//     levels (catalogEfforts, for every family), and one the catalog does not know
//     takes the channel's own defaults (ModelDiscover.Efforts).
//
// The levels filled in become part of the upstream snapshot, so what the owner ticks or clears by hand afterwards
// stays theirs (mergeOwnedDiscovery reads ownership against that snapshot).

// discoveryFilter is the model filter a channel configures (ModelDiscover.Include / Exclude): include keeps,
// exclude then skips, by name pattern.
// An empty filter keeps everything. Both are lists of patterns; a pattern is matched whole and case-insensitively,
// where "*" is any run of characters and "?" exactly one.
type discoveryFilter struct {
	include []string
	exclude []string
}

// parseDiscoveryFilter reads patterns from stored config: trimmed, empties dropped, duplicates dropped, in order.
// A pattern is trimmed of surrounding spaces; nothing else is normalized, so what a person typed is what they see.
func parseDiscoveryFilter(include, exclude []string) discoveryFilter {
	return discoveryFilter{include: cleanPatterns(include), exclude: cleanPatterns(exclude)}
}

func cleanPatterns(in []string) []string {
	var out []string
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" || slices.Contains(out, p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// Empty reports whether f keeps everything.
func (f discoveryFilter) Empty() bool { return len(f.include) == 0 && len(f.exclude) == 0 }

// Keep reports whether the model id id passes f: it matches some include pattern when there are any, and no exclude
// pattern.
func (f discoveryFilter) Keep(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return false
	}
	if len(f.include) > 0 && !slices.ContainsFunc(f.include, func(p string) bool { return matchModelPattern(p, id) }) {
		return false
	}
	return !slices.ContainsFunc(f.exclude, func(p string) bool { return matchModelPattern(p, id) })
}

// matchModelPattern reports whether id (lower case already) matches pattern, case-insensitively and whole: "*" is any
// run of characters, "?" one character, every other character itself. A pattern with no "*" matches only that id, so
// a typo keeps nothing rather than everything.
func matchModelPattern(pattern, id string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	if pattern == "" {
		return false
	}
	// Iterative wildcard match: pi walks the pattern, si the id; star remembers the last "*" and the id position it
	// was tried at, so a mismatch backtracks to it without recursion (a pattern is short, but this keeps it bounded).
	pi, si, star, mark := 0, 0, -1, 0
	for si < len(id) {
		switch {
		case pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == id[si]):
			pi++
			si++
		case pi < len(pattern) && pattern[pi] == '*':
			star, mark = pi, si
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

// filterDiscovered applies f to what the upstream listed, in the upstream's order, and reports how many it skipped.
func filterDiscovered(models []proto.ChannelModel, f discoveryFilter) ([]proto.ChannelModel, int) {
	if f.Empty() {
		return models, 0
	}
	kept := make([]proto.ChannelModel, 0, len(models))
	for _, m := range models {
		if f.Keep(m.Canonical) {
			kept = append(kept, m)
		}
	}
	return kept, len(models) - len(kept)
}

// fitChannelModels keeps at most limit of models, in their order, and reports how many did not fit. Order of
// preference: a model the owner added by hand (owned, by canonical id), then the ones the upstream still lists
// (listed), then the ones only the previous snapshot had. So the owner's own additions are never the ones dropped,
// and a model that is still served survives a stale one that is not; within a group the later ones go first.
func fitChannelModels(models []proto.ChannelModel, listed, owned map[string]bool, limit int) ([]proto.ChannelModel, int) {
	if len(models) <= limit {
		return models, 0
	}
	group := func(m proto.ChannelModel) int {
		switch {
		case owned[m.Canonical]:
			return 0
		case listed[m.Canonical]:
			return 1
		}
		return 2
	}
	order := make([]int, len(models))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return group(models[a]) - group(models[b]) })
	keep := make([]bool, len(models))
	for _, i := range order[:limit] {
		keep[i] = true
	}
	out := make([]proto.ChannelModel, 0, limit)
	for i, m := range models {
		if keep[i] {
			out = append(out, m)
		}
	}
	return out, len(models) - limit
}

// maxSuffixStrips bounds how many trailing segments catalogEfforts tries without: a serving channel's suffix is one
// segment ("-region"), two cover a channel and a tier word, three is already unusual and keeps the lookups bounded.
const maxSuffixStrips = 3

// catalogEfforts are the thinking levels the built-in catalog gives id, for any family (catalogClaudeEfforts is the
// Claude-only form for launcher rows). A gateway that lists one id per serving channel or region
// ("vendor/model-region") says nothing about levels; they are those of the catalog row the id is of, found by
// CatalogModel (vendor prefix, date, "[1m]", an unlisted newer generation) and, failing that, by dropping trailing
// "-segments" one at a time (stripFamilySuffix). nil: the catalog does not know it, or says it takes no level.
func catalogEfforts(id string) []string {
	levels, _ := catalogEffortRow(id)
	return levels
}

// catalogEffortRow is catalogEfforts with the catalog's default level for id ("" when it states none or the default is
// not one of the levels).
func catalogEffortRow(id string) ([]string, string) {
	for i := 0; ; i++ {
		if c, ok := CatalogModel(id); ok {
			if c.NoEffort || len(c.Efforts) == 0 {
				return nil, ""
			}
			levels := proto.ProjectEfforts(c.Efforts, proto.EffortLevels)
			if !slices.Contains(levels, c.DefaultEffort) {
				return levels, ""
			}
			return levels, c.DefaultEffort
		}
		next, ok := stripFamilySuffix(id)
		if !ok || i == maxSuffixStrips {
			return nil, ""
		}
		id = next
	}
}

// stripFamilySuffix is id without its last "-segment" when that segment may name a serving channel rather than the
// model itself. A segment that starts with a digit (a version, a size such as 27b, a date) is the model's own and is
// never dropped, nor is anything of a vendor prefix ("vendor-x/model"), and what is left keeps at least two
// characters of model name. No vendor or channel name is known here: the catalog decides whether the shorter id is a
// model, so "-flash" stays wherever the catalog lists a flash row.
func stripFamilySuffix(id string) (string, bool) {
	id = strings.TrimSpace(id)
	i := strings.LastIndex(id, "-")
	if i <= 0 || i == len(id)-1 || i < strings.LastIndex(id, "/") {
		return "", false
	}
	if c := id[i+1]; c >= '0' && c <= '9' {
		return "", false
	}
	head := id[:i]
	name := head[strings.LastIndex(head, "/")+1:]
	if len(name) < 2 {
		return "", false
	}
	return head, true
}
