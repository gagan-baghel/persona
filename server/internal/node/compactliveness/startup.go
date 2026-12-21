package compactliveness

import (
	"strings"

	"github.com/nwverse/persona/server/internal/screen"
)

// SkipUpdateKeys returns the keys that skip Codex's update offer on screen
// text. Its "› 1. Update now" row can pass for the input box's prompt, and that
// is how a /compact once picked Update now and quit Codex (#11316). It is the
// pure move of the node path's codexUpdateOfferKeys: an "Update available"
// screen with the three known choices is safe to skip with Esc.
func SkipUpdateKeys(text string) []string {
	if !strings.Contains(screen.Plain(text), "Update available") {
		return nil
	}
	d := screen.ParseDialog(text)
	if d == nil || len(d.Options) != 3 {
		return nil
	}
	if first := d.Options[0].Label; (first == "Update now" || strings.HasPrefix(first, "Update now (")) &&
		d.Options[1].Label == "Skip" && d.Options[2].Label == "Skip until next version" {
		return []string{"escape"}
	}
	return nil
}

// StartupScreen reads a Codex pane's visible text for what stands before its
// input box: the keys that skip its update offer, else the first line of any
// other dialog with numbered options, else neither.
func StartupScreen(text string) (skip []string, dialog string) {
	if keys := SkipUpdateKeys(text); keys != nil {
		return keys, ""
	}
	if d := screen.ParseDialog(text); d != nil && len(d.Options) > 0 {
		head := d.Options[0].Label
		if q := strings.TrimSpace(d.Question); q != "" {
			head = q
		}
		return nil, ClipLine(head, 120)
	}
	return nil, ""
}

// ClipLine is s on one line, at most n runes.
func ClipLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
