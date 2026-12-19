// Package gates is the Core Task's execution gates' rules that read no to-do (docs/assistant/todos.md; the Task
// Kernel's "flat, synchronous execution gates" in #19908): the blockers several to-dos wait on together, the normal
// form of a PR a blocker waits for, the blocked_by_pr URL list, which resolution of a to-do's blockers came last, and
// the weakest-link delivery gate over a task's target repositories with the "waiting on a PR" it shows. It moved out
// of the root package (docs/server/architecture.md "The assistant root package"; step 3 of the plan on #19908). The
// root keeps what reads the to-do book: the blockers' reconciliation, the start readiness and the gate routes.
//
//persona:layer library
package gates
