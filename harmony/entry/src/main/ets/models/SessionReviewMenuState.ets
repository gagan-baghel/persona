import {
  classifySessionReviewStartError,
  extractHubErrorMessage,
  isSessionReviewSourceBusy,
  parseSessionReviewStart,
  parseSessionReviewState,
  sessionReviewTargetKey,
  showSessionReviewerPicker,
  supportsSessionReview
} from '../core/CrossModelReview';
import type { SessionReviewBusyInput, SessionReviewReviewer, SessionReviewStateResponse } from '../core/CrossModelReview';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { ClientModel } from './ClientModel';
import { interactionIsSessionReview } from './InteractionDecision';
import { toastCenter } from './ToastCenter';
import { Decision, Wire } from './Wire';

/**
 * Shared reactive controller for Session Review menu actions ("Review this work" and
 * heterogeneous "Review with...") across Conversation.ets and Index.ets.
 *
 * Enforces strict cross-session isolation and generation race guards:
 * - Switching sessions immediately invalidates in-flight GET /review fetches via `reqSeq`
 *   and resets state so stale responses never leak into another session.
 * - `startReview` invalidates in-flight GET /review requests on entry and on state writeback
 *   so late GET responses (`running: false`) can never clobber a newly started review.
 * - Per-session `startingKeys` isolates in-flight POST /review requests across sessions.
 * - `dispose()` prevents late callbacks from mutating disposed UI state.
 */
@ObservedV2
export class SessionReviewMenuState {
  @Trace targetKey: string = '';
  @Trace loading: boolean = false;
  @Trace state: SessionReviewStateResponse | undefined = undefined;
  @Trace loadError: string = '';
  @Trace startingKeys: string[] = [];

  private reqSeq: number = 0;
  private mounted: boolean = true;
  private lastMenuOpen: boolean = false;

  private sessionMachine(model: ClientModel): string {
    return (model.selected.machine || '').trim();
  }

  private sessionId(model: ClientModel): string {
    return (model.selected.session || model.selected.id || '').trim();
  }

  private isFullRole(model: ClientModel): boolean {
    const role = (model.viewerRole || 'full').trim().toLowerCase();
    return role === 'full';
  }

  eligible(model: ClientModel): boolean {
    if (!supportsSessionReview(model.features)) return false;
    if (!model.connected || model.demo) return false;
    if (!this.isFullRole(model)) return false;
    if (model.selected.kind !== 'session') return false;
    const mid = this.sessionMachine(model);
    const sid = this.sessionId(model);
    if (!mid || !sid) return false;
    const selectedData = model.selected.data();
    const isSubagent = sid.includes('@') ||
      Wire.bool(selectedData, 'is_subagent') ||
      Wire.text(selectedData, 'source_kind') === 'subagent_transcript';
    if (isSubagent) return false;
    const isArchivedOrDeleted = Wire.bool(selectedData, 'archived') ||
      !!Wire.text(selectedData, 'archived_at') ||
      Wire.bool(selectedData, 'deleted') ||
      !!Wire.text(selectedData, 'deleted_at');
    if (isArchivedOrDeleted) return false;
    const isAssistantSession = Wire.bool(selectedData, 'assistant') ||
      Wire.bool(selectedData, 'is_assistant') ||
      Wire.text(selectedData, 'kind') === 'assistant' ||
      Wire.text(selectedData, 'source_kind') === 'assistant';
    return !isAssistantSession;
  }

  private computeTargetKey(model: ClientModel): string {
    if (!this.eligible(model)) return '';
    return sessionReviewTargetKey(model.scope(), this.sessionMachine(model), this.sessionId(model));
  }

  syncTarget(model: ClientModel): string {
    const nextKey = this.computeTargetKey(model);
    if (nextKey !== this.targetKey) {
      this.reqSeq++;
      this.targetKey = nextKey;
      this.loading = false;
      this.state = undefined;
      this.loadError = '';
    }
    return nextKey;
  }

  onContext(model: ClientModel, menuOpen: boolean): void {
    const prevKey = this.targetKey;
    const nextKey = this.syncTarget(model);
    const openedTransition = menuOpen && !this.lastMenuOpen;
    const targetSwitched = nextKey !== prevKey;
    this.lastMenuOpen = menuOpen;
    if (menuOpen && (openedTransition || targetSwitched) && this.eligible(model) && !this.loading && !this.isStartingFor(nextKey)) {
      void this.refresh(model);
    }
  }

  isStartingFor(key: string): boolean {
    return !!key && this.startingKeys.includes(key);
  }

  private addStartingKey(key: string): void {
    if (!key || this.startingKeys.includes(key)) return;
    this.startingKeys = this.startingKeys.concat([key]);
  }

  private removeStartingKey(key: string): void {
    if (!key || !this.startingKeys.includes(key)) return;
    this.startingKeys = this.startingKeys.filter((item: string) => item !== key);
  }

  private decisionBelongsToSession(decision: Decision, mid: string, sid: string): boolean {
    const raw = Wire.parse(decision.raw);
    const nested = Wire.object(raw, 'interaction');
    const dMid = (decision.machine || Wire.text(raw, 'machine_id') || Wire.text(nested, 'machine_id')).trim();
    const dSid = (decision.session || Wire.text(raw, 'session_id') || Wire.text(nested, 'session_id')).trim();
    if (dMid && dMid !== mid) return false;
    if (dSid && dSid !== sid) return false;
    return true;
  }

  isBusy(model: ClientModel): boolean {
    const key = this.computeTargetKey(model);
    const mid = this.sessionMachine(model);
    const sid = this.sessionId(model);
    const data = model.selected.data();
    const rawPending: Decision[] = model.pendingDecisions.length > 0
      ? model.pendingDecisions
      : (model.decision ? [model.decision] : []);
    const pending: Decision[] = rawPending.filter((decision: Decision) => this.decisionBelongsToSession(decision, mid, sid));
    const reviewPendingCount = pending.filter((decision: Decision) => interactionIsSessionReview(decision)).length;
    const stateText = (model.selected.state || Wire.text(data, 'status') || '').trim();
    const busyInput: SessionReviewBusyInput = {
      starting: this.isStartingFor(key),
      sessionStarting: Wire.bool(data, 'starting'),
      sessionStatusIsStarting: stateText === 'starting',
      isWorking: stateText === 'working' || Wire.bool(data, 'working'),
      isNeedsYou: stateText === 'needs_you',
      totalInteractionsCount: pending.length,
      pendingReviewInteractionsCount: reviewPendingCount,
      sessionPendingInteractions: Wire.number(data, 'pending_interactions')
    };
    return isSessionReviewSourceBusy(busyInput);
  }

  disabledReason(model: ClientModel): string {
    const key = this.computeTargetKey(model);
    if (!key) return '';
    if (this.isStartingFor(key)) return tr('session_review_starting');
    if (this.isBusy(model)) return tr('session_review_busy');
    if (this.targetKey !== key || this.loading) return tr('session_review_checking');
    if (this.loadError) return this.loadError;
    if (!this.state) return tr('session_review_checking');
    if (this.state.running) return tr('session_review_running');
    if (!this.state.has_changes) return tr('session_review_no_change');
    return '';
  }

  canTrigger(model: ClientModel): boolean {
    const key = this.computeTargetKey(model);
    if (!key || this.targetKey !== key) return false;
    if (this.loading || this.isBusy(model)) return false;
    if (!this.state || this.state.running || !this.state.has_changes) return false;
    return true;
  }

  showPicker(model: ClientModel): boolean {
    if (!this.canTrigger(model)) return false;
    return showSessionReviewerPicker(this.state);
  }

  reviewers(model: ClientModel): SessionReviewReviewer[] {
    const key = this.computeTargetKey(model);
    if (!key || this.targetKey !== key || !this.state) return [];
    return this.state.reviewers;
  }

  defaultLauncher(model: ClientModel): string {
    const key = this.computeTargetKey(model);
    if (!key || this.targetKey !== key || !this.state) return '';
    return this.state.default_launcher || '';
  }

  private mergeSessionState(
    running: boolean,
    hasChanges: boolean,
    startedAt?: string
  ): SessionReviewStateResponse {
    const prev = this.state;
    return {
      running,
      has_changes: hasChanges,
      started_at: startedAt || prev?.started_at,
      default_launcher: prev?.default_launcher,
      default_model: prev?.default_model,
      default_effort: prev?.default_effort,
      reviewers: prev ? prev.reviewers : []
    };
  }

  async refresh(model: ClientModel): Promise<void> {
    const key = this.syncTarget(model);
    if (!key || this.isStartingFor(key)) return;
    const seq = ++this.reqSeq;
    const gen = model.connectionGeneration();
    const scope = model.scope();
    const mid = this.sessionMachine(model);
    const sid = this.sessionId(model);
    this.loading = true;
    this.loadError = '';
    try {
      const raw = await model.repo().getSessionReviewState(
        mid,
        sid,
        (): boolean => this.mounted && seq === this.reqSeq && this.targetKey === key && model.owns(gen, scope)
      );
      if (!this.mounted || seq !== this.reqSeq || this.targetKey !== key || !model.owns(gen, scope)) {
        return;
      }
      this.state = parseSessionReviewState(raw);
    } catch (err) {
      if (!this.mounted || seq !== this.reqSeq || this.targetKey !== key || !model.owns(gen, scope)) {
        return;
      }
      if (err instanceof HttpFailure && err.status === 401) {
        model.reportError(err);
      }
      const readable = err instanceof HttpFailure
        ? extractHubErrorMessage(err.rawBody, err.userMessage)
        : '';
      this.state = undefined;
      this.loadError = readable ? readable : tr('session_review_failed').replace('{error}', tr('failed'));
    } finally {
      if (this.mounted && seq === this.reqSeq && this.targetKey === key) {
        this.loading = false;
      }
    }
  }

  async startReview(model: ClientModel, launcher: string = ''): Promise<void> {
    const key = this.syncTarget(model);
    if (!key || this.isBusy(model) || this.isStartingFor(key)) return;
    // Invalidate any in-flight GET /review so late responses cannot overwrite this launch.
    this.reqSeq++;
    this.loading = false;
    const gen = model.connectionGeneration();
    const scope = model.scope();
    const mid = this.sessionMachine(model);
    const sid = this.sessionId(model);
    const req: Record<string, Object> = {};
    if (launcher.trim()) {
      req['launcher'] = launcher.trim();
    }
    this.addStartingKey(key);
    Haptics.tap();
    toastCenter.info(tr('session_review_starting'));
    try {
      const raw = await model.repo().startSessionReview(
        mid,
        sid,
        req,
        (): boolean => this.mounted && model.owns(gen, scope)
      );
      if (!this.mounted || !model.owns(gen, scope)) return;
      const started = parseSessionReviewStart(raw);
      if (this.targetKey === key) {
        this.reqSeq++;
        this.loading = false;
        this.loadError = '';
        this.state = this.mergeSessionState(true, this.state ? this.state.has_changes : true, started.started_at || undefined);
      }
      Haptics.success();
      toastCenter.success(tr('session_review_requested'));
    } catch (err) {
      if (!this.mounted || !model.owns(gen, scope)) return;
      if (err instanceof HttpFailure && err.status === 401) {
        model.reportError(err);
      }
      const status = err instanceof HttpFailure ? err.status : 0;
      const code = err instanceof HttpFailure ? err.code : '';
      const rawBody = err instanceof HttpFailure ? err.rawBody : '';
      const userMessage = err instanceof HttpFailure ? err.userMessage : '';
      const classified = classifySessionReviewStartError(status, code, userMessage, rawBody);
      if (classified.kind === 'read_only_unsupported') {
        Haptics.error();
        toastCenter.error(classified.message || tr('session_review_read_only_unsupported'));
      } else if (classified.kind === 'review_running') {
        if (this.targetKey === key) {
          this.reqSeq++;
          this.loading = false;
          this.loadError = '';
          this.state = this.mergeSessionState(true, this.state ? this.state.has_changes : true);
        }
        toastCenter.info(classified.message || tr('session_review_running'));
      } else if (classified.kind === 'no_change') {
        if (this.targetKey === key) {
          this.reqSeq++;
          this.loading = false;
          this.loadError = '';
          this.state = this.mergeSessionState(this.state ? this.state.running : false, false);
        }
        toastCenter.info(classified.message || tr('session_review_no_change'));
      } else if (classified.kind === 'session_busy') {
        toastCenter.info(classified.message || tr('session_review_busy'));
      } else {
        Haptics.error();
        toastCenter.error(
          classified.message
            ? classified.message
            : tr('session_review_failed').replace('{error}', tr('failed'))
        );
      }
    } finally {
      this.removeStartingKey(key);
    }
  }

  dispose(): void {
    this.mounted = false;
    this.reqSeq++;
  }
}
