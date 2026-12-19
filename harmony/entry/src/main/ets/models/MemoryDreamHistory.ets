import { HttpFailure } from '../platform/HubTransport';
import type { ClientModel } from './ClientModel';
import type { MemoryDreamRun, MemoryDreamStatus } from './MemoryDreamWire';
import { Wire } from './Wire';

const HISTORY = '/api/v1/assistant/memory/dreams';
const REFRESH_MS = 10000;

function statusFrom(raw: Record<string, Object>): MemoryDreamStatus | undefined {
  const current = Wire.object(raw, 'current');
  return typeof current['state'] === 'string' && Array.isArray(raw['history']) ? raw as Object as MemoryDreamStatus : undefined;
}

@ObservedV2
export class MemoryDreamHistory {
  @Trace data: MemoryDreamStatus | undefined = undefined;
  @Trace loadFailed: boolean = false;
  @Trace undoFailed: boolean = false;
  @Trace undoing: boolean = false;
  private owner: ClientModel | undefined = undefined;
  private scope: string = '';
  private generation: number = 0;
  private timer: number = -1;
  private request: number = 0;
  private loading: boolean = false;
  private unsupported: boolean = false;

  show(owner: ClientModel): void {
    const scope = owner.scope(), generation = owner.connectionGeneration();
    if (this.owner === owner && this.scope === scope && this.generation === generation) return;
    this.hide();
    this.owner = owner;
    this.scope = scope;
    this.generation = generation;
    void this.load();
    this.timer = setInterval(() => { void this.load(); }, REFRESH_MS);
  }

  hide(): void {
    clearInterval(this.timer);
    this.timer = -1;
    this.request++;
    this.owner = undefined;
    this.loading = false;
    this.unsupported = false;
    this.data = undefined;
    this.loadFailed = false;
    this.undoing = false;
    this.undoFailed = false;
  }

  private authorized(owner: ClientModel, request: number): boolean {
    return this.owner === owner && this.request === request && owner.isAppInForeground() &&
      (owner.connected || owner.demo) && owner.owns(this.generation, this.scope);
  }

  run(id: string): MemoryDreamRun | undefined {
    return this.data?.last?.id === id ? this.data.last : this.data?.history.find((run: MemoryDreamRun) => run.id === id);
  }

  async load(): Promise<void> {
    const owner = this.owner;
    if (!owner || this.loading || this.undoing || this.unsupported || !this.authorized(owner, this.request)) return;
    const request = ++this.request;
    this.loading = true;
    try {
      const raw = await owner.repo().call(HISTORY, 'GET', {}, '', (): boolean => this.authorized(owner, request));
      if (!this.authorized(owner, request)) return;
      this.data = statusFrom(raw);
      this.unsupported = !this.data;
      this.loadFailed = false;
    } catch (error) {
      if (!this.authorized(owner, request)) return;
      const failure = error as HttpFailure;
      this.unsupported = failure instanceof HttpFailure && (failure.status === 404 || failure.status === 403);
      if (this.unsupported) this.data = undefined;
      this.loadFailed = !this.unsupported;
    } finally {
      if (this.request === request) this.loading = false;
    }
  }

  async undo(id: string): Promise<boolean> {
    const owner = this.owner;
    if (!owner || this.undoing || !this.authorized(owner, this.request) || this.run(id)?.change?.undo !== 'available') return false;
    const request = ++this.request;
    this.loading = false;
    this.undoing = true;
    this.undoFailed = false;
    let reload = false;
    try {
      const path = HISTORY + '/' + encodeURIComponent(id) + '/undo';
      const raw = await owner.repo().call(path, 'POST', {}, '', (): boolean => this.authorized(owner, request));
      if (!this.authorized(owner, request)) return false;
      const next = statusFrom(raw);
      if (next) this.data = next;
      else reload = true;
      return this.run(id)?.change?.undo === 'undone';
    } catch (error) {
      if (!this.authorized(owner, request)) return false;
      const failure = error as HttpFailure;
      const next = failure instanceof HttpFailure && (failure.status === 409 || failure.status === 202) ?
        statusFrom(Wire.parse(failure.rawBody || '{}')) : undefined;
      if (next) this.data = next;
      else {
        this.undoFailed = !failure.resultPending && !failure.resultUnknown;
        reload = true;
      }
      return false;
    } finally {
      if (this.request === request) {
        this.undoing = false;
        if (reload) void this.load();
      }
    }
  }
}
