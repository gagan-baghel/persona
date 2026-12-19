// Package tray sorts one conversation's tray, the entries above the Assistant's composer (#25810,
// docs/assistant/unified-entry.md "Needs you and In progress"): which entry each task, Agent opened by hand, plan and
// message card goes to, in what order, the top-level row each row folds under, and the number each entry's capsule and
// tray header show. Clients draw what it says and count nothing themselves.
//
// It is the web's assistantEntries (web/src/lib/assistant-entries.ts) moved to the manager, rule for rule, with the
// helpers it calls: a task's status (lib/todos.ts todoStatus), the To-dos page's triage (lib/todo-triage.ts), the
// supervision and park rules (lib/supervision.ts), the task card slots (lib/task-cards.ts), a session's folded state
// (lib/child-sessions.ts, lib/side-fold.ts, lib/legacy-agent-view.ts) and its background work
// (lib/background-work.ts). spec/fixtures/entries pins the result (expected.tray, and the grouping cases in
// spec/fixtures/entries/tray), and this package replays every case; the web replays the same cases until it reads the
// manager's tray.
//
// What stays the device's: Later on a card or decision (it stays in the browser until Needs you moves, #25810 D4) and
// a Finished row cleared with its ×. A restore from shelved is the to-do's restored_at.
//
// It holds no state and runs nothing: the caller passes the conversation's inputs and the moment to sort at.
//
//persona:layer library
package tray
