# Permission card titles

What a permission card says it is about, in the owner's words, on every client: "Add an event to your calendar"
instead of "Bash · ol POST /calendar/events '{"summary":"…"}'" (the Inbox History redesign of 2026-12-06, web #23839,
iPhone #23884). The Inbox History tab serves everyone using the Inbox, not only people who read shell commands.

**This is a client-side stopgap.** A card should arrive from the hub with one sentence saying what it asks for, the
way every other piece of shared product truth does (`docs/architecture/server-first-logic.md`; the hub-sent summary is
#20160). Until that exists, each client recognizes the few actions Persona takes on the owner's behalf from the same
table, so they at least say the same thing. Nothing here guesses: an action the table does not name falls back to
"Allow the Agent to run <command or tool name>", which is true of anything.

| Rule | Cases |
| --- | --- |
| A tool of Persona's own is named by what it does. | `persona_tool_todo_complete`, `persona_tool_todo_create`, `persona_tool_todo_update`, `persona_tool_mail_send`, `persona_tool_message_send`, `persona_tool_schedule_followup`, `persona_tool_schedule_routine`, `persona_tool_kb_update` |
| Persona's own actions also arrive as the command `ol <METHOD> <path>`, matched by that method and path. | `ol_calendar_event`, `ol_todo_update`, `ol_message_in_a_chat` |
| Anything the table does not name falls back to the command, or the tool's name when there is no command. | `ol_path_nobody_named`, `plain_command`, `tool_nobody_named` |
| The fallback shows one line: a command that runs over several is cut at the first. | `a_long_command_is_cut_to_its_first_line` |
| A card with neither a tool nor a command has no title of this kind, and the client keeps its own. | `nothing_to_go_by` |

- Structure: `{"version": 1, "cases": [...]}`. `input.tool_name` is the tool the card names and `input.command` the
  command it would run (`tool_input.command`), both optional. `expected.key` is the localization key under the
  client's notifications namespace (`permission_…`), `""` when the table says nothing; `expected.values` are the
  values the key's text takes.
- Each client holds the words themselves, in its own localization style and in `en`, `zh-Hans` and `ja`
  (`docs/protocol/i18n.md`). The table pins which key an input picks, not the letters.
- **What the table is for**: a card that names only a tool and a command. Words written about this very card win over
  it, on every client: the sentence the hub will send with the card (#20160) first, then this table, then the client's
  own title. The web keeps that order as "the table only stands in for a bare tool name"
  (`web/src/views/inbox/HistoryRow.tsx`, `itemTitle`).
- Replayed by `web/src/lib/permission-title.test.ts`; iPhone replays it in #23884.
