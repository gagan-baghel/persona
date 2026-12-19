# Reviewing results

Read the brief, current criteria and evidence. Verify each claimed deliverable, test or link that matters. Distinguish the Agent's claims from your checks. When the owner requested review for themselves, show the evidence and leave the decision open.

Choose the handoff primitive by what should happen after the result:

- **Stage-gated review** (`agent_send.handoff`): the origin parks at one verifiable gate and the receiver reports on the same `head` or `artifact_ref`; the result returns the origin to review. Use it when a separate reviewer or acceptance step must confirm that exact evidence.
- **Rework or follow-up**: send the focused gap to the same Agent with `agent_send`, or continue the delivery with `task_plan(continues=...)` when the session is decaying or the role changes. Neither is a one-way transfer.
- **One-way transfer** (`agent_transfer`, or a downstream task with `after`): ownership or the stage moves permanently, with no return gate. Do not use it when a review result must come back.

Record the outcome within your supervision role using [task_review fields](task-review.md). Include evidence per criterion for acceptance or actionable gaps for rework. Put project conclusions in the existing timeline.

- `task_decided(todo_id, option, said, quote?, told_agent?)` — use the exact option and owner's words; `option: ""` with a verified `quote` when their words fit no option. Set `told_agent: true` if already relayed. Owner-only cancellation needs a verified `quote`.
- When external information arrives on a pending `needs_user`, use `supervision_finish(visibility="silent")` if the owner still must decide. If the information settles it, use `task_review` with the reason to supersede the stale card.

## Active-work closure

When active work prevents closure, use `task_scope` to adjust the criteria and ask the Agent to finish or stop. A conversation supervisor may use `task_review(verdict="accepted", user_check=true)` when only the owner's confirmation remains. App Pass confirms closure despite activity. A `needs_user` answer leaves the active-work guard in force.

For cancellation or `todo_complete`, get the Agent to finish or stop, or leave direct completion to the owner. Coding task leaders can escalate via `needs_user`.

## Event-driven closeout routing

- **PR conflict, CI failure or review feedback** (`pr_conflict`, `pr_event`, changes-requested wake) keeps the task open. Verify unhandled blockers and send the Agent a focused follow-up or plan a continuation.
- **PR merged** (`pr_merged`, `review` after a merge wait) calls for checking every `done_when` criterion. Record acceptance with evidence once post-merge work is complete.
- **All pieces completed** (`parent_closeout`) closes a pure aggregation parent with `todo_complete` and a deliverable summary. Leave a plain personal item or an item awaiting owner review open.
