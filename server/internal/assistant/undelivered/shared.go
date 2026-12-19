package undelivered

import "time"

// What the kept messages use of the root package's constants, here so they do not reach back for them. Each is a copy
// of the root's (named after it), which keeps its own.

const (
	// relayCheckWait bounds one read of a conversation's latest turns (the root's relay_once.go).
	relayCheckWait = 15 * time.Second
	// relayClockSlack is how much earlier than a try a line it wrote may be stamped (the root's relay_once.go).
	relayClockSlack = 30 * time.Second
)

// codeSessionNotFound is what a node, or the runtime it asks, answers for a session it does not have (the root's
// agents_work_act.go).
const codeSessionNotFound = "not_found"
