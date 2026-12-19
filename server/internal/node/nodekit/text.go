package nodekit

import (
	"strings"

	"github.com/nwverse/persona/server/internal/osproc"
)

// ClipText truncates s to at most n runes, marking the cut with an ellipsis. It is the node's shared short-text
// clip for notes and diagnostics.
func ClipText(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}

// OneLine is the last n lines of a process's output on one line, for an app-facing note.
func OneLine(out string, n int) string {
	return strings.ReplaceAll(osproc.LastLines(strings.TrimSpace(out), n), "\n", " / ")
}
