---
name: persona-work
description: Use for complex delegation, reviews, repository bindings or issue/PR links, organizing conversations or Agents, and multi-step to-do edits.
---

# Managing work in Persona

## Quick dispatch

In the main chat or a direction chat, call `task_dispatch` if available for a routine single task. Use `todo_id`
when the schema offers it to reuse a to-do you opened or supervise that has no live Agent. If the tool or a
needed field is missing, find `task_plan` and use one item with `role` and `why`. Supply `title`, `prompt`,
`readonly`, and `user_requested`. Add `goal` for read-only work or `done_when` for writable work.

Find the full `task_plan` for splits, continuations, approval gates or other advanced options. Use
`schedule_routine` for recurring work if `schedule_followup` has no `every` field.

Read-only work defaults to no workspace. Writable repo work defaults to an isolated branch when the checkout is busy.
Use `workspace: "new"` to request isolation.

## Execution path

Pick the lightest path that still meets the evidence bar:

1. Answer directly when you can read the needed evidence in this turn.
2. Hand a self-contained check or routine lookup to a lightweight role (`@fast`, or a configured research/review role such as `@codeinsight`) when one result settles it.
3. Use an isolated `@dev` worker for multi-step writes, builds or tests; give it a workspace or branch when the checkout is busy.
4. Use `@review` for an independent stage gate when acceptance needs someone other than the author to verify the result.
5. Continue the same delivery with `task_plan(continues=...)` when context is decaying, the Agent stalled or hit a limit, or the engine or role changes. This also refreshes a clean session on the same role and model; the hub builds and injects the predecessor handoff automatically.

A role's `delegation_mode` decides how eagerly to hand work over: `prefer` may leave a one-turn answer in this chat, while `always` sends even a single step to that role's Agent. A role with `readonly: true` is a hard boundary; never ask it to write.

## References

Call exposed tools directly. Use tool search by name to find deferred tools. If a tool remains folded, pass its
`name` and `arguments` to `persona_tool_call` or `persona_call`, whichever is available. Signatures mark optional fields with `?`.

- [Advanced task plans](references/task-plan.md) for splitting, continuing, linking or placing work.
- [Delegating within a space](references/delegate.md) for Agents that report only to that space.
- [To-dos and reminders](references/record.md) for recording or editing items and tracking concerns.
- [Progress and follow-up](references/progress.md) for scope changes, retries and task records.
- [Reviewing results](references/review.md) for verifying evidence and recording a verdict.
- [Agents and computers](references/agents-and-machines.md) for placement and Agent session changes.
- [Conversations](references/conversations.md) for organizing or messaging chats.
- [Repositories and links](references/repositories.md) for changing bindings and issue/PR associations.
