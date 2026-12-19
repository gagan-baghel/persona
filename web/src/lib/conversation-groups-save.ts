// All three sidebar group writes compare the action's exact list. Previews are for display only; the
// profile returned here is the fresh body that confirmed the result, never an optimistic copy or a receipt.
import { t } from "../i18n";
import { toast } from "../ui/atoms";
import { ApiError, enc, errorText } from "./api";
import { conversationGroups, groupPreview, groupsSupported, nextGroupColor, previewGroupWrite, sameGroups, sameTags, type GroupTagChange } from "./conversation-groups";
import { movedTags } from "./conversation-group-actions";
import { captureGroupWrite, groupWriteCurrent, scopeCurrent, type GroupWriteContext } from "./conversation-groups-scope";
import { MANAGER_HEADER } from "./manager-choice";
import { isNetworkFailure } from "./network-failure";
import { apiOp } from "./ops";
import { liveAssistantProfile, refreshAssistant } from "./store";
import type { AssistantInfo, ConversationGroup, ConversationGroupColor, Session } from "./types";

const submitted = new WeakSet<GroupWriteContext>();
type Mutation = {
  path: string;
  method: "PUT" | "POST";
  body: Record<string, unknown>;
  groups: readonly ConversationGroup[];
  /** A replacement, creation or rename must materialize the saved list, not just its filter projection. */
  savesList?: boolean;
  rows?: GroupTagChange[];
  matches?: (profile: AssistantInfo) => boolean;
};

/** Delivery and retryability are different: a manager can answer that delivery is unknown without inviting a retry. */
function unknownDelivery(error: unknown): boolean {
  if (error instanceof ApiError) return error.status !== 409 && error.body.delivered === "unknown";
  return isNetworkFailure(error);
}

async function write(action: GroupWriteContext, mutation: Mutation): Promise<AssistantInfo | undefined> {
  if (!groupWriteCurrent(action) || submitted.has(action) || groupPreview(action.profile).profile) return;
  submitted.add(action);
  const { scope, expected } = action;
  const { path, method, body, groups, rows = [] } = mutation;
  const listChanged = !sameGroups(expected, groups);
  const changeExpected = listChanged || (mutation.savesList && !Array.isArray(action.profile.conversation_groups))
    || rows.some(({ id, tags }) => !sameTags(action.profile.conversations.find(c => c.session_id === id)?.tags, tags));
  const clear = previewGroupWrite(action.profile, listChanged ? groups.map(g => ({ ...g })) : undefined, rows);
  try {
    if (!groupWriteCurrent(action)) return;
    let mayHaveCommitted = false;
    let failure: unknown;
    try {
      const answer = await apiOp<{ ok?: boolean; changed?: boolean; state?: string; delivered?: string }>(path, {
        opId: action.opId, method, json: { ...body, expected_conversation_groups: expected },
        token: scope.token, tokenOwner: scope.owner, headers: { [MANAGER_HEADER]: scope.manager },
        isAuthContextCurrent: () => groupWriteCurrent(action),
      });
      // A 202 receipt is inconclusive. Only the fresh, matching profile below can confirm it.
      mayHaveCommitted = answer?.state === "pending" || answer?.state === "unknown" || answer?.delivered === "unknown"
        || (answer?.ok === true && typeof answer.changed === "boolean" && (!changeExpected || answer.changed));
    } catch (error) {
      failure = error;
      mayHaveCommitted = unknownDelivery(error);
    }
    if (!scopeCurrent(scope)) return;
    // Even a refusal refreshes the display. Only an acknowledged write or an uncertain delivery can be confirmed.
    let confirmed: AssistantInfo | undefined;
    try {
      await refreshAssistant({ reconcile: {
        manager: scope.manager, current: () => scopeCurrent(scope),
        accept(profile) { confirmed = profile; },
      } });
    } catch { /* An unavailable read cannot authorize success or Undo. */ }
    if (!scopeCurrent(scope)) return;
    const profile = confirmed;
    if (mayHaveCommitted && profile && liveAssistantProfile(scope.owner) === profile && groupsSupported(profile)
      && (!mutation.savesList || Array.isArray(profile.conversation_groups)) && sameGroups(conversationGroups(profile), groups)
      && rows.every(({ id, tags }) => {
        const row = profile.conversations.find(c => c.session_id === id);
        return !!row && sameTags(row.tags, tags);
      }) && (!mutation.matches || mutation.matches(profile))) return profile;
    toast(failure && !mayHaveCommitted
      ? t(path.endsWith("/group") ? "conversation-groups.move_failed" : "conversation-groups.save_failed", { error: errorText(failure) })
      : t("conversation-groups.unconfirmed"), "error");
  } finally {
    clear();
  }
}

export function moveToGroup(action: GroupWriteContext, chat: Pick<Session, "session_id" | "tags">, group: string, color?: ConversationGroupColor) {
  const groups = action.expected;
  const created = !!group && !groups.some(g => g.tag === group);
  const chosen = color ?? nextGroupColor(groups);
  return write(action, {
    path: `/assistant/conversations/${enc(chat.session_id)}/group`, method: "PUT", body: created ? { group, color: chosen } : { group },
    savesList: created, groups: created ? [...groups, { tag: group, color: chosen }] : groups,
    rows: [{ id: chat.session_id, tags: movedTags(chat.tags, groups, group) }],
  });
}

export function saveGroups(action: GroupWriteContext, next: readonly ConversationGroup[]) {
  const groups = next.map(({ tag, color }) => ({ tag, color }));
  return write(action, { path: "/assistant/conversation-groups", method: "PUT", body: { conversation_groups: groups }, groups, savesList: true });
}

/** Undo restores exactly the pre-write list, conditional on the confirmed post-write profile and list. */
export async function ungroup(action: GroupWriteContext, tag: string) {
  const next = action.expected.filter(g => g.tag !== tag);
  if (next.length === action.expected.length) return;
  const confirmed = await saveGroups(action, next);
  const undo = confirmed && captureGroupWrite(confirmed, next, action.scope);
  if (undo) toast(t("conversation-groups.ungrouped", { name: tag }), "info", {
    label: t("conversation-groups.undo"), run: () => { void saveGroups(undo, action.expected); },
  });
}

/** The manager renames on all chats, in the group list and in the All chats filter entries in one operation. */
export function renameGroup(action: GroupWriteContext, from: string, to: string) {
  const renamed = (tags: readonly string[]) => [...new Set(tags.map(tag => tag === from ? to : tag))];
  const filters = action.profile.conversation_tag_filters;
  const nextFilters = filters?.includes(from) ? renamed(filters) : filters;
  return write(action, {
    path: "/assistant/conversation-groups/rename", method: "POST", body: { from, to },
    savesList: true, groups: action.expected.map(g => g.tag === from ? { ...g, tag: to } : g),
    rows: action.profile.conversations.flatMap(c => c.tags?.includes(from) ? [{ id: c.session_id, tags: renamed(c.tags) }] : []),
    matches: profile => (nextFilters == null ? profile.conversation_tag_filters == null
      : Array.isArray(profile.conversation_tag_filters) && sameTags(profile.conversation_tag_filters, nextFilters))
      && !profile.conversations.some(c => c.tags?.includes(from)),
  });
}
