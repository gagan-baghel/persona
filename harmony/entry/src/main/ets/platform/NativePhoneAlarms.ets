import { common } from '@kit.AbilityKit';
import { preferences } from '@kit.ArkData';
import { util } from '@kit.ArkTS';
import { notificationManager } from '@kit.NotificationKit';
import { reminderAgentManager } from '@kit.BackgroundTasksKit';
import { Wire } from '../models/Wire';
import { tr } from '../design/Strings';
import type { NativePhoneWritePlan } from './NativePhoneWrites';

const groupPrefix: string = 'persona.phone.alarm.';
const pausedPrefsName: string = 'persona.phone.alarms.paused';
const pausedStoreKey: string = 'paused_timers';
const weekdays: string[] = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
const alarmType = reminderAgentManager.ReminderType.REMINDER_TYPE_ALARM;
const timerType = reminderAgentManager.ReminderType.REMINDER_TYPE_TIMER;
const calendarType = reminderAgentManager.ReminderType.REMINDER_TYPE_CALENDAR;

interface PausedTimerEntry {
  id: string;
  label: string;
  seconds: number;
  remainingSeconds: number;
  pausedAt: string;
}

const memoryPausedTimers: Map<string, PausedTimerEntry> = new Map();

@ObservedV2
export class PhoneAlarmChanges { @Trace revision: number = 0; }
export const phoneAlarmChanges = new PhoneAlarmChanges();

export async function phoneAlarmGranted(): Promise<boolean> {
  try { return canIUse('SystemCapability.Notification.ReminderAgent') && await notificationManager.isNotificationEnabled(); }
  catch (_) { return false; }
}

export class PhoneAlarm {
  id: string = '';
  kind: string = '';
  label: string = '';
  time: string = '';
  days: string[] = [];
  seconds: number = 0;
  remainingSeconds: number = 0;
  endsAt: string = '';
  state: string = '';
  nativeId: number = -1;
  group: string = '';
  identity(): string {
    return JSON.stringify([this.nativeId, this.id, this.group, this.kind, this.label, this.time, this.days, this.seconds, this.remainingSeconds, this.endsAt, this.state]);
  }
  wire(): Record<string, Object> {
    const resolvedState = this.state || (this.kind === 'timer' ? 'countdown' : 'scheduled');
    const data = Wire.payload(['id', 'label', 'state'], [this.id, this.label, resolvedState]);
    if (this.kind === 'timer') {
      data['timer_seconds'] = this.seconds;
      if (resolvedState === 'paused' && this.remainingSeconds > 0) {
        data['remaining_seconds'] = this.remainingSeconds;
      } else if (this.endsAt) {
        data['ends_at'] = this.endsAt;
      }
    } else {
      const schedule = this.time.includes('T') ? Wire.payload(['at'], [this.time]) : Wire.payload(['time'], [this.time]);
      if (this.days.length) schedule['repeat'] = this.days;
      data['schedule'] = schedule;
    }
    return data;
  }
}

function pad(value: number): string { return String(value).padStart(2, '0'); }
function checkCurrent(admit: () => boolean): void { if (!admit()) throw new Error('phone_action_cancelled'); }

async function loadPausedTimers(context?: common.UIAbilityContext): Promise<Map<string, PausedTimerEntry>> {
  if (context) {
    try {
      const store = await preferences.getPreferences(context, pausedPrefsName);
      const raw = store.getSync(pausedStoreKey, '') as string;
      if (raw) {
        const parsed = JSON.parse(raw) as Object;
        if (Array.isArray(parsed)) {
          memoryPausedTimers.clear();
          for (const item of parsed as Object[]) {
            const rec = Wire.record(item);
            const id = Wire.text(rec, 'id');
            const remaining = Wire.number(rec, 'remainingSeconds', 0);
            if (id && remaining > 0) {
              memoryPausedTimers.set(id, {
                id: id,
                label: Wire.text(rec, 'label') || tr('phone_native_timer'),
                seconds: Math.max(remaining, Wire.number(rec, 'seconds', remaining)),
                remainingSeconds: remaining,
                pausedAt: Wire.text(rec, 'pausedAt')
              });
            }
          }
        }
      }
    } catch (_) { }
  }
  return new Map<string, PausedTimerEntry>(memoryPausedTimers);
}

async function savePausedTimers(context: common.UIAbilityContext | undefined, map: Map<string, PausedTimerEntry>): Promise<void> {
  memoryPausedTimers.clear();
  map.forEach((value: PausedTimerEntry, key: string) => { memoryPausedTimers.set(key, value); });
  if (!context) return;
  try {
    const store = await preferences.getPreferences(context, pausedPrefsName);
    const list: PausedTimerEntry[] = Array.from(map.values());
    store.putSync(pausedStoreKey, JSON.stringify(list));
    await store.flush();
  } catch (_) { }
}

export function resetPausedTimersMemory(): void {
  memoryPausedTimers.clear();
}

function fromReminder(item: reminderAgentManager.ReminderInfo): PhoneAlarm | undefined {
  const req = item.reminderReq, group = req.groupId || '', owned = group.startsWith(groupPrefix);
  if (req.reminderType !== alarmType && req.reminderType !== timerType && !(req.reminderType === calendarType && owned)) return undefined;
  const alarm = new PhoneAlarm();
  alarm.nativeId = item.reminderId;
  alarm.group = group;
  alarm.id = owned ? group.slice(groupPrefix.length) : 'native-' + String(item.reminderId);
  alarm.kind = req.reminderType === timerType ? 'timer' : 'alarm';
  alarm.state = alarm.kind === 'timer' ? 'countdown' : 'scheduled';
  alarm.label = req.title || tr(alarm.kind === 'timer' ? 'phone_native_timer' : 'phone_native_alarm');
  if (req.reminderType === timerType) {
    alarm.seconds = (req as reminderAgentManager.ReminderRequestTimer).triggerTimeInSeconds;
    const params = req.wantAgent?.parameters;
    if (params) alarm.endsAt = Wire.text(params, 'ends_at');
  } else if (req.reminderType === alarmType) {
    const clock = req as reminderAgentManager.ReminderRequestAlarm;
    alarm.time = pad(clock.hour) + ':' + pad(clock.minute);
    alarm.days = (clock.daysOfWeek || []).filter((d: number) => d >= 1 && d <= 7).map((d: number) => weekdays[d - 1]);
  } else {
    const date = (req as reminderAgentManager.ReminderRequestCalendar).dateTime;
    if (!date) return undefined;
    alarm.time = new Date(date.year, date.month - 1, date.day, date.hour, date.minute, date.second || 0).toISOString();
  }
  return alarm;
}

function fromPaused(entry: PausedTimerEntry): PhoneAlarm {
  const alarm = new PhoneAlarm();
  alarm.id = entry.id;
  alarm.kind = 'timer';
  alarm.state = 'paused';
  alarm.label = entry.label;
  alarm.seconds = entry.seconds;
  alarm.remainingSeconds = entry.remainingSeconds;
  alarm.group = groupPrefix + entry.id;
  alarm.nativeId = -1;
  return alarm;
}

export async function nativeAlarmRows(context?: common.UIAbilityContext): Promise<PhoneAlarm[]> {
  const reminders = await reminderAgentManager.getAllValidReminders();
  const rows: PhoneAlarm[] = [];
  const liveIds: Set<string> = new Set();
  for (const item of reminders) {
    const row = fromReminder(item);
    if (row) {
      rows.push(row);
      liveIds.add(row.id);
    }
  }
  const paused = await loadPausedTimers(context);
  paused.forEach((entry: PausedTimerEntry) => {
    if (!liveIds.has(entry.id)) {
      rows.push(fromPaused(entry));
    }
  });
  return rows;
}

export async function cancelNativeAlarm(shown: PhoneAlarm, admit: () => boolean, context?: common.UIAbilityContext): Promise<void> {
  const current = (await nativeAlarmRows(context)).find((row: PhoneAlarm) => row.id === shown.id);
  checkCurrent(admit);
  if (!current || current.identity() !== shown.identity()) throw new Error('phone_alarm_changed');
  if (current.state === 'paused') {
    const paused = await loadPausedTimers(context);
    paused.delete(current.id);
    await savePausedTimers(context, paused);
    phoneAlarmChanges.revision++;
    return;
  }
  await reminderAgentManager.cancelReminder(current.nativeId);
  phoneAlarmChanges.revision++;
}

function nativeAlarmSpec(args: Record<string, Object>, timer: boolean): PhoneAlarm {
  const keys = timer ? ['seconds', 'label'] : ['time', 'repeat', 'label'];
  if (Object.keys(args).some((key: string) => !keys.includes(key))) throw new Error('invalid_phone_argument');
  const raw = args['label'];
  if (Wire.has(args, 'label') && (typeof raw !== 'string' || raw.length > 160 || raw.includes('\u0000'))) throw new Error('invalid_phone_argument');
  const spec = new PhoneAlarm();
  spec.id = util.generateRandomUUID();
  spec.group = groupPrefix + spec.id;
  spec.kind = timer ? 'timer' : 'alarm';
  spec.state = timer ? 'countdown' : 'scheduled';
  spec.label = Wire.text(args, 'label').trim() || tr(timer ? 'phone_native_timer' : 'phone_native_alarm');
  if (timer) {
    spec.seconds = Wire.number(args, 'seconds', -1);
    if (!Number.isInteger(spec.seconds) || spec.seconds < 1 || spec.seconds > 86400) throw new Error('invalid_phone_argument');
    return spec;
  }
  const time = Wire.text(args, 'time'), days = args['repeat'];
  if (days !== undefined && (!Array.isArray(days) || days.some((day: Object) => typeof day !== 'string' || !weekdays.includes(day as string)))) throw new Error('invalid_phone_argument');
  spec.days = weekdays.filter((day: string) => Array.isArray(days) && days.includes(day));
  if (/^\d{1,2}:\d{2}$/.test(time)) {
    const parts = time.split(':'), h = Number(parts[0]), m = Number(parts[1]);
    if (h > 23 || m > 59) throw new Error('invalid_phone_argument');
    spec.time = pad(h) + ':' + pad(m);
    return spec;
  }
  const epoch = Date.parse(time);
  if (spec.days.length || !/^\d{4}-\d{2}-\d{2}T.*(?:Z|[+-]\d{2}:\d{2})$/i.test(time) || !Number.isFinite(epoch) || epoch <= Date.now()) throw new Error('invalid_phone_argument');
  spec.time = new Date(epoch).toISOString();
  return spec;
}

async function publish(context: common.UIAbilityContext, spec: PhoneAlarm, admit: () => boolean): Promise<Record<string, Object>> {
  if (!await notificationManager.isNotificationEnabled()) throw new Error('notifications_denied');
  checkCurrent(admit);
  if (spec.kind === 'timer') spec.endsAt = new Date(Date.now() + spec.seconds * 1000).toISOString();
  const params = Wire.payload(['personaAlarm', 'ends_at'], [spec.id, spec.endsAt]);
  const bundleName = context.abilityInfo?.bundleName || 'com.example.persona.harmony';
  const abilityName = context.abilityInfo?.name || 'EntryAbility';
  const want: reminderAgentManager.WantAgent = { pkgName: bundleName, abilityName: abilityName, parameters: params };
  let request: reminderAgentManager.ReminderRequest;
  if (spec.kind === 'timer') {
    const timer: reminderAgentManager.ReminderRequestTimer = { reminderType: timerType, triggerTimeInSeconds: spec.seconds };
    request = timer;
  } else if (spec.time.includes('T')) {
    const t = new Date(spec.time);
    if (t.getTime() <= Date.now()) throw new Error('invalid_phone_argument');
    const fixed: reminderAgentManager.ReminderRequestCalendar = {
      reminderType: calendarType,
      dateTime: {
        year: t.getFullYear(), month: t.getMonth() + 1, day: t.getDate(),
        hour: t.getHours(), minute: t.getMinutes(), second: t.getSeconds()
      }
    };
    request = fixed;
  } else {
    const clock: reminderAgentManager.ReminderRequestAlarm = {
      reminderType: alarmType,
      hour: Number(spec.time.slice(0, 2)),
      minute: Number(spec.time.slice(3)),
      daysOfWeek: spec.days.map((day: string) => weekdays.indexOf(day) + 1)
    };
    request = clock;
  }
  request.groupId = spec.group;
  request.title = spec.label;
  request.content = spec.label;
  request.wantAgent = want;
  request.ringDuration = 30;
  request.slotType = notificationManager.SlotType.SERVICE_INFORMATION;
  const live = await reminderAgentManager.getAllValidReminders();
  const used = new Set<number>();
  for (const item of live) used.add(item.reminderReq.notificationId || 0);
  let notification = 0x50000000 + parseInt(spec.id.slice(0, 7), 16);
  while (used.has(notification)) notification = notification === 0x5fffffff ? 0x50000000 : notification + 1;
  request.notificationId = notification;
  checkCurrent(admit);
  spec.nativeId = await reminderAgentManager.publishReminder(request);
  phoneAlarmChanges.revision++;
  const result = spec.wire();
  if (spec.kind === 'timer') result['seconds'] = spec.seconds;
  return result;
}

export async function pauseNativeAlarm(
  context: common.UIAbilityContext | undefined,
  args: Record<string, Object>,
  admit: () => boolean
): Promise<Record<string, Object>> {
  const id = Wire.text(args, 'id').trim();
  if (!id || Object.keys(args).length !== 1) throw new Error('invalid_phone_argument');
  const rows = await nativeAlarmRows(context);
  const current = rows.find((row: PhoneAlarm) => row.id === id);
  checkCurrent(admit);
  if (!current) throw new Error('phone_alarm_not_found');
  if (current.kind !== 'timer') throw new Error('phone_alarm_pause_timer_only');
  if (current.state === 'paused') {
    return Wire.payload(['id', 'state', 'remaining_seconds'], [current.id, 'paused', current.remainingSeconds]);
  }
  const endEpoch = current.endsAt ? Date.parse(current.endsAt) : NaN;
  const nowMs = Date.now();
  if (Number.isFinite(endEpoch) && endEpoch <= nowMs) {
    throw new Error('phone_alarm_expired');
  }
  const remaining = Number.isFinite(endEpoch)
    ? Math.max(1, Math.ceil((endEpoch - nowMs) / 1000))
    : Math.max(1, current.seconds);
  const paused = await loadPausedTimers(context);
  const previousEntry = paused.get(current.id);
  paused.set(current.id, {
    id: current.id,
    label: current.label,
    seconds: current.seconds,
    remainingSeconds: remaining,
    pausedAt: new Date(nowMs).toISOString()
  });
  // Persist paused state BEFORE cancelling the active reminder so a failure never loses the timer.
  await savePausedTimers(context, paused);
  try {
    await reminderAgentManager.cancelReminder(current.nativeId);
  } catch (err) {
    if (previousEntry) paused.set(current.id, previousEntry);
    else paused.delete(current.id);
    await savePausedTimers(context, paused);
    throw err as Error;
  }
  phoneAlarmChanges.revision++;
  return Wire.payload(['id', 'state', 'remaining_seconds'], [current.id, 'paused', remaining]);
}

export async function resumeNativeAlarm(
  context: common.UIAbilityContext,
  args: Record<string, Object>,
  admit: () => boolean
): Promise<Record<string, Object>> {
  const id = Wire.text(args, 'id').trim();
  if (!id || Object.keys(args).length !== 1) throw new Error('invalid_phone_argument');
  const paused = await loadPausedTimers(context);
  const entry = paused.get(id);
  checkCurrent(admit);
  if (!entry) throw new Error('phone_alarm_not_paused');
  const spec = new PhoneAlarm();
  spec.id = entry.id;
  spec.group = groupPrefix + entry.id;
  spec.kind = 'timer';
  spec.state = 'countdown';
  spec.label = entry.label;
  spec.seconds = Math.max(1, Math.min(86400, Math.round(entry.remainingSeconds)));
  const published = await publish(context, spec, admit);
  paused.delete(id);
  await savePausedTimers(context, paused);
  const result = Wire.payload(['id', 'state', 'seconds'], [spec.id, 'countdown', spec.seconds]);
  if (typeof published['ends_at'] === 'string') result['ends_at'] = published['ends_at'];
  return result;
}

export async function nativeAlarmPlan(context: common.UIAbilityContext, name: string, args: Record<string, Object>): Promise<NativePhoneWritePlan> {
  const empty: Record<string, Object> = {};
  if (name === 'phone_alarm_cancel') {
    const id = Wire.text(args, 'id');
    if (!id || Object.keys(args).length !== 1) throw new Error('invalid_phone_argument');
    const shown = (await nativeAlarmRows(context)).find((row: PhoneAlarm) => row.id === id);
    if (!shown) throw new Error('phone_alarm_changed');
    const result = Wire.payload(['id', 'cancelled'], [id, true]);
    return {
      before: shown.wire(),
      after: result,
      execute: async (admit: () => boolean): Promise<Record<string, Object>> => {
        await cancelNativeAlarm(shown, admit, context);
        return result;
      }
    };
  }
  if (name !== 'phone_alarm_create' && name !== 'phone_timer_start') throw new Error('no_capability');
  const spec = nativeAlarmSpec(args, name === 'phone_timer_start');
  return {
    before: empty,
    after: spec.wire(),
    execute: (admit: () => boolean): Promise<Record<string, Object>> => publish(context, spec, admit)
  };
}
