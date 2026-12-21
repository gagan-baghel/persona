package recapalgo

import "slices"

// TookPush is the destinations of a push that took it, kept, with those that took
// it now: each once, sorted. Verbatim move of writers.tookPush.
func TookPush(kept, now []string) []string {
	out := slices.Clone(kept)
	for _, to := range now {
		if to != "" && !slices.Contains(out, to) {
			out = append(out, to)
		}
	}
	slices.Sort(out)
	return out
}
