/** Sidebar presentation of assistantwire.ConversationGroup and the convtags membership rules. */
export type GroupColor = 'gray' | 'blue' | 'green' | 'amber' | 'orange' | 'pink' | 'purple' | 'teal';
export const GROUP_COLORS: GroupColor[] = ['gray', 'blue', 'green', 'amber', 'orange', 'pink', 'purple', 'teal'];
export const GROUPS_MAX = 20;
export interface ConversationGroup {
  readonly tag: string;
  readonly color: GroupColor;
}

export function makeConversationGroup(tag: string, color: GroupColor): ConversationGroup {
  return { tag, color };
}

export interface GroupSnapshot {
  readonly supported: boolean;
  readonly groups: ConversationGroup[];
}

export function nextGroupColor(groups: readonly ConversationGroup[]): GroupColor {
  for (let i = 1; i <= GROUP_COLORS.length; i++) {
    const color = GROUP_COLORS[i % GROUP_COLORS.length];
    if (!groups.some(group => group.color === color)) return color;
  }
  return GROUP_COLORS[(groups.length + 1) % GROUP_COLORS.length];
}

export function groupNameError(name: string): string {
  if (!name.trim()) return 'conversation_groups_name_required';
  return Array.from(name.trim()).length > 32 ? 'conversation_groups_too_long' : '';
}

/**
 * A writable group model requires both the atomic-write capability and a valid effective snapshot.
 * Older Hubs can still supply groups (or only tag filters) for display, but those projections are read-only.
 * A present `[]` is authoritative and must never be filled from `conversation_tag_filters`.
 */
export function readConversationGroups(profile: Record<string, Object>): GroupSnapshot {
  const raw = profile['conversation_groups'];
  const supported = profile['conversation_groups_conditional'] === true;
  if (raw === undefined || raw === null) {
    const groups: ConversationGroup[] = [];
    const filters = profile['conversation_tag_filters'];
    if (Array.isArray(filters)) {
      for (const item of filters as Object[]) {
        if (typeof item !== 'string') continue;
        const tag = item.trim();
        if (!groupNameError(tag) && !groups.some(group => group.tag === tag)) groups.push({ tag, color: nextGroupColor(groups) });
        if (groups.length === GROUPS_MAX) break;
      }
    }
    return { supported: false, groups };
  }
  if (!Array.isArray(raw) || raw.length > GROUPS_MAX) throw new Error('response_invalid');
  const groups: ConversationGroup[] = [];
  for (const item of raw as Object[]) {
    if (!item || typeof item !== 'object') throw new Error('response_invalid');
    const fields = item as Record<string, Object>;
    const tag = fields['tag'], color = fields['color'];
    if (typeof tag !== 'string' || groupNameError(tag) || tag !== tag.trim() ||
        !GROUP_COLORS.includes(color as GroupColor) || groups.some(group => group.tag === tag)) throw new Error('response_invalid');
    groups.push({ tag, color: color as GroupColor });
  }
  return { supported, groups };
}

export function conversationGroupOf(tags: readonly string[], groups: readonly ConversationGroup[]): string {
  return groups.find(group => tags.includes(group.tag))?.tag || '';
}

/** A move that would exceed ten tags fails atomically, including when the destination group is new. */
export function movedConversationTags(tags: readonly string[], groups: readonly ConversationGroup[], destination: string): string[] | undefined {
  const groupTags = new Set(groups.map(group => group.tag));
  const next = tags.filter(tag => tag === destination || !groupTags.has(tag));
  if (destination && !next.includes(destination)) next.push(destination);
  return next.length <= 10 ? next : undefined;
}

export interface GroupTagChoice {
  tag: string;
  count: number;
}

export interface SidebarGroup<Row> {
  group: ConversationGroup;
  rows: Row[];
}

export function sidebarGroups<Row>(rows: readonly Row[], groups: readonly ConversationGroup[], tagsOf: (row: Row) => string[]): SidebarGroup<Row>[] {
  const sections = groups.map((group): SidebarGroup<Row> => ({ group, rows: [] }));
  const byTag = new Map<string, SidebarGroup<Row>>();
  for (const section of sections) byTag.set(section.group.tag, section);
  for (const row of rows) byTag.get(conversationGroupOf(tagsOf(row), groups))?.rows.push(row);
  return sections;
}

/** Count other ungrouped chats that will join if this tag becomes a group, including a suggestion with zero others. */
export function groupTagChoices<Row>(rows: readonly Row[], groups: readonly ConversationGroup[], tagsOf: (row: Row) => string[],
  isTarget: (row: Row) => boolean): GroupTagChoice[] {
  const counts = new Map<string, number>();
  const names = new Set(groups.map(group => group.tag));
  for (const row of rows) {
    const tags = tagsOf(row);
    const joins = !isTarget(row) && !conversationGroupOf(tags, groups);
    for (const tag of new Set(tags)) {
      if (!names.has(tag) && !groupNameError(tag)) counts.set(tag, (counts.get(tag) || 0) + (joins ? 1 : 0));
    }
  }
  const choices: GroupTagChoice[] = [];
  counts.forEach((count: number, tag: string) => { choices.push({ tag, count }); });
  return choices.sort((left, right) => left.tag.localeCompare(right.tag));
}
