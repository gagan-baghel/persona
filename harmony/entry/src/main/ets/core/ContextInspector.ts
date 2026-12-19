// Inspection is a local snapshot. Keep transcript locators distinct from UI keys and never
// expand a folded transcript page or request additional data to fill a gap in a report.
import type { JsonObject, JsonValue, TranscriptItem } from './Domain';
import { legacyContextTag } from './WireCompatibility.ts';

export const contextPreviewLimit = 6000;
export const contextSegmentLimit = 80;
const scanLimit = 64000;
const inputLimit = 256;
const maxDepth = 8;
const maxParts = 16;
const bucketNames: string[] = ['system_and_rules', 'tools_and_mcp', 'persona_context', 'turns_and_outputs'];

export type ContextSourceKind = 'system' | 'tools' | 'runtime' | 'context' | 'recovery' | 'user' | 'assistant' | 'tool' | 'other';
export interface ContextPreview {
  text: string;
  truncated: boolean;
}

function clip(text: string, room: number): string {
  if (room <= 0) return '';
  if (text.length <= room) return text;
  const last = text.charCodeAt(room - 1);
  return text.slice(0, last >= 0xd800 && last <= 0xdbff ? room - 1 : room);
}

function textOf(value: JsonValue | undefined): string {
  return typeof value === 'string' ? value : '';
}

function recordOf(value: JsonValue | undefined): JsonObject | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as JsonObject : undefined;
}

// Bound the walk before serialization. Large strings, deep containers, repeated references
// and arrays with many small elements all share one budget per preview.
class InputPreview {
  text: string = '';
  truncated: boolean = false;
  private visited: number = 0;
  private ancestors: Set<Object> = new Set<Object>();

  private append(s: string): void {
    const part = clip(s, contextPreviewLimit - this.text.length);
    this.text += part;
    if (part.length < s.length) this.truncated = true;
  }

  write(v: JsonValue | undefined, depth: number): void {
    if (this.truncated || this.text.length >= contextPreviewLimit || ++this.visited > inputLimit || depth > maxDepth) {
      this.truncated = true;
      return;
    }
    if (v === null || typeof v !== 'object') {
      const sample = typeof v === 'string' ? clip(v, contextPreviewLimit) : v;
      this.append(JSON.stringify(sample) || 'null');
      if (typeof v === 'string' && v.length > contextPreviewLimit) this.truncated = true;
      return;
    }
    if (this.ancestors.has(v)) { this.truncated = true; return; }
    this.ancestors.add(v);
    if (Array.isArray(v)) {
      this.append('[');
      const values = v as JsonValue[];
      for (let i = 0; i < values.length && !this.truncated; i++) {
        if (this.visited >= inputLimit) { this.truncated = true; break; }
        if (i) this.append(', ');
        this.write(values[i], depth + 1);
      }
      this.append(']');
    } else {
      this.append('{');
      const data = v as JsonObject;
      const keys = Object.keys(data);
      for (let i = 0; i < keys.length && !this.truncated; i++) {
        if (this.visited >= inputLimit) { this.truncated = true; break; }
        if (i) this.append(', ');
        const key = keys[i];
        this.append(JSON.stringify(clip(key, contextPreviewLimit)) + ': ');
        if (this.truncated || key.length > contextPreviewLimit) { this.truncated = true; break; }
        this.write(data[key], depth + 1);
      }
      this.append('}');
    }
    this.ancestors.delete(v);
  }
}

export function contextPayloadPreview(value: JsonValue | undefined): ContextPreview {
  if (typeof value === 'string') return { text: clip(value, contextPreviewLimit), truncated: value.length > contextPreviewLimit };
  const result = new InputPreview();
  result.write(value, 0);
  return { text: result.text, truncated: result.truncated };
}

export class ContextSource {
  key: string;
  kind: ContextSourceKind;
  title: string = '';
  itemId: string = '';
  lineId: string = '';
  weight: number = 0;
  tokens: number | null = null;
  bucket: number = -1;
  truncated: boolean = false;
  private parts: string[] = [];
  private remaining: number = contextPreviewLimit;
  number: number = 0;

  constructor(key: string, kind: ContextSourceKind) {
    this.key = key;
    this.kind = kind;
  }

  add(text: string, characters: number = text.length): void {
    this.weight += characters;
    if (!text) return;
    const separator = this.parts.length ? 2 : 0;
    if (this.parts.length >= maxParts || this.remaining <= separator) { this.truncated = true; return; }
    const part = clip(text, this.remaining - separator);
    if (part.length < text.length) this.truncated = true;
    if (part) this.parts.push(part);
    this.remaining -= part.length + separator;
  }

  preview(): ContextPreview {
    return { text: this.parts.join('\n\n'), truncated: this.truncated };
  }

  hasPayload(): boolean { return this.parts.length > 0; }
}

export class ContextBucket {
  key: string;
  tokens: number | null = null;
  weight: number = 0;
  segments: ContextSource[] = [];
  constructor(key: string) { this.key = key; }

  add(source: ContextSource): void {
    this.weight += source.weight;
    if (this.segments.length < contextSegmentLimit) {
      this.segments.push(source);
      return;
    }
    if (this.segments.length === contextSegmentLimit) {
      const remaining = new ContextSource(this.key + '-rest', 'other');
      remaining.bucket = source.bucket;
      this.segments.push(remaining);
    }
    this.segments[contextSegmentLimit].weight += source.weight;
  }

  allocate(): void {
    if (this.tokens === null) return;
    let accumulated = 0, assigned = 0;
    for (const segment of this.segments) {
      accumulated += segment.weight;
      const end = this.weight > 0 ? Math.round(this.tokens * accumulated / this.weight) : 0;
      segment.tokens = end - assigned;
      assigned = end;
    }
  }
}

export class ContextInspection {
  buckets: ContextBucket[] = bucketNames.map((name: string) => new ContextBucket(name));
  top: ContextSource[] = [];
  window: number = 0;
  occupied: number = 0;
  free: number | null = null;
  threshold: number | null = null;
  limited: boolean = false;
  partial: boolean = false;
  reported: boolean = false;

  contains(source: ContextSource): boolean {
    return this.top.includes(source) || !!this.buckets[source.bucket]?.segments.includes(source);
  }

  include(index: number, source: ContextSource): void {
    source.bucket = index;
    this.buckets[index].add(source);
    if (this.buckets[index].segments.length > contextSegmentLimit) this.limited = true;
    if (index === 3) this.rank(source);
  }

  rank(source: ContextSource): void {
    if (!source.weight) return;
    const old = this.top.indexOf(source);
    if (old >= 0) this.top.splice(old, 1);
    const position = this.top.findIndex((s: ContextSource) => s.weight < source.weight);
    this.top.splice(position < 0 ? this.top.length : position, 0, source);
    if (this.top.length > 5) this.top.pop();
  }
}

// Two possible owners for the same ID do not constitute a reliable jump target.
export function registerContextLine(locations: Map<string, string>, id: string, line: string): void {
  if (!id) return;
  const prior = locations.get(id);
  locations.set(id, prior !== undefined && prior !== line ? '' : line);
}

const leading = new RegExp('^\\s*<(persona-context|' + legacyContextTag + ')\\b([^>]*)>([\\s\\S]*?)<\\/\\1>\\s*');
function separateContext(text: string, source: ContextSource, view: ContextInspection): number {
  const sample = text.slice(0, scanLimit);
  let cursor = 0;
  for (let n = 0; n < contextSegmentLimit; n++) {
    const match = leading.exec(sample.slice(cursor));
    if (!match) break;
    const recovery = /\bkind=["']compaction-recovery["']/.test(match[2]);
    const block = new ContextSource(source.key + '-context-' + n, recovery ? 'recovery' : 'context');
    block.title = clip(/\btitle="([^"]*)"/.exec(match[2])?.[1] || '', 160);
    block.itemId = source.itemId;
    block.lineId = source.lineId;
    block.add(match[0]);
    view.include(2, block);
    cursor += match[0].length;
    if (n === contextSegmentLimit - 1) view.limited = true;
  }
  if (text.length > scanLimit) view.limited = true;
  return cursor;
}

function count(value: JsonValue | undefined): number | null {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null;
}

function allocate(view: ContextInspection, data: JsonObject): void {
  const raw = recordOf(data.context_breakdown);
  const report = raw && (raw.source === 'exact' || raw.source === 'estimated') ? raw : undefined;
  const system = count(report?.system_and_rules), tools = count(report?.tools_and_mcp);
  const conversation = count(report?.conversation), outputs = count(report?.tool_outputs);
  const capacity = count(data.context_window) || 0;
  view.window = capacity;
  view.threshold = count(report?.auto_compact_threshold) || null;
  view.free = count(report?.free);
  const counts: Array<number | null> = [system, tools, conversation, outputs];
  const known = counts.filter((v: number | null) => v !== null).length;
  view.reported = known > 0;
  view.partial = known !== counts.length;
  const history = (conversation || 0) + (outputs || 0);
  const injected = view.buckets[2].weight;
  // The conversation count already includes injected context. Never add it a second time.
  const persona = injected > 0 && conversation !== null ?
    Math.min(conversation, Math.round(history * injected / (injected + view.buckets[3].weight))) : null;
  counts[2] = persona;
  counts[3] = conversation === null && outputs === null ? null : history - (persona || 0);
  view.buckets.forEach((b: ContextBucket, index: number) => {
    b.tokens = view.reported ? counts[index] : b.weight > 0 ? Math.ceil(b.weight / 4) : null;
    view.occupied += b.tokens || 0;
    // Keep unobservable runtime content explicit. An estimate never manufactures a payload.
    if ((index < 2 && (b.tokens === null || b.tokens * 4 > b.weight)) || (b.tokens && b.weight === 0)) {
      const missing = new ContextSource(b.key + '-unknown', 'runtime');
      missing.bucket = index;
      missing.weight = Math.max(0, (b.tokens || 0) * 4 - b.weight);
      b.weight += missing.weight;
      b.segments.unshift(missing);
    }
    b.allocate();
  });
  for (const item of view.top) {
    const b = view.buckets[item.bucket];
    if (b.tokens !== null && item.tokens === null && b.weight > 0) item.tokens = Math.round(b.tokens * item.weight / b.weight);
  }
  if (view.free === null && capacity > 0 && view.reported) {
    const used = view.partial ? Math.max(view.occupied, count(data.context_tokens) || 0) : view.occupied;
    view.free = Math.max(0, capacity - used);
  }
}

function omitted(item: TranscriptItem): boolean {
  return item.withdrawn === true || !!item.supervision_user || !!item.fold || !!item.wake ||
    item.kind === 'thinking' || item.kind === 'image' || item.kind === 'turn_duration' ||
    typeof item.model_switch === 'string' || item.hidden === true || item.secret === true;
}

/** Call once, on explicit inspection. The caller restricts the snapshot to displayed transcript rows. */
export function buildContextInspector(items: readonly TranscriptItem[], data: JsonObject,
  locations: Map<string, string>, hasOlder: boolean = false): ContextInspection {
  const view = new ContextInspection();
  view.limited = hasOlder;
  const calls = new Map<string, ContextSource>();
  const privateCalls = new Set<string>();
  const names = new Set<string>();
  let ordinal = 0, users = 0, answers = 0;
  for (const item of items) {
    const callId = textOf(item.tool_use_id) || textOf(item.toolUseId);
    const use = item.kind === 'tool_use', result = item.kind === 'tool_result';
    const name = clip(textOf(item.tool_name) || textOf(item.tool), 160);
    if (use && callId) calls.delete(callId);
    if (use && (omitted(item) || !locations.has(item.id) || /(?:^|[._])secret_(?:run|store|read|get)$/i.test(name))) {
      if (callId) privateCalls.add(callId);
      continue;
    }
    if (omitted(item) || !locations.has(item.id) || (result && privateCalls.has(callId))) continue;
    const text = textOf(item.text);
    const owner = result && callId ? calls.get(callId) : undefined;
    if (owner) {
      owner.add(text);
      const turns = view.buckets[3];
      turns.weight += text.length;
      if (!turns.segments.includes(owner)) turns.segments[contextSegmentLimit].weight += text.length;
      view.rank(owner);
      continue;
    }
    const recovery = item.kind === 'recap' || !!item.compact;
    const context = !!item.injected || recovery;
    if (!use && !result && !context && item.kind !== 'text' && item.kind !== 'notice') continue;
    const kind: ContextSourceKind = context ? (recovery ? 'recovery' : 'context') :
      (use || result) ? 'tool' : item.role === 'system' ? 'system' : item.role === 'assistant' ? 'assistant' : 'user';
    const entry = new ContextSource('source-' + ordinal++, kind);
    if (kind === 'user') entry.number = ++users;
    if (kind === 'assistant') entry.number = ++answers;
    entry.itemId = item.id;
    entry.lineId = locations.get(item.id) || '';
    if (context) {
      const injection = recordOf(item.injected);
      entry.title = clip(textOf(injection?.title), 160);
      entry.add(text || [textOf(injection?.line), textOf(injection?.detail)].filter((s: string) => !!s).join('\n'));
      if (entry.weight) view.include(2, entry);
      continue;
    }
    if (use) {
      entry.title = name;
      if (name && names.size < contextSegmentLimit) names.add(name);
      if (callId) calls.set(callId, entry);
    }
    const start = item.kind === 'text' && item.role === 'user' ? separateContext(text, entry, view) : 0;
    entry.add(text.slice(start, start + contextPreviewLimit + 1), text.length - start);
    const input = item.tool_input ?? item.input;
    if (use && input !== undefined && input !== null) {
      const sample = contextPayloadPreview(input);
      entry.add(sample.text);
      entry.truncated = entry.truncated || sample.truncated;
    }
    if (entry.weight || use) view.include(kind === 'system' ? 0 : 3, entry);
  }
  allocate(view, data);
  if (names.size) {
    const tools = new ContextSource('observed-tools', 'tools');
    tools.bucket = 1;
    tools.add(Array.from(names).join('\n'));
    view.buckets[1].segments.push(tools);
  }
  return view;
}
