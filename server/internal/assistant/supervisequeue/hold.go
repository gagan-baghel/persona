package supervisequeue

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A put-back signal waits HoldMin, doubling per put-back up to HoldMax: the bound on how late a released wake or a
// cancelled one is noticed.
const (
	HoldMin = 15 * time.Second
	HoldMax = 2 * time.Minute
)

// Hold keeps a supervision signal that a delivery attempt put back untold (a wake still to come, a recipient in its
// turn) from being taken again at once: putting it back also gives back the last-message time, so without a hold the
// digest would retry it immediately, over and over. The zero Hold holds nothing. It lives in memory only.
type Hold struct {
	until time.Time
	count int
	to    string
}

// Defer is h after one more put-back at now: until retry when that is still to come and sooner than the backoff,
// otherwise for the backoff. busyTo names the recipient seen in its turn, whose end releases it (Release); empty: none.
func (h Hold) Defer(now, retry time.Time, busyTo string) Hold {
	until := now.Add(holdBackoff(h.count))
	if retry.After(now) && retry.Before(until) {
		until = retry
	}
	return Hold{until: until, count: h.count + 1, to: busyTo}
}

// Later is whichever of h and o ends later: the same stretch put back twice keeps the longer wait.
func (h Hold) Later(o Hold) Hold {
	if o.until.After(h.until) {
		return o
	}
	return h
}

// Notable reports whether h is worth a log line: its first put-back, or the one whose backoff first reached HoldMax.
// The ones between are the retries a log every time would turn into noise.
func (h Hold) Notable() bool {
	return h.count == 1 || h.count > 1 && holdBackoff(h.count-1) == HoldMax && holdBackoff(h.count-2) < HoldMax
}

// holdBackoff is the wait after n earlier put-backs: HoldMin doubling, capped at HoldMax (and kept from overflowing).
func holdBackoff(n int) time.Duration {
	if n >= 8 {
		return HoldMax
	}
	return min(HoldMin<<n, HoldMax)
}

// Pending reports whether h still holds at now (Holds).
func (h Hold) Pending(now time.Time) bool { return Holds(h.until, now, false) }

// Holds reports whether a signal not before notBefore still waits at now. Within a second it is due, so one digest
// takes signals that fall due together; exact (an outage recovery's announced time) allows no such second.
func Holds(notBefore, now time.Time, exact bool) bool {
	if exact {
		return notBefore.After(now)
	}
	return notBefore.After(now.Add(time.Second))
}

// Due is when a signal not before notBefore may go under h.
func (h Hold) Due(notBefore time.Time) time.Time {
	if h.until.After(notBefore) {
		return h.until
	}
	return notBefore
}

// Release ends h's wait, keeping its backoff, when list shows its busy recipient out of its turn; ok reports a change.
func (h Hold) Release(list []proto.Session) (Hold, bool) {
	if h.to == "" {
		return h, false
	}
	for _, c := range list {
		if c.SessionID == h.to && c.Status != proto.StatusWorking && !c.Starting {
			return Hold{count: h.count}, true
		}
	}
	return h, false
}

// InTurn is to when its listed session c is in its turn (Defer's busyTo), otherwise empty.
func InTurn(c proto.Session, listed bool, to string) string {
	if listed && (c.Status == proto.StatusWorking || c.Starting) {
		return to
	}
	return ""
}
