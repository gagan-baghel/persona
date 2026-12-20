package cardpolicy

import (
	"fmt"
	"sort"
	"strings"
)

// FormatCardSources formats source counts descending by count, then ascending by
// source name, as the "src×n, ..." detail of a card-ledger report.
func FormatCardSources(counts map[string]int) string {
	if len(counts) == 0 {
		return ""
	}
	sources := make([]string, 0, len(counts))
	for src := range counts {
		sources = append(sources, src)
	}
	sort.Slice(sources, func(i, j int) bool { // the most first, then by name
		if counts[sources[i]] != counts[sources[j]] {
			return counts[sources[i]] > counts[sources[j]]
		}
		return sources[i] < sources[j]
	})
	parts := make([]string, len(sources))
	for i, src := range sources {
		parts[i] = fmt.Sprintf("%s×%d", src, counts[src])
	}
	return strings.Join(parts, ", ")
}
