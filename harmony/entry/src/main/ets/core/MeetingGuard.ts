/**
 * Shared meeting stop & `MEETING_GUARD` push/notification action rules (`#22604`, `#23866`)
 * matching `server/internal/assistantwire/recording_stop.go` and `apple/Persona/Recording/MeetingHubStop.swift`.
 *
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export const MEETING_GUARD_CATEGORY = 'MEETING_GUARD';
export const MEETING_GUARD_END_ACTION = 'MEETING_GUARD_END';
export const MEETING_REMINDER_KEY_PREFIX = 'meeting-reminder:';

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function asRecord(value: Object | undefined | null): Record<string, Object> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
}

function readText(obj: Record<string, Object> | undefined, key: string): string {
  if (!obj) return '';
  const val = obj[key];
  return typeof val === 'string' ? val.trim() : '';
}

/**
 * Extracts a normalized recording UUID from `recording_id`, `recordingId`, or `related_key`
 * (`"meeting-reminder:<uuid>:<reason>"`). Returns lowercase UUID or empty string.
 */
export function extractMeetingGuardRecordingId(payload: Object | undefined | null): string {
  const root = asRecord(payload);
  if (!root) return '';
  const nestedData = asRecord(root['data']);
  const candidates: string[] = [
    readText(root, 'recording_id'),
    readText(root, 'recordingId'),
    readText(nestedData, 'recording_id'),
    readText(nestedData, 'recordingId')
  ];
  for (const raw of candidates) {
    if (raw && UUID_PATTERN.test(raw)) return raw.toLowerCase();
  }
  const relatedKeys: string[] = [
    readText(root, 'related_key'),
    readText(root, 'relatedKey'),
    readText(nestedData, 'related_key'),
    readText(nestedData, 'relatedKey')
  ];
  for (const rel of relatedKeys) {
    if (!rel.startsWith(MEETING_REMINDER_KEY_PREFIX)) continue;
    const rest = rel.slice(MEETING_REMINDER_KEY_PREFIX.length);
    const idPart = rest.split(':')[0]?.trim() || '';
    if (UUID_PATTERN.test(idPart)) return idPart.toLowerCase();
  }
  return '';
}

/**
 * Reads the notification category from top-level `category`, `aps.category`, or `data.category`.
 * Also recognizes `related_key` starting with `meeting-reminder:` as `MEETING_GUARD` when a recording id is present.
 */
export function extractPushNotificationCategory(payload: Object | undefined | null): string {
  const root = asRecord(payload);
  if (!root) return '';
  const aps = asRecord(root['aps']);
  const nestedData = asRecord(root['data']);
  const nestedAps = asRecord(nestedData?.['aps']);
  const direct =
    readText(root, 'category') ||
    readText(root, 'notificationCategory') ||
    readText(aps, 'category') ||
    readText(nestedData, 'category') ||
    readText(nestedAps, 'category');
  if (direct) return direct;
  const rel = readText(root, 'related_key') || readText(nestedData, 'related_key');
  if (rel.startsWith(MEETING_REMINDER_KEY_PREFIX)) {
    return MEETING_GUARD_CATEGORY;
  }
  return '';
}

/** Whether a notification payload belongs to `MEETING_GUARD` with an actionable recording UUID. */
export function isMeetingGuardNotification(payload: Object | undefined | null): boolean {
  return extractPushNotificationCategory(payload) === MEETING_GUARD_CATEGORY &&
    extractMeetingGuardRecordingId(payload).length > 0;
}

/**
 * Whether an incoming notification/Want parameters object requests ending a meeting via `MEETING_GUARD_END`.
 * Returns the normalized recording UUID or `''` if the category/action/recordingId doesn't match.
 */
export function parseMeetingGuardEndRequest(params: Object | undefined | null): string {
  const root = asRecord(params);
  if (!root) return '';
  const category =
    readText(root, 'notificationCategory') ||
    readText(root, 'category') ||
    extractPushNotificationCategory(root);
  const action =
    readText(root, 'notificationAction') ||
    readText(root, 'action');
  if (category !== MEETING_GUARD_CATEGORY || action !== MEETING_GUARD_END_ACTION) {
    return '';
  }
  return extractMeetingGuardRecordingId(root);
}

export function parseMeetingGuardOpenRequest(params: Object | undefined | null): boolean {
  const root = asRecord(params);
  if (!root) return false;
  if (parseMeetingGuardEndRequest(root)) return false;
  const action = readText(root, 'notificationAction') || readText(root, 'action');
  if (action === MEETING_GUARD_END_ACTION) return false;
  const link = readText(root, 'link');
  const category =
    readText(root, 'notificationCategory') ||
    readText(root, 'category') ||
    extractPushNotificationCategory(root);
  return link === '/meetings' || category === MEETING_GUARD_CATEGORY;
}

/** Builds a XiaoYi route payload navigating directly to the Meetings/Recordings space. */
export function meetingGuardOpenRouteJson(params: Object | undefined | null): string {
  const root = asRecord(params);
  const route: Record<string, Object> = {};
  route['dest'] = 'recording';
  route['profile'] = readText(root, 'profile');
  route['manager'] = readText(root, 'manager');
  route['machine'] = '';
  route['session'] = '';
  route['autoStart'] = false;
  route['text'] = '';
  route['title'] = '';
  route['url'] = '';
  route['focus'] = '';
  return JSON.stringify(route);
}

/**
 * Pure equivalent of `MeetingHubStopRule.stops`: true only when the active capture matches the stopped id.
 */
export function shouldRemoteStopCapture(
  stoppedRecordingId: string,
  activeCaptureId: string,
  captureRunning: boolean
): boolean {
  const stopped = (stoppedRecordingId || '').trim().toLowerCase();
  const active = (activeCaptureId || '').trim().toLowerCase();
  return captureRunning && !!stopped && !!active && stopped === active;
}

/**
 * Parses HTTP 200 JSON body from `PUT /api/v1/recordings/{id}/audio?at=...` (`uploadGap`)
 * to check whether the hub instructed the client to stop recording (`"stop": true`).
 */
export function uploadGapResponseRequestsStop(result: Object | undefined | null): boolean {
  const rec = asRecord(result);
  return !!rec && rec['stop'] === true;
}

export function meetingGuardEndFailureKey(status: number, code: string): string {
  const cleanCode = (code || '').trim();
  if (cleanCode === 'kb_read_only') return 'meeting_guard_end_kb_read_only';
  if (status === 403 || cleanCode === 'forbidden') return 'meeting_guard_end_not_allowed';
  if (cleanCode === 'recording_not_found' || status === 410 || cleanCode === 'recording_deleted') {
    return 'meeting_guard_end_already_ended';
  }
  if (status === 404 || status === 405 || status === 501 || cleanCode === 'not_found') {
    return 'meeting_guard_end_old_hub';
  }
  return 'supervision_meeting_stop_failed';
}
