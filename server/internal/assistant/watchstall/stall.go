package watchstall

import (
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// stall rule identifiers used inside the pure decision. They are untyped string
// constants on purpose: a named string type would itself be counted as an
// application named-primitive.
const (
	stallMaxWait   = "max_wait"
	stallUnchanged = "unchanged"
)

// stallDecision is the pure result of evaluating one watch round against its bounds.
type stallDecision struct {
	Kind     string
	Since    time.Time
	Elapsed  time.Duration
	Expected time.Duration
	Key      string
}

// watchStall evaluates whether an active watch is stalled. It is pure: the caller resolves effective
// bounds (per-watch values, setting defaults and explicit off) and supplies the current time.
// maxWait and stallAfter of zero disable their respective rule. max_wait is a parkAt-clock backstop
// and therefore does not require a successful observation: a watch that never produced one (nil
// observation, zero CheckedAt, or persistent command failure) must still warn past the bound. The
// unchanged rule needs a successful reading and wins when both hold because it names the more
// specific failure; its key stays stable while the hash is unchanged, so one frozen stretch alerts
// and escalates once.
func watchStall(parkAt time.Time, next db.ParkWatchObservation, maxWait, stallAfter time.Duration, now time.Time) (stallDecision, bool) {
	// A condition hit is handled by the existing review wake, never by the stall guard, including
	// the max_wait backstop.
	if next.Hit {
		return stallDecision{}, false
	}
	// The unchanged rule needs a successful, stamped observation. A nil/zero observation or a
	// persistent failure only skips that rule; max_wait below is evaluated from parkAt alone.
	if next.Failure == nil && !next.CheckedAt.IsZero() {
		if stallAfter > 0 && !next.LastChangeAt.IsZero() {
			// Require a later successful poll than the one that stamped LastChangeAt. ObserveWatch
			// stamps LastChangeAt on the first/changed reading and leaves it fixed while repeated polls
			// return the same hash, advancing CheckedAt each time; a changed hash refreshes
			// LastChangeAt to the same instant as CheckedAt. Thus CheckedAt after LastChangeAt means a
			// subsequent matching observation exists. Without it a long interval (interval >
			// stallAfter) or a skipped execution that replays the old observation could fire on a
			// single reading before the next check was due.
			repeated := next.CheckedAt.After(next.LastChangeAt)
			since := next.LastChangeAt
			if elapsed := now.Sub(since); repeated && elapsed >= stallAfter {
				hash := next.Result.OutputHash
				return stallDecision{
					Kind: stallUnchanged, Since: since, Elapsed: elapsed, Expected: stallAfter,
					Key: fmt.Sprintf("watch_stall@%s@%s", parkAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano), hashPrefix(hash)),
				}, true
			}
		}
	}
	if maxWait > 0 && !parkAt.IsZero() {
		if elapsed := now.Sub(parkAt); elapsed >= maxWait {
			return stallDecision{
				Kind: stallMaxWait, Since: parkAt, Elapsed: elapsed, Expected: maxWait,
				Key: "watch_max_wait@" + parkAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano),
			}, true
		}
	}
	return stallDecision{}, false
}

func hashPrefix(hash string) string {
	hash = strings.TrimSpace(hash)
	if len(hash) > 12 {
		return hash[:12]
	}
	if hash == "" {
		return "nohash"
	}
	return hash
}
