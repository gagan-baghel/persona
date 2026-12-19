package inboxage

import (
	"testing"
	"time"
)

func TestEligible(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	cutoff := Cutoff(now, 7*day)
	if want := time.Date(2026, time.January, 8, 12, 0, 0, 0, time.UTC); !cutoff.Equal(want) {
		t.Fatalf("cutoff = %v, want %v", cutoff, want)
	}
	oldNoise := Candidate{updatedAt: now.Add(-8 * day), noise: true, folded: true}
	tests := []struct {
		name string
		edit func(*Candidate)
		want bool
	}{
		{name: "old folded noise", want: true},
		{name: "just before cutoff", edit: func(c *Candidate) { c.updatedAt = cutoff.Add(-time.Nanosecond) }, want: true},
		{name: "at cutoff", edit: func(c *Candidate) { c.updatedAt = cutoff }},
		{name: "recent", edit: func(c *Candidate) { c.updatedAt = now.Add(-6 * day) }},
		{name: "unknown activity time", edit: func(c *Candidate) { c.updatedAt = time.Time{} }},
		{name: "other list status", edit: func(c *Candidate) { c.noise = false }},
		{name: "other now key", edit: func(c *Candidate) { c.folded = false }},
		{name: "user folder", edit: func(c *Candidate) { c.userFolder = true }},
		{name: "handoff", edit: func(c *Candidate) { c.handoffs = true }},
		{name: "follow-up", edit: func(c *Candidate) { c.followed = true }},
		{name: "being handled", edit: func(c *Candidate) { c.handled = true }},
		{name: "forwarded to a to-do", edit: func(c *Candidate) { c.todoForward = true }},
		{name: "to-do parent", edit: func(c *Candidate) { c.todoParent = true }},
		{name: "Agent to-do", edit: func(c *Candidate) { c.agentTodo = true }},
		{name: "deferred Agent", edit: func(c *Candidate) { c.agentDeferred = true }},
		{name: "reopened after age-out", edit: func(c *Candidate) { c.agedOutBefore = true }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			row := oldNoise
			if tc.edit != nil {
				tc.edit(&row)
			}
			if got := row.Eligible(cutoff); got != tc.want {
				t.Errorf("Eligible = %t, want %t", got, tc.want)
			}
		})
	}
}
