// Package inboxage decides when folded Inbox noise can be filed for inactivity.
//
//persona:layer library
package inboxage

import "time"

// Reason identifies a filing caused by inactivity.
const Reason = "aged_out"

// Cutoff is the start of the Inbox activity window.
func Cutoff(now time.Time, window time.Duration) time.Time { return now.Add(-window) }

// PastCutoff reports whether an item has a known activity time older than the window.
func PastCutoff(updatedAt, cutoff time.Time) bool {
	return !updatedAt.IsZero() && updatedAt.Before(cutoff)
}

// Candidate is the state of an Inbox row relevant to age-out.
type Candidate struct {
	updatedAt                      time.Time
	noise, folded                  bool
	userFolder, handoffs, followed bool
	handled                        bool
	todoForward, todoParent        bool
	agentTodo, agentDeferred       bool
	agedOutBefore                  bool
}

// NewCandidate captures a row's list state, work associations and filing history.
func NewCandidate(
	updatedAt time.Time, noise, folded bool,
	userFolder, handoffs, followed, handled bool,
	todoForward, todoParent, agentTodo, agentDeferred bool,
	agedOutBefore bool,
) Candidate {
	return Candidate{
		updatedAt:     updatedAt,
		noise:         noise,
		folded:        folded,
		userFolder:    userFolder,
		handoffs:      handoffs,
		followed:      followed,
		handled:       handled,
		todoForward:   todoForward,
		todoParent:    todoParent,
		agentTodo:     agentTodo,
		agentDeferred: agentDeferred,
		agedOutBefore: agedOutBefore,
	}
}

// Eligible reports whether the row can be filed automatically. A prior age-out
// marker protects a row the user has reopened.
func (c Candidate) Eligible(cutoff time.Time) bool {
	return PastCutoff(c.updatedAt, cutoff) && c.noise && c.folded && !c.agedOutBefore &&
		!c.userFolder && !c.handoffs && !c.followed && !c.handled &&
		!c.todoForward && !c.todoParent && !c.agentTodo && !c.agentDeferred
}
