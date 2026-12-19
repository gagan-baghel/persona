import type { ClientModel } from './ClientModel';
import { ResourceRow, Wire } from './Wire';
import { searchHitRanges } from '../core/PhoneSearchExcerpt';
import {
  ARCHIVE_SEARCH_FEATURE,
  ASSISTANT_SEARCH_FEATURE,
  ASSISTANT_SEARCH_LIMIT,
  RUNTIME_SEARCH_FEATURE,
  RUNTIME_SEARCH_PAGE_SIZE,
  assistantSearchPath,
  parseRuntimeSessionSearchAnswer,
  runtimeAgentSearchPath
} from '../core/AssistantSearch';

export class PhoneChatMatch {
  row: ResourceRow;
  subtitle: string;
  hitId: string;
  ranges: number[][];
  archived: boolean;
  constructor(row: ResourceRow, subtitle: string, hitId: string = '', ranges: number[][] = [], archived: boolean = false) {
    this.row = row;
    this.subtitle = subtitle;
    this.hitId = hitId;
    this.ranges = ranges;
    this.archived = archived || Wire.bool(row.data(), 'archived');
  }
}

function lastText(row: ResourceRow): string {
  return Wire.text(row.data(), 'last_text') || row.detail;
}
function newer(a: ResourceRow, b: ResourceRow): number {
  const date = (r: ResourceRow): number => Date.parse(Wire.text(r.data(), 'updated_at') || Wire.text(r.data(), 'last_at')) || 0;
  return date(b) - date(a);
}
export function localChatMatches(rows: ResourceRow[], term: string, agents: boolean): PhoneChatMatch[] {
  const words = term.trim().toLowerCase().split(/\s+/).filter((v: string) => !!v);
  return rows.filter((r: ResourceRow) => {
    const data = r.data();
    if (Wire.bool(data, 'archived') || agents && (Wire.bool(data, 'is_subagent') || Wire.bool(data, 'assistant'))) return false;
    const text = [r.title, lastText(r), agents ? r.path + ' ' + r.machine : ''].join(' ').toLowerCase();
    return words.every((word: string) => text.includes(word));
  }).sort(newer).map((r: ResourceRow) => new PhoneChatMatch(r, lastText(r) || (agents ? r.path : '')));
}

@ObservedV2
export class PhoneSearchIndex {
  @Trace matches: PhoneChatMatch[] = [];
  @Trace partial: boolean = false;
  @Trace busy: boolean = false;
  @Trace failed: boolean = false;
  private revision: number = 0;
  private timer: number = -1;

  close(): void {
    this.revision++;
    if (this.timer >= 0) clearTimeout(this.timer);
    this.timer = -1; this.matches = []; this.busy = false; this.partial = false; this.failed = false;
  }
  schedule(model: ClientModel, input: string, agents: boolean): void {
    this.close();
    const term = input.trim();
    if (!term || !model.connected) return;
    const feature = agents ? RUNTIME_SEARCH_FEATURE : ASSISTANT_SEARCH_FEATURE;
    if (!model.features.includes(feature)) return;
    const rev = this.revision, scope = model.scope(), epoch = model.connectionGeneration();
    this.busy = true;
    this.timer = setTimeout(() => {
      this.timer = -1;
      if (agents) {
        this.lookupAgents(model, term, rev, epoch, scope);
      } else {
        this.lookup(model, term, rev, epoch, scope);
      }
    }, 200);
  }
  private async lookup(model: ClientModel, q: string, rev: number, epoch: number, scope: string): Promise<void> {
    const current = (): boolean => rev === this.revision && model.owns(epoch, scope);
    if (!current()) return;
    const includeArchived = model.features.includes(ARCHIVE_SEARCH_FEATURE);
    try {
      const res = await model.repo().call(assistantSearchPath(q, ASSISTANT_SEARCH_LIMIT, includeArchived));
      if (!current()) return;
      const found: PhoneChatMatch[] = [];
      for (const v of Wire.rows(res, 'results')) {
        const id = Wire.text(v, 'session_id'), machine = Wire.text(v, 'machine_id');
        if (!id || !machine) continue;
        const row = model.conversations.find((r: ResourceRow) => r.id === id && r.machine === machine) || ResourceRow.from(v, 'conversation');
        if (!model.conversations.includes(row)) {
          row.id = id; row.machine = machine; row.session = id;
          row.manager = model.profile.manager; row.group = model.profile.id;
        }
        const hit = Wire.rows(v, 'hits')[0];
        const archived = Wire.bool(v, 'archived') || Wire.bool(row.data(), 'archived');
        found.push(new PhoneChatMatch(
          row,
          hit ? Wire.text(hit, 'snippet') : lastText(row),
          hit ? Wire.text(hit, 'item_id') : '',
          hit ? searchHitRanges(hit['ranges']) : [],
          archived
        ));
      }
      this.matches = found;
      this.partial = Wire.bool(res, 'partial');
    } catch (err) {
      if (current()) {
        const reason = (err as Error).message;
        this.failed = reason !== 'unsupported' && reason !== 'not_found' && reason !== 'unsupported_feature';
      }
    } finally { if (current()) this.busy = false; }
  }
  private async lookupAgents(model: ClientModel, q: string, rev: number, epoch: number, scope: string): Promise<void> {
    const current = (): boolean => rev === this.revision && model.owns(epoch, scope);
    if (!current()) return;
    const includeArchived = model.features.includes(ARCHIVE_SEARCH_FEATURE);
    try {
      const path = runtimeAgentSearchPath(q, RUNTIME_SEARCH_PAGE_SIZE, includeArchived);
      const res = await model.repo().call(path);
      if (!current()) return;
      const parsed = parseRuntimeSessionSearchAnswer(res);
      if (!parsed) {
        this.matches = [];
        this.partial = false;
        this.failed = true;
        return;
      }
      const found: PhoneChatMatch[] = [];
      for (const item of parsed.hits) {
        const row = item.archived
          ? model.mergeArchivedSearchRow(item)
          : (model.directorySessions.find((r: ResourceRow) =>
              r.machine === item.machine_id && (r.session || r.id) === item.session_id) ||
              model.mergeArchivedSearchRow(item));
        const ev = item.evidence;
        let subtitle = lastText(row) || item.cwd || '';
        let ranges: number[][] = [];
        if (ev) {
          const text = ev.before + ev.match + ev.after;
          subtitle = text;
          if (ev.match.length > 0) {
            ranges = [[ev.before.length, ev.before.length + ev.match.length]];
          }
        }
        found.push(new PhoneChatMatch(row, subtitle, '', ranges, item.archived));
      }
      this.matches = found;
      this.partial = parsed.has_more;
    } catch (err) {
      if (current()) {
        const reason = (err as Error).message;
        this.failed = reason !== 'unsupported' && reason !== 'not_found' && reason !== 'unsupported_feature';
      }
    } finally { if (current()) this.busy = false; }
  }
}

export function mergeChatMatches(local: PhoneChatMatch[], remote: PhoneChatMatch[]): PhoneChatMatch[] {
  const result = local.slice();
  for (const hit of remote) {
    const sid = hit.row.session || hit.row.id;
    const i = result.findIndex((v: PhoneChatMatch) => (v.row.session || v.row.id) === sid && v.row.machine === hit.row.machine);
    if (i < 0) result.push(hit);
    else if (hit.subtitle) {
      result[i] = new PhoneChatMatch(result[i].row, hit.subtitle, hit.hitId, hit.ranges, hit.archived || result[i].archived);
    }
  }
  return result;
}
