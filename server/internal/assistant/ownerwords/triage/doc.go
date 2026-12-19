// Package triage sorts the owner's pending words (owner_utterances, the queue of package ownerwords) into the Task
// Workspace with the triage model: each line is attached to one of the owner's open tasks, opens a new task, is not a
// task, or is not sure (docs/assistant/owner-utterances.md "Triage"; the design is
// docs/design/proposals/owner-utterances.md, section 7).
//
// The model decides which task a line belongs to. Code here only collects what the model reads (the lines with their
// place and the turns around them, the open tasks with their latest lines and sessions, where each session's recent
// lines went as a hint, the owner's latest corrections as examples), triggers the rounds, checks the answer and writes
// the result: what a model's row means is the core's rule (sorting), and anything that does not hold becomes "not
// sure", never dropped.
//
// The triage runs only while a loaded module runs its loop (Triage.Run, which the Task Workspace module's background
// job calls through modapi.OwnerUtterancePort), the Task Kernel experiment is on, and the owner opts in. Triage is
// off by default and leaves the lines pending. Each round holds the manager's background lease owner-words-triage,
// so no two rounds sort the same lines.
//
//persona:layer application
package triage
