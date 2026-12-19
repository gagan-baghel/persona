# Progress and follow-up

Use recorded evidence and link the task when reporting progress. Send new instructions to the existing Agent with `agent_send`.

- `task_scope(todo_id, change, why, title?, done_when?, expect_minutes?, work_mode?, completion_mode?, inbox_item?)` — record an authorized change with the full criteria in `done_when` if they change.
- `task_retry(todo_id, reason, launcher?, model?)` — retry after resolving a failed start. `model` requires `launcher`. Main can retry any task. Other conversations can retry their supervised tasks.
- `leader_progress(reached?, doing?, needs_you?, links?)` — directions only. Give at least one of `reached`, `doing` or `needs_you` and up to five evidence links.

Main assigns work to existing directions and creates a direction only at the owner's request. Use the work-log card for a direction summary when available.

{{if .TasksKernel}}Use `task_get(id)` for task details and criteria.

- `task_gates(id, action, kind?, target?, condition?, gate_id?)` — `list` needs no other fields. `add` takes `kind` and `target` (prerequisite ID for `todo_done`, PR URL for `pr_merged`, check reference for `manual_wait`). `remove`/`satisfy` need `gate_id`. Satisfy only owner-confirmed manual waits.
- `task_links(id, action, link?)` — `list` needs no other fields. `add` takes `link.kind` and `link.external_ref` without `link.id`. `update` replaces mutable fields by `link.id`. `remove` takes only `link.id`. Use `role: "delivery"` for the task's own output and for `delivery_state`.
- `task_decisions(id, action, all?, question?, choice?, reason?)` — `list` with `all: true` includes superseded decisions. `record` needs `question` and `choice`. Use `task_decided` for the owner's pending answer.
- `task_external_run(id, action, run?)` — `link`/`update` need `run` with `source`, `run_id`, `status` (`running`, `waiting`, `done`, `failed`, `cancelled`) and `updated_at` (RFC 3339). `unlink` takes no `run`.
{{end}}{{if .TaskWorkspace}}
Use `workspace_task_trace(task_id)` for recorded causes and `workspace_hierarchy_get(task_id)` for the parent and direct children.
{{end -}}
