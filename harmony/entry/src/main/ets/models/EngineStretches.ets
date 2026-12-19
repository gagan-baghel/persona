import type { ClientModel } from './ClientModel';
import { segment } from './HubRepository';
import type { ChatMessage } from './Wire';
import { ResourceRow, Wire } from './Wire';
import type { TranscriptItem } from '../core/Domain';
import type { EngineLegInfo } from '../core/EngineSwitch';
import { parseEngineHistory, splitStretches, stretchesKey } from '../core/EngineSwitch';
import { otherEngineName } from '../core/AssistantModelSwitchLogic';

export interface EarlierStretchesProjection {
  messages: ChatMessage[];
  hasMore: boolean;
  loading: boolean;
  errorAgent: string;
  hasFailures: boolean;
}

@ObservedV2
export class EngineStretchesLoader {
  @Trace revision: number = 0;
  @Trace loading: boolean = false;
  @Trace errorAgent: string = '';
  @Trace hasMore: boolean = false;
  @Trace nextLegAgentLabel: string = '';

  private targetKey: string = '';
  private historyKey: string = '';
  private liveSessionId: string = '';
  private history: EngineLegInfo[] = [];
  private itemsBySession: Map<string, TranscriptItem[]> = new Map();
  private hasMoreBySession: Map<string, boolean> = new Map();
  private loadingSessions: Set<string> = new Set();
  private failedSessions: Map<string, string> = new Map();
  private sequence: number = 0;

  dispose(): void {
    this.sequence++;
    this.targetKey = '';
    this.historyKey = '';
    this.liveSessionId = '';
    this.history = [];
    this.itemsBySession.clear();
    this.hasMoreBySession.clear();
    this.loadingSessions.clear();
    this.failedSessions.clear();
    this.loading = false;
    this.errorAgent = '';
    this.hasMore = false;
    this.nextLegAgentLabel = '';
  }

  private refreshSummary(): void {
    let anyMore = false;
    let loadingLabel = '';
    let moreLabel = '';
    let fallbackLabel = '';
    for (let i = this.history.length - 1; i >= 0; i--) {
      const leg = this.history[i];
      if (!leg.sessionId || leg.sessionId === this.liveSessionId) continue;
      const label = otherEngineName(leg.agent || 'claude');
      if (!fallbackLabel) fallbackLabel = label;
      if (!loadingLabel && this.loadingSessions.has(leg.sessionId)) loadingLabel = label;
      if (this.hasMoreBySession.get(leg.sessionId) === true) {
        anyMore = true;
        if (!moreLabel) moreLabel = label;
      }
    }
    this.hasMore = anyMore;
    this.nextLegAgentLabel = loadingLabel || this.errorAgent || moreLabel || fallbackLabel;
  }

  sync(client: ClientModel, row: ResourceRow): void {
    const sid = row.session || row.id;
    const data = row.data();
    const history = parseEngineHistory(data);
    const nextHistoryKey = stretchesKey(history);
    const nextTargetKey = JSON.stringify([client.scope(), client.connectionGeneration(), row.machine, sid]);

    if (!history.length) {
      if (this.targetKey || this.history.length) {
        this.dispose();
        this.revision++;
      }
      return;
    }

    if (nextTargetKey === this.targetKey && nextHistoryKey === this.historyKey) {
      return;
    }

    this.targetKey = nextTargetKey;
    this.historyKey = nextHistoryKey;
    this.liveSessionId = sid;
    this.history = history;
    this.itemsBySession.clear();
    this.hasMoreBySession.clear();
    this.loadingSessions.clear();
    this.failedSessions.clear();
    this.errorAgent = '';
    this.refreshSummary();
    const seq = ++this.sequence;
    this.revision++;

    void this.fetchInitialLegs(client, row, history, seq);
  }

  private async fetchInitialLegs(
    client: ClientModel,
    row: ResourceRow,
    history: readonly EngineLegInfo[],
    seq: number
  ): Promise<void> {
    const liveSid = row.session || row.id;
    const seen = new Set<string>();
    const targets: EngineLegInfo[] = [];
    for (let i = history.length - 1; i >= 0; i--) {
      const leg = history[i];
      if (!leg.sessionId || leg.sessionId === liveSid || seen.has(leg.sessionId)) continue;
      seen.add(leg.sessionId);
      targets.push(leg);
    }
    if (!targets.length) return;

    this.loading = true;
    const repo = client.repo();
    for (const leg of targets) {
      if (seq !== this.sequence) return;
      this.loadingSessions.add(leg.sessionId);
      this.refreshSummary();
      try {
        const path = '/api/v1/sessions/' + segment(row.machine) + '/' + segment(leg.sessionId) +
          '/items?turns=4&fold_work=1&lazy_images=1';
        const data = await repo.call(path);
        if (seq !== this.sequence) return;
        const items = this.extractItems(data);
        this.itemsBySession.set(leg.sessionId, items);
        this.hasMoreBySession.set(leg.sessionId, Wire.bool(data, 'has_more'));
        this.failedSessions.delete(leg.sessionId);
      } catch (_) {
        if (seq !== this.sequence) return;
        const label = otherEngineName(leg.agent || 'claude');
        this.failedSessions.set(leg.sessionId, label);
        if (!this.errorAgent) this.errorAgent = label;
      } finally {
        this.loadingSessions.delete(leg.sessionId);
        if (seq === this.sequence) {
          this.refreshSummary();
          this.revision++;
        }
      }
    }
    if (seq === this.sequence) {
      this.loading = false;
      this.refreshSummary();
      this.revision++;
    }
  }

  async loadOlder(client: ClientModel, row: ResourceRow): Promise<boolean> {
    if (!this.history.length || this.loading) return false;
    const liveSid = row.session || row.id;
    let targetLeg: EngineLegInfo | undefined = undefined;
    for (let i = this.history.length - 1; i >= 0; i--) {
      const leg = this.history[i];
      if (leg.sessionId === liveSid) continue;
      if (this.hasMoreBySession.get(leg.sessionId) || this.failedSessions.has(leg.sessionId)) {
        targetLeg = leg;
        break;
      }
    }
    if (!targetLeg) return false;
    const seq = this.sequence;
    const currentItems = this.itemsBySession.get(targetLeg.sessionId) || [];
    const firstSeq = currentItems.length ? currentItems[0].seq : 0;
    const query = firstSeq > 0
      ? 'before_seq=' + String(firstSeq) + '&turns=4&fold_work=1&lazy_images=1'
      : 'turns=4&fold_work=1&lazy_images=1';
    this.loading = true;
    this.loadingSessions.add(targetLeg.sessionId);
    this.refreshSummary();
    try {
      const path = '/api/v1/sessions/' + segment(row.machine) + '/' + segment(targetLeg.sessionId) + '/items?' + query;
      const data = await client.repo().call(path);
      if (seq !== this.sequence) return false;
      const older = this.extractItems(data);
      const merged = older.concat(currentItems);
      this.itemsBySession.set(targetLeg.sessionId, merged);
      this.hasMoreBySession.set(targetLeg.sessionId, Wire.bool(data, 'has_more'));
      this.failedSessions.delete(targetLeg.sessionId);
      this.errorAgent = this.firstFailureLabel();
      this.refreshSummary();
      this.revision++;
      return true;
    } catch (_) {
      if (seq === this.sequence) {
        const label = otherEngineName(targetLeg.agent || 'claude');
        this.failedSessions.set(targetLeg.sessionId, label);
        this.errorAgent = label;
        this.refreshSummary();
        this.revision++;
      }
      return false;
    } finally {
      this.loadingSessions.delete(targetLeg.sessionId);
      if (seq === this.sequence) {
        this.loading = false;
        this.refreshSummary();
        this.revision++;
      }
    }
  }

  private firstFailureLabel(): string {
    for (const label of this.failedSessions.values()) return label;
    return '';
  }

  private extractItems(data: Record<string, Object>): TranscriptItem[] {
    const raw = data['items'];
    if (!Array.isArray(raw)) return [];
    return (raw as Object[]).map((item: Object) => item as Object as TranscriptItem);
  }

  project(
    liveSessionId: string,
    liveRawItems: readonly TranscriptItem[],
    projectFn: (items: readonly TranscriptItem[], running: boolean, historical: boolean) => ChatMessage[]
  ): EarlierStretchesProjection {
    const touch = this.revision;
    if (!this.history.length || touch < 0) {
      return { messages: [], hasMore: false, loading: false, errorAgent: '', hasFailures: false };
    }
    const messages: ChatMessage[] = [];
    const splitBySession = new Map<string, Map<number, TranscriptItem[]>>();
    for (let i = 0; i < this.history.length; i++) {
      const leg = this.history[i];
      if (!leg.sessionId || splitBySession.has(leg.sessionId)) continue;
      const sourceItems = leg.sessionId === liveSessionId
        ? liveRawItems
        : (this.itemsBySession.get(leg.sessionId) || []);
      splitBySession.set(leg.sessionId, splitStretches(sourceItems, this.history, leg.sessionId));
    }

    for (let i = 0; i < this.history.length; i++) {
      const leg = this.history[i];
      const stretchItems = splitBySession.get(leg.sessionId)?.get(i) || [];
      if (!stretchItems.length) continue;
      const projected = projectFn(stretchItems, false, true);
      for (const msg of projected) {
        msg.id = 'stretch:' + String(i) + ':' + leg.sessionId + ':' + msg.id;
        msg.historical = true;
        messages.push(msg);
      }
    }

    let hasMore = false;
    this.hasMoreBySession.forEach((more: boolean) => { if (more) hasMore = true; });
    return {
      messages,
      hasMore,
      loading: this.loading,
      errorAgent: this.errorAgent,
      hasFailures: this.failedSessions.size > 0
    };
  }
}
