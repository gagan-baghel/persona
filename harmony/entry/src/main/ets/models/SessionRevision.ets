import { util } from '@kit.ArkTS';
import {
  sessionRevisionCutItem,
  sessionRevisionEntry,
  sessionRevisionFingerprint,
  sessionRevisionHydrationMatches,
  sessionRevisionPromptForItem,
  sessionRevisionSnapshot,
  sessionRevisionTarget,
} from '../core/SessionRevision';
import type {
  SessionRevisionReason,
  SessionRevisionRestore,
  SessionRevisionTarget as RevisionTarget,
} from '../core/SessionRevision';
import {
  blockReasonToStringKey,
  countLaterTurns,
  evaluateRewindEligibility,
  isTerminalClaudeSession,
  parseBranchGroup,
  parseBranchPayload,
  projectBranchView,
  resolveBranchStep,
  splitEditablePrefix,
  transcriptItemSourceKind,
} from '../core/RewindEdit';
import type {
  BranchGroupMeta,
  BranchPayload,
  BranchViewProjection,
  EditActionLabel,
  RewindCapabilities,
  RewindConfirmNotice,
  RewindEligibility,
  RewindEligibilityItem,
  RewindEligibilitySession,
  RewindTurnCounts,
  SelectedBranchRef,
  TailBranchSummary,
  ViewerRole,
} from '../core/RewindEdit';
import type { JsonObject, TranscriptItem } from '../core/Domain';
import type { ClientModel } from './ClientModel';
import type { HubRepository } from './HubRepository';
import { segment } from './HubRepository';
import { ResourceRow, Wire } from './Wire';
import { HttpFailure } from '../platform/HubTransport';

const FORK_PATH: string = '/fork';
const REWIND_PATH: string = '/rewind';
const MESSAGES_PATH: string = '/messages';
const TERMINAL_CLAUDE_EDIT_SETTLE_MS: number = 1500;
const MAX_CACHED_BRANCHES: number = 50;

export class SessionRevisionOutcome {
  state: string = 'failed';
  error: string = '';
  prompt: string = '';
  restore: string = '';
  inputCleared: boolean = false;
  codeRestored: boolean = false;
  branchId: string = '';
  branchGroupId: string = '';
  history: string = '';
  capturedDraft: string = '';
  capturedDraftRevision: string = '';
  draftUnchanged: boolean = false;
  canFillDraft: boolean = false;
}

function cloneRow(row: ResourceRow): ResourceRow {
  const copy = new ResourceRow(row.id, row.title, row.kind);
  copy.detail = row.detail;
  copy.state = row.state;
  copy.group = row.group;
  copy.manager = row.manager;
  copy.machine = row.machine;
  copy.session = row.session;
  copy.path = row.path;
  copy.raw = row.raw;
  return copy;
}

function isConversation(row: ResourceRow): boolean {
  return row.kind === 'conversation' || row.kind === 'session';
}

function sessionId(row: ResourceRow): string {
  return row.session || row.id;
}

function imageHasToolUse(item: TranscriptItem): boolean {
  return (item.tool_use_id !== undefined && item.tool_use_id !== null) ||
    (item.toolUseId !== undefined && item.toolUseId !== null);
}

function queuedItem(item: TranscriptItem): boolean {
  return item['queued'] === true;
}

function injectedItem(item: TranscriptItem): boolean {
  const value = item['injected'];
  return value === true || (value !== undefined && value !== null && typeof value === 'object');
}

function hasOwnQueuedEntries(data: Record<string, Object>): boolean {
  const raw = data['queued'];
  if (!Array.isArray(raw)) return false;
  const total = (raw as Object[]).length;
  if (total === 0) return false;
  const relayed = Wire.has(data, 'queued_relayed') ? Math.max(0, Math.floor(Wire.number(data, 'queued_relayed'))) : 0;
  return total > relayed;
}

function hasWaitingUndelivered(data: Record<string, Object>): boolean {
  return Wire.rows(data, 'undelivered').some((item: Record<string, Object>) => Wire.text(item, 'state') === 'waiting');
}

function defaultSettleDelay(ms: number): Promise<void> {
  return new Promise<void>((resolve: () => void) => {
    setTimeout(resolve, ms);
  });
}

function extractCapabilities(data: Record<string, Object>): RewindCapabilities | null {
  if (!Wire.has(data, 'capabilities')) return null;
  const raw = data['capabilities'];
  if (raw === null || raw === undefined || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const caps = Wire.record(raw);
  return {
    read: Wire.has(caps, 'read') ? Wire.bool(caps, 'read') : true,
    send: Wire.has(caps, 'send') ? Wire.bool(caps, 'send') : true,
    rewind: Wire.has(caps, 'rewind') ? Wire.bool(caps, 'rewind') : null,
    rewindCode: Wire.has(caps, 'rewind_code') ? Wire.bool(caps, 'rewind_code') : null,
    editInPlace: Wire.bool(caps, 'edit_in_place'),
  };
}

@ObservedV2
export class SessionRevision {
  @Trace forkState: string = 'idle';
  @Trace forkError: string = '';
  @Trace rewindState: string = 'idle';
  @Trace rewindError: string = '';

  // In-place edit state (#18238)
  @Trace editState: string = 'idle';
  @Trace editItemId: string = '';
  @Trace editText: string = '';
  @Trace editOriginalText: string = '';
  @Trace editOptimisticText: string = '';
  @Trace editError: string = '';
  @Trace editBranchChanged: boolean = false;
  @Trace editTurnsAfter: number = 0;
  @Trace editHiddenBackgroundTurns: number = 0;
  @Trace editConfirmNotice: string = '';
  @Trace editHasImages: boolean = false;

  // Read-only historical branch state (#18238)
  @Trace selectedBranchGroupId: string = '';
  @Trace selectedBranchId: string = '';
  @Trace branchLoading: boolean = false;
  @Trace branchError: string = '';
  @Trace branchRevision: number = 0;
  @Trace archivedNoticeCurrent: number = 0;
  @Trace archivedNoticeTotal: number = 0;

  private model: ClientModel | undefined;
  private row: ResourceRow | undefined;
  private repository: HubRepository | undefined;
  private ownerScope: string = '';
  private ownerTarget: string = '';
  private ownerGeneration: number = 0;
  private ownerRowKey: string = '';
  private ownerMachine: string = '';
  private ownerSession: string = '';
  private items: TranscriptItem[] = [];
  private currentHistory: string = '';
  private currentTailBranches: TailBranchSummary[] = [];
  private visible: boolean = false;
  private epoch: number = 0;
  private forkInFlight: boolean = false;
  private rewindInFlight: boolean = false;

  // In-place edit internal latch & idempotency state
  private editEpoch: number = 0;
  private editSourcePrefix: string = '';
  private editFingerprint: string = '';
  private editExpectedHistory: string = '';
  private editClientMsgId: string = '';
  private editGroupId: string = '';
  private editClearDraft: string = '';
  private editRewound: boolean = false;
  private editIsTerminalClaude: boolean = false;

  // Lazy-loaded historical branch cache (bounded to MAX_CACHED_BRANCHES)
  private branchPayloads: Map<string, BranchPayload> = new Map();
  private branchFetchEpoch: number = 0;
  private lastBranchGroupId: string = '';
  private lastBranchId: string = '';

  // Injectable delay for terminal Claude settle wait so unit tests run synchronously without sleeping.
  private settleDelay: (ms: number) => Promise<void> = defaultSettleDelay;

  setSettleDelayForTests(fn: (ms: number) => Promise<void>): void {
    this.settleDelay = fn;
  }

  /** Bind one visible conversation to an immutable copy of its raw transcript. This starts no reads or streams. */
  open(
    model: ClientModel,
    row: ResourceRow,
    items: readonly TranscriptItem[],
    visible: boolean = true,
    history: string = '',
    tailBranches: readonly TailBranchSummary[] = [],
  ): void {
    this.hide();
    this.epoch++;
    this.model = model;
    this.row = cloneRow(row);
    this.ownerScope = model.scope();
    this.ownerTarget = model.target(row);
    this.ownerGeneration = model.connectionGeneration();
    this.ownerRowKey = row.key();
    this.ownerMachine = row.machine;
    this.ownerSession = sessionId(row);
    this.items = sessionRevisionSnapshot(items);
    this.currentHistory = history;
    this.currentTailBranches = tailBranches.slice();
    this.visible = visible;
    try { this.repository = model.repo(); } catch (_) { this.repository = undefined; }
    this.forkState = 'idle';
    this.forkError = '';
    this.rewindState = 'idle';
    this.rewindError = '';
    this.forkInFlight = false;
    this.rewindInFlight = false;
    this.resetEditState();
    this.resetBranchState();
  }

  /** Replace the retained raw transcript snapshot. Rendered message strings are never accepted here. */
  updateItems(
    items: readonly TranscriptItem[],
    history?: string,
    tailBranches?: readonly TailBranchSummary[],
  ): void {
    if (!this.visible) return;
    this.items = sessionRevisionSnapshot(items);
    if (history !== undefined) this.currentHistory = history;
    if (tailBranches !== undefined) this.currentTailBranches = tailBranches.slice();
    if (this.editState === 'editing' && this.editItemId) {
      const currentFingerprint = sessionRevisionFingerprint(this.items, this.editItemId, undefined, '', this.currentHistory);
      const historyChanged = this.editExpectedHistory.length > 0 && this.currentHistory.length > 0 &&
        this.currentHistory !== this.editExpectedHistory;
      if (currentFingerprint !== this.editFingerprint || historyChanged) {
        this.editBranchChanged = true;
      }
    }
    this.branchRevision++;
  }

  /** Revoke pending admissions and release the snapshot. No automatic work is stopped or started. */
  hide(): void {
    this.visible = false;
    this.epoch++;
    this.items = [];
    this.currentHistory = '';
    this.currentTailBranches = [];
    this.model = undefined;
    this.row = undefined;
    this.repository = undefined;
    this.ownerScope = '';
    this.ownerTarget = '';
    this.ownerGeneration = 0;
    this.ownerRowKey = '';
    this.ownerMachine = '';
    this.ownerSession = '';
    this.resetEditState();
    this.resetBranchState();
  }

  private resetEditState(): void {
    this.editEpoch++;
    this.editState = 'idle';
    this.editItemId = '';
    this.editText = '';
    this.editOriginalText = '';
    this.editOptimisticText = '';
    this.editError = '';
    this.editBranchChanged = false;
    this.editTurnsAfter = 0;
    this.editHiddenBackgroundTurns = 0;
    this.editConfirmNotice = '';
    this.editSourcePrefix = '';
    this.editFingerprint = '';
    this.editExpectedHistory = '';
    this.editHasImages = false;
    this.editClientMsgId = '';
    this.editGroupId = '';
    this.editClearDraft = '';
    this.editRewound = false;
    this.editIsTerminalClaude = false;
  }

  private resetBranchState(): void {
    this.branchFetchEpoch++;
    this.selectedBranchGroupId = '';
    this.selectedBranchId = '';
    this.lastBranchGroupId = '';
    this.lastBranchId = '';
    this.branchLoading = false;
    this.branchError = '';
    this.archivedNoticeCurrent = 0;
    this.archivedNoticeTotal = 0;
    this.branchPayloads.clear();
    this.branchRevision++;
  }

  isCurrent(): boolean {
    return this.currentOwner(this.epoch);
  }

  history(): string {
    return this.currentHistory;
  }

  tailBranches(): readonly TailBranchSummary[] {
    return this.currentTailBranches.slice();
  }

  /** The native confirmation can retain this value and pass it back to fork/rewind. */
  fingerprint(itemId: string): string {
    if (!this.isCurrent()) return '';
    return sessionRevisionFingerprint(this.items, itemId, undefined, '', this.currentHistory);
  }

  /** Evaluates the shared cross-platform edit/rewind eligibility contract for one item. */
  eligibility(itemId: string): RewindEligibility {
    const empty: RewindEligibility = {
      showEditAction: false,
      actionLabel: 'none',
      canEditInPlace: false,
      canRewind: false,
      canRewindCode: false,
      blockReason: 'unsupported',
      confirmNotice: null,
    };
    if (!this.currentOwner(this.epoch)) return empty;
    const model = this.model;
    const row = model?.selected;
    if (!model || !row || !isConversation(row)) return empty;
    const item = this.items.find((candidate: TranscriptItem) => candidate.id === itemId);
    if (!item) {
      return {
        showEditAction: false,
        actionLabel: 'none',
        canEditInPlace: false,
        canRewind: false,
        canRewindCode: false,
        blockReason: 'non_user_item',
        confirmNotice: null,
      };
    }
    const entry = sessionRevisionEntry(itemId);
    if (entry === undefined || (item.kind === 'image' && imageHasToolUse(item))) {
      return {
        showEditAction: false,
        actionLabel: 'none',
        canEditInPlace: false,
        canRewind: false,
        canRewindCode: false,
        blockReason: 'non_user_item',
        confirmNotice: null,
      };
    }
    const session = this.buildEligibilitySession(model, row);
    const candidateItem = this.buildEligibilityItem(item);
    const viewerRole: ViewerRole = model.viewerRole || 'full';
    return evaluateRewindEligibility(viewerRole, session, candidateItem);
  }

  /** Fork support is authoritative only when this row explicitly carries can_fork=true. */
  canFork(itemId?: string): boolean {
    if (this.forkGate(itemId, true) !== '') return false;
    return true;
  }

  /** Returns a stable reason key when rewind is unavailable, or an empty string when it can be confirmed. */
  rewindBlock(itemId: string): string {
    return this.rewindGate(itemId, true);
  }

  canRewind(itemId: string): boolean {
    return this.rewindBlock(itemId) === '';
  }

  canRewindCode(itemId: string): boolean {
    return this.canRewind(itemId) && this.eligibility(itemId).canRewindCode;
  }

  canEditInPlace(itemId: string): boolean {
    return this.rewindBlock(itemId) === '' && this.eligibility(itemId).canEditInPlace;
  }

  editActionLabel(itemId: string): EditActionLabel {
    return this.eligibility(itemId).actionLabel;
  }

  confirmNotice(itemId: string): RewindConfirmNotice | null {
    return this.eligibility(itemId).confirmNotice;
  }

  laterTurnCounts(itemId: string): RewindTurnCounts {
    return countLaterTurns(this.items, itemId, sessionRevisionEntry);
  }

  /** Create an offline branch from a transcript reply after native confirmation. */
  async fork(itemId: string, expectedFingerprint: string): Promise<ResourceRow | undefined> {
    const gate = this.forkGate(itemId, true);
    if (gate !== '') { this.forkState = 'failed'; this.forkError = gate; return undefined; }
    if (!expectedFingerprint || this.fingerprint(itemId) !== expectedFingerprint) {
      this.forkState = 'failed'; this.forkError = 'session_revision_target_changed'; return undefined;
    }
    if (this.forkInFlight) return undefined;
    const model = this.model, row = this.row, repo = this.repository, epoch = this.epoch;
    if (!model || !row || !repo) { this.forkState = 'failed'; this.forkError = 'offline'; return undefined; }
    const sourceSession = this.ownerSession;
    const path = this.path(FORK_PATH);
    if (model.operationBlocked(path)) { this.forkState = 'pending'; this.forkError = 'pending_action'; return undefined; }
    const fingerprint = expectedFingerprint;
    const op = util.generateRandomUUID();
    this.forkInFlight = true; this.forkState = 'branching'; this.forkError = '';
    try {
      const result = await repo.call(path, 'POST', Wire.payload(['at_item_id'], [itemId]), op,
        (): boolean => this.forkAdmitted(model, row, repo, epoch, itemId, fingerprint));
      const forkedSession = Wire.text(result, 'session_id');
      if (!forkedSession || forkedSession === sourceSession) {
        if (this.epoch === epoch) { this.forkState = 'unknown'; this.forkError = 'result_unknown'; }
        return undefined;
      }
      if (this.epoch === epoch) { this.forkState = 'done'; this.forkError = ''; }
      return this.forkedRow(row, forkedSession);
    } catch (error) {
      const key = this.errorKey(error as Error, false);
      if (this.epoch === epoch) {
        this.forkError = key;
        this.forkState = error instanceof HttpFailure && error.resultPending ? 'pending' :
          error instanceof HttpFailure && error.resultUnknown ? 'unknown' : 'failed';
      }
      return undefined;
    } finally { if (this.epoch === epoch) this.forkInFlight = false; }
  }

  /** Rewind one user message after confirmation or as phase 1 of an in-place edit. */
  async rewind(
    itemId: string,
    restore: SessionRevisionRestore,
    expectedFingerprint: string,
    reason: SessionRevisionReason = 'rewind',
  ): Promise<SessionRevisionOutcome> {
    const outcome = new SessionRevisionOutcome();
    outcome.restore = restore;
    outcome.capturedDraft = this.model?.draft || '';
    outcome.capturedDraftRevision = this.model?.draftRevision || '';
    const gate = this.rewindGate(itemId, true);
    if (gate !== '') { outcome.error = gate; this.rewindState = 'failed'; this.rewindError = gate; return outcome; }
    if (restore !== 'conversation' && restore !== 'code_and_conversation') {
      outcome.error = 'unsupported'; this.rewindState = 'failed'; this.rewindError = outcome.error; return outcome;
    }
    const elig = this.eligibility(itemId);
    if (restore === 'code_and_conversation' && !elig.canRewindCode) {
      outcome.error = 'session_revision_unsupported'; this.rewindState = 'failed'; this.rewindError = outcome.error; return outcome;
    }
    if (!expectedFingerprint || this.fingerprint(itemId) !== expectedFingerprint) {
      outcome.error = 'session_revision_target_changed'; this.rewindState = 'failed'; this.rewindError = outcome.error; return outcome;
    }
    if (this.rewindInFlight) {
      outcome.error = 'pending_action'; this.rewindState = 'pending'; this.rewindError = outcome.error; return outcome;
    }
    const model = this.model, row = this.row, repo = this.repository, epoch = this.epoch;
    if (!model || !row || !repo) {
      outcome.error = 'offline'; this.rewindState = 'failed'; this.rewindError = outcome.error; return outcome;
    }
    const path = this.path(REWIND_PATH);
    if (model.operationBlocked(path)) {
      outcome.error = 'pending_action'; this.rewindState = 'pending'; this.rewindError = outcome.error; return outcome;
    }
    const fingerprint = expectedFingerprint;
    const snapshot = sessionRevisionSnapshot(this.items);
    const snapshotHistory = this.currentHistory;
    const sessionMeta = this.buildEligibilitySession(model, model.selected);
    const allowEmptyText = sessionMeta.capabilities?.editInPlace === true;
    let target: RevisionTarget | undefined = sessionRevisionTarget(snapshot, itemId, undefined, allowEmptyText);
    let hydratedItemId: string = '';
    let hydratedText: string | undefined = undefined;
    if (!target) {
      outcome.error = 'session_revision_no_text'; this.rewindState = 'failed'; this.rewindError = outcome.error; return outcome;
    }
    this.rewindInFlight = true; this.rewindState = 'rewinding'; this.rewindError = '';
    try {
      if (target.cutItemId) {
        hydratedItemId = target.cutItemId;
        const fullPath = this.path('/items/' + segment(hydratedItemId) + '/full');
        const full = await repo.call(fullPath, 'GET', {}, '',
          (): boolean => this.rewindAdmitted(model, row, repo, epoch, itemId, fingerprint));
        hydratedText = Wire.text(full, 'text');
        if (!this.rewindHydratedAdmitted(model, row, repo, epoch, snapshot, snapshotHistory, itemId, hydratedText, hydratedItemId)) {
          outcome.error = 'session_revision_target_changed'; this.setRewindState(epoch, 'failed', outcome.error); return outcome;
        }
        target = sessionRevisionTarget(snapshot, itemId, hydratedText, allowEmptyText);
        if (!target) {
          outcome.error = 'session_revision_no_text'; this.setRewindState(epoch, 'failed', outcome.error); return outcome;
        }
      }
      const admitted = hydratedText === undefined ? this.rewindAdmitted(model, row, repo, epoch, itemId, fingerprint) :
        this.rewindHydratedAdmitted(model, row, repo, epoch, snapshot, snapshotHistory, itemId, hydratedText, hydratedItemId);
      if (!admitted) {
        outcome.error = 'session_revision_target_changed'; this.setRewindState(epoch, 'failed', outcome.error); return outcome;
      }
      const body: Record<string, Object> = Wire.payload(
        ['prompt', 'occurrence', 'prompts_after', 'restore', 'target_item_id', 'reason'],
        [target.prompt, target.occurrence, target.promptsAfter, restore, itemId, reason],
      );
      if (snapshotHistory) body['expected_history'] = snapshotHistory;
      const result = await repo.call(path, 'POST', body, util.generateRandomUUID(),
        (): boolean => hydratedText === undefined ? this.rewindAdmitted(model, row, repo, epoch, itemId, fingerprint) :
          this.rewindHydratedAdmitted(model, row, repo, epoch, snapshot, snapshotHistory, itemId, hydratedText, hydratedItemId));
      outcome.prompt = Wire.text(result, 'prompt', target.prompt) || target.prompt;
      outcome.restore = Wire.text(result, 'restore', restore);
      outcome.inputCleared = Wire.bool(result, 'input_cleared');
      outcome.codeRestored = Wire.bool(result, 'code_restored');
      outcome.branchId = Wire.text(result, 'branch_id');
      outcome.branchGroupId = Wire.text(result, 'branch_group_id');
      outcome.history = Wire.text(result, 'history');
      outcome.state = 'done';
      outcome.draftUnchanged = this.currentOwner(epoch) && model.draft === outcome.capturedDraft &&
        model.draftRevision === outcome.capturedDraftRevision;
      outcome.canFillDraft = outcome.inputCleared && outcome.capturedDraft.trim().length === 0 && outcome.draftUnchanged;
      if (this.epoch === epoch) { this.rewindState = 'done'; this.rewindError = ''; }
      return outcome;
    } catch (error) {
      const key = this.errorKey(error as Error, true);
      outcome.error = key;
      outcome.state = error instanceof HttpFailure && error.resultPending ? 'pending' :
        error instanceof HttpFailure && error.resultUnknown ? 'unknown' : 'failed';
      if (this.epoch === epoch) { this.rewindState = outcome.state; this.rewindError = key; }
      return outcome;
    } finally { if (this.epoch === epoch) this.rewindInFlight = false; }
  }

  /** Opens the inline in-place editor on one eligible user bubble with zero network requests for untruncated text. */
  beginEdit(itemId: string, displayedText?: string): boolean {
    if (!this.isCurrent() || this.viewingHistory()) return false;
    if (this.editState === 'rewinding' || this.editState === 'sending' || this.editState === 'send_failed') return false;
    const elig = this.eligibility(itemId);
    if (!elig.canEditInPlace || this.rewindGate(itemId, true) !== '') return false;
    const model = this.model, row = model?.selected;
    if (!model || !row) return false;
    const prompt = sessionRevisionPromptForItem(this.items, itemId);
    const item = this.items.find((candidate: TranscriptItem) => candidate.id === itemId);
    if (!prompt || !item) return false;
    const rawText = prompt.raw;
    const shown = displayedText !== undefined ? displayedText : rawText;
    const split = splitEditablePrefix(rawText, shown);
    const counts = countLaterTurns(this.items, itemId, sessionRevisionEntry);
    const session = this.buildEligibilitySession(model, row);
    const existingGroup = parseBranchGroup(item['branch_group']);

    this.editEpoch++;
    this.editState = 'editing';
    this.editItemId = itemId;
    this.editSourcePrefix = split.prefix;
    this.editOriginalText = split.editable;
    this.editText = split.editable;
    this.editOptimisticText = '';
    this.editError = '';
    this.editBranchChanged = false;
    this.editTurnsAfter = counts.turnsAfter;
    this.editHiddenBackgroundTurns = counts.hiddenBackgroundTurns;
    this.editConfirmNotice = elig.confirmNotice || (session.assistant ? 'assistant_baseline' : 'agent_conversation');
    this.editFingerprint = this.fingerprint(itemId);
    this.editExpectedHistory = this.currentHistory;
    this.editHasImages = prompt.hasImages;
    this.editClientMsgId = '';
    this.editGroupId = existingGroup?.group_id || '';
    this.editClearDraft = '';
    this.editRewound = false;
    this.editIsTerminalClaude = isTerminalClaudeSession(session);

    const cutId = sessionRevisionCutItem(this.items, itemId);
    if (cutId && this.repository) {
      void this.hydrateEditOriginal(this.epoch, this.editEpoch, cutId, split.editable);
    }
    return true;
  }

  private async hydrateEditOriginal(epoch: number, editEpoch: number, cutItemId: string, initialEditable: string): Promise<void> {
    const repo = this.repository;
    if (!repo) return;
    try {
      const full = await repo.call(this.path('/items/' + segment(cutItemId) + '/full'), 'GET', {}, '',
        (): boolean => this.epoch === epoch && this.editEpoch === editEpoch && this.editState === 'editing');
      if (this.epoch !== epoch || this.editEpoch !== editEpoch || this.editState !== 'editing') return;
      const fullText = Wire.text(full, 'text');
      if (!fullText) return;
      if (this.editText === initialEditable) {
        const split = splitEditablePrefix(fullText, fullText.startsWith(this.editSourcePrefix)
          ? fullText.slice(this.editSourcePrefix.length) : fullText);
        this.editOriginalText = split.editable;
        this.editText = split.editable;
      }
    } catch (_) { /* Submit still hydrates via /full before rewinding. */ }
  }

  updateEditText(text: string): void {
    if (this.editState !== 'editing') return;
    this.editText = text;
    if (this.editError && !this.editBranchChanged) this.editError = '';
  }

  canSubmitEdit(): boolean {
    if (this.editState !== 'editing' || !this.editItemId || this.editBranchChanged) return false;
    if (!this.editText.trim() || this.editText === this.editOriginalText) return false;
    return this.canEditInPlace(this.editItemId);
  }

  /** Cancels in-place editing or dismisses a failed replacement bubble with zero network requests. */
  cancelEdit(): void {
    if (this.editState === 'rewinding' || this.editState === 'sending') return;
    this.resetEditState();
  }

  /** Refreshes the edit confirmation target after the transcript changed while the editor was open. */
  acknowledgeEditBranchChange(): boolean {
    if (this.editState !== 'editing' || !this.editItemId) return false;
    if (!this.canEditInPlace(this.editItemId)) {
      this.editError = this.rewindBlock(this.editItemId) || 'session_revision_target_changed';
      return false;
    }
    const counts = countLaterTurns(this.items, this.editItemId, sessionRevisionEntry);
    this.editFingerprint = this.fingerprint(this.editItemId);
    this.editExpectedHistory = this.currentHistory;
    this.editTurnsAfter = counts.turnsAfter;
    this.editHiddenBackgroundTurns = counts.hiddenBackgroundTurns;
    this.editBranchChanged = false;
    this.editError = '';
    return true;
  }

  /**
   * Executes two-phase in-place edit:
   * 1. `POST .../rewind` (`restore: 'conversation'`, `target_item_id`, `expected_history`, `reason: 'edit'`).
   *    If rewind fails, restores the inline editor with the user's edited text intact and never sends.
   * 2. `POST .../messages` (`client_msg_id`, `edit_group_id`, optional `reuse_images_from_item_id` / `clear_draft`).
   *    If send fails, preserves the edited text in `send_failed` state with Retry Send — never retrying rewind.
   */
  async submitEdit(): Promise<boolean> {
    if (this.editState !== 'editing' || !this.editItemId) return false;
    if (!this.editText.trim() || this.editText === this.editOriginalText) return false;
    if (!this.currentOwner(this.epoch)) {
      this.editError = 'request_updated';
      return false;
    }
    const itemId = this.editItemId;
    const currentFingerprint = this.fingerprint(itemId);
    const historyChanged = this.editExpectedHistory.length > 0 && this.currentHistory.length > 0 &&
      this.currentHistory !== this.editExpectedHistory;
    if (this.editBranchChanged || !currentFingerprint || currentFingerprint !== this.editFingerprint || historyChanged) {
      this.editBranchChanged = true;
      this.editError = 'session_revision_target_changed';
      return false;
    }
    if (!this.canEditInPlace(itemId)) {
      this.editError = this.rewindBlock(itemId) || 'session_revision_unsupported';
      return false;
    }
    const epoch = this.epoch;
    const editEpoch = this.editEpoch;
    const fingerprint = this.editFingerprint;
    const isTerminalClaude = this.editIsTerminalClaude;

    this.editOptimisticText = this.editText;
    this.editState = 'rewinding';
    this.editError = '';

    const outcome = await this.rewind(itemId, 'conversation', fingerprint, 'edit');
    if (this.epoch !== epoch || this.editEpoch !== editEpoch) return false;
    if (outcome.state !== 'done') {
      this.editState = 'editing';
      this.editOptimisticText = '';
      this.editError = outcome.error || 'session_revision_failed';
      if (outcome.error === 'session_revision_mismatch' || outcome.error === 'session_revision_target_changed') {
        this.editBranchChanged = true;
      }
      return false;
    }

    // Rewind committed on the server: latch `editRewound` so rewind is never re-run for this edit.
    this.editRewound = true;
    if (outcome.branchGroupId) this.editGroupId = outcome.branchGroupId;
    if (outcome.history) this.currentHistory = outcome.history;
    this.editClearDraft = isTerminalClaude ? outcome.prompt : '';
    if (!this.editClientMsgId) this.editClientMsgId = util.generateRandomUUID();

    if (isTerminalClaude) {
      await this.settleDelay(TERMINAL_CLAUDE_EDIT_SETTLE_MS);
      if (this.epoch !== epoch || this.editEpoch !== editEpoch || !this.currentOwner(epoch)) {
        if (this.epoch === epoch && this.editEpoch === editEpoch) {
          this.editState = 'send_failed';
          this.editError = 'request_updated';
        }
        return false;
      }
    }

    return this.dispatchEditedMessage(epoch, editEpoch);
  }

  /** Retries only phase 2 (`POST .../messages`) after a send failure without ever re-running rewind. */
  async retryEditSend(): Promise<boolean> {
    if (this.editState !== 'send_failed' || !this.editRewound || !this.editClientMsgId) return false;
    if (!this.currentOwner(this.epoch)) {
      this.editError = 'request_updated';
      return false;
    }
    return this.dispatchEditedMessage(this.epoch, this.editEpoch);
  }

  private async dispatchEditedMessage(epoch: number, editEpoch: number): Promise<boolean> {
    const model = this.model, row = this.row, repo = this.repository;
    if (!model || !row || !repo || !this.currentOwner(epoch)) {
      if (this.epoch === epoch && this.editEpoch === editEpoch) {
        this.editState = 'send_failed';
        this.editError = 'offline';
      }
      return false;
    }
    this.editState = 'sending';
    this.editError = '';
    const fullText = this.editSourcePrefix + this.editText;
    const body: Record<string, Object> = Wire.payload(['text', 'client_msg_id'], [fullText, this.editClientMsgId]);
    if (this.editGroupId) body['edit_group_id'] = this.editGroupId;
    if (this.editHasImages && this.editItemId) body['reuse_images_from_item_id'] = this.editItemId;
    if (this.editClearDraft) body['clear_draft'] = this.editClearDraft;
    try {
      await repo.call(
        this.path(MESSAGES_PATH),
        'POST',
        body,
        this.editClientMsgId,
        (): boolean => this.currentOwner(epoch) && this.epoch === epoch && this.editEpoch === editEpoch,
        true,
      );
      if (this.epoch !== epoch || this.editEpoch !== editEpoch) return false;
      this.resetEditState();
      return true;
    } catch (error) {
      if (this.epoch !== epoch || this.editEpoch !== editEpoch) return false;
      this.editState = 'send_failed';
      this.editError = this.errorKey(error as Error, false);
      return false;
    }
  }

  /** Returns the selected historical branch ref, or null when viewing the active branch. */
  selectedBranch(): SelectedBranchRef | null {
    if (!this.selectedBranchId || !this.selectedBranchGroupId) return null;
    if (!this.branchPayloads.has(this.selectedBranchId)) return null;
    return { group_id: this.selectedBranchGroupId, branch_id: this.selectedBranchId };
  }

  viewingHistory(): boolean {
    return this.selectedBranch() !== null;
  }

  /** Computes the current active or read-only historical branch projection. */
  branchView(activeFeed: readonly JsonObject[] = []): BranchViewProjection {
    const payloads: Record<string, BranchPayload> = {};
    this.branchPayloads.forEach((payload: BranchPayload, key: string) => {
      payloads[key] = payload;
    });
    return projectBranchView({
      active_items: this.items,
      active_feed: activeFeed,
      tail_branches: this.currentTailBranches,
      branch_payloads: payloads,
      selected_branch: this.selectedBranch(),
    });
  }

  /** Steps backward (`-1`) or forward (`+1`) on an edited bubble's `‹ k/n ›` pill. */
  async stepBranch(groupId: string, delta: -1 | 1): Promise<boolean> {
    if (!this.isCurrent() || this.editState !== 'idle') return false;
    const step = resolveBranchStep(this.items, this.selectedBranch(), groupId, delta);
    if (step.kind === 'active') {
      this.returnToCurrentBranch();
      return true;
    }
    if (step.kind === 'branch' && step.selected) {
      return this.selectBranch(step.selected.group_id, step.selected.branch_id);
    }
    return false;
  }

  /** Opens a detached pure-rewind tail branch read-only. */
  async openTailBranch(branchId?: string): Promise<boolean> {
    if (!this.isCurrent() || this.editState !== 'idle' || this.currentTailBranches.length === 0) return false;
    const target = branchId
      ? this.currentTailBranches.find((entry: TailBranchSummary) => entry.branch_id === branchId)
      : this.currentTailBranches[0];
    if (!target) return false;
    return this.selectBranch(target.group_id, target.branch_id);
  }

  /** Returns the decoded BranchGroup metadata for an active or historical transcript item if it has multiple versions. */
  branchGroupFor(itemId: string): BranchGroupMeta | undefined {
    if (!itemId) return undefined;
    const item = this.items.find((candidate: TranscriptItem) => candidate.id === itemId);
    if (item) {
      const activeGroup = parseBranchGroup(item['branch_group']);
      if (activeGroup !== undefined) return activeGroup;
    }
    const selected = this.selectedBranch();
    const payload = selected ? this.branchPayloads.get(selected.branch_id) : undefined;
    if (!payload) return undefined;
    const histItem = payload.items.find((candidate: TranscriptItem) => candidate.id === itemId);
    if (histItem) {
      const nested = parseBranchGroup(histItem['branch_group']);
      if (nested !== undefined) return nested;
    }
    const rootId = payload.replaced_item_id || (payload.items.length > 0 ? payload.items[0].id : '');
    if (itemId === rootId) {
      for (const candidate of this.items) {
        const group = parseBranchGroup(candidate['branch_group']);
        if (group !== undefined && group.group_id === payload.group_id) return group;
      }
    }
    return undefined;
  }

  /** Lazily fetches and enters a read-only historical branch via GET .../branches/{branch_id}. */
  async selectBranch(groupId: string, branchId: string): Promise<boolean> {
    if (!groupId || !branchId || !this.isCurrent() || this.editState !== 'idle') return false;
    this.lastBranchGroupId = groupId;
    this.lastBranchId = branchId;
    this.archivedNoticeCurrent = 0;
    this.archivedNoticeTotal = 0;
    if (this.branchPayloads.has(branchId)) {
      this.selectedBranchGroupId = groupId;
      this.selectedBranchId = branchId;
      this.branchError = '';
      this.branchLoading = false;
      this.branchRevision++;
      return true;
    }
    const repo = this.repository;
    if (!repo) {
      this.branchError = 'offline';
      return false;
    }
    const epoch = this.epoch;
    const fetchEpoch = ++this.branchFetchEpoch;
    this.branchLoading = true;
    this.branchError = '';
    const path = this.branchPath(branchId);
    try {
      const result = await repo.call(path, 'GET', {}, '',
        (): boolean => this.currentOwner(epoch) && this.epoch === epoch && this.branchFetchEpoch === fetchEpoch);
      if (this.epoch !== epoch || this.branchFetchEpoch !== fetchEpoch || !this.currentOwner(epoch)) return false;
      const parsed = parseBranchPayload(result);
      if (!parsed) {
        this.branchError = 'branch_unavailable';
        return false;
      }
      this.cacheBranchPayload(parsed);
      this.selectedBranchGroupId = groupId;
      this.selectedBranchId = parsed.branch_id;
      this.branchError = '';
      this.branchRevision++;
      return true;
    } catch (error) {
      if (this.epoch !== epoch || this.branchFetchEpoch !== fetchEpoch) return false;
      if (error instanceof HttpFailure && [404, 405, 501].includes(error.status)) {
        this.branchError = 'branch_unavailable';
      } else {
        this.branchError = this.errorKey(error as Error, false);
      }
      return false;
    } finally {
      if (this.epoch === epoch && this.branchFetchEpoch === fetchEpoch) {
        this.branchLoading = false;
      }
    }
  }

  /** Retries the most recently requested historical branch after a transient load failure. */
  async retrySelectedBranch(): Promise<boolean> {
    if (this.branchLoading || !this.lastBranchGroupId || !this.lastBranchId) return false;
    return this.selectBranch(this.lastBranchGroupId, this.lastBranchId);
  }

  /** Opens an edited/archived historical branch version and records version notice metadata. */
  async openArchivedItem(groupId: string, branchId: string, currentIndex?: number, total?: number): Promise<boolean> {
    const ok = await this.selectBranch(groupId, branchId);
    if (!ok) return false;
    const group = this.items
      .map((candidate: TranscriptItem) => parseBranchGroup(candidate['branch_group']))
      .find((entry: BranchGroupMeta | undefined) => entry !== undefined && entry.group_id === groupId);
    const matchedVersion = group?.versions.find((v) => v.branch_id === branchId);
    const resolvedCurrent = currentIndex ?? matchedVersion?.version_index ?? this.branchPayloads.get(branchId)?.version_index ?? 0;
    const resolvedTotal = total ?? group?.total ?? 0;
    if (resolvedCurrent > 0 && resolvedTotal > 1) {
      this.archivedNoticeCurrent = resolvedCurrent;
      this.archivedNoticeTotal = resolvedTotal;
    }
    this.branchRevision++;
    return true;
  }

  /** Returns immediately to the current active branch with zero network requests. */
  returnToCurrentBranch(): void {
    this.branchFetchEpoch++;
    this.selectedBranchGroupId = '';
    this.selectedBranchId = '';
    this.lastBranchGroupId = '';
    this.lastBranchId = '';
    this.branchLoading = false;
    this.branchError = '';
    this.archivedNoticeCurrent = 0;
    this.archivedNoticeTotal = 0;
    this.branchRevision++;
  }

  private cacheBranchPayload(payload: BranchPayload): void {
    if (this.branchPayloads.has(payload.branch_id)) {
      this.branchPayloads.delete(payload.branch_id);
    }
    this.branchPayloads.set(payload.branch_id, payload);
    while (this.branchPayloads.size > MAX_CACHED_BRANCHES) {
      const oldest = this.branchPayloads.keys().next().value as string | undefined;
      if (!oldest) break;
      this.branchPayloads.delete(oldest);
    }
  }

  private buildEligibilitySession(model: ClientModel, row: ResourceRow): RewindEligibilitySession {
    const sessRow = typeof model.revisionSessionRow === 'function' ? model.revisionSessionRow(row) : row;
    const convRow = typeof model.revisionConversationRow === 'function' ? model.revisionConversationRow(row) : undefined;
    const sessData = sessRow.data();
    const convData: Record<string, Object> = convRow ? convRow.data() : {};
    const caps = extractCapabilities(sessData) ?? extractCapabilities(convData);
    const sid = sessionId(row);
    const assistant = row.kind === 'conversation' || Wire.bool(sessData, 'assistant') || Wire.bool(convData, 'assistant');
    const agent = Wire.text(sessData, 'agent') || Wire.text(sessData, 'launcher') ||
      Wire.text(convData, 'agent') || Wire.text(convData, 'launcher');
    // Pass the raw driver descriptor through into the eligibility snapshot so the
    // RewindEdit branch can parse descriptor-declared behaviors (e.g. behaviors.rewind).
    const driver = Object.keys(Wire.object(sessData, 'driver')).length > 0
      ? Wire.object(sessData, 'driver')
      : (Object.keys(Wire.object(convData, 'driver')).length > 0 ? Wire.object(convData, 'driver') : undefined);
    const rawSource = Wire.text(sessData, 'source_kind') || Wire.text(convData, 'source_kind');
    const sourceKind = rawSource ? rawSource : null;
    const isSubagent = Wire.bool(sessData, 'is_subagent') || Wire.bool(convData, 'is_subagent') || sid.includes('@');
    const guest = Wire.bool(sessData, 'guest') || Wire.bool(convData, 'guest') ||
      !!Wire.text(sessData, 'guest_kind') || !!Wire.text(convData, 'guest_kind');
    const archived = Wire.bool(sessData, 'archived') || Wire.bool(convData, 'archived');
    const readOnly = Wire.bool(sessData, 'read_only', Wire.bool(sessData, 'readonly')) ||
      Wire.bool(convData, 'read_only', Wire.bool(convData, 'readonly'));

    const states = [
      Wire.text(sessData, 'state'),
      Wire.text(sessData, 'status'),
      Wire.text(convData, 'state'),
      Wire.text(convData, 'status'),
      sessRow.state,
      row.state,
    ];
    let state = 'idle';
    if (states.includes('needs_you') || states.includes('blocked')) state = 'needs_you';
    else if (states.includes('working')) state = 'working';
    else if (states.includes('offline')) state = 'offline';

    const starting = Wire.bool(sessData, 'starting') || Wire.bool(convData, 'starting');
    let pendingInteractions = Math.max(
      Wire.number(sessData, 'pending_interactions'),
      Wire.number(convData, 'pending_interactions'),
    );
    if (this.hasOpenDecision(model)) pendingInteractions = Math.max(1, pendingInteractions);

    const hasQueuedMessages = Wire.bool(sessData, 'has_queued_messages') || Wire.bool(convData, 'has_queued_messages') ||
      hasOwnQueuedEntries(sessData) || hasOwnQueuedEntries(convData) ||
      hasWaitingUndelivered(sessData) || hasWaitingUndelivered(convData);
    const hasPendingInput = Wire.bool(sessData, 'has_pending_input') || Wire.bool(convData, 'has_pending_input') ||
      Wire.bool(sessData, 'pending_input') || Wire.bool(convData, 'pending_input') ||
      Wire.bool(sessData, 'conversation_input_pending') || Wire.bool(convData, 'conversation_input_pending');
    const switching = Wire.bool(sessData, 'switching') || Wire.bool(convData, 'switching') ||
      Object.keys(Wire.object(sessData, 'pending_switch')).length > 0 ||
      Object.keys(Wire.object(convData, 'pending_switch')).length > 0;
    const compacting =
      Wire.text(Wire.object(sessData, 'compaction'), 'state') === 'running' ||
      Wire.text(Wire.object(convData, 'compaction'), 'state') === 'running' ||
      (typeof model.hasCompactionInFlight === 'function' ? model.hasCompactionInFlight() : false);
    const localSending = (typeof model.hasLocalSendInFlight === 'function' ? model.hasLocalSendInFlight() : false) || compacting;

    return {
      sessionId: sid,
      assistant,
      assistantKind: Wire.text(convData, 'assistant_kind', Wire.text(sessData, 'assistant_kind')) || undefined,
      agent,
      sourceKind,
      isSubagent,
      guest,
      archived,
      readOnly,
      state,
      starting,
      pendingInteractions,
      hasQueuedMessages,
      hasPendingInput,
      switching,
      localSending,
      capabilities: caps,
      driver,
    };
  }

  private buildEligibilityItem(item: TranscriptItem): RewindEligibilityItem {
    const prompt = sessionRevisionPromptForItem(this.items, item.id);
    const hasImages = prompt ? prompt.hasImages : (item.kind === 'image' && !imageHasToolUse(item));
    const imageOnly = prompt ? prompt.imageOnly : (item.kind === 'image' && !imageHasToolUse(item));
    const from = typeof item['from'] === 'string' ? item['from'] as string : '';
    return {
      id: item.id,
      role: item.role || '',
      kind: item.kind,
      text: typeof item.text === 'string' ? item.text : '',
      hasImages,
      imageOnly,
      queued: queuedItem(item),
      wake: item.wake === true,
      from,
      injected: injectedItem(item),
      sourceKind: transcriptItemSourceKind(item),
      beforeCompact: item['before_compact'] === true,
      retiredSegment: item['retired_segment'] === true,
      withdrawn: (item as Object as Record<string, Object>)['withdrawn'] === true,
    };
  }

  private hasOpenDecision(model: ClientModel): boolean {
    const decision = model.decision;
    return !!decision && decision.machine === this.ownerMachine && decision.session === this.ownerSession &&
      ['open', 'pending', 'unknown', 'answering'].includes(decision.status);
  }

  private currentOwner(epoch: number): boolean {
    const model = this.model, row = this.row, repo = this.repository;
    if (!this.visible || epoch !== this.epoch || !model || !row || !repo || !this.ownerMachine || !this.ownerSession ||
      !model.connected) return false;
    if (model.connectionGeneration() !== this.ownerGeneration || model.scope() !== this.ownerScope || !model.owns(this.ownerGeneration, this.ownerScope)) return false;
    if (model.target() !== this.ownerTarget || model.target(row) !== this.ownerTarget || model.selected.key() !== this.ownerRowKey) return false;
    if (model.selected.manager !== row.manager || model.selected.machine !== this.ownerMachine || sessionId(model.selected) !== this.ownerSession) return false;
    try { if (model.repo() !== repo) return false; } catch (_) { return false; }
    return true;
  }

  private forkGate(itemId: string | undefined, includeBusy: boolean): string {
    if (!this.currentOwner(this.epoch)) return 'request_updated';
    const model = this.model;
    if (!model) return 'request_updated';
    const row = model.selected;
    const sid = this.ownerSession || sessionId(row);
    if (sid.includes('@') || Wire.bool(row.data(), 'is_subagent') || Wire.text(row.data(), 'source_kind') === 'subagent_transcript') {
      return 'session_revision_unsupported';
    }
    if (!isConversation(row) || Wire.bool(row.data(), 'can_fork') !== true) return 'session_revision_unsupported';
    if (includeBusy) {
      if (this.forkInFlight || this.forkState === 'pending' || this.forkState === 'unknown') return 'pending_action';
      if (model.operationBlocked(this.path(FORK_PATH))) return 'pending_action';
    }
    if (itemId !== undefined) {
      const item = this.items.find((candidate: TranscriptItem) => candidate.id === itemId);
      if (!item || item.role !== 'assistant' || sessionRevisionEntry(itemId) === undefined) return 'session_revision_target_invalid';
    }
    return '';
  }

  private rewindGate(itemId: string, includeBusy: boolean): string {
    if (!this.currentOwner(this.epoch)) return 'request_updated';
    const model = this.model, row = model?.selected;
    if (!row || !model || !isConversation(row)) return 'session_revision_unsupported';
    const elig = this.eligibility(itemId);
    if (!elig.canRewind) {
      if (elig.blockReason === 'needs_you' && this.hasOpenDecision(model)) return 'session_revision_open_request';
      return blockReasonToStringKey(elig.blockReason) || 'session_revision_unsupported';
    }
    if (includeBusy && (this.rewindInFlight || this.rewindState === 'pending' || this.rewindState === 'unknown' ||
      model.operationBlocked(this.path(REWIND_PATH)))) return 'pending_action';
    return '';
  }

  private forkAdmitted(model: ClientModel, row: ResourceRow, repo: HubRepository, epoch: number, itemId: string, fingerprint: string): boolean {
    return this.currentOwner(epoch) && this.model === model && this.row?.key() === row.key() && this.repository === repo &&
      this.forkGate(itemId, false) === '' &&
      sessionRevisionFingerprint(this.items, itemId, undefined, '', this.currentHistory) === fingerprint;
  }

  private rewindAdmitted(model: ClientModel, row: ResourceRow, repo: HubRepository, epoch: number, itemId: string, fingerprint: string): boolean {
    return this.currentOwner(epoch) && this.model === model && this.row?.key() === row.key() && this.repository === repo &&
      this.rewindGate(itemId, false) === '' &&
      sessionRevisionFingerprint(this.items, itemId, undefined, '', this.currentHistory) === fingerprint;
  }

  private rewindHydratedAdmitted(
    model: ClientModel,
    row: ResourceRow,
    repo: HubRepository,
    epoch: number,
    snapshot: readonly TranscriptItem[],
    snapshotHistory: string,
    itemId: string,
    full: string,
    hydratedItemId: string,
  ): boolean {
    return this.currentOwner(epoch) && this.model === model && this.row?.key() === row.key() && this.repository === repo &&
      this.rewindGate(itemId, false) === '' &&
      sessionRevisionHydrationMatches(snapshot, this.items, itemId, full, hydratedItemId, snapshotHistory, this.currentHistory);
  }

  private path(suffix: string): string {
    return '/api/v1/sessions/' + segment(this.ownerMachine) + '/' + segment(this.ownerSession) + suffix;
  }

  private branchPath(branchId: string): string {
    return '/api/v1/assistant/conversations/' + segment(this.ownerMachine) + '/' + segment(this.ownerSession) +
      '/branches/' + segment(branchId) + '?fold_work=1&lazy_images=1';
  }

  private forkedRow(source: ResourceRow, id: string): ResourceRow {
    const data = Wire.payload(['id', 'session_id', 'machine_id', 'manager', 'title', 'cwd', 'status', 'state', 'can_fork'],
      [id, id, source.machine, source.manager, source.title, source.path, 'offline', 'offline', Wire.bool(source.data(), 'can_fork')]);
    const row = ResourceRow.from(data, source.kind);
    row.manager = source.manager; row.machine = source.machine; row.session = id; row.path = source.path; row.state = 'offline';
    return row;
  }

  private setRewindState(epoch: number, state: string, error: string): void {
    if (this.epoch !== epoch) return;
    this.rewindState = state;
    this.rewindError = error;
  }

  private errorKey(error: Error, rewind: boolean): string {
    if (error instanceof HttpFailure) {
      if (error.resultPending) return 'pending';
      if (error.resultUnknown) return 'result_unknown';
      if (rewind && (error.status === 404 || error.status === 405) && error.code !== 'gone') return 'session_revision_hub_outdated';
      if (rewind && error.status === 403) return 'session_revision_full_access';
      if (error.code.includes('timeout')) return 'session_revision_timeout';
      if (rewind) {
        if (error.code === 'rewind_busy') return 'session_revision_working';
        if (error.code === 'dialog_open') return 'session_revision_dialog_open';
        if (error.code === 'input_draft') return 'session_revision_input_draft';
        if (error.code === 'rewind_unsupported' || error.code === 'node_outdated') return 'session_revision_unsupported';
        if (error.code === 'rewind_before_compact') return 'session_revision_before_compact';
        if (error.code === 'rewind_retired_segment') return 'session_revision_retired_segment';
        if (error.code === 'rewind_nothing') return 'session_revision_nothing';
        if (error.code === 'rewind_mismatch') return 'session_revision_mismatch';
        if (error.code === 'rewind_failed') return 'session_revision_failed';
      } else {
        if (error.code === 'fork_unsupported') return 'session_revision_unsupported';
        if (error.code === 'fork_turn_running') return 'session_revision_fork_turn_running';
        if (error.code === 'fork_item_missing') return 'session_revision_target_changed';
      }
      return error.code || 'failed';
    }
    if (['offline', 'pending_action', 'request_updated', 'permission_denied', 'storage_unavailable'].includes(error.message)) return error.message;
    if (error.message.includes('timeout')) return 'session_revision_timeout';
    return 'failed';
  }
}
