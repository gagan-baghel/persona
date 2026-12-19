# Tasks GA regression baseline

Phase 2B completed general availability for To-dos v2 and Task Kernel on Server and Web. These release notes and
regression samples serve people upgrading Persona and maintainers checking compatibility across versions.
[GA tracker](https://github.com/nwverse/persona/issues/27236) · [Tasks architecture](https://github.com/nwverse/persona/issues/19908)

## Release notes

- Tasks is available by default. The Web Labs switches for To-dos v2 and Task Kernel and the old writable To-dos page
  have been retired. Turn on Personal To-dos or Task Workspace from its detail in Settings › Integrations. The six settings
  for automatic seen status, review timing, can-wait timing, folding subtasks, quiet hours, and digest timing are in
  Settings › Automation.
- On a fresh installation, Personal To-dos and Task Workspace are both off. If a Manager database previously saved
  `tasks_kernel: false` and module seeding is still pending, the first GA startup enables each matching module once
  when there is real usage evidence. Personal items, including undated plain-text to-dos, count toward Personal To-dos.
  Saved directions, including directions without notes, or workspace settings count toward Task Workspace. Explicit
  module choices to enable or disable either module always take priority.
- Saved `todos_v2: false` and `tasks_kernel: false` values stay as written so an older binary can read them after a
  rollback. Older clients can still use `/api/v1/todos*` against the same ledger as Core Tasks and the optional modules
  through Phase 5.

## Settings conflict and inheritance samples

`GET /api/v1/assistant` on a GA Manager reports `todos_v2: true` and `tasks_kernel: true`. An explicitly addressed
`PUT /api/v1/assistant` with either flag set to `false` returns `409` with
`todos_v2_graduated` or `tasks_kernel_graduated`, even when an accompanying expectation is stale. A `true` write with
the corresponding `expected_todos_v2: false` or `expected_tasks_kernel: false` returns `409 configuration_conflict`.
Each conflict contains a nonempty `error` message. The fixture includes a launcher, a conversation opened by an
extension, and a time zone in the same patch. Rejection takes place before model saves, conversation-origin changes,
settings writes, broadcasts, or snapshot publication. [Integrations handler](../../../server/internal/assistant/integrationscompat/integrations_compat.go) · [HTTP fixture](../../../server/internal/hub/tasks_ga_baseline_test.go)

An accepted `true` write or a `tasks_kernel: null` reset can accompany other settings edits while preserving the saved
Labs values. The six attention preferences are independently writable. [Profile lifecycle](../../../server/internal/assistant/profile_tasks_kernel_test.go)

The PostgreSQL fixture starts with both Labs flags stored as `false`, an untyped dated reminder, and saved direction
usage. The first GA boot seeds the choices and inherits both optional modules when there are no explicit choices. A
separate case keeps Task Workspace off when it was explicitly disabled. A second boot retains the inherited choice
after removal of the evidence. Both boots preserve the saved `false` values. The broader seeding test also covers
fresh databases, undated plain-text items, and saved directions without notes.
[Upgrade fixture](../../../server/internal/assistant/task/taskapp/integration/tasks_ga_inheritance_baseline_test.go) · [Module seeding tests](../../../server/internal/assistant/task/taskapp/integration/module_seeding_integration_test.go) · [HTTP rollback regression](../../../server/internal/hub/todo_v2_rollback_e2e_test.go)

## Manager and address samples

Use the same `id` on a capable Manager A and legacy Manager B. A serves its Core detail, B serves its own legacy detail,
and a Core read directed to B returns `409 tasks_contracts_unavailable`. The 409 also occurs when a replacement
connection has advertised read routes and its first snapshot is pending. Once B advertises support, both explicit Core
reads return their own Manager's record. An offline B returns `503 assistant_offline`. An authenticated extension owned
by B that requests A receives `403 other_manager`. [Hub fixture](../../../server/internal/hub/tasks_ga_baseline_test.go)

The Web samples start from saved `/todos` URLs and preserve `conversation`, `direction`, calendar `mode` and `date`,
and the `(manager, id)` pair used for a direct item read. The same ID can open Personal To-dos on one Manager and Tasks
on another when the latter has only a task schedule. When Personal To-dos is off, ordinary list and item links open
Tasks and explicit calendar links offer setup for the target Manager. [Web fixture](../../../web/src/lib/todos-ga-baseline.test.ts) · [Single-home rollout](https://github.com/nwverse/persona/pull/26822)

## Web rollback handoff with #24893

Phase 2B delivered the five Web rollback boundaries recorded in the #24893 handoff. The iPhone rollout uses its own
release gates. [Phase 2B handoff](https://github.com/nwverse/persona/issues/24893#issuecomment-7553066182)

| Area | GA contract |
| --- | --- |
| Labs rollback and navigation | Web has retired both experiment switches. Tasks keeps its page key and needs-you badge. Personal To-dos appears when its Manager module is loaded and visible in the browser. Binary rollback reads the saved Labs values. [Labs retirement](https://github.com/nwverse/persona/pull/27813) |
| Module controls and attention settings | Settings › Integrations saves each built-in switch on the named Manager and shows whether it applies live or needs a restart. The detail has a separate browser visibility preference. The six attention controls are in Settings › Automation. [Manager module controls](../../../web/src/views/settings/integrations/ModuleLifecycleControls.tsx) · [Attention settings](../../../web/src/views/settings-v2/AutomationPage.tsx) |
| Saved links and page selection | `/todos*` resolves by the target Manager and preserves conversation, direction, calendar mode and date, and `(manager, id)`. Tasks receives the saved To-dos start page and ordinary module-off links. Explicit calendar requests offer setup for their target. [Split gate](../../../web/src/views/TodosSplitGate.tsx) · [Link normalization](https://github.com/nwverse/persona/pull/27498) |
| Read-only legacy adapter | Confirmed legacy Managers use a thin read-only adapter. The Web client keeps capability pending, offline, and forbidden states distinct within the target scope. Writes require advertised support. [Legacy adapter](../../../web/src/views/TodosLinkPages.tsx) · [Capability negotiation](../../../server/internal/hub/task_reads.go) |
| Legacy API and shared Web flows | Shared flows moved out of `features/todos/`, and the writable shell was removed. Core Task Details uses the Core Tasks API to defer and restore decisions. Older clients keep using `/api/v1/todos*` on the shared ledger through Phase 5. [Shell retirement](https://github.com/nwverse/persona/pull/27863) · [Core decision endpoints](https://github.com/nwverse/persona/pull/27853) |
