package memoryapp

import (
	"slices"
	"strconv"
	"strings"
)

// Dimension-drop counters are aggregate only: keys are "dimension/reason" and
// values are entry counts. They never carry an entry id or its text.

// AddDrop records one ignored applicability dimension and returns the map,
// creating it when nil.
func AddDrop(drops map[string]int, dimension, reason string) map[string]int {
	if drops == nil {
		drops = map[string]int{}
	}
	drops[dimension+"/"+reason]++
	return drops
}

// MergeDrops adds src's counters to dst and returns dst, creating it when nil.
func MergeDrops(dst, src map[string]int) map[string]int {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = map[string]int{}
	}
	for key, count := range src {
		dst[key] += count
	}
	return dst
}

// PrefixDrops copies drops with source in front of every key, so one batch can
// aggregate several extensions without mixing their counters.
func PrefixDrops(source string, drops map[string]int) map[string]int {
	if len(drops) == 0 {
		return nil
	}
	out := make(map[string]int, len(drops))
	for key, count := range drops {
		out[source+"/"+key] = count
	}
	return out
}

// FormatDrops renders stable, one-line key=count summary text for a log.
func FormatDrops(drops map[string]int) string {
	if len(drops) == 0 {
		return ""
	}
	keys := make([]string, 0, len(drops))
	for key := range drops {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var b strings.Builder
	for i, key := range keys {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(strconv.Itoa(drops[key]))
	}
	return b.String()
}
