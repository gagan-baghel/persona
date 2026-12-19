// The whole document of /kb/selection. Edits retain history and untouched optional fields.
export const MESSAGE_RULES = ["mentions", "mine", "dm", "group", "bot", "official", "muted", "collapsed", "done"] as const;
export const DOC_RULES = ["mentions", "comment_mentions", "authored", "viewed"] as const;
/** Legal per-source override keys: connector ids and manifest archive_sources (mirrors the Go validator). */
export const SOURCE_KEY_PATTERN = /^[a-z][a-z0-9]*$/;
export interface SelectionRule {
  on: boolean;
  days: number | null;
  attachment_days?: number | null;
  include_all?: boolean | null;
  context?: number | null;
}
/** One source's per-rule overrides: rule name -> complete rule value for that source. */
export type MessageSourceRules = Record<string, SelectionRule>;
export interface SelectionRules {
  order: string[][];
  rules: Record<string, SelectionRule>;
  /** Per-source chat-rule overrides keyed by source id then rule name (messages only); absent when unset. */
  sources?: Record<string, MessageSourceRules> | null;
}
export interface SelectionItem {
  source: string;
  kind: "chat" | "doc";
  id: string;
  name?: string;
  read: boolean;
  store: boolean;
  days: number | null;
}
export interface KBSelection {
  version: number;
  messages: SelectionRules;
  docs: SelectionRules;
  items: SelectionItem[] | null;
  history: Record<string, { back_days: number | null }> | null;
}
export interface SelectionCandidates {
  source: string;
  cached?: boolean;
  chats: { id: string; name: string; source: string }[];
}

/** One source of GET /api/v1/kb/selection/sources (the manager-advertised importable sources, K2b #16266). */
export interface SelectionSource {
  id: string;
  history_anchors?: boolean;
}

/** The manager's advertisement of which chat sources the history import can read now. */
export interface SelectionSources {
  available: boolean;
  reason?: string;
  sources: SelectionSource[];
}

/** A connector row as the source selector needs it (the HubConnector shape is a superset). */
export interface ChatSourceConnector {
  id: string;
  manager?: string;
  capabilities?: string[];
}

/**
 * The chat sources the Add-chat picker lists. The manager advertisement is authoritative when the hub
 * sends it: it names exactly the sources the importer can read, and `available: false` empties the list
 * so the picker says the import is unavailable instead of guessing from capabilities. An older hub does
 * not send the advertisement (the call 404s); the caller passes `null` and the picker keeps the legacy
 * check for connectors declaring the `history` capability, filtered to the selected manager.
 */
export function selectChatSources<T extends ChatSourceConnector>(
  connectors: T[],
  manager: string,
  defaultManagerId: string,
  advertised: SelectionSources | null,
): T[] {
  const owned = connectors.filter((c) => (c.manager ?? defaultManagerId) === manager);
  if (advertised === null) {
    return owned.filter((c) => c.capabilities?.includes("history"));
  }
  if (!advertised.available) return [];
  const ids = new Set(advertised.sources.map((s) => s.id));
  return owned.filter((c) => ids.has(c.id));
}

/** Whether an unknown JSON answer is the manager's sources advertisement (a newer/older shape otherwise). */
export function isSelectionSources(value: unknown): value is SelectionSources {
  if (!value || typeof value !== "object") return false;
  const v = value as Partial<SelectionSources>;
  return typeof v.available === "boolean" && Array.isArray(v.sources)
    && v.sources.every((s) => !!s && typeof s === "object" && typeof (s as SelectionSource).id === "string");
}

export const selectionItemKey = (item: Pick<SelectionItem, "source" | "kind" | "id">): string => JSON.stringify([item.source, item.kind, item.id]);
const daysValid = (n: unknown): boolean => n === null || (typeof n === "number" && Number.isInteger(n) && n >= 1 && n <= 36500);

/** One chat rule's field bounds, shared by global rules and per-source overrides (mirrors kb.checkMessageRule). */
function validMessageRule(name: string, r: unknown): r is SelectionRule {
  if (!r || typeof r !== "object") return false;
  const rule = r as SelectionRule;
  if (typeof rule.on !== "boolean" || !daysValid(rule.days) || !daysValid(rule.attachment_days ?? null)) return false;
  if (rule.include_all != null && (name !== "mentions" || typeof rule.include_all !== "boolean")) return false;
  if (rule.context != null && (name !== "mine" || !Number.isInteger(rule.context) || (rule.context as number) < 0 || (rule.context as number) > 200)) return false;
  return true;
}

/**
 * The rule that applies to a source: the source's override when it names the rule, else the global rule.
 * This is the Web mirror of kb.Selection.EffectiveMessageRule; the server is the authoritative resolver.
 */
export function effectiveMessageRule(messages: SelectionRules, source: string, name: string): SelectionRule {
  return messages.sources?.[source]?.[name] ?? messages.rules[name];
}

/** Validate the optional messages.sources map with the same boundaries as the Go validator. */
function validSourceOverrides(sources: unknown): boolean {
  if (sources === undefined || sources === null) return true;
  if (typeof sources !== "object" || Array.isArray(sources)) return false;
  for (const [source, rules] of Object.entries(sources as Record<string, unknown>)) {
    if (!SOURCE_KEY_PATTERN.test(source)) return false;
    if (!rules || typeof rules !== "object" || Array.isArray(rules) || Object.keys(rules).length === 0) return false;
    for (const [name, rule] of Object.entries(rules as Record<string, unknown>)) {
      if (!MESSAGE_RULES.includes(name as (typeof MESSAGE_RULES)[number]) || !validMessageRule(name, rule)) return false;
    }
  }
  return true;
}

/** Refuse unsupported/malformed reads, rather than enable a save of invented defaults. */
export function validSelection(value: unknown): value is KBSelection {
  if (!value || typeof value !== "object") return false;
  const s = value as KBSelection;
  if (s.version !== 1 || (s.items !== null && !Array.isArray(s.items)) || (s.history !== null && (typeof s.history !== "object" || Array.isArray(s.history)))) return false;
  for (const [part, names] of [[s.messages, MESSAGE_RULES], [s.docs, DOC_RULES]] as const) {
    if (!part || !part.rules || !Array.isArray(part.order) || !part.order.length || part.order.some((l) => !Array.isArray(l) || !l.length)) return false;
    const flat = part.order.flat();
    if (flat.length !== names.length || new Set(flat).size !== names.length || names.some((n) => !flat.includes(n))) return false;
    if (Object.keys(part.rules).length !== names.length) return false;
    for (const name of names) {
      if (part === s.messages) {
        if (!validMessageRule(name, part.rules[name])) return false;
      } else {
        const r = part.rules[name];
        if (!r || typeof r.on !== "boolean" || !daysValid(r.days)) return false;
      }
    }
  }
  if (!validSourceOverrides(s.messages?.sources)) return false;
  const keys = new Set<string>();
  for (const item of s.items ?? []) {
    if (!item || typeof item.source !== "string" || !item.source || typeof item.id !== "string" || !item.id || !["chat", "doc"].includes(item.kind) || typeof item.read !== "boolean" || typeof item.store !== "boolean" || (item.store && !item.read) || !daysValid(item.days)) return false;
    const key = selectionItemKey(item);
    if (keys.has(key)) return false;
    keys.add(key);
  }
  return Object.values(s.history ?? {}).every((h) => h && daysValid(h.back_days));
}

/** Group operations never put the implicit per-item tier in the reorderable rule levels. */
export function moveSelectionLevel(order: string[][], level: number, delta: -1 | 1): string[][] {
  const next = order.map((l) => [...l]);
  const to = level + delta;
  if (level >= 0 && to >= 0 && level < next.length && to < next.length) [next[level], next[to]] = [next[to], next[level]];
  return next;
}

export function groupSelectionRule(order: string[][], name: string, joinPrevious: boolean): string[][] {
  const next = order.map((l) => [...l]);
  const i = next.findIndex((l) => l.includes(name));
  if (i < 0 || (joinPrevious ? i === 0 : next[i].length === 1)) return next;
  next[i] = next[i].filter((n) => n !== name);
  if (joinPrevious) next[i - 1].push(name);
  else next.splice(i + 1, 0, [name]);
  return next.filter((l) => l.length);
}
