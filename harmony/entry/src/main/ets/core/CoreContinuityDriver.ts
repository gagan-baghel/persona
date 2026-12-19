import type {
  Action,
  ChatEvent,
  ChatPatch,
  ChatSnapshot,
  Effect,
  ListOp,
  Payload,
  Request,
  WireBatch
} from './rustcore/WireTypes';
import type {
  TranscriptAction,
  TranscriptBatch,
  TranscriptItem,
  TranscriptSnapshot
} from './Domain';
import { TranscriptReducer, TranscriptSync } from './Domain';

export interface ContinuityCoreHost {
  changed(version: number): void;
  changedChat?(chat: string, version: number): void;
  run(effect: Effect): void;
}

export interface ContinuityCoreClient {
  open(host: ContinuityCoreHost): void;
  dispatch(action: Action): boolean;
  drain(chat: string): ChatPatch | null;
  flush(timeoutMillis: number): boolean;
  close(): void;
}

export type ContinuityCoreFactory = () => ContinuityCoreClient;

let registeredCoreFactory: ContinuityCoreFactory | null = null;

/**
 * Registers the process-wide native `PersonaCore` factory once (from `NativeCore.ets` in
 * `EntryAbility.onCreate()`), or binds a `host_replay` factory in host integration tests.
 */
export function registerContinuityCoreFactory(factory: ContinuityCoreFactory | null): void {
  registeredCoreFactory = factory;
}

export function hasContinuityCoreFactory(): boolean {
  return registeredCoreFactory !== null;
}

export interface ContinuityState {
  readonly items: readonly TranscriptItem[];
  readonly history: string | null;
  readonly covered: number;
  readonly hasMore: boolean | null;
  readonly loadedOnce: boolean;
  readonly verified: boolean;
  readonly version: number;
  readonly contentVersion: number;
  readonly acked: number | null;
}

export interface CoreContinuityDriverCallbacks {
  readonly onStateChanged?: (state: ContinuityState, patchOpsCount: number) => void;
  readonly onEffect?: (request: Request, foldId: string | null) => void;
  readonly onRejected?: (reason: string) => void;
}

export interface CoreContinuityDriverOptions {
  readonly clientFactory?: ContinuityCoreFactory | null;
  readonly callbacks?: CoreContinuityDriverCallbacks;
  readonly fallbackReducer?: TranscriptReducer;
  readonly fallbackSync?: TranscriptSync;
}

interface AckWaiter {
  readonly seq: number;
  readonly resolve: (acked: boolean) => void;
}

export function toWireSnapshot(snapshot?: TranscriptSnapshot | null): ChatSnapshot {
  if (!snapshot) {
    return { items_json: '[]', history: null, covered: 0, has_more: null, loaded_once: false };
  }
  return {
    items_json: JSON.stringify(snapshot.items || []),
    history: snapshot.history ?? null,
    covered: Math.max(0, snapshot.covered || 0),
    has_more: snapshot.hasMore ?? null,
    loaded_once: snapshot.loadedOnce === true
  };
}

export function toWireBatch(batch: TranscriptBatch, backlogOverride?: boolean): WireBatch {
  return {
    items_json: JSON.stringify(batch.items || []),
    history: batch.history ?? null,
    from_seq: batch.fromSeq !== undefined ? batch.fromSeq : null,
    to_seq: batch.toSeq !== undefined ? batch.toSeq : null,
    committed_to_seq: null,
    backlog: backlogOverride !== undefined ? backlogOverride : batch.backlog === true,
    has_more: batch.hasMore !== undefined ? batch.hasMore : null,
    more_after: batch.moreAfter === true
  };
}

export function openChatAction(chat: string, snapshot?: TranscriptSnapshot | null): Action {
  return { kind: 'open_chat', chat, snapshot: toWireSnapshot(snapshot) };
}

export function closeChatAction(chat: string): Action {
  return { kind: 'close_chat', chat };
}

export function wirePayloadAction(chat: string, payload: Payload): Action {
  return { kind: 'wire_payload', chat, payload };
}

export function payloadFromKind(kind: Payload['kind'], body: string, foldId?: string | null): Payload {
  switch (kind) {
    case 'latest': return { kind: 'latest', body };
    case 'newer': return { kind: 'newer', body };
    case 'reloaded': return { kind: 'reloaded', body };
    case 'older': return { kind: 'older', body };
    case 'range': return { kind: 'range', fold_id: foldId ?? null, body };
    case 'frame': return { kind: 'frame', body };
  }
}

export function payloadActionFromKind(
  chat: string,
  kind: Payload['kind'],
  body: string,
  foldId?: string | null
): Action {
  return wirePayloadAction(chat, payloadFromKind(kind, body, foldId));
}

export function chatEventAction(chat: string, event: ChatEvent): Action {
  return { kind: 'chat', chat, event };
}

export function latestAction(chat: string, batch: TranscriptBatch): Action {
  return chatEventAction(chat, { kind: 'latest', batch: toWireBatch(batch, true) });
}

export function pushedAction(chat: string, batch: TranscriptBatch): Action {
  return chatEventAction(chat, { kind: 'pushed', batch: toWireBatch(batch) });
}

export function afterAction(chat: string, batch: TranscriptBatch): Action {
  return chatEventAction(chat, { kind: 'after', batch: toWireBatch(batch, false) });
}

export function reloadedAction(
  chat: string,
  items: readonly TranscriptItem[],
  history: string | null,
  toSeq: number | null,
  hasMore: boolean,
  committedToSeq: number | null = null
): Action {
  return chatEventAction(chat, {
    kind: 'reloaded',
    items_json: JSON.stringify(items || []),
    history,
    to_seq: toSeq,
    committed_to_seq: committedToSeq,
    has_more: hasMore
  });
}

export function olderAction(chat: string, items: readonly TranscriptItem[], hasMore: boolean): Action {
  return chatEventAction(chat, {
    kind: 'older',
    items_json: JSON.stringify(items || []),
    has_more: hasMore
  });
}

export function rangeAction(
  chat: string,
  foldId: string | null,
  items: readonly TranscriptItem[],
  more: boolean
): Action {
  return chatEventAction(chat, {
    kind: 'range',
    fold_id: foldId,
    items_json: JSON.stringify(items || []),
    more
  });
}

export function reconnectedAction(chat: string): Action {
  return chatEventAction(chat, { kind: 'reconnected' });
}

export function loadOlderAction(chat: string): Action {
  return chatEventAction(chat, { kind: 'load_older' });
}

export function openFoldAction(chat: string, foldId: string): Action {
  return chatEventAction(chat, { kind: 'open_fold', fold_id: foldId });
}

export function fillFailedAction(chat: string): Action {
  return chatEventAction(chat, { kind: 'fill_failed' });
}

export function olderFailedAction(chat: string): Action {
  return chatEventAction(chat, { kind: 'older_failed' });
}

export function rangeFailedAction(chat: string, foldId: string | null): Action {
  return chatEventAction(chat, { kind: 'range_failed', fold_id: foldId });
}

export function continueFillAction(chat: string): Action {
  return { kind: 'continue_fill', chat };
}

export function hubChangedAction(chat: string): Action {
  return { kind: 'hub_changed', chat };
}

export function ackAction(chat: string, seq: number): Action {
  return { kind: 'ack', chat, seq };
}

/** Applies Rust `ChatPatch.ops` incrementally to `items`, returning a fresh array only when ops are non-empty. */
export function applyChatPatchOps(items: readonly TranscriptItem[], ops: readonly ListOp[]): TranscriptItem[] {
  if (ops.length === 0) return items as TranscriptItem[];
  const next: TranscriptItem[] = items.slice();
  for (let i = 0; i < ops.length; i++) {
    const op = ops[i];
    if (op.kind === 'remove') {
      if (op.index >= 0 && op.index < next.length) {
        next.splice(op.index, 1);
      }
    } else if (op.kind === 'insert') {
      const parsed = JSON.parse(op.json) as TranscriptItem;
      const idx = op.index < 0 ? 0 : (op.index > next.length ? next.length : op.index);
      next.splice(idx, 0, parsed);
    } else {
      const parsed = JSON.parse(op.json) as TranscriptItem;
      if (op.index >= 0 && op.index < next.length) {
        next[op.index] = parsed;
      } else {
        const idx = op.index < 0 ? 0 : next.length;
        next.splice(idx, 0, parsed);
      }
    }
  }
  return next;
}

export function effectToTranscriptAction(request: Request): TranscriptAction {
  switch (request.kind) {
    case 'fetch_after':
      return { kind: 'fetch_after', afterSeq: request.after_seq };
    case 'fetch_latest':
      return { kind: 'fetch_latest', foldWork: true };
    case 'subscribe':
      return request.since_seq !== null
        ? { kind: 'subscribe', sinceSeq: request.since_seq, foldWork: true }
        : { kind: 'subscribe', foldWork: true };
    case 'fetch_older':
      return { kind: 'fetch_older', beforeSeq: request.before_seq, foldWork: true };
    case 'fetch_range':
      return { kind: 'fetch_range', fromSeq: request.from_seq, throughSeq: request.through_seq };
  }
}

function transcriptActionToRequest(action: TranscriptAction, foldId: string | null = null): Request {
  switch (action.kind) {
    case 'fetch_after':
      return { kind: 'fetch_after', after_seq: action.afterSeq };
    case 'fetch_latest':
      return { kind: 'fetch_latest', fold_work: action.foldWork };
    case 'subscribe':
      return { kind: 'subscribe', since_seq: action.sinceSeq ?? null, fold_work: action.foldWork };
    case 'fetch_older':
      return { kind: 'fetch_older', before_seq: action.beforeSeq, fold_work: action.foldWork };
    case 'fetch_range':
      return { kind: 'fetch_range', fold_id: foldId, from_seq: action.fromSeq, through_seq: action.throughSeq };
  }
}

/**
 * Production continuity driver over `PersonaCore` (`libpersona_core_ohos.so`).
 *
 * Uses the injected or globally registered native `PersonaCore` backend and falls back to pure-TS
 * `TranscriptSync` ONLY if no factory is registered or the NAPI handle fails to open.
 * Never calls `coreFlush()` on the UI thread; all callbacks are generation-fenced and `close()`
 * synchronously releases the underlying native runtime handle.
 */
export class CoreContinuityDriver {
  readonly baseChat: string;
  private readonly explicitFactory: ContinuityCoreFactory | null | undefined;
  private readonly callbacks: CoreContinuityDriverCallbacks;
  private readonly fallbackReducer: TranscriptReducer;
  private fallbackSync: TranscriptSync;

  private core: ContinuityCoreClient | null = null;
  private _mode: 'uninitialized' | 'rustcore' | 'fallback' = 'uninitialized';
  private _closed: boolean = false;
  private _generation: number = 0;
  private chatEpoch: number = 0;
  private activeChatId: string = '';
  private chatOpened: boolean = false;
  private initializedPatch: boolean = false;

  private _items: readonly TranscriptItem[] = [];
  private _history: string | null = null;
  private _covered: number = 0;
  private _hasMore: boolean | null = null;
  private _loadedOnce: boolean = false;
  private _verified: boolean = false;
  private _version: number = 0;
  private _contentVersion: number = 0;
  private _acked: number | null = null;
  private nextAckSeq: number = 0;
  private ackWaiters: AckWaiter[] = [];
  private _rejectionCount: number = 0;
  private _lastRejectionReason: string = '';
  private fallbackVerified: boolean = false;
  private fallbackActiveFoldId: string | null = null;

  constructor(baseChat: string, options?: CoreContinuityDriverOptions) {
    this.baseChat = baseChat;
    this.explicitFactory = options?.clientFactory;
    this.callbacks = options?.callbacks ?? {};
    this.fallbackReducer = options?.fallbackReducer ?? new TranscriptReducer();
    this.fallbackSync = options?.fallbackSync ?? new TranscriptSync(this.fallbackReducer);
  }

  get closed(): boolean { return this._closed; }
  get generation(): number { return this._generation; }
  get mode(): 'rustcore' | 'fallback' {
    return this._mode === 'rustcore' ? 'rustcore' : 'fallback';
  }
  get usesRustCore(): boolean { return this._mode === 'rustcore'; }
  get activeChat(): string { return this.activeChatId; }
  get rejectionCount(): number { return this._rejectionCount; }
  get lastRejectionReason(): string { return this._lastRejectionReason; }

  get items(): readonly TranscriptItem[] {
    return this._mode === 'rustcore' ? this._items : this.fallbackReducer.items;
  }
  get history(): string | null {
    return this._mode === 'rustcore' ? this._history : this.fallbackReducer.history;
  }
  get covered(): number {
    return this._mode === 'rustcore' ? this._covered : this.fallbackReducer.covered;
  }
  get hasMore(): boolean | null {
    return this._mode === 'rustcore' ? this._hasMore : this.fallbackReducer.hasMore;
  }
  get loadedOnce(): boolean {
    return this._mode === 'rustcore' ? this._loadedOnce : this.fallbackReducer.loadedOnce;
  }
  get verified(): boolean {
    return this._mode === 'rustcore' ? this._verified : this.fallbackVerified;
  }
  get version(): number {
    return this._mode === 'rustcore' ? this._version : this.fallbackReducer.contentVersion;
  }
  get contentVersion(): number {
    return this._mode === 'rustcore' ? this._contentVersion : this.fallbackReducer.contentVersion;
  }
  get firstSeq(): number | null {
    if (this._mode !== 'rustcore') return this.fallbackReducer.firstSeq;
    const list = this._items;
    if (list.length === 0) return null;
    let min = list[0].seq;
    for (let i = 1; i < list.length; i++) {
      if (list[i].seq < min) min = list[i].seq;
    }
    return min;
  }
  get behind(): boolean {
    return this._mode === 'rustcore' ? false : this.fallbackSync.behind;
  }

  state(): ContinuityState {
    return {
      items: this.items,
      history: this.history,
      covered: this.covered,
      hasMore: this.hasMore,
      loadedOnce: this.loadedOnce,
      verified: this.verified,
      version: this.version,
      contentVersion: this.contentVersion,
      acked: this._acked
    };
  }

  snapshot(): TranscriptSnapshot {
    if (this._mode !== 'rustcore') {
      return this.fallbackReducer.snapshot();
    }
    return {
      items: this._items.slice(),
      covered: this._covered,
      history: this._history,
      hasMore: this._hasMore,
      loadedOnce: this._loadedOnce
    };
  }

  hasItemsPastCovered(): boolean {
    const cov = this.covered;
    const list = this.items;
    for (let i = 0; i < list.length; i++) {
      if (list[i].seq > cov) return true;
    }
    return false;
  }

  private resolveFactory(): ContinuityCoreFactory | null {
    if (this.explicitFactory !== undefined) return this.explicitFactory;
    return registeredCoreFactory;
  }

  /**
   * Opens the native `PersonaCore` runtime handle if a factory is available.
   * Falls back to `TranscriptSync` ONLY if no factory is registered or opening NAPI fails.
   */
  ensureBackend(): 'rustcore' | 'fallback' {
    if (this._closed) return this.mode;
    if (this._mode === 'rustcore' && this.core !== null) return 'rustcore';
    if (this._mode === 'fallback') return 'fallback';

    const factory = this.resolveFactory();
    if (!factory) {
      this._mode = 'fallback';
      return 'fallback';
    }

    let created: ContinuityCoreClient | null = null;
    const gen = this._generation;
    try {
      created = factory();
      created.open({
        changed: (version: number): void => {
          this.handleChanged(gen, this.activeChatId, version, true);
        },
        changedChat: (chat: string, version: number): void => {
          this.handleChanged(gen, chat, version, false);
        },
        run: (effect: Effect): void => {
          this.handleEffect(gen, effect);
        }
      });
      if (this._closed || gen !== this._generation) {
        try { created.close(); } catch (_) {}
        return this.mode;
      }
      this.core = created;
      this._mode = 'rustcore';
      return 'rustcore';
    } catch (_) {
      if (created !== null) {
        try { created.close(); } catch (_) {}
      }
      this.core = null;
      this._mode = 'fallback';
      return 'fallback';
    }
  }

  private nextScopedChatId(): string {
    this.chatEpoch++;
    return String(this.chatEpoch) + '|' + this.baseChat;
  }

  private openChatInRust(snapshot?: TranscriptSnapshot | null): string {
    const core = this.core;
    if (!core || this._closed) return '';
    this.resolveAllPending(false);
    if (this.chatOpened && this.activeChatId) {
      try {
        core.dispatch(closeChatAction(this.activeChatId));
      } catch (_) {}
    }
    this.activeChatId = this.nextScopedChatId();
    this.chatOpened = true;
    this.initializedPatch = false;
    this._items = Object.freeze([]);
    this._history = snapshot?.history ?? null;
    this._covered = Math.max(0, snapshot?.covered || 0);
    this._hasMore = snapshot?.hasMore ?? null;
    this._loadedOnce = snapshot?.loadedOnce === true;
    this._verified = false;
    this._version = 0;
    this._contentVersion++;
    let dispatched = false;
    try {
      dispatched = core.dispatch(openChatAction(this.activeChatId, snapshot));
    } catch (_) {
      dispatched = false;
    }
    if (!dispatched) {
      this.chatOpened = false;
      this.activeChatId = '';
      return '';
    }
    return this.activeChatId;
  }

  private ensureChatOpenedInRust(): string {
    if (!this.chatOpened || !this.activeChatId) {
      return this.openChatInRust(null);
    }
    return this.activeChatId;
  }

  private submitRustAction(action: Action): Promise<boolean> {
    const core = this.core;
    if (!core || this._closed) return Promise.resolve(false);
    const chat = this.activeChatId;
    const seq = ++this.nextAckSeq;
    const gen = this._generation;
    const promise = new Promise<boolean>((resolve: (acked: boolean) => void) => {
      this.ackWaiters.push({ seq, resolve });
    });
    let dispatched = false;
    try {
      dispatched = core.dispatch(action);
    } catch (_) {
      dispatched = false;
    }
    if (!dispatched || this._closed || gen !== this._generation) {
      this.removeAckWaiter(seq, false);
      return Promise.resolve(false);
    }
    let acked = false;
    try {
      acked = core.dispatch(ackAction(chat, seq));
    } catch (_) {
      acked = false;
    }
    if (!acked) {
      this.removeAckWaiter(seq, false);
      return Promise.resolve(false);
    }
    return promise;
  }

  private removeAckWaiter(seq: number, result: boolean): void {
    const idx = this.ackWaiters.findIndex((w: AckWaiter) => w.seq === seq);
    if (idx >= 0) {
      const waiter = this.ackWaiters.splice(idx, 1)[0];
      waiter.resolve(result);
    }
  }

  private resolveAckWaitersUpTo(ackedSeq: number): void {
    if (this.ackWaiters.length === 0) return;
    const remaining: AckWaiter[] = [];
    const resolved: AckWaiter[] = [];
    for (let i = 0; i < this.ackWaiters.length; i++) {
      const w = this.ackWaiters[i];
      if (w.seq <= ackedSeq) resolved.push(w);
      else remaining.push(w);
    }
    this.ackWaiters = remaining;
    for (let i = 0; i < resolved.length; i++) {
      resolved[i].resolve(true);
    }
  }

  private resolveAllPending(result: boolean): void {
    if (this.ackWaiters.length === 0) return;
    const pending = this.ackWaiters.splice(0, this.ackWaiters.length);
    for (let i = 0; i < pending.length; i++) {
      pending[i].resolve(result);
    }
  }

  private handleEffect(gen: number, effect: Effect): void {
    if (this._closed || gen !== this._generation) return;
    if (effect.kind === 'rejected') {
      this._rejectionCount++;
      this._lastRejectionReason = effect.reason;
      if (this.callbacks.onRejected) {
        this.callbacks.onRejected(effect.reason);
      }
      return;
    }
    if (!this.activeChatId || effect.chat !== this.activeChatId) return;
    if (this.callbacks.onEffect) {
      const foldId = effect.request.kind === 'fetch_range' ? effect.request.fold_id : null;
      this.callbacks.onEffect(effect.request, foldId);
    }
  }

  private handleChanged(gen: number, chat: string, _version: number, isGlobalWake: boolean): void {
    if (this._closed || gen !== this._generation || !this.core) return;
    if (!this.activeChatId) return;
    if (!isGlobalWake && chat !== this.activeChatId) return;
    let patch: ChatPatch | null = null;
    try {
      patch = this.core.drain(this.activeChatId);
    } catch (_) {
      return;
    }
    if (!patch || patch.version === 0 || this._closed || gen !== this._generation) return;

    const opsCount = patch.ops.length;
    const opsChanged = opsCount > 0;
    const covered = Math.max(0, patch.covered);
    const metadataChanged =
      !this.initializedPatch ||
      this._covered !== covered ||
      this._history !== patch.history ||
      this._hasMore !== patch.has_more ||
      this._loadedOnce !== patch.loaded_once ||
      this._verified !== patch.verified;

    if (opsChanged || metadataChanged) {
      this.initializedPatch = true;
      this._version = patch.version;
      if (opsChanged) {
        this._items = Object.freeze(applyChatPatchOps(this._items, patch.ops));
        this._contentVersion++;
      }
      this._covered = covered;
      this._history = patch.history;
      this._hasMore = patch.has_more;
      this._loadedOnce = patch.loaded_once;
      this._verified = patch.verified;
      if (this.callbacks.onStateChanged) {
        this.callbacks.onStateChanged(this.state(), opsCount);
      }
    } else if (patch.version > this._version) {
      this._version = patch.version;
    }

    if (patch.acked !== null && patch.acked !== undefined) {
      this._acked = patch.acked;
      this.resolveAckWaitersUpTo(patch.acked);
    }
  }

  private emitFallback(actions: readonly TranscriptAction[], emitState: boolean, foldId: string | null = null): void {
    if (this._closed) return;
    if (emitState && this.callbacks.onStateChanged) {
      this.callbacks.onStateChanged(this.state(), 1);
    }
    for (let i = 0; i < actions.length; i++) {
      if (this._closed) return;
      if (this.callbacks.onEffect) {
        const req = transcriptActionToRequest(actions[i], foldId);
        this.callbacks.onEffect(req, req.kind === 'fetch_range' ? (foldId ?? null) : null);
      }
    }
  }

  async openChat(snapshot?: TranscriptSnapshot | null): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.openChatInRust(snapshot);
      if (!chat) return;
      const seq = ++this.nextAckSeq;
      const gen = this._generation;
      const core = this.core;
      if (!core) return;
      const promise = new Promise<boolean>((resolve: (acked: boolean) => void) => {
        this.ackWaiters.push({ seq, resolve });
      });
      let dispatched = false;
      try {
        dispatched = core.dispatch(ackAction(chat, seq));
      } catch (_) {
        dispatched = false;
      }
      if (!dispatched || this._closed || gen !== this._generation) {
        this.removeAckWaiter(seq, false);
        return;
      }
      await promise;
      return;
    }
    if (snapshot) {
      this.fallbackReducer.restore(snapshot);
    } else {
      this.fallbackReducer.restore({ items: [], covered: 0, history: null, hasMore: null, loadedOnce: false });
    }
    this.fallbackSync = new TranscriptSync(this.fallbackReducer);
    this.fallbackVerified = false;
    this.fallbackActiveFoldId = null;
    this.emitFallback([], true);
  }

  async resetToHistory(history: string | null): Promise<void> {
    await this.openChat({ items: [], history, covered: 0, hasMore: null, loadedOnce: false });
  }

  async latest(batch: TranscriptBatch): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(latestAction(chat, batch));
      return;
    }
    const gap = this.fallbackReducer.latest(batch);
    this.fallbackVerified = gap === 'none';
    const actions = this.fallbackSync.settle(gap);
    this.emitFallback(actions, true);
  }

  async pushed(batch: TranscriptBatch): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(pushedAction(chat, batch));
      return;
    }
    const gap = this.fallbackReducer.apply(batch);
    this.fallbackVerified = gap === 'none' && (batch.backlog === true || this.fallbackVerified);
    const actions = this.fallbackSync.settle(gap);
    this.emitFallback(actions, true);
  }

  async after(batch: TranscriptBatch): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(afterAction(chat, batch));
      return;
    }
    const result = this.fallbackSync.after(batch);
    this.fallbackVerified = result.gap === 'none';
    this.emitFallback(result.actions, true);
  }

  async reloaded(
    items: readonly TranscriptItem[],
    history: string | null,
    toSeq: number | null,
    hasMore: boolean
  ): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(reloadedAction(chat, items, history, toSeq, hasMore));
      return;
    }
    this.fallbackSync.reload(items, history, toSeq, hasMore);
    this.fallbackVerified = !this.hasItemsPastCovered();
    this.emitFallback([], true);
  }

  async older(items: readonly TranscriptItem[], hasMore: boolean): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(olderAction(chat, items, hasMore));
      return;
    }
    this.fallbackSync.older(items, hasMore);
    this.emitFallback([], true);
  }

  async range(foldId: string | null, items: readonly TranscriptItem[], more: boolean): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(rangeAction(chat, foldId, items, more));
      return;
    }
    const activeFold = foldId ?? this.fallbackActiveFoldId;
    const actions = this.fallbackSync.range(items, more);
    if (actions.length === 0) {
      this.fallbackActiveFoldId = null;
    }
    this.emitFallback(actions, actions.length === 0, activeFold);
  }

  async reconnect(anchored: boolean = true): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(reconnectedAction(chat));
      return;
    }
    const actions = this.fallbackSync.reconnect(anchored);
    this.emitFallback(actions, false);
  }

  async loadOlder(): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(loadOlderAction(chat));
      return;
    }
    const actions = this.fallbackSync.loadOlder();
    this.emitFallback(actions, false);
  }

  async openFold(foldId: string): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(openFoldAction(chat, foldId));
      return;
    }
    const actions = this.fallbackSync.openFold(foldId);
    if (actions.length > 0) this.fallbackActiveFoldId = foldId;
    this.emitFallback(actions, false, foldId);
  }

  async fillFailed(): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(fillFailedAction(chat));
      return;
    }
    this.fallbackSync.finishFill();
  }

  async olderFailed(): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(olderFailedAction(chat));
      return;
    }
    this.fallbackSync.finishOlder();
  }

  async rangeFailed(foldId: string | null): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(rangeFailedAction(chat, foldId));
      return;
    }
    this.fallbackActiveFoldId = null;
    this.fallbackSync.cancelFold();
  }

  async continueFill(): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(continueFillAction(chat));
      return;
    }
    const actions = this.fallbackSync.continueFill();
    this.emitFallback(actions, false);
  }

  async hubChanged(): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(hubChangedAction(chat));
      return;
    }
    const actions = this.fallbackSync.settle('fill');
    this.emitFallback(actions, false);
  }

  async wirePayload(kind: Payload['kind'], body: string, foldId?: string | null): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      await this.submitRustAction(payloadActionFromKind(chat, kind, body, foldId));
      return;
    }
    const parsed = JSON.parse(body) as Record<string, Object>;
    const items = (Array.isArray(parsed['items']) ? parsed['items'] : []) as TranscriptItem[];
    const history = typeof parsed['history'] === 'string' ? (parsed['history'] as string) : null;
    const fromSeq = typeof parsed['from_seq'] === 'number' ? (parsed['from_seq'] as number) : null;
    const toSeq = typeof parsed['to_seq'] === 'number' ? (parsed['to_seq'] as number) : null;
    const backlog = parsed['backlog'] === true;
    const hasMore = typeof parsed['has_more'] === 'boolean' ? (parsed['has_more'] as boolean) : null;
    const moreAfter = parsed['more_after'] === true;
    const more = parsed['more'] === true;
    if (kind === 'latest') {
      await this.latest({ items, history, fromSeq, toSeq, backlog: true, hasMore, moreAfter });
    } else if (kind === 'newer') {
      await this.after({ items, history, fromSeq, toSeq, backlog: false, hasMore: null, moreAfter });
    } else if (kind === 'reloaded') {
      await this.reloaded(items, history, toSeq, hasMore === true);
    } else if (kind === 'older') {
      await this.older(items, hasMore === true);
    } else if (kind === 'range') {
      await this.range(foldId ?? null, items, more);
    } else {
      await this.pushed({ items, history, fromSeq, toSeq, backlog, hasMore, moreAfter });
    }
  }

  async ack(seq?: number): Promise<void> {
    if (this._closed) return;
    if (this.ensureBackend() === 'rustcore') {
      const chat = this.ensureChatOpenedInRust();
      if (!chat) return;
      const targetSeq = seq ?? ++this.nextAckSeq;
      if (targetSeq > this.nextAckSeq) this.nextAckSeq = targetSeq;
      const core = this.core;
      if (!core) return;
      const gen = this._generation;
      const promise = new Promise<boolean>((resolve: (acked: boolean) => void) => {
        this.ackWaiters.push({ seq: targetSeq, resolve });
      });
      let dispatched = false;
      try {
        dispatched = core.dispatch(ackAction(chat, targetSeq));
      } catch (_) {
        dispatched = false;
      }
      if (!dispatched || this._closed || gen !== this._generation) {
        this.removeAckWaiter(targetSeq, false);
      }
      await promise;
    }
  }

  /** Resets the current chat scope on hub/profile change without leaving open native handles. */
  resetScope(): void {
    if (this._closed) return;
    this._generation++;
    const core = this.core;
    const chatId = this.activeChatId;
    this.activeChatId = '';
    this.chatOpened = false;
    this.initializedPatch = false;
    this.resolveAllPending(false);
    this._items = Object.freeze([]);
    this._history = null;
    this._covered = 0;
    this._hasMore = null;
    this._loadedOnce = false;
    this._verified = false;
    this._version = 0;
    this._contentVersion++;
    if (core !== null) {
      try {
        if (chatId) core.dispatch(closeChatAction(chatId));
      } catch (_) {}
      try {
        core.close();
      } catch (_) {}
      this.core = null;
      this._mode = 'uninitialized';
    } else {
      this.fallbackReducer.restore({ items: [], covered: 0, history: null, hasMore: null, loadedOnce: false });
      this.fallbackSync = new TranscriptSync(this.fallbackReducer);
      this.fallbackVerified = false;
      this.fallbackActiveFoldId = null;
    }
  }

  /** Synchronously closes the `PersonaCore` runtime handle and invalidates all late callbacks. */
  close(): void {
    if (this._closed) return;
    this._closed = true;
    this._generation++;
    const core = this.core;
    const chatId = this.activeChatId;
    this.core = null;
    this.activeChatId = '';
    this.chatOpened = false;
    this.resolveAllPending(false);
    if (core !== null) {
      try {
        if (chatId) {
          core.dispatch(closeChatAction(chatId));
        }
      } catch (_) {}
      try {
        core.close();
      } catch (_) {}
    }
  }
}
