// The conversational background behind a permission card: the assistant's own
// explanation immediately before the call (the "why"), and the owner request
// that opened the turn. The card is often shown detached from the transcript
// (the To decide dock, a needs-you row), so it has to carry a short excerpt and
// a stable message id to land on. Correlation follows the same rules as
// decision-details.ts and approval-wait.ts: the runtime's tool_use id first,
// then the normalized command.
import { commandFromToolInput } from "./approval-wait";
import type { Interaction, Item } from "./types";

export interface PermissionSourceText {
  id: string;
  text: string;
}

export interface PermissionContext {
  /** The assistant message that explains the call, nearest before it. */
  rationale?: PermissionSourceText;
  /** The owner message that requested the work. */
  request?: PermissionSourceText;
  /** The message a jump should land on (the rationale when present). */
  sourceItemId?: string;
}

/** Items scanned backwards from the call: a long turn still keeps the search bounded. */
const WINDOW = 400;
// Older cards without a call ID or command can only use the recent turn that was waiting when the card arrived.
const LEGACY_CONTEXT_MS = 60_000;

function isVisibleText(item: Item | undefined): item is Item & { text: string } {
  return Boolean(item && item.kind === "text" && item.role && item.text?.trim() && !item.withdrawn);
}

export function stripPermissionProtocol(text: string): string {
  const open = /<persona-[\w-]*(?=[\s/>]|$)/gi;
  let result = "";
  let from = 0;
  for (let match = open.exec(text); match; match = open.exec(text)) {
    result += text.slice(from, match.index);
    const end = text.indexOf(">", open.lastIndex);
    if (end < 0) return result.trim();
    if (text[end - 1] === "/") {
      from = end + 1;
    } else {
      const close = new RegExp(`</${match[0].slice(1)}\\s*>`, "gi");
      close.lastIndex = end + 1;
      const found = close.exec(text);
      if (!found) return result.trim();
      from = close.lastIndex;
    }
    open.lastIndex = from;
  }
  return (result + text.slice(from)).trim();
}

/** Normalize for excerpt display and matching: collapse whitespace, drop markdown emphasis. */
export function permissionExcerpt(text: string, max = 240): string {
  const flat = text.replace(/\*\*|__|`/g, "").replace(/\s+/g, " ").trim();
  return flat.length > max ? `${flat.slice(0, max - 1)}…` : flat;
}

/** An ID pins the exact call. A command can match only in the card's own turn and never after the card. */
function findCallIndex(id: string | undefined, command: string | undefined, cardAt: number, items: readonly Item[]): number {
  for (let i = items.length - 1; i >= Math.max(0, items.length - WINDOW); i--) {
    const item = items[i]!;
    if (id) {
      if (item.kind === "tool_use" && item.tool_use_id === id) return i;
      continue;
    }
    if (Date.parse(item.ts ?? "") > cardAt) continue;
    if (item.kind === "tool_use" && commandFromToolInput(item.tool_input ?? {}) === command) return i;
    if (item.role === "user" && !item.tool_use_id && isVisibleText(item) && stripPermissionProtocol(item.text)) break;
  }
  return -1;
}

/** Extract the motivating messages from the permission card's own transcript. */
export function permissionContext(ix: Interaction, items: readonly Item[]): PermissionContext {
  // A mirror can carry the current chat's IDs. Prepared operations and settings cards need no local runtime call.
  if (ix.kind !== "permission" || !ix.machine_id?.trim() || ix.machine_id === "server" || !ix.session_id?.trim() ||
      ix.mirror_of || ix.can_clarify || ix.owner_proposal || ix.tool_name === "persona_settings") return {};
  const id = ix.tool_use_id?.trim();
  const command = commandFromToolInput(ix.tool_input ?? {});
  const cardAt = Date.parse(ix.created_at ?? "");
  const call = id || command ? findCallIndex(id, command, cardAt, items) : -1;
  if (call < 0 && (id || command || !Number.isFinite(cardAt))) return {};

  const out: PermissionContext = {};
  const scanFrom = call >= 0 ? call - 1 : items.length - 1;
  for (let i = scanFrom; i >= Math.max(0, items.length - WINDOW); i--) {
    const item = items[i]!;
    if (!isVisibleText(item)) continue;
    const text = stripPermissionProtocol(item.text);
    if (!text) continue;
    if (call < 0) {
      const at = Date.parse(item.ts ?? "");
      if (!(at < cardAt && at >= cardAt - LEGACY_CONTEXT_MS)) break;
    }
    if (item.role === "assistant" && !out.rationale) {
      out.rationale = { id: item.id, text: permissionExcerpt(text) };
      out.sourceItemId = item.id;
    } else if (item.role === "user" && !item.tool_use_id) {
      out.request = { id: item.id, text: permissionExcerpt(text) };
      out.sourceItemId ??= item.id;
      break;
    }
  }
  return call >= 0 || out.request ? out : {};
}
