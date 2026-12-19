import { ResourceRow, Wire } from './Wire';
import type {
  ConversationTray,
  ConversationTrayEntries,
  ConversationTrayEntry,
  ConversationTrayRow
} from './ConversationTrayWire';
import type { TraySyncDecision, TraySyncSnapshot } from './AssistantTrays';

type ReadArchive = (path: string) => Promise<Record<string, Object>>;

interface SessionRecordDataSource {
  data?: () => Record<string, Object>;
}

function sessionRecordData(rawOrRow: Object | undefined | null): Record<string, Object> {
  if (!rawOrRow || typeof rawOrRow !== 'object') return {};
  if (rawOrRow instanceof ResourceRow) return rawOrRow.data();
  const obj = rawOrRow as Record<string, Object>;
  const dataFn = obj['data'];
  if (typeof dataFn === 'function') {
    const src = rawOrRow as SessionRecordDataSource;
    const res = src.data ? src.data() : undefined;
    return res && typeof res === 'object' ? res : {};
  }
  return obj;
}

function sessionActivityToken(data: Record<string, Object>): string {
  return Wire.text(data, 'activity').trim() || Wire.text(data, 'state').trim();
}

/**
 * Mirrors server `IsUnanswerableClaudeBg` (`#26069`): a blocked headless `claude_bg` session
 * with zero pending interactions, neither terminal nor approve capability, and no active background work.
 */
export function isUnanswerableClaudeBg(rawOrRow: Object | undefined | null): boolean {
  const data = sessionRecordData(rawOrRow);
  if (!Object.keys(data).length) return false;
  if (Wire.text(data, 'source_kind').trim() !== 'claude_bg') return false;
  if (Wire.text(data, 'status').trim() !== 'blocked') return false;
  if (Wire.number(data, 'pending_interactions') !== 0) return false;
  const capabilities = Wire.object(data, 'capabilities');
  if (Wire.bool(capabilities, 'terminal') || Wire.bool(capabilities, 'approve')) return false;
  if (Wire.bool(data, 'starting') || Wire.text(data, 'state').trim() === 'working' || sessionActivityToken(data) === 'working') return false;
  if (Wire.bool(data, 'background_working') || Wire.bool(data, 'background_waiting')) return false;
  if (Wire.rows(data, 'background').length > 0 || Wire.number(data, 'background_count') > 0) return false;
  if (Wire.number(data, 'running_subagents') > 0 || Wire.rows(data, 'subagents').some((s: Record<string, Object>) => Wire.bool(s, 'running'))) return false;
  if (Wire.number(data, 'running_workflows') > 0 || Wire.rows(data, 'workflows').some((w: Record<string, Object>) => Wire.bool(w, 'running'))) return false;
  return true;
}

/** Whether archiving a session is currently blocked by active work (`#26069` exempts unanswerable `claude_bg`). */
export function isSessionArchiveBusy(rawOrRow: Object | undefined | null): boolean {
  const data = sessionRecordData(rawOrRow);
  const status = Wire.text(data, 'status').trim();
  const activity = sessionActivityToken(data);
  const unanswerable = isUnanswerableClaudeBg(data);
  return (
    Wire.bool(data, 'starting') ||
    status === 'working' ||
    activity === 'working' ||
    (!unanswerable && (status === 'blocked' || activity === 'needs_you')) ||
    Wire.bool(data, 'background_working') ||
    Wire.bool(data, 'background_waiting') ||
    Wire.number(data, 'pending_interactions') > 0 ||
    Wire.rows(data, 'background').length > 0 ||
    Wire.number(data, 'background_count') > 0 ||
    Wire.number(data, 'running_subagents') > 0 ||
    Wire.rows(data, 'subagents').some((s: Record<string, Object>) => Wire.bool(s, 'running')) ||
    Wire.number(data, 'running_workflows') > 0 ||
    Wire.rows(data, 'workflows').some((w: Record<string, Object>) => Wire.bool(w, 'running'))
  );
}

/** Whether closing a session is blocked (`closeBusy` keeps `blocked` / `needs_you` strict even for `claude_bg`). */
export function isSessionCloseBusy(rawOrRow: Object | undefined | null): boolean {
  const data = sessionRecordData(rawOrRow);
  const status = Wire.text(data, 'status').trim();
  const state = Wire.text(data, 'state').trim() || sessionActivityToken(data);
  const hasLoop = !!Wire.text(data, 'loop').trim() || Object.keys(Wire.object(data, 'loop')).length > 0;
  return (
    isSessionArchiveBusy(data) ||
    status === 'blocked' ||
    state === 'needs_you' ||
    hasLoop ||
    Wire.rows(data, 'queued').length > 0 ||
    Wire.rows(data, 'ports').length > 0
  );
}

/** Whether a non-assistant session can be archived (`#26069`). */
export function canArchiveSessionRecord(rawOrRow: Object | undefined | null): boolean {
  const data = sessionRecordData(rawOrRow);
  if (!Object.keys(data).length) return false;
  if (Wire.bool(data, 'assistant') || Wire.bool(data, 'archived') || Wire.bool(data, 'deleted')) return false;
  return !isSessionArchiveBusy(data);
}

/** Whether a non-assistant session can be deleted (`#26069` allows unanswerable blocked `claude_bg`). */
export function canDeleteSessionRecord(rawOrRow: Object | undefined | null): boolean {
  const data = sessionRecordData(rawOrRow);
  if (!Object.keys(data).length) return false;
  if (Wire.bool(data, 'assistant') || Wire.bool(data, 'starting') || Wire.bool(data, 'deleted')) return false;
  const status = Wire.text(data, 'status').trim();
  return ['offline', 'done', 'idle', 'unknown', 'interrupted'].includes(status) || isUnanswerableClaudeBg(data);
}

export interface OptimisticArchiveResult {
  readonly rows: ResourceRow[];
  readonly changed: boolean;
}

/** Optimistically flips `archived` on matching machine/session rows until the next Hub snapshot agrees (#26006). */
export function applyOptimisticArchivedToRows(
  rows: readonly ResourceRow[],
  machineId: string,
  sessionId: string,
  archived: boolean
): OptimisticArchiveResult {
  const targetMachine = (machineId || '').trim();
  const targetSession = (sessionId || '').trim();
  if (!targetSession) return { rows: rows.slice(), changed: false };
  let changed = false;
  const next = rows.map((row: ResourceRow): ResourceRow => {
    const sid = row.session || row.id;
    const sameMachine = !targetMachine || !row.machine || row.machine === targetMachine;
    if (sid !== targetSession || !sameMachine) return row;
    const data = row.data();
    if (Wire.bool(data, 'archived') === archived) return row;
    data['archived'] = archived;
    const updated = row.copy(row.group, row.state);
    updated.raw = JSON.stringify(data);
    changed = true;
    return updated;
  });
  return { rows: next, changed };
}

function parseTrayRowList(rawRows: Object | undefined): ConversationTrayRow[] | undefined {
  if (!Array.isArray(rawRows)) return undefined;
  const out: ConversationTrayRow[] = [];
  for (let i = 0; i < rawRows.length; i++) {
    const rec = Wire.record(rawRows[i] as Object);
    const key = Wire.text(rec, 'key').trim();
    if (!key) continue;
    const row: ConversationTrayRow = { key };
    const root = Wire.text(rec, 'root').trim();
    if (root) row.root = root;
    if (rec['uncounted'] === true) row.uncounted = true;
    if (rec['fresh'] === true) row.fresh = true;
    out.push(row);
  }
  return out;
}

function parseTrayBucketEntry(raw: Object | undefined): ConversationTrayEntry | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const rec = raw as Record<string, Object>;
  const rawN = rec['n'];
  if (typeof rawN !== 'number' || !Number.isInteger(rawN) || rawN < 0) return undefined;
  const out: ConversationTrayEntry = { n: rawN };
  const rows = parseTrayRowList(rec['rows']);
  if (rows && rows.length > 0) out.rows = rows;
  const shelved = parseTrayRowList(rec['shelved']);
  if (shelved && shelved.length > 0) out.shelved = shelved;
  const rawMore = rec['more'];
  if (rawMore !== undefined) {
    if (typeof rawMore !== 'number' || !Number.isInteger(rawMore) || rawMore < 0) return undefined;
    if (rawMore > 0) out.more = rawMore;
  }
  return out;
}

/** Parses hub-authored `ConversationTray` wire payload without cyclic runtime imports (`#26059`). */
export function parseConversationTrayRecord(raw: Object | undefined | null): ConversationTray | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const rec = raw as Record<string, Object>;
  const epoch = Wire.text(rec, 'epoch').trim();
  const revRaw = rec['rev'];
  const asOfRaw = rec['as_of'];
  const rawEntries = rec['entries'];
  if (!epoch ||
    typeof revRaw !== 'number' || !Number.isInteger(revRaw) || revRaw < 0 ||
    typeof asOfRaw !== 'number' || !Number.isInteger(asOfRaw) || asOfRaw < 0 ||
    !rawEntries || typeof rawEntries !== 'object' || Array.isArray(rawEntries)) {
    return undefined;
  }
  const eRec = rawEntries as Record<string, Object>;
  const entries: ConversationTrayEntries = {};
  const running = parseTrayBucketEntry(eRec['running']); if (running) entries.running = running;
  const verify = parseTrayBucketEntry(eRec['verify']); if (verify) entries.verify = verify;
  const parked = parseTrayBucketEntry(eRec['parked']); if (parked) entries.parked = parked;
  const review = parseTrayBucketEntry(eRec['review']); if (review) entries.review = review;
  const finished = parseTrayBucketEntry(eRec['finished']); if (finished) entries.finished = finished;
  return { epoch, rev: revRaw, as_of: asOfRaw, entries };
}

/** Monotonic `epoch`/`rev` acceptance guard matching `AssistantTrays.acceptConversationTray`. */
export function acceptConversationTrayRecord(
  current: TraySyncSnapshot | undefined,
  incoming: ConversationTray | undefined | null
): TraySyncDecision {
  if (!incoming || !incoming.epoch || !Number.isInteger(incoming.rev) || incoming.rev < 0) {
    return { accepted: false, snapshot: current };
  }
  if (!current || current.tray.epoch !== incoming.epoch || incoming.rev > current.tray.rev) {
    return { accepted: true, snapshot: { tray: incoming } };
  }
  return { accepted: false, snapshot: current };
}

/** The archived directory of one Hub/manager pair. Lists may refresh all machines or just one. */
@ObservedV2
export class SessionArchive {
  @Trace rows: ResourceRow[] = [];
  private request: number = 0;
  private allRead: number = 0;
  private machineReads = new Map<string, number>();

  has(machine: string): boolean { return this.allRead > 0 || this.machineReads.has(machine); }

  async read(fetch: ReadArchive, group: string, manager: string, machine: string, current: () => boolean): Promise<ResourceRow[]> {
    const revision = ++this.request;
    const params: string[] = [];
    if (machine) params.push('machine_id=' + encodeURIComponent(machine));
    if (manager) params.push('manager=' + encodeURIComponent(manager));
    const data = await fetch('/api/v1/sessions/archived' + (params.length ? '?' + params.join('&') : ''));
    if (!current()) return [];
    if (!Array.isArray(data['sessions'])) throw new Error('incomplete_sessions');
    const rows: ResourceRow[] = [];
    for (const entry of Wire.rows(data, 'sessions')) {
      if (Wire.bool(entry, 'assistant') || (Wire.has(entry, 'archived') && !Wire.bool(entry, 'archived'))) continue;
      // Older archive responses identify archived sessions by the collection alone.
      entry['archived'] = true;
      const row = ResourceRow.from(entry, 'session');
      if (!row.manager) row.manager = manager;
      if (row.manager !== manager || !row.machine || !row.id || (machine && row.machine !== machine)) continue;
      row.group = group;
      rows.push(row);
    }
    if (machine) {
      if (revision > Math.max(this.allRead, this.machineReads.get(machine) || 0)) {
        this.machineReads.set(machine, revision);
        this.rows = ResourceRow.reconcile(this.rows, this.rows.filter(row => row.machine !== machine).concat(rows));
      }
      return this.rows.filter(row => row.machine === machine);
    }
    if (revision > this.allRead) {
      this.allRead = revision;
      const newer = (row: ResourceRow): boolean => (this.machineReads.get(row.machine) || 0) > revision;
      this.rows = ResourceRow.reconcile(this.rows, rows.filter(row => !newer(row)).concat(this.rows.filter(newer)));
      this.machineReads.forEach((version: number, id: string) => { if (version <= revision) this.machineReads.delete(id); });
    }
    return this.rows;
  }
}
