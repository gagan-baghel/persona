package watchstall

import (
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// EvaluateWatch is the admission-aware entry point for one parked command watch. The root extracts
// the neutral facts from its Todo/Supervision; the component owns the stopped/kind/watch gates plus
// the until exemption. A nil observation stays admitted because the parkAt-clock max_wait backstop
// must fire for a watch that never produced an observation. Scalar arguments avoid an exported
// record the domain ratchet would count.
func EvaluateWatch(cfg Settings, stopped bool, kind string, watch *db.ParkWatchCondition,
	observation *db.ParkWatchObservation, parkAt, until, now time.Time) (Case, bool) {
	if stopped || kind != "watch" || watch == nil {
		return Case{}, false
	}
	return Evaluate(cfg, parkAt, until, *watch, observation, now)
}
