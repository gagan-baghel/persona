/**
 * Pure TypeScript Phone Screen (`POST /api/v1/machines/{mid}/computer/phone-screen`)
 * wire types and helpers aligned with `server/internal/extmgr/computer_phonescreen.go`
 * and `apple/Modules/ScreenShare/PhoneScreenLink.swift`.
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export type PhoneScreenOp = 'start' | 'windows' | 'place' | 'stop';
export type PhoneScreenPhase = 'off' | 'starting' | 'on' | 'failed';

export interface PhoneScreenDisplay {
  readonly id: number;
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
  readonly main: boolean;
  readonly scale: number;
}

export interface PhoneScreenWindow {
  readonly id: string;
  readonly pid: number;
  readonly window: number;
  readonly app: string;
  readonly bundle: string;
  readonly title: string;
  readonly minimized: boolean;
  readonly placed: boolean;
}

export interface PhoneScreenReply {
  readonly display: PhoneScreenDisplay | null;
  readonly displays: PhoneScreenDisplay[];
  readonly windows: PhoneScreenWindow[];
  readonly placed: PhoneScreenWindow | null;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const v = rec[key];
  return typeof v === 'string' ? v : fallback;
}

function num(rec: Record<string, Object>, key: string, fallback: number = 0): number {
  const v = rec[key];
  return typeof v === 'number' && Number.isFinite(v) ? v : fallback;
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const v = rec[key];
  return typeof v === 'boolean' ? v : fallback;
}

export function phoneScreenPath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent((machineId || '').trim()) + '/computer/phone-screen';
}

export function buildPhoneScreenBody(
  pair: string,
  op: PhoneScreenOp,
  width: number = 0,
  height: number = 0,
  pid: number = 0,
  windowId: number = 0
): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['pair'] = pair;
  body['op'] = op;
  if (op === 'start' && width > 0 && height > 0) {
    body['width'] = Math.round(width);
    body['height'] = Math.round(height);
  }
  if (op === 'place' && pid > 0 && windowId > 0) {
    body['pid'] = Math.floor(pid);
    body['window'] = Math.floor(windowId);
  }
  return body;
}

export function parsePhoneScreenDisplay(raw: Object | undefined | null): PhoneScreenDisplay | null {
  const rec = asRecord(raw);
  const w = Math.floor(num(rec, 'width', 0));
  const h = Math.floor(num(rec, 'height', 0));
  if (w <= 0 || h <= 0) return null;
  return {
    id: Math.floor(num(rec, 'id', 0)),
    x: Math.floor(num(rec, 'x', 0)),
    y: Math.floor(num(rec, 'y', 0)),
    width: w,
    height: h,
    main: bool(rec, 'main', false),
    scale: num(rec, 'scale', 0)
  };
}

export function parsePhoneScreenWindow(raw: Object | undefined | null): PhoneScreenWindow | null {
  const rec = asRecord(raw);
  const pid = Math.floor(num(rec, 'pid', 0));
  const win = Math.floor(num(rec, 'window', 0));
  if (pid <= 0 || win <= 0) return null;
  return {
    id: String(pid) + '/' + String(win),
    pid,
    window: win,
    app: str(rec, 'app'),
    bundle: str(rec, 'bundle'),
    title: str(rec, 'title'),
    minimized: bool(rec, 'minimized', false),
    placed: bool(rec, 'placed', false)
  };
}

export function parsePhoneScreenReply(raw: Record<string, Object>): PhoneScreenReply {
  const display = parsePhoneScreenDisplay(raw['display']);
  const displays: PhoneScreenDisplay[] = [];
  if (Array.isArray(raw['displays'])) {
    for (const item of raw['displays'] as Object[]) {
      const parsed = parsePhoneScreenDisplay(item);
      if (parsed) displays.push(parsed);
    }
  }
  const windows: PhoneScreenWindow[] = [];
  if (Array.isArray(raw['windows'])) {
    for (const item of raw['windows'] as Object[]) {
      const parsed = parsePhoneScreenWindow(item);
      if (parsed) windows.push(parsed);
    }
  }
  const placed = parsePhoneScreenWindow(raw['placed']);
  return { display, displays, windows, placed };
}

export function replacePhoneScreenDisplay(
  displays: readonly PhoneScreenDisplay[],
  updated: PhoneScreenDisplay
): PhoneScreenDisplay[] {
  const out: PhoneScreenDisplay[] = [];
  let found = false;
  for (const d of displays) {
    if (d.id === updated.id) {
      out.push(updated);
      found = true;
    } else {
      out.push(d);
    }
  }
  if (!found) out.push(updated);
  return out;
}

export function phoneScreenAspectWithinTolerance(
  prevW: number,
  prevH: number,
  nextW: number,
  nextH: number
): boolean {
  if (prevW <= 0 || prevH <= 0 || nextW <= 0 || nextH <= 0) return false;
  const prevRatio = prevH / prevW;
  const nextRatio = nextH / nextW;
  return Math.abs(nextRatio - prevRatio) < 0.05 * prevRatio;
}

export function phoneScreenErrorKey(code: string): string {
  switch ((code || '').trim()) {
    case 'permission': return 'phone_screen_err_permission';
    case 'busy': return 'phone_screen_err_busy';
    case 'unavailable': return 'phone_screen_err_unavailable';
    case 'not_signed_in': return 'phone_screen_err_not_signed_in';
    case 'window_gone':
    case 'no_session':
    case 'no_display':
    case 'not_found':
      return 'phone_screen_err_window_gone';
    case 'not_responding': return 'phone_screen_err_not_responding';
    default: return 'phone_screen_err_failed';
  }
}
