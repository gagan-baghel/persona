package compactliveness

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// ErrGone is returned by Wait when a probe reports the Agent no longer runs.
// The node wrapper cross-checks live evidence and debounces before turning it
// into a user-facing "the agent quit" error (#33691).
var ErrGone = errors.New("the agent stopped while compacting")

// RestTicks is the reads in a row an Agent must be at rest without a
// compaction record for its /compact to count as finished without compacting
// (its record may land just after its status flips).
const RestTicks = 10

// GoneTicks is the consecutive probes with neither registry entry nor live
// evidence before the Agent is called gone. A wholesale inventory rebuild can
// drop a live Codex pane for one refresh while its identity is unresolved, so
// one missing map entry is not an exit (#33691).
const GoneTicks = 4

// Plan is a send's compaction plan. It is an int alias (not `type Plan int`)
// so a new library package adds no app-named-primitive ratchet.
type Plan = int

const (
	// PlanNo sends as without the option.
	PlanNo Plan = iota
	// PlanThenSend compacts now, then sends.
	PlanThenSend
	// PlanHold holds the message nearly full mid-turn and decides again after the turn.
	PlanHold
)

// DecidePlan decides a send's compaction: only one that asked, to an Agent
// Persona can compact, nearly full.
func DecidePlan(asked, compactable, busy, full bool) Plan {
	switch {
	case !asked || !compactable || !full:
		return PlanNo
	case busy:
		return PlanHold
	default:
		return PlanThenSend
	}
}

// Progress is one read of a compaction under way. Fields stay unexported; the
// node builds it with NewProgress and Wait reads it inside this package.
type Progress struct {
	compacted bool   // the transcript has a compaction record after the /compact, or the context shrank
	grew      bool   // the transcript was written to after the /compact: it is at work on it
	busy      bool   // the Agent works
	live      bool   // the Agent still runs
	reason    string // an error the runtime wrote about it, "" when none
}

// NewProgress builds one probe result.
func NewProgress(compacted, grew, busy, live bool, reason string) Progress {
	return Progress{compacted: compacted, grew: grew, busy: busy, live: live, reason: reason}
}

// Wait reads probe every poll until the compaction is over: nil once a record
// is there and the Agent rests, else why it failed (the Agent stopped, came
// back to rest without a record, never began within grace, or deadline).
func Wait(ctx context.Context, probe func() Progress, poll, grace, deadline time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	began := time.Now()
	started, rest := false, 0
	for {
		p := probe()
		switch {
		case !p.live:
			return ErrGone
		case p.compacted && !p.busy:
			return nil
		case p.busy || p.compacted:
			started, rest = true, 0
		case !started && p.reason != "":
			return errors.New("it did not compact: " + p.reason)
		case started:
			if rest++; rest >= RestTicks {
				if p.reason != "" {
					return errors.New("it finished /compact without compacting: " + p.reason)
				}
				return errors.New("it finished /compact without compacting")
			}
		case p.grew:
			// Written to, never seen at work: a Codex whose status lags its rollout. Its record or the deadline decides.
		case time.Since(began) >= grace:
			if p.reason != "" {
				return errors.New("it did not start compacting: " + p.reason)
			}
			return errors.New("it did not start compacting within " + grace.String())
		}
		select {
		case <-ctx.Done():
			if p.reason != "" {
				return errors.New("no compaction record within " + deadline.String() + ": " + p.reason)
			}
			return errors.New("no compaction record within " + deadline.String())
		case <-tick.C:
		}
	}
}

// marks are the transcript lines a compaction writes: Claude Code's
// compact_boundary, a Codex rollout's compacted item and its context_compacted event.
var marks = [][]byte{[]byte(`"subtype":"compact_boundary"`), []byte(`"type":"compacted"`), []byte(`"type":"context_compacted"`)}

// errorRE matches what Claude Code writes when its /compact fails ("Error during compaction: …").
var errorRE = lazyre.New(`(?i)error (?:during|while) compact[^"\\]{0,200}`)

// Since reads transcript path from offset off: whether a compaction record is
// there, whether anything was written since, and the error the runtime wrote
// about a failed one.
func Since(path string, off int64) (compacted, grew bool, reason string) {
	if path == "" {
		return false, false, ""
	}
	f, err := os.Open(path)
	if err != nil {
		return false, false, ""
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return false, false, ""
	}
	b, err := io.ReadAll(io.LimitReader(f, 64<<20))
	if err != nil {
		return false, false, ""
	}
	grew = len(bytes.TrimSpace(b)) > 0
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		compact := bytes.ReplaceAll(line, []byte(`": "`), []byte(`":"`))
		for _, m := range marks {
			if bytes.Contains(compact, m) {
				return true, grew, ""
			}
		}
	}
	if all := errorRE.FindAll(b, -1); len(all) > 0 {
		reason = string(bytes.TrimSpace(all[len(all)-1]))
	}
	return false, grew, reason
}

// ShrinkShare is the share of the context before a /compact that a reply after
// it may see for the drop to count as the compaction.
const ShrinkShare = 0.6

// Shrank reports whether now is at most ShrinkShare of before, as only a
// compaction makes a context.
func Shrank(before, now int) bool {
	return before > 0 && now > 0 && float64(now) <= ShrinkShare*float64(before)
}
