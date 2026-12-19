package nodekit

import (
	"slices"
	"strings"
)

// RestartWhy records why a send to an assistant conversation starts a process
// instead of writing into a live one, using short fixed words for node logs.
type RestartWhy []string

// Add records reason once, preserving first-seen order.
func (w *RestartWhy) Add(reason string) {
	if !slices.Contains(*w, reason) {
		*w = append(*w, reason)
	}
}

// When records reason when cond holds.
func (w *RestartWhy) When(cond bool, reason string) {
	if cond {
		w.Add(reason)
	}
}

func (w RestartWhy) String() string {
	if len(w) == 0 {
		return "none running"
	}
	return strings.Join(w, ",")
}
