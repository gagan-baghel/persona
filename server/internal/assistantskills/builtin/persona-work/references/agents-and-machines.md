# Agents and computers

Omit `machine` in `task_plan` for automatic placement unless the task needs a specific computer. When choosing a computer manually, use `machines_list` and check when resources were last measured. Confirm the checkout path independently of the repository URL.

Find the exact machine and session with `agents_list`. Use `agent_read` for the relevant turns. Interrupt or change the launcher only for the requested Agent. Preview bulk switches and follow the confirmation procedure.

Archiving a list entry and closing its terminal are separate actions. Auto Rename for a coding Agent requires confirmation. Main can add supervision to an independent Agent with `agent_supervise`.

## Messages, resume and handoffs

`agent_send` delivers text to an existing Agent. A busy Agent may queue it. Give `task` only for new work and include `done_when`; omit it for a reply. A changed task scope restarts `user_check`, and another conversation's title or owner is refused. A failed send creates no task. Full contexts compact first; unused branches start on first send. `/exit` or `/quit` stops an Agent and keeps its tab, and only the owner closes another chat's Agent.

`resume` with `resume_why` resumes a stopped Agent; an owner or exit stop needs the owner's Resume. `wait_seconds` observes one dispatch up to 50s and returns `completed`, `question`, `timeout`, `cancelled`, `unavailable`, `interrupted` or `failed` inline; it never answers, accepts, resends or cancels. `task_review` supervision applies.

For a stopped to-do at a gate, use `agent_send.handoff` rather than a free-form message: name a commit `head`, or an `artifact_ref` for a non-code stage, and let the receiver confirm the same evidence. `agent_transfer` is different: it moves an open Agent task to another direction or main permanently and keeps the task, brief and Agent. It has no return gate, so do not use it when a result must come back.
