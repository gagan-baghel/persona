/**
 * Pure TypeScript NotificationSettings model, isolated partial PUT payload builders,
 * roster-filtered `muted_managers` helpers, and serialized PUT queue with single-retry
 * `409 push_registration_required` recovery.
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */
import { supportedInterfaceLocale } from './ClientLocale.ts';

export type DonePref = 'off' | 'long' | 'always';

export interface QuietHoursConfig {
  readonly enabled: boolean;
  readonly start: string;
  readonly end: string;
  readonly tz?: string;
}

export interface NotifyPrefsState {
  readonly input: boolean;
  readonly done: DonePref;
  readonly live_activity: boolean;
  readonly lock_details: boolean;
  readonly mute_while_desktop: boolean;
  readonly muted_managers?: string[];
  readonly quiet?: QuietHoursConfig;
  readonly long_turn_seconds?: number;
  readonly done_delay_seconds?: number;
}

export interface CoreNotifyPrefsPatch {
  readonly input?: boolean;
  readonly done?: DonePref;
  readonly live_activity?: boolean;
  readonly lock_details?: boolean;
}

export interface QuietHoursPatch {
  readonly enabled?: boolean;
  readonly start?: string;
  readonly end?: string;
  readonly tz?: string;
}

export type NotifyPrefsMutationKind = 'core' | 'mute_while_desktop' | 'muted_managers' | 'quiet';

export const DEFAULT_QUIET_START = '23:00';
export const DEFAULT_QUIET_END = '07:00';
export const DEFAULT_LONG_TURN_SECONDS = 60;
export const DEFAULT_DONE_DELAY_SECONDS = 60;
export const MAX_MUTED_MANAGERS = 64;
export const PUSH_REGISTRATION_REQUIRED_CODE = 'push_registration_required';

function mergeQuietHours(base: QuietHoursConfig | undefined, patch: QuietHoursPatch): QuietHoursConfig {
  const seed: QuietHoursConfig = base || { enabled: false, start: DEFAULT_QUIET_START, end: DEFAULT_QUIET_END };
  const rawStart = patch.start !== undefined ? patch.start.trim() : seed.start;
  const rawEnd = patch.end !== undefined ? patch.end.trim() : seed.end;
  const tzCandidate = patch.tz !== undefined ? patch.tz.trim() : (seed.tz || '').trim();
  return {
    enabled: patch.enabled !== undefined ? patch.enabled : seed.enabled,
    start: isValidClockHHMM(rawStart) ? rawStart : seed.start,
    end: isValidClockHHMM(rawEnd) ? rawEnd : seed.end,
    ...(tzCandidate ? { tz: tzCandidate } : {})
  };
}

function isRecord(value: Object | undefined | null): value is Record<string, Object> {
  return !!value && typeof value === 'object' && !Array.isArray(value);
}

export function deviceRegisterPath(): string {
  return '/api/v1/devices';
}

export function devicePrefsPath(deviceId: string): string {
  return '/api/v1/devices/' + encodeURIComponent(deviceId.trim()) + '/prefs';
}

export function isValidClockHHMM(value: string | undefined): boolean {
  return /^([01]\d|2[0-3]):([0-5]\d)$/.test((value || '').trim());
}

export function clockToMinutes(value: string | undefined): number {
  const clean = (value || '').trim();
  if (!isValidClockHHMM(clean)) return 0;
  const parts = clean.split(':');
  return Number(parts[0]) * 60 + Number(parts[1]);
}

export function minutesToClock(totalMinutes: number): string {
  const m = ((Math.floor(totalMinutes) % 1440) + 1440) % 1440;
  return String(Math.floor(m / 60)).padStart(2, '0') + ':' + String(m % 60).padStart(2, '0');
}

export function cleanManagerIds(ids: readonly string[]): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  for (const raw of ids) {
    if (typeof raw !== 'string') continue;
    const id = raw.trim();
    if (!id || id.length > 64 || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
    if (out.length >= MAX_MUTED_MANAGERS) break;
  }
  return out;
}

export function filterMutedManagersByRoster(
  mutedIds: readonly string[],
  rosterManagerIds: readonly string[]
): string[] {
  const cleaned = cleanManagerIds(mutedIds);
  if (rosterManagerIds.length === 0) return [];
  const allowed = new Set<string>(cleanManagerIds(rosterManagerIds));
  return cleaned.filter((id: string) => allowed.has(id));
}

export function toggleManagerMuted(
  currentMuted: readonly string[],
  managerId: string,
  muted: boolean,
  rosterManagerIds?: readonly string[]
): string[] {
  const target = managerId.trim();
  if (!target) return rosterManagerIds ? filterMutedManagersByRoster(currentMuted, rosterManagerIds) : cleanManagerIds(currentMuted);
  const filtered = currentMuted.filter((id: string) => id.trim() !== target);
  const next = muted ? filtered.concat([target]) : filtered;
  return rosterManagerIds ? filterMutedManagersByRoster(next, rosterManagerIds) : cleanManagerIds(next);
}

export function parseQuietHoursConfig(raw: Object | undefined | null): QuietHoursConfig | undefined {
  if (!isRecord(raw)) return undefined;
  const enabled = raw['enabled'] === true;
  const rawStart = typeof raw['start'] === 'string' ? raw['start'].trim() : '';
  const rawEnd = typeof raw['end'] === 'string' ? raw['end'].trim() : '';
  const start = isValidClockHHMM(rawStart) ? rawStart : DEFAULT_QUIET_START;
  const end = isValidClockHHMM(rawEnd) ? rawEnd : DEFAULT_QUIET_END;
  const tz = typeof raw['tz'] === 'string' && raw['tz'].trim() ? raw['tz'].trim() : undefined;
  return tz ? { enabled, start, end, tz } : { enabled, start, end };
}

export function validateQuietHoursConfig(quiet: QuietHoursConfig): boolean {
  if (!isValidClockHHMM(quiet.start) || !isValidClockHHMM(quiet.end)) return false;
  return true;
}

export function parseNotifyPrefs(raw: Record<string, Object> | undefined | null): NotifyPrefsState {
  const rec = isRecord(raw) ? raw : {};
  const rawDone = rec['done'];
  const done: DonePref = rawDone === 'off' ? 'off' : rawDone === 'always' ? 'always' : 'long';
  const input = typeof rec['input'] === 'boolean' ? rec['input'] === true : true;
  const liveActivity = typeof rec['live_activity'] === 'boolean' ? rec['live_activity'] === true : true;
  const lockDetails = typeof rec['lock_details'] === 'boolean' ? rec['lock_details'] === true : false;
  const muteWhileDesktop = typeof rec['mute_while_desktop'] === 'boolean' ? rec['mute_while_desktop'] === true : false;

  let mutedManagers: string[] | undefined = undefined;
  if (Array.isArray(rec['muted_managers'])) {
    const rawList: string[] = [];
    for (const item of rec['muted_managers'] as Object[]) {
      if (typeof item === 'string') rawList.push(item);
    }
    mutedManagers = cleanManagerIds(rawList);
  }

  const quiet = parseQuietHoursConfig(rec['quiet']);
  const longTurn = typeof rec['long_turn_seconds'] === 'number' && Number.isFinite(rec['long_turn_seconds']) && rec['long_turn_seconds'] > 0
    ? Math.floor(rec['long_turn_seconds'])
    : undefined;
  const doneDelay = typeof rec['done_delay_seconds'] === 'number' && Number.isFinite(rec['done_delay_seconds']) && rec['done_delay_seconds'] > 0
    ? Math.floor(rec['done_delay_seconds'])
    : undefined;

  return {
    input,
    done,
    live_activity: liveActivity,
    lock_details: lockDetails,
    mute_while_desktop: muteWhileDesktop,
    ...(mutedManagers !== undefined ? { muted_managers: mutedManagers } : {}),
    ...(quiet !== undefined ? { quiet } : {}),
    ...(longTurn !== undefined ? { long_turn_seconds: longTurn } : {}),
    ...(doneDelay !== undefined ? { done_delay_seconds: doneDelay } : {})
  };
}

export function buildCoreNotifyPrefsPayload(
  prefs: Pick<NotifyPrefsState, 'input' | 'done' | 'live_activity' | 'lock_details'>
): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['input'] = prefs.input;
  payload['done'] = prefs.done;
  payload['live_activity'] = prefs.live_activity;
  payload['lock_details'] = prefs.lock_details;
  return payload;
}

export function buildMuteWhileDesktopPayload(enabled: boolean): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['mute_while_desktop'] = enabled;
  return payload;
}

export function buildMutedManagersPayload(
  mutedIds: readonly string[],
  rosterManagerIds?: readonly string[]
): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['muted_managers'] = rosterManagerIds
    ? filterMutedManagersByRoster(mutedIds, rosterManagerIds)
    : cleanManagerIds(mutedIds);
  return payload;
}

export function buildQuietHoursPayload(quiet: QuietHoursConfig): Record<string, Object> {
  const q: Record<string, Object> = {};
  q['enabled'] = quiet.enabled;
  q['start'] = isValidClockHHMM(quiet.start) ? quiet.start.trim() : DEFAULT_QUIET_START;
  q['end'] = isValidClockHHMM(quiet.end) ? quiet.end.trim() : DEFAULT_QUIET_END;
  if (quiet.tz && quiet.tz.trim()) {
    q['tz'] = quiet.tz.trim();
  }
  const payload: Record<string, Object> = {};
  payload['quiet'] = q;
  return payload;
}

export function buildDeviceRegisterPayload(
  deviceId: string,
  name: string = 'HarmonyOS',
  locale: string = ''
): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['device_id'] = deviceId;
  payload['name'] = (name || 'HarmonyOS').trim().slice(0, 128);
  payload['kind'] = 'phone';
  if (locale && locale.trim()) {
    payload['locale'] = locale.trim();
  }
  return payload;
}

export function isPushRegistrationRequiredError(error: Object | undefined | null): boolean {
  if (!error || typeof error !== 'object') return false;
  const rec = error as Record<string, Object>;
  const status = rec['status'];
  const code = rec['code'];
  const msg = rec['message'];
  return status === 409 && (code === PUSH_REGISTRATION_REQUIRED_CODE || msg === PUSH_REGISTRATION_REQUIRED_CODE);
}

export function formatNotifyDurationSpec(seconds: number | undefined): { readonly count: number; readonly unit: 'm' | 's' } {
  const s = typeof seconds === 'number' && Number.isFinite(seconds) && seconds > 0
    ? Math.floor(seconds)
    : DEFAULT_LONG_TURN_SECONDS;
  if (s >= 60 && s % 60 === 0) {
    return { count: Math.floor(s / 60), unit: 'm' };
  }
  return { count: s, unit: 's' };
}

export function currentTimeZoneId(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || '';
  } catch (_) {
    return '';
  }
}

export function quietTimeZoneDiffers(tz: string | undefined, localTz: string = currentTimeZoneId()): boolean {
  const clean = (tz || '').trim();
  if (!clean || !localTz) return false;
  return clean !== localTz;
}

export interface NotifyPrefsMutationDeps {
  readonly putPrefs: (payload: Record<string, Object>) => Promise<Record<string, Object>>;
  readonly registerDevice: () => Promise<boolean>;
  readonly onApplied: (prefs: NotifyPrefsState) => void;
  readonly onSaved?: (prefs: NotifyPrefsState) => void;
  readonly onFailed?: (error: Error, kind: NotifyPrefsMutationKind) => void;
}

interface QueuedPrefsEdit {
  readonly epoch: number;
  readonly kind: NotifyPrefsMutationKind;
  readonly applyOptimistic: (current: NotifyPrefsState) => NotifyPrefsState;
  readonly buildPayload: (confirmed: NotifyPrefsState) => Record<string, Object>;
  readonly resolve: (saved: boolean) => void;
}

/**
 * Serializes isolated partial `PUT /api/v1/devices/{id}/prefs` mutations one at a time.
 * Reapplies remaining queued edits over each confirmed server response so a single failed write
 * reverts only itself without rolling back later changes, and retries once after device re-registration
 * when the hub returns `409 push_registration_required`.
 */
export class NotifyPrefsMutationQueue {
  private readonly deps: NotifyPrefsMutationDeps;
  private confirmed: NotifyPrefsState | undefined = undefined;
  private pending: QueuedPrefsEdit[] = [];
  private flushing: boolean = false;
  private epoch: number = 0;

  constructor(deps: NotifyPrefsMutationDeps) {
    this.deps = deps;
  }

  getConfirmed(): NotifyPrefsState | undefined {
    return this.confirmed;
  }

  getShown(): NotifyPrefsState | undefined {
    if (!this.confirmed) return undefined;
    let current = this.confirmed;
    for (const item of this.pending) {
      current = item.applyOptimistic(current);
    }
    return current;
  }

  hasPending(): boolean {
    return this.pending.length > 0;
  }

  reset(): void {
    this.epoch++;
    this.confirmed = undefined;
    const dropped = this.pending.splice(0);
    for (const item of dropped) {
      item.resolve(false);
    }
    this.flushing = false;
  }

  setLoaded(raw: Record<string, Object>): NotifyPrefsState {
    const parsed = parseNotifyPrefs(raw);
    this.confirmed = parsed;
    const shown = this.getShown() || parsed;
    this.deps.onApplied(shown);
    return shown;
  }

  enqueueCoreChange(patch: CoreNotifyPrefsPatch): Promise<boolean> {
    const apply = (cur: NotifyPrefsState): NotifyPrefsState => ({
      ...cur,
      ...(patch.input !== undefined ? { input: patch.input } : {}),
      ...(patch.done !== undefined ? { done: patch.done } : {}),
      ...(patch.live_activity !== undefined ? { live_activity: patch.live_activity } : {}),
      ...(patch.lock_details !== undefined ? { lock_details: patch.lock_details } : {})
    });
    return this.enqueue('core', apply, (base: NotifyPrefsState) => buildCoreNotifyPrefsPayload(apply(base)));
  }

  enqueueMuteWhileDesktop(enabled: boolean): Promise<boolean> {
    return this.enqueue(
      'mute_while_desktop',
      (cur: NotifyPrefsState): NotifyPrefsState => ({ ...cur, mute_while_desktop: enabled }),
      () => buildMuteWhileDesktopPayload(enabled)
    );
  }

  enqueueToggleMutedManager(
    managerId: string,
    muted: boolean,
    rosterManagerIds?: readonly string[]
  ): Promise<boolean> {
    const apply = (cur: NotifyPrefsState): NotifyPrefsState => ({
      ...cur,
      muted_managers: toggleManagerMuted(cur.muted_managers || [], managerId, muted, rosterManagerIds)
    });
    return this.enqueue(
      'muted_managers',
      apply,
      (base: NotifyPrefsState) =>
        buildMutedManagersPayload(toggleManagerMuted(base.muted_managers || [], managerId, muted, rosterManagerIds), rosterManagerIds)
    );
  }

  enqueueMutedManagers(
    mutedIds: readonly string[],
    rosterManagerIds?: readonly string[]
  ): Promise<boolean> {
    const normalized = rosterManagerIds
      ? filterMutedManagersByRoster(mutedIds, rosterManagerIds)
      : cleanManagerIds(mutedIds);
    return this.enqueue(
      'muted_managers',
      (cur: NotifyPrefsState): NotifyPrefsState => ({ ...cur, muted_managers: normalized.slice() }),
      () => buildMutedManagersPayload(normalized, rosterManagerIds)
    );
  }

  enqueueQuietHours(patch: QuietHoursPatch): Promise<boolean> {
    const apply = (cur: NotifyPrefsState): NotifyPrefsState => ({
      ...cur,
      quiet: mergeQuietHours(cur.quiet, patch)
    });
    return this.enqueue(
      'quiet',
      apply,
      (base: NotifyPrefsState) => buildQuietHoursPayload(mergeQuietHours(base.quiet, patch))
    );
  }

  private enqueue(
    kind: NotifyPrefsMutationKind,
    applyOptimistic: (current: NotifyPrefsState) => NotifyPrefsState,
    buildPayload: (confirmed: NotifyPrefsState) => Record<string, Object>
  ): Promise<boolean> {
    if (!this.confirmed) return Promise.resolve(false);
    const epoch = this.epoch;
    return new Promise<boolean>((resolve) => {
      this.pending.push({ epoch, kind, applyOptimistic, buildPayload, resolve });
      const shown = this.getShown();
      if (shown) this.deps.onApplied(shown);
      if (!this.flushing) {
        void this.flush(epoch);
      }
    });
  }

  private async putWithReregisterRetry(payload: Record<string, Object>, epoch: number): Promise<Record<string, Object>> {
    try {
      return await this.deps.putPrefs(payload);
    } catch (err) {
      if (epoch !== this.epoch || !isPushRegistrationRequiredError(err as Object)) {
        throw err as Error;
      }
      const reregistered = await this.deps.registerDevice();
      if (epoch !== this.epoch || !reregistered) {
        throw err as Error;
      }
      return await this.deps.putPrefs(payload);
    }
  }

  private async flush(startEpoch: number): Promise<void> {
    this.flushing = true;
    try {
      while (this.pending.length > 0 && this.epoch === startEpoch && this.confirmed) {
        const current = this.pending[0];
        if (current.epoch !== startEpoch) {
          this.pending.shift();
          current.resolve(false);
          continue;
        }
        const payload = current.buildPayload(this.confirmed);
        let ok = false;
        let failure: Error | undefined = undefined;
        try {
          const answer = await this.putWithReregisterRetry(payload, startEpoch);
          if (this.epoch !== startEpoch) return;
          this.confirmed = parseNotifyPrefs(answer);
          ok = true;
        } catch (err) {
          if (this.epoch !== startEpoch) return;
          failure = err as Error;
        }
        this.pending.shift();
        const shown = this.getShown();
        if (shown) this.deps.onApplied(shown);
        if (ok && shown) {
          this.deps.onSaved?.(shown);
          current.resolve(true);
        } else {
          if (failure) this.deps.onFailed?.(failure, current.kind);
          current.resolve(false);
        }
      }
    } finally {
      if (this.epoch === startEpoch) {
        this.flushing = false;
      }
    }
  }
}

/**
 * Extension alert categories (`#13402`, `#23142`, `#23289`) matching
 * `schema/wire/extension-notifications.schema.json` and `web/src/lib/extension-alerts.ts`.
 */
export const EXTENSION_NOTIFY_CATEGORIES_FEATURE = 'extension_notify_categories';

export interface ExtensionNotificationCategory {
  readonly extension: string;
  readonly extensionName: string;
  readonly id: string;
  readonly title: string;
  readonly priority: string;
  readonly enabled: boolean;
  readonly canDisable: boolean;
}

export function extensionNotificationCategoriesPath(): string {
  return '/api/v1/extensions/-/notification-categories';
}

export function extensionNotificationLanguageHeaders(
  modelLanguage: string | undefined
): Record<string, string> | undefined {
  const clean = (modelLanguage || '').trim();
  if (!clean || clean === 'default') return undefined;
  return { 'Accept-Language': supportedInterfaceLocale(clean) };
}

export function extensionNotificationCategoryTogglePath(extensionId: string, categoryId: string): string {
  return '/api/v1/extensions/' +
    encodeURIComponent(extensionId.trim()) +
    '/-/contributions/notification_categories/' +
    encodeURIComponent(categoryId.trim());
}

export function buildExtensionCategoryTogglePayload(enabled: boolean): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['enabled'] = enabled;
  return payload;
}

export function extensionCategoryKey(extensionId: string, categoryId: string): string {
  return JSON.stringify([extensionId.trim(), categoryId.trim()]);
}

export function parseExtensionNotificationCategories(
  raw: Record<string, Object> | undefined | null
): ExtensionNotificationCategory[] {
  const rec = isRecord(raw) ? raw : {};
  const list = rec['categories'];
  if (!Array.isArray(list)) return [];
  const out: ExtensionNotificationCategory[] = [];
  for (const item of list as Object[]) {
    if (!isRecord(item)) continue;
    const extension = typeof item['extension'] === 'string' ? item['extension'].trim() : '';
    const id = typeof item['id'] === 'string' ? item['id'].trim() : '';
    const title = typeof item['title'] === 'string' ? item['title'].trim() : '';
    if (!extension || !id || !title) continue;
    const extensionName = typeof item['extension_name'] === 'string' && item['extension_name'].trim()
      ? item['extension_name'].trim()
      : extension;
    const rawPriority = typeof item['priority'] === 'string' ? item['priority'].trim() : '';
    const priority = rawPriority === 'P0' || rawPriority === 'P2' ? rawPriority : 'P1';
    const enabled = item['enabled'] !== false;
    const canDisable = item['can_disable'] !== false;
    out.push({
      extension,
      extensionName,
      id,
      title,
      priority,
      enabled,
      canDisable
    });
  }
  return out;
}

export function applyOptimisticExtensionCategoryEnabled(
  categories: readonly ExtensionNotificationCategory[],
  extensionId: string,
  categoryId: string,
  enabled: boolean
): ExtensionNotificationCategory[] {
  return categories.map((item: ExtensionNotificationCategory): ExtensionNotificationCategory => {
    if (item.extension !== extensionId || item.id !== categoryId) return item;
    return {
      extension: item.extension,
      extensionName: item.extensionName,
      id: item.id,
      title: item.title,
      priority: item.priority,
      enabled,
      canDisable: item.canDisable
    };
  });
}

export function extensionCategorySubtitle(
  category: ExtensionNotificationCategory,
  saving: boolean,
  readOnlySession: boolean,
  trFn: (key: string) => string
): string {
  const reason = saving
    ? trFn('extension_alerts_saving')
    : !category.canDisable
      ? trFn('extension_alerts_reason_config_readonly')
      : readOnlySession
        ? trFn('extension_alerts_reason_readonly')
        : '';
  return reason ? category.extensionName + ' · ' + reason : category.extensionName;
}

export function isExtensionCategoryNotFoundError(error: Object | undefined | null): boolean {
  if (!error || typeof error !== 'object') return false;
  const rec = error as Record<string, Object>;
  return rec['status'] === 404;
}
