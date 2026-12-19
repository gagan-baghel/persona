// What a permission card is about, in the owner's words (#23839): "Add an event to your calendar" instead of
// "Bash · ol POST /calendar/events '{"summary":"…"}'". The History tab serves everyone using the Inbox, not only
// people who read shell commands.
//
// This is a client-side stopgap, and the table is shared so the clients at least say the same thing:
// spec/fixtures/permission-title/cases.json, which its README explains and web/src/lib/permission-title.test.ts
// replays. The real fix is one sentence per card from the hub (#20160). Nothing here guesses: an action the table
// does not name falls back to the command, which is true of anything.
import { t } from "../i18n";

/** What the card names: the tool it would use and, when that tool runs something, the command. */
export interface PermissionTitleInput {
  toolName?: string;
  command?: string;
}

/** Persona's own tools, by what they do for the owner. */
const TOOLS: Record<string, string> = {
  personal_todo_complete: "permission_todo_complete",
  todo_complete: "permission_todo_complete",
  personal_todo_create: "permission_todo_create",
  todo_create: "permission_todo_create",
  personal_todo_update: "permission_todo_update",
  todo_update: "permission_todo_update",
  mail_send: "permission_mail_send",
  message_send: "permission_message_send",
  conversation_send: "permission_message_send",
  schedule_followup: "permission_reminder_set",
  schedule_routine: "permission_routine_set",
  kb_update: "permission_knowledge_write",
};

/** The same actions as they arrive from a shell: `ol <METHOD> <path>`, with an id standing in for any one segment. */
const PATHS: { method: string; path: RegExp; key: string }[] = [
  { method: "POST", path: /^\/calendar\/events\/?$/, key: "permission_calendar_event_add" },
  { method: "PATCH", path: /^\/todos\/[^/]+\/?$/, key: "permission_todo_update" },
  { method: "POST", path: /^\/todos\/?$/, key: "permission_todo_create" },
  { method: "POST", path: /^\/conversations\/[^/]+\/messages\/?$/, key: "permission_message_send" },
];

const OL = /^ol\s+(GET|POST|PATCH|PUT|DELETE)\s+(\/\S*)/;

/** The key a card's title comes from, and the values its text takes; `key` is "" when there is nothing to go by. */
export function permissionTitleKey(input: PermissionTitleInput): { key: string; values?: Record<string, string> } {
  const tool = input.toolName?.trim();
  const command = input.command?.trim();
  if (tool && TOOLS[tool]) return { key: TOOLS[tool] };
  const ol = command?.match(OL);
  if (ol) {
    const known = PATHS.find((p) => p.method === ol[1] && p.path.test(ol[2]));
    if (known) return { key: known.key };
  }
  // one line: a command that runs over several would push everything else off the row
  const what = command?.split("\n")[0].trim() || tool;
  return what ? { key: "permission_run_fallback", values: { what } } : { key: "" };
}

/** A permission card's title in the owner's words, "" when the card names neither a tool nor a command. */
export function permissionTitle(input: PermissionTitleInput): string {
  const { key, values } = permissionTitleKey(input);
  return key ? t(`notifications.${key}`, values) : "";
}
