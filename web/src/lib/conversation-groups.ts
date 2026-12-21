// The sidebar's groups of Persona chats (#25940), drawn like a browser's tab groups. A group is a tag: a chat is in the
// group "planning" when it carries the tag "planning", and a chat carrying several group tags is in the first group in
// the list's order (the hub's convtags.GroupOf; rows carry no group of their own). The list, its order and its colors
// are the hub's `conversation_groups`; a hub without them leaves the sidebar with the filter entries as plain groups.
import { useSyncExternalStore } from "react";
import type { AssistantInfo, ConversationGroup, ConversationGroupColor, Session } from "./types";

/** In the order the clients show them; the hub's assistantwire.ConversationGroupColors. */
export const GROUP_COLORS: readonly ConversationGroupColor[] = ["gray", "blue", "green", "amber", "orange", "pink", "purple", "teal"];

/** The most groups the hub keeps (convtags.GroupsMax). */
export const GROUPS_MAX = 20;

export interface ConversationTagGroup<T extends Pick<Session, "tags"> = Session> {
  tag: string;
  color: ConversationGroupColor;
  items: T[];
}

/** Whether the hub admits atomic group mutations. Older hubs can still expose the filter projection below, but remain read-only. */
export function groupsSupported(assistant: Pick<AssistantInfo, "conversation_groups_conditional" | "conversation_groups"> | null | undefined): boolean {
  return assistant?.conversation_groups_conditional === true;
}

/** A saved list wins, including []. Unset settings on a conditional manager must match convtags.Groups exactly:
 * take the first 20 filter entries unchanged, in order. Older managers keep their display-only filter projection. */
export function conversationGroups(assistant: Pick<AssistantInfo, "conversation_groups" | "conversation_tag_filters" | "conversation_groups_conditional"> | null | undefined): ConversationGroup[] {
  if (!assistant) return [];
  if (Array.isArray(assistant.conversation_groups)) return assistant.conversation_groups;
  const out: ConversationGroup[] = [];
  const conditional = groupsSupported(assistant);
  for (const raw of assistant.conversation_tag_filters ?? []) {
    const tag = conditional ? raw : raw.trim();
    if (!conditional && (!tag || out.some((g) => g.tag === tag))) continue;
    out.push({ tag, color: nextGroupColor(out) });
    if (conditional && out.length === GROUPS_MAX) break;
  }
  return out;
}

export function sameGroups(a: readonly ConversationGroup[], b: readonly ConversationGroup[]): boolean {
  return a.length === b.length && a.every((g, i) => g.tag === b[i].tag && g.color === b[i].color);
}

/** The color a new group takes: the first one no group has, from blue on and gray last (the hub's nextColor). */
export function nextGroupColor(groups: readonly Pick<ConversationGroup, "color">[]): ConversationGroupColor {
  for (let i = 0; i < GROUP_COLORS.length; i++) {
    const color = GROUP_COLORS[(i + 1) % GROUP_COLORS.length];
    if (!groups.some((g) => g.color === color)) return color;
  }
  return GROUP_COLORS[(groups.length + 1) % GROUP_COLORS.length];
}

/**
 * Partitions conversations into the groups (in list order) and the ungrouped rest, keeping the input order (the user's
 * `conversation_order` or activity time). A chat carrying several group tags joins only the first, so no chat is drawn twice.
 */
export function groupConversations<T extends Pick<Session, "tags">>(
  conversations: readonly T[],
  groups: readonly ConversationGroup[],
): { groups: ConversationTagGroup<T>[]; ungrouped: T[] } {
  if (groups.length === 0) return { groups: [], ungrouped: conversations.slice() };
  const out: ConversationTagGroup<T>[] = groups.map((g) => ({ tag: g.tag, color: g.color, items: [] }));
  const ungrouped: T[] = [];
  for (const conv of conversations) {
    const group = out.find((g) => conv.tags?.includes(g.tag));
    (group?.items ?? ungrouped).push(conv);
  }
  return { groups: out, ungrouped };
}

/** Collision-free browser-local fold key for a group (`fold:tag-group:<encoded-tag>`). */
export function tagGroupFoldKey(tag: string): string {
  return `tag-group:${encodeURIComponent(tag)}`;
}

// Display only. Neither an in-flight write nor its cleanup patches the assistant body used by ETag/304 and offline caches.
export interface GroupPreview {
  profile?: AssistantInfo;
  groups?: ConversationGroup[];
  tags: ReadonlyMap<string, string[]>;
}
export interface GroupTagChange { id: string; tags: string[] }
const empty: GroupPreview = { tags: new Map() };
let preview = empty;
const listeners = new Set<() => void>();
function publish(next: GroupPreview) {
  preview = next;
  for (const fn of listeners) fn();
}
const subscribe = (fn: () => void) => {
  listeners.add(fn);
  return () => listeners.delete(fn);
};

const groupSnapshots = new WeakMap<AssistantInfo, object>();
const groupSnapshot = (profile: AssistantInfo) => groupSnapshots.get(profile) ?? profile;

export function withRuntimeConversations(profile: AssistantInfo, conversations: Session[]): AssistantInfo {
  const next = { ...profile, conversations };
  if (conversations.length === profile.conversations.length && conversations.every((row, index) => {
    const before = profile.conversations[index];
    return row === before || (row.machine_id === before.machine_id && row.session_id === before.session_id
      && row.manager === before.manager && row.assistant === before.assistant && row.origin === before.origin
      && row.archived === before.archived && row.deleted === before.deleted && sameTags(row.tags, before.tags));
  })) {
    const snapshot = groupSnapshots.get(profile) ?? {};
    groupSnapshots.set(profile, snapshot);
    groupSnapshots.set(next, snapshot);
  }
  return next;
}

export function sameGroupProfile(profile: AssistantInfo, current: AssistantInfo) {
  return groupSnapshot(profile) === groupSnapshot(current);
}

export const groupPreview = (profile: AssistantInfo | null | undefined) =>
  profile && preview.profile && sameGroupProfile(profile, preview.profile) ? preview : empty;
export function useGroupPreview(profile: AssistantInfo | null | undefined) {
  const read = () => groupPreview(profile);
  return useSyncExternalStore(subscribe, read, read);
}
export function clearGroupPreview() {
  if (preview !== empty) publish(empty);
}

/** Only one group write is displayed per profile. Its cleanup must never clear a replacement operation's preview. */
export function previewGroupWrite(profile: AssistantInfo, groups: ConversationGroup[] | undefined, rows: readonly GroupTagChange[]) {
  const own: GroupPreview = { profile, groups, tags: new Map(rows.map(({ id, tags }) => [id, tags])) };
  publish(own);
  return () => { if (preview === own) publish(empty); };
}

/** The list with the waiting tags drawn in; a row the hub already agrees with keeps its object (memoized rows). */
export function withPendingTags<T extends Pick<Session, "session_id" | "tags">>(list: readonly T[], waiting: ReadonlyMap<string, string[]>): readonly T[] {
  if (waiting.size === 0) return list;
  return list.map((c) => {
    const tags = waiting.get(c.session_id);
    return tags && !sameTags(c.tags, tags) ? { ...c, tags } : c;
  });
}

export function sameTags(a: readonly string[] | undefined, b: readonly string[] | undefined): boolean {
  const x = a ?? [], y = b ?? [];
  return x.length === y.length && x.every((t, i) => t === y[i]);
}
