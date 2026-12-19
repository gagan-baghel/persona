package ownerwords

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage"
)

// SetWindowPolls makes the window command ask how a run goes every poll, and wait for a busy lease up to busyWait,
// asking every busyPoll (5 s, 10 min and 15 s in production); it restores them when the test ends.
func SetWindowPolls(cleanup func(func()), poll, busyWait, busyPoll time.Duration) {
	p, w, b := windowPoll, windowBusyWait, windowBusyPoll
	windowPoll, windowBusyWait, windowBusyPoll = poll, busyWait, busyPoll
	cleanup(func() { windowPoll, windowBusyWait, windowBusyPoll = p, w, b })
}

// WithoutOpened is st without the tasks opened (--without-opened).
func WithoutOpened(st triage.DryStore, opened []string) triage.DryStore {
	return withoutOpened{DryStore: st, opened: opened}
}
