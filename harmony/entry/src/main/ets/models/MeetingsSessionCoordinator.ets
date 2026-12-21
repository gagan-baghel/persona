/**
 * ArkUI-free lifecycle, suspension, reconciliation, and grant-launch coordinator
 * for `MeetingsBookingModel` + `MeetingsAutoJoinRulesModel`.
 */
import {
  isMeetingsJoinSupported,
  MEETINGS_POLL_INTERVAL_MS,
  normalizeSafeExternalGrantUrl,
  type MeetingProviderView
} from '../core/MeetingsBooking';
import type { ClientModel } from './ClientModel';
import type { MeetingsAutoJoinRulesModel } from './MeetingsAutoJoinRulesModel';
import type { MeetingsBookingModel } from './MeetingsBookingModel';

export interface MeetingsLifecycleContext {
  readonly pageAvailable: boolean;
  readonly visible: boolean;
  readonly isRecordingsRoot: boolean;
  readonly scopeKey: string;
}

export interface MeetingsTimerScheduler {
  setTimeout(fn: () => void, ms: number): number;
  clearTimeout(id: number): void;
}

class DefaultMeetingsTimerScheduler implements MeetingsTimerScheduler {
  setTimeout(fn: () => void, ms: number): number {
    return setTimeout(fn, ms) as number;
  }

  clearTimeout(id: number): void {
    clearTimeout(id);
  }
}

const DEFAULT_SCHEDULER: MeetingsTimerScheduler = new DefaultMeetingsTimerScheduler();

export class MeetingsSessionCoordinator {
  private static readonly GRANT_POLL_DELAYS_MS: readonly number[] = [3000, 6000, 12000, 20000];
  private readonly bookings: MeetingsBookingModel;
  private readonly rules: MeetingsAutoJoinRulesModel;
  private readonly scheduler: MeetingsTimerScheduler;
  private waitingPollTimerId: number | null = null;
  private waitingPollAttemptId: number = -1;
  private waitingPollJoinId: string = '';
  private waitingPollInFlight: boolean = false;
  private waitingPollToken: number = 0;
  private pendingGrantProviders: Set<string> = new Set<string>();
  private grantPollTimerId: number | null = null;
  private grantPollInFlight: boolean = false;
  private grantPollToken: number = 0;
  private grantPollAttempt: number = 0;
  scopeOwner: string = '';
  lifecycleRevision: number = 0;
  grantLaunchRevision: number = 0;
  private ownerSessionEpoch: number = 0;
  private grantOpenSeqByProvider: Map<string, number> = new Map<string, number>();

  constructor(
    bookings: MeetingsBookingModel,
    rules: MeetingsAutoJoinRulesModel,
    scheduler?: MeetingsTimerScheduler
  ) {
    this.bookings = bookings;
    this.rules = rules;
    this.scheduler = scheduler ? scheduler : DEFAULT_SCHEDULER;
  }

  private clearWaitingPollTimer(): void {
    if (this.waitingPollTimerId !== null) {
      this.scheduler.clearTimeout(this.waitingPollTimerId);
      this.waitingPollTimerId = null;
    }
    this.waitingPollAttemptId = -1;
    this.waitingPollJoinId = '';
  }

  private clearGrantPollTimer(): void {
    if (this.grantPollTimerId !== null) {
      this.scheduler.clearTimeout(this.grantPollTimerId);
      this.grantPollTimerId = null;
    }
  }

  private shouldRunForegroundPoll(model: ClientModel, ctx: MeetingsLifecycleContext): boolean {
    if (!ctx.pageAvailable || !ctx.visible || !ctx.isRecordingsRoot) return false;
    if (!ctx.scopeKey || ctx.scopeKey !== this.scopeOwner) return false;
    return isMeetingsJoinSupported(model.features) && this.bookings.isAvailable(model) && !this.bookings.hiddenByError;
  }

  private shouldPollWaitingJoin(model: ClientModel, ctx: MeetingsLifecycleContext): boolean {
    if (!this.shouldRunForegroundPoll(model, ctx)) return false;
    const join = this.bookings.activeJoin;
    return join !== null && join.state === 'waiting' && join.joinId !== '';
  }

  private prunePendingGrantProviders(): void {
    if (this.pendingGrantProviders.size === 0) return;
    if (!this.bookings.providersSnapshotCurrent) return;
    // Upstream `meetings/service.go:486-507` omits providers on transient per-provider errors;
    // prune only providers explicitly reporting a non-`needs_grant` calendar status.
    // Omitted providers remain bounded by GRANT_POLL_DELAYS_MS.length (4 attempts per uninterrupted
    // polling cycle, reset on a new successful grant handoff) and cleared on teardown().
    const refuted: Set<string> = new Set<string>();
    for (let i = 0; i < this.bookings.providers.length; i += 1) {
      if (this.bookings.providers[i].calendar !== 'needs_grant') {
        refuted.add(this.bookings.providers[i].provider);
      }
    }
    const stale: string[] = [];
    this.pendingGrantProviders.forEach((provider: string) => {
      if (refuted.has(provider)) {
        stale.push(provider);
      }
    });
    for (let i = 0; i < stale.length; i += 1) {
      this.pendingGrantProviders.delete(stale[i]);
    }
  }

  private armGrantPollTimer(model: ClientModel, getCtx: () => MeetingsLifecycleContext): void {
    this.prunePendingGrantProviders();
    if (this.pendingGrantProviders.size === 0 ||
      this.grantPollAttempt >= MeetingsSessionCoordinator.GRANT_POLL_DELAYS_MS.length) {
      this.clearGrantPollTimer();
      this.pendingGrantProviders.clear();
      this.grantPollAttempt = 0;
      return;
    }
    const ctx = getCtx();
    if (!this.shouldRunForegroundPoll(model, ctx)) {
      this.clearGrantPollTimer();
      return;
    }
    if (this.grantPollTimerId !== null || this.grantPollInFlight) return;
    const capturedScope = ctx.scopeKey;
    const capturedLifecycle = this.lifecycleRevision;
    const delay = MeetingsSessionCoordinator.GRANT_POLL_DELAYS_MS[this.grantPollAttempt];
    this.grantPollTimerId = this.scheduler.setTimeout(() => {
      this.grantPollTimerId = null;
      const curCtx = getCtx();
      if (this.lifecycleRevision !== capturedLifecycle ||
        curCtx.scopeKey !== capturedScope ||
        !this.shouldRunForegroundPoll(model, curCtx)) {
        return;
      }
      this.prunePendingGrantProviders();
      if (this.pendingGrantProviders.size === 0 ||
        this.grantPollAttempt >= MeetingsSessionCoordinator.GRANT_POLL_DELAYS_MS.length) {
        this.pendingGrantProviders.clear();
        this.grantPollAttempt = 0;
        return;
      }
      this.grantPollAttempt += 1;
      const pollToken = ++this.grantPollToken;
      this.grantPollInFlight = true;
      void this.bookings.refresh(model, 14, true).finally(() => {
        if (this.grantPollToken !== pollToken) return;
        this.grantPollInFlight = false;
        const nextCtx = getCtx();
        if (this.lifecycleRevision === capturedLifecycle && nextCtx.scopeKey === capturedScope) {
          this.armGrantPollTimer(model, getCtx);
        }
      });
    }, delay);
  }

  /** Arms or cancels the non-overlapping 15s background poll while a `waiting` join is displayed on Recordings root. */
  syncWaitingJoinPoll(model: ClientModel, getCtx: () => MeetingsLifecycleContext): void {
    const ctx = getCtx();
    if (!this.shouldPollWaitingJoin(model, ctx)) {
      this.clearWaitingPollTimer();
      return;
    }
    const liveAttempt = this.bookings.activeJoinAttemptId;
    const liveJoinId = this.bookings.activeJoin?.joinId || '';
    if (this.waitingPollTimerId !== null) {
      if (this.waitingPollAttemptId === liveAttempt && this.waitingPollJoinId === liveJoinId) {
        return;
      }
      this.clearWaitingPollTimer();
    }
    if (this.waitingPollInFlight) return;
    const capturedScope = ctx.scopeKey;
    const capturedLifecycle = this.lifecycleRevision;
    this.waitingPollAttemptId = liveAttempt;
    this.waitingPollJoinId = liveJoinId;
    this.waitingPollTimerId = this.scheduler.setTimeout(() => {
      this.waitingPollTimerId = null;
      this.waitingPollAttemptId = -1;
      this.waitingPollJoinId = '';
      const curCtx = getCtx();
      if (this.lifecycleRevision !== capturedLifecycle ||
        curCtx.scopeKey !== capturedScope ||
        !this.shouldPollWaitingJoin(model, curCtx)) {
        return;
      }
      if (this.bookings.activeJoinAttemptId !== liveAttempt ||
        (this.bookings.activeJoin?.joinId || '') !== liveJoinId) {
        // Attempt changed before timer expiry (e.g. minimal waiting -> manual waiting recovery): re-arm for the new attempt.
        this.syncWaitingJoinPoll(model, getCtx);
        return;
      }
      const pollToken = ++this.waitingPollToken;
      this.waitingPollInFlight = true;
      void this.bookings.pollActiveJoin(model).finally(() => {
        if (this.waitingPollToken !== pollToken) return;
        this.waitingPollInFlight = false;
        const nextCtx = getCtx();
        if (this.lifecycleRevision === capturedLifecycle && nextCtx.scopeKey === capturedScope) {
          this.syncWaitingJoinPoll(model, getCtx);
        }
      });
    }, MEETINGS_POLL_INTERVAL_MS);
  }

  private hasActiveState(): boolean {
    return this.scopeOwner !== '' ||
      this.waitingPollTimerId !== null ||
      this.grantPollTimerId !== null ||
      this.pendingGrantProviders.size > 0 ||
      this.bookings.events.length > 0 ||
      this.bookings.bookings.length > 0 ||
      this.bookings.providers.length > 0 ||
      this.bookings.activeJoin !== null ||
      this.bookings.hasPendingOperation() ||
      this.rules.ruleSets.length > 0 ||
      this.rules.savingProvider !== '' ||
      this.rules.reconcileRequired;
  }

  teardown(onClearAllDrafts: () => void): void {
    this.ownerSessionEpoch += 1;
    this.grantOpenSeqByProvider.clear();
    this.lifecycleRevision += 1;
    this.grantLaunchRevision += 1;
    this.clearWaitingPollTimer();
    this.clearGrantPollTimer();
    this.waitingPollToken += 1;
    this.grantPollToken += 1;
    this.waitingPollInFlight = false;
    this.grantPollInFlight = false;
    this.pendingGrantProviders.clear();
    this.grantPollAttempt = 0;
    this.scopeOwner = '';
    this.bookings.reset();
    this.rules.reset();
    onClearAllDrafts();
  }

  suspendForHide(onClearTransientDrafts: () => void): boolean {
    this.lifecycleRevision += 1;
    this.grantLaunchRevision += 1;
    this.clearWaitingPollTimer();
    this.clearGrantPollTimer();
    this.waitingPollToken += 1;
    this.grantPollToken += 1;
    this.waitingPollInFlight = false;
    this.grantPollInFlight = false;
    onClearTransientDrafts();
    const keptBookingOp = this.bookings.suspendForHide();
    const keptRuleOp = this.rules.suspendForHide();
    // Retain scopeOwner and pendingGrantProviders across temporary hides for foreground return.
    return keptBookingOp || keptRuleOp;
  }

  syncLifecycle(
    model: ClientModel,
    ctx: MeetingsLifecycleContext,
    onClearTransientDrafts: () => void,
    onClearAllDrafts: () => void,
    getLiveCtx?: () => MeetingsLifecycleContext
  ): void {
    if (!ctx.pageAvailable || !ctx.isRecordingsRoot) {
      if (this.hasActiveState()) {
        this.teardown(onClearAllDrafts);
      }
      return;
    }
    const meetingsReady = ctx.scopeKey !== '' && isMeetingsJoinSupported(model.features);
    if (!ctx.visible) {
      if (!meetingsReady || (this.scopeOwner !== '' && this.scopeOwner !== ctx.scopeKey)) {
        if (this.hasActiveState()) {
          this.teardown(onClearAllDrafts);
        }
      } else if (this.hasActiveState()) {
        this.suspendForHide(onClearTransientDrafts);
      }
      return;
    }
    if (!meetingsReady) {
      if (this.hasActiveState()) {
        this.teardown(onClearAllDrafts);
      }
      return;
    }
    if (this.scopeOwner !== '' && this.scopeOwner !== ctx.scopeKey) {
      this.teardown(onClearAllDrafts);
    }
    this.scopeOwner = ctx.scopeKey;
    this.bookings.resumeFromHide();
    this.rules.resumeFromHide();
    const ctxGetter = getLiveCtx ? getLiveCtx : (): MeetingsLifecycleContext => ctx;
    const capturedScope = ctx.scopeKey;
    const capturedLifecycle = this.lifecycleRevision;
    void this.bookings.refresh(model, 14, this.bookings.reconcileRequired || this.bookings.joinReconcileRequired, false).finally(() => {
      const curCtx = ctxGetter();
      if (this.lifecycleRevision === capturedLifecycle && curCtx.scopeKey === capturedScope) {
        if (this.pendingGrantProviders.size > 0) {
          this.armGrantPollTimer(model, ctxGetter);
        }
        this.syncWaitingJoinPoll(model, ctxGetter);
      }
    });
    void this.rules.refresh(model, this.rules.reconcileRequired);
    if (this.bookings.activeJoin?.state === 'waiting') {
      void this.bookings.pollActiveJoin(model);
    }
    this.syncWaitingJoinPoll(model, ctxGetter);
  }

  private refreshBookingsIfCurrent(model: ClientModel, ctx: MeetingsLifecycleContext): void {
    if (!ctx.pageAvailable || !ctx.visible || !ctx.isRecordingsRoot) return;
    if (!ctx.scopeKey || ctx.scopeKey !== this.scopeOwner || !isMeetingsJoinSupported(model.features)) return;
    void this.bookings.refresh(model, 14, true);
  }

  onRulesReconcileStateChanged(): void {
    if (this.rules.reconcileRequired) {
      this.bookings.markBookingsStale();
    }
  }

  onRulesReconciled(model: ClientModel, ctx: MeetingsLifecycleContext): void {
    if (!ctx.pageAvailable || !ctx.visible || !ctx.isRecordingsRoot) return;
    if (!ctx.scopeKey || ctx.scopeKey !== this.scopeOwner || !isMeetingsJoinSupported(model.features)) return;
    this.bookings.markBookingsStale();
    void this.bookings.refresh(model, 14, true);
  }

  onRulesSaved(model: ClientModel, ctx: MeetingsLifecycleContext): void {
    this.refreshBookingsIfCurrent(model, ctx);
  }

  private isGrantLaunchCurrent(
    model: ClientModel,
    ctx: MeetingsLifecycleContext,
    capturedScope: string,
    capturedLifecycle: number,
    capturedGrantRev: number
  ): boolean {
    if (!ctx.pageAvailable || !ctx.visible || !ctx.isRecordingsRoot) return false;
    if (this.lifecycleRevision !== capturedLifecycle || this.grantLaunchRevision !== capturedGrantRev) return false;
    if (ctx.scopeKey !== capturedScope || this.scopeOwner !== capturedScope) return false;
    return isMeetingsJoinSupported(model.features) && this.bookings.isAvailable(model) && !this.bookings.hiddenByError;
  }

  private isPostHandoffGrantCurrent(
    model: ClientModel,
    ctx: MeetingsLifecycleContext,
    capturedScope: string,
    capturedLifecycle: number,
    capturedOwnerSession: number,
    provider: string,
    capturedOpenSeq: number
  ): boolean {
    if (!ctx.pageAvailable || !ctx.visible || !ctx.isRecordingsRoot) return false;
    if (this.ownerSessionEpoch !== capturedOwnerSession || this.lifecycleRevision !== capturedLifecycle) return false;
    if (this.grantOpenSeqByProvider.get(provider) !== capturedOpenSeq) return false;
    if (ctx.scopeKey !== capturedScope || this.scopeOwner !== capturedScope) return false;
    return isMeetingsJoinSupported(model.features) && this.bookings.isAvailable(model) && !this.bookings.hiddenByError;
  }

  async launchCalendarGrant(
    model: ClientModel,
    status: MeetingProviderView,
    getCtx: () => MeetingsLifecycleContext,
    openLink: (url: string) => Promise<void>
  ): Promise<boolean> {
    const startCtx = getCtx();
    if (!startCtx.pageAvailable || !startCtx.visible || !startCtx.isRecordingsRoot ||
      !startCtx.scopeKey || startCtx.scopeKey !== this.scopeOwner ||
      !isMeetingsJoinSupported(model.features) || !this.bookings.isAvailable(model)) {
      return false;
    }
    if (!this.bookings.canActionCalendarGrant(model, status.provider)) {
      return false;
    }
    const capturedScope = startCtx.scopeKey;
    const capturedLifecycle = this.lifecycleRevision;
    const capturedGrantRev = ++this.grantLaunchRevision;
    const link = await this.bookings.requestCalendarGrant(model, status);
    const endCtx = getCtx();
    if (!this.isGrantLaunchCurrent(model, endCtx, capturedScope, capturedLifecycle, capturedGrantRev)) {
      return false;
    }
    if (this.bookings.isProviderGrantRefuted(status.provider)) {
      return false;
    }
    const safeLink = normalizeSafeExternalGrantUrl(link);
    if (!safeLink) {
      if (link || this.bookings.lastErrorCode === '') {
        this.bookings.reportGrantOpenFailed();
      }
      return false;
    }
    const capturedOwnerSession = this.ownerSessionEpoch;
    const capturedOpenSeq = (this.grantOpenSeqByProvider.get(status.provider) || 0) + 1;
    this.grantOpenSeqByProvider.set(status.provider, capturedOpenSeq);
    const wasAlreadyPending = this.pendingGrantProviders.has(status.provider);
    // Register pending grant before external browser handoff so page hide cannot lose bounded retry tracking.
    this.pendingGrantProviders.add(status.provider);
    const capturedErrorRev = this.bookings.currentErrorRevision();
    try {
      await openLink(safeLink);
      if (this.ownerSessionEpoch === capturedOwnerSession &&
        this.grantOpenSeqByProvider.get(status.provider) === capturedOpenSeq) {
        this.grantPollAttempt = 0;
      }
      if (this.isPostHandoffGrantCurrent(model, getCtx(), capturedScope, capturedLifecycle, capturedOwnerSession, status.provider, capturedOpenSeq)) {
        this.armGrantPollTimer(model, getCtx);
      }
      return true;
    } catch (_err) {
      if (this.ownerSessionEpoch === capturedOwnerSession &&
        this.grantOpenSeqByProvider.get(status.provider) === capturedOpenSeq &&
        !wasAlreadyPending) {
        this.pendingGrantProviders.delete(status.provider);
      }
      if (this.isPostHandoffGrantCurrent(model, getCtx(), capturedScope, capturedLifecycle, capturedOwnerSession, status.provider, capturedOpenSeq) &&
        !this.bookings.isProviderGrantRefuted(status.provider)) {
        this.bookings.reportGrantOpenFailed(capturedErrorRev);
      }
      return false;
    }
  }
}
