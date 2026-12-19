import { common } from '@kit.AbilityKit';
import { workScheduler } from '@kit.BackgroundTasksKit';
import {
  WIDGET_STORE_LAST_BG_REFRESH_KEY,
  WIDGET_STORE_NAME,
  WIDGET_STORE_RECONCILE_FLAG_KEY
} from '../core/WidgetCards';
import { widgetSharedStore } from './WidgetSharedStore';

export const WIDGET_REFRESH_WORK_ID: number = 2901;
export const WORK_SCHEDULER_ABILITY_NAME: string = 'PersonaWorkSchedulerAbility';
export const MIN_WORK_SCHEDULER_CYCLE_MS: number = 20 * 60 * 1000;
export const DEFAULT_WORK_SCHEDULER_CYCLE_MS: number = 30 * 60 * 1000;

export interface ReconcileResumeFlag {
  pendingCount: number;
  flaggedAt: number;
  reason: string;
}

function resolveBundleName(context: common.Context | undefined): string {
  try {
    const name = context?.applicationInfo?.name;
    if (typeof name === 'string' && name.trim().length > 0) {
      return name.trim();
    }
  } catch (_) {}
  return 'com.example.persona.harmony';
}

function parseReconcileFlag(raw: string): ReconcileResumeFlag | undefined {
  if (!raw || !raw.trim()) return undefined;
  try {
    const parsed = JSON.parse(raw) as Object;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return undefined;
    const rec = parsed as Record<string, Object>;
    const pendingCount = typeof rec['pendingCount'] === 'number' && Number.isFinite(rec['pendingCount'])
      ? Math.max(0, Math.floor(rec['pendingCount']))
      : 0;
    const flaggedAt = typeof rec['flaggedAt'] === 'number' && Number.isFinite(rec['flaggedAt'])
      ? Math.max(0, Math.floor(rec['flaggedAt']))
      : 0;
    const reason = typeof rec['reason'] === 'string' ? rec['reason'] : 'work_scheduler';
    return {
      pendingCount: pendingCount,
      flaggedAt: flaggedAt,
      reason: reason
    };
  } catch (_) {
    return undefined;
  }
}

export function isWorkSchedulerSupported(): boolean {
  try {
    return canIUse('SystemCapability.ResourceSchedule.WorkScheduler');
  } catch (_) {
    return false;
  }
}

export function buildWidgetRefreshWorkInfo(
  context: common.Context | undefined,
  cycleMs: number = DEFAULT_WORK_SCHEDULER_CYCLE_MS
): workScheduler.WorkInfo {
  const safeCycle = Number.isFinite(cycleMs)
    ? Math.max(MIN_WORK_SCHEDULER_CYCLE_MS, Math.floor(cycleMs))
    : DEFAULT_WORK_SCHEDULER_CYCLE_MS;
  return {
    workId: WIDGET_REFRESH_WORK_ID,
    bundleName: resolveBundleName(context),
    abilityName: WORK_SCHEDULER_ABILITY_NAME,
    networkType: workScheduler.NetworkType.NETWORK_TYPE_ANY,
    isRepeat: true,
    isPersisted: true,
    repeatCycleTime: safeCycle
  };
}

/**
 * Guarded wrapper around `@kit.BackgroundTasksKit` `workScheduler` for periodic widget
 * snapshot refresh and stale `'unknown'` mutation flagging across background suspensions.
 * Persists flags via multi-process-safe SQLite WAL (`widgetSharedStore`).
 */
export class NativeWorkSchedulerController {
  private scheduled: boolean = false;

  get isScheduled(): boolean {
    return this.scheduled;
  }

  schedulePeriodicRefresh(
    context: common.Context,
    cycleMs: number = DEFAULT_WORK_SCHEDULER_CYCLE_MS
  ): boolean {
    if (!isWorkSchedulerSupported()) return false;
    const workInfo = buildWidgetRefreshWorkInfo(context, cycleMs);
    try {
      workScheduler.startWork(workInfo);
      this.scheduled = true;
      return true;
    } catch (_) {
      return false;
    }
  }

  cancelPeriodicRefresh(context: common.Context): boolean {
    this.scheduled = false;
    if (!isWorkSchedulerSupported()) return false;
    const workInfo = buildWidgetRefreshWorkInfo(context);
    try {
      workScheduler.stopWork(workInfo, true);
      return true;
    } catch (_) {
      try {
        workScheduler.stopAndClearWorks();
        return true;
      } catch (_inner) {
        return false;
      }
    }
  }

  async flagReconcileNeededOnResume(
    context: common.Context,
    pendingCount: number,
    reason: string = 'work_scheduler'
  ): Promise<void> {
    const safeCount = Number.isFinite(pendingCount) ? Math.max(0, Math.floor(pendingCount)) : 0;
    try {
      const payload: ReconcileResumeFlag = {
        pendingCount: safeCount,
        flaggedAt: Date.now(),
        reason: reason
      };
      const writes: Record<string, string> = {};
      writes[WIDGET_STORE_RECONCILE_FLAG_KEY] = JSON.stringify(payload);
      writes[WIDGET_STORE_LAST_BG_REFRESH_KEY] = String(payload.flaggedAt);
      await widgetSharedStore.putMany(context, writes, WIDGET_STORE_NAME);
    } catch (_) {}
  }

  /**
   * Peeks the background reconcile flag WITHOUT clearing it so callers can wait until
   * `client.ready && client.connected` before actually running `reconcileWrites()`.
   */
  async peekReconcileNeededOnResume(context: common.Context): Promise<ReconcileResumeFlag | undefined> {
    try {
      const raw = await widgetSharedStore.get(context, WIDGET_STORE_RECONCILE_FLAG_KEY, WIDGET_STORE_NAME);
      return parseReconcileFlag(raw);
    } catch (_) {
      return undefined;
    }
  }

  async clearReconcileNeededOnResume(context: common.Context): Promise<void> {
    try {
      const writes: Record<string, string> = {};
      writes[WIDGET_STORE_RECONCILE_FLAG_KEY] = '';
      await widgetSharedStore.putMany(context, writes, WIDGET_STORE_NAME);
    } catch (_) {}
  }

  async consumeReconcileNeededOnResume(context: common.Context): Promise<ReconcileResumeFlag | undefined> {
    const flag = await this.peekReconcileNeededOnResume(context);
    if (!flag) return undefined;
    await this.clearReconcileNeededOnResume(context);
    return flag;
  }

  /**
   * Cancels WorkScheduler & clears reconcile flag ONLY when forgetting the active or last
   * remaining paired Hub (`shouldCancel === true`). Forgetting an inactive secondary Hub
   * leaves background widget refresh intact for the active Hub.
   */
  async clearOnForget(
    _hubId: string,
    context: common.Context,
    shouldCancel: boolean = true
  ): Promise<void> {
    if (!shouldCancel) return;
    this.cancelPeriodicRefresh(context);
    await this.clearReconcileNeededOnResume(context);
  }
}

export const nativeWorkScheduler: NativeWorkSchedulerController = new NativeWorkSchedulerController();

export function cancelWorkSchedulerOnForget(
  hubId: string,
  context: common.Context,
  shouldCancel: boolean = true
): Promise<void> {
  return nativeWorkScheduler.clearOnForget(hubId, context, shouldCancel);
}
