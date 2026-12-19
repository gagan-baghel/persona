package inboxtranslate

import (
	"errors"

	"github.com/nwverse/persona/server/internal/ai"
)

// What translation uses of the root package's own words, here so it does not reach back for them. Each is a copy of
// the root's, which keeps its own.

// modelPaused: the model's connection is held; quota: its quota is used up (rather than busy). The root's
// inbox_hub.go has it.
func modelPaused(err error) (paused, quota bool) {
	var p *ai.PausedError
	if !errors.As(err, &p) {
		return false, false
	}
	return true, p.Reason == ai.ReasonQuota
}
