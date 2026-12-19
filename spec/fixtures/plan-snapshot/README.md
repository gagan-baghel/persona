# Plan snapshot fixtures

The plan a plan call's result carries (`Item.plan_snapshot`, `schema/wire/plan-snapshot.schema.json`, #29553): the
agent's whole plan right after the call changed it, as the node counts it with the rules that make `Session.plan`
(`docs/integrations/agent-goal.md` "Plan"). Clients draw it as the chat's plan card and pill; they never fold the calls
into a list themselves (`docs/architecture/evolution-guide.md`, "A strongly typed core").

| Rule | Cases |
| --- | --- |
| `TaskCreate` adds an item (pending unless it says otherwise), `TaskUpdate` changes one by id and keeps what it leaves out; an item in progress is `current`, by its active form, else its subject. | `task_tools_create_update_complete` |
| A failed or refused call, one whose JSON says `success: false`, `Task #N not found` and a call with no result change nothing and carry no plan (`null`). | `failed_refused_unknown_and_unanswered_calls_change_nothing` |
| A deleted task goes. | `a_deleted_task_goes` |
| `TaskList` replaces the task items: a task it does not name goes, a task already known keeps its own subject (the text lines add the owner and blockers after it), a new one takes the line's. | `a_task_list_in_text_replaces_the_list_and_known_tasks_keep_their_subject` |
| A `TaskList` entry in JSON without a status keeps the task's status; a new one without a status is pending. | `a_task_list_in_json_keeps_the_status_of_an_entry_that_names_none` |
| A `TaskList` result that is a bare array replaces the list too; `[]` and `No tasks found` clear it (an empty plan, `total` 0). | `a_task_list_as_a_bare_array_replaces_the_list_and_an_empty_one_clears_it` |
| A `TodoWrite` and the task tools share one plan, as in `Session.plan`; a `TodoWrite` replaces only its own items, which then come after the task items; a status that is none of the three counts as pending. | `todo_write_and_the_task_tools_share_one_plan` |

- Structure: `{"version": 1, "cases": [...]}`; `input.calls` are the calls in order (`tool_use_id`, `tool`, `input`,
  `result`: the result's text, `null` for none, and `is_error`); `expected.plan_snapshots[i]` is what the result of
  call `i` carries, `null` for none.
- All data is made up.
- Run: `cd server && go test ./internal/transcript/ -run PlanSnapshot` (replays every case through the parser, checks
  `Session.plan` counts the same and every value holds to the schema), `cd web && npx vitest run
  src/views/chat/PlanCard.interact.test.tsx` (draws a case's plans as the card), and `python3
  scripts/test/test_wire_schema.py` (every sample names exactly the schema's fields).
