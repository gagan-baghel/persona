// Package livesnapshot selects and fits the live snapshot that accompanies an assistant turn.
//
//persona:layer library
package livesnapshot

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// snapshotOmits are the sections Fit leaves out, the least needed first (the recently notified list, a hint
// against repeating oneself, goes before everything else: first as a count alone, then not at all). Never left out: the agents waiting
// for the user (needs you, awaiting a reply, unread ones stopped on the user's decision), the plan cards waiting for
// "Start" and the failed scheduled runs (no tool lists them), the calendar and the chats that @ the user. Finished
// agents and the other unread chats are counts with their lookup in every snapshot (#16606), so there is nothing of
// theirs to leave out.
var snapshotOmits = []func(*prompts.SnapshotOmit){
	func(o *prompts.SnapshotOmit) { o.Notified = true },    // only a reminder not to repeat: the first to go, as a short count
	func(o *prompts.SnapshotOmit) { o.NotifiedAll = true }, // not even the count: it may not push out what waits for the owner
	func(o *prompts.SnapshotOmit) { o.Waiting = true },
	func(o *prompts.SnapshotOmit) { o.Routines = true },
	func(o *prompts.SnapshotOmit) { o.Following = true },
	func(o *prompts.SnapshotOmit) { o.Followups = true },
	func(o *prompts.SnapshotOmit) { o.KB = true },
	func(o *prompts.SnapshotOmit) { o.Asked = true },
	func(o *prompts.SnapshotOmit) { o.Unaccepted = true },
	func(o *prompts.SnapshotOmit) { o.OpenTodos = true },
	func(o *prompts.SnapshotOmit) { o.Tasks = true },
	func(o *prompts.SnapshotOmit) { o.Approvals = true },
}

// Fit renders s within its character budget. If it overflows, fold the unstarted preview before omitting any
// other sections in snapshotOmits' order. Cut short only when those omissions are insufficient. The source slices
// stay unchanged because other conversations may be rendering the same cached snapshot.
func Fit(s prompts.Snapshot, budget int) string {
	text := prompts.RenderSnapshot(s)
	if utf8.RuneCountInString(text) > budget && slices.ContainsFunc(s.Tasks, func(t prompts.SnapshotTask) bool { return t.Unstarted }) {
		folded := map[string]bool{}
		s.Tasks, _ = firstOf(s.Tasks, len(s.Tasks), func(t prompts.SnapshotTask) bool {
			if t.Unstarted {
				folded[t.ID] = true
			}
			return !t.Unstarted
		})
		s.OpenTodos, _ = firstOf(s.OpenTodos, len(s.OpenTodos), func(t prompts.SnapshotOpenTodo) bool { return !folded[t.ID] })
		s.UnstartedHidden += len(folded)
		text = prompts.RenderSnapshot(s)
	}
	for _, omit := range snapshotOmits {
		if utf8.RuneCountInString(text) <= budget {
			return text
		}
		omit(&s.Omit)
		text = prompts.RenderSnapshot(s)
	}
	if utf8.RuneCountInString(text) <= budget {
		return text
	}
	return cutSnapshot(text, budget)
}

// cutSnapshot is text cut short, with the line saying so, within budget: for what no section can be left out
// of. The agents waiting for the user come first in the template, so they are what stays; the cut is at a line break
// unless that would lose more than half the block (one agent list is one line).
func cutSnapshot(text string, budget int) string {
	tail := "\n" + prompts.SnapshotCut()
	head := textfmt.Cut(text, budget-utf8.RuneCountInString(tail))
	if i := strings.LastIndexByte(head, '\n'); i > len(head)/2 {
		head = head[:i]
	}
	return head + tail
}
