/**
 * Pure TypeScript helpers for Linux VNC desktop detection, RFB port routing,
 * and VNCSignIn validation aligned with `server/internal/proto/desktop.go`,
 * `server/internal/extmgr/desktop.go`, `server/internal/hub/ports.go`,
 * `apple/Shared/Models.swift` (`MachineDesktop`), and
 * `apple/Persona/Views/Machines/DesktopSection.swift`.
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export const DEFAULT_VNC_PORT: number = 5900;
export const VNC_SIGN_IN_TYPES: readonly number[] = [1, 2, 19, 30];

export type DesktopEntryKind = 'hidden' | 'no_server' | 'unsupported' | 'vnc';

export interface MachineDesktopInfo {
  readonly present: boolean;
  readonly vnc: boolean;
  readonly port: number;
  readonly vncPort: number;
  readonly version: string;
  readonly security_types: number[];
  readonly checked: string;
  readonly signsIn: boolean;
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

export function isMacOs(os: string): boolean {
  const lower = (os || '').trim().toLowerCase();
  return lower === '' || lower === 'mac' || lower === 'macos' || lower === 'darwin';
}

export function isLinuxOs(os: string): boolean {
  return (os || '').trim().toLowerCase() === 'linux';
}

export function machineOsFromData(data: Record<string, Object>): string {
  const direct = str(data, 'os');
  if (direct) return direct;
  return str(asRecord(data['system']), 'os');
}

export function validVncPort(port: number): number {
  return Number.isInteger(port) && port >= 1 && port <= 65535 ? port : DEFAULT_VNC_PORT;
}

export function parseMachineDesktop(raw: Object | undefined | null): MachineDesktopInfo {
  const rec = asRecord(raw);
  const present = Object.keys(rec).length > 0;
  const vnc = bool(rec, 'vnc', false);
  const rawPort = Math.floor(num(rec, 'port', 0));
  const vncPort = validVncPort(rawPort);
  const version = str(rec, 'version');
  const checked = str(rec, 'checked');
  const securityTypes: number[] = [];
  if (Array.isArray(rec['security_types'])) {
    for (const item of rec['security_types'] as Object[]) {
      if (typeof item === 'number' && Number.isInteger(item)) {
        securityTypes.push(item);
      }
    }
  }
  const signsIn = securityTypes.length === 0 || securityTypes.some((t: number) => VNC_SIGN_IN_TYPES.includes(t));
  return {
    present,
    vnc,
    port: rawPort,
    vncPort,
    version,
    security_types: securityTypes,
    checked,
    signsIn
  };
}

export function desktopEntryKind(desktop: MachineDesktopInfo, online: boolean, screenModule: boolean = true): DesktopEntryKind {
  if (!screenModule || !online || !desktop.present) return 'hidden';
  if (!desktop.vnc) return 'no_server';
  if (!desktop.signsIn) return 'unsupported';
  return 'vnc';
}

export function machineSupportsScreenData(data: Record<string, Object>): boolean {
  const online = bool(data, 'online', false);
  const pending = bool(data, 'pending', false) || bool(data, 'pending_confirm', false);
  const trust = str(data, 'trust');
  if (!online || pending || !['', 'confirmed', 'personal', 'work'].includes(trust)) {
    return false;
  }
  const os = machineOsFromData(data);
  if (isMacOs(os)) return true;
  if (isLinuxOs(os)) {
    const desktop = parseMachineDesktop(data['desktop']);
    return desktop.vnc && desktop.signsIn;
  }
  return false;
}

export function machineDesktopPath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent((machineId || '').trim()) + '/desktop';
}

export function screenConnectPort(isLinuxDesktop: boolean, desktop?: MachineDesktopInfo): number {
  if (isLinuxDesktop && desktop && desktop.vnc) {
    return validVncPort(desktop.port);
  }
  return DEFAULT_VNC_PORT;
}

export function screenRelayPath(machineId: string, port: number = DEFAULT_VNC_PORT, pairToken: string = ''): string {
  const safePort = validVncPort(port);
  const base = '/api/v1/machines/' + encodeURIComponent((machineId || '').trim()) + '/ports/' + String(safePort) + '/connect';
  const cleanPair = (pairToken || '').trim();
  if (cleanPair && safePort === DEFAULT_VNC_PORT) {
    return base + '?pair=' + encodeURIComponent(cleanPair);
  }
  return base;
}

/** Extracts default login short name from home path (`/Users/<name>` or `/home/<name>`). */
export function defaultScreenAccount(home: string): string {
  const clean = (home || '').trim();
  for (const prefix of ['/Users/', '/home/']) {
    if (clean.startsWith(prefix)) {
      const rest = clean.slice(prefix.length).split('/').filter((seg: string) => !!seg);
      return rest[0] || '';
    }
  }
  return '';
}

/**
 * Connect button enablement matching `VNCSignIn.canConnect`:
 * Password is always required; account may be empty on Linux desktop VNC (Type 2 needs no username).
 */
export function canConnectVnc(account: string, password: string, isLinuxDesktop: boolean): boolean {
  if (!password || password.length > 256) return false;
  const trimmed = (account || '').trim();
  if (trimmed.length > 256) return false;
  return isLinuxDesktop || trimmed.length > 0;
}

export function generateScreenPairToken(randomBytes?: Uint8Array): string {
  const bytes = new Uint8Array(16);
  if (randomBytes && randomBytes.length >= 16) {
    bytes.set(randomBytes.subarray(0, 16));
  } else {
    for (let i = 0; i < 16; i++) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  let out = '';
  for (let i = 0; i < 16; i++) {
    out += bytes[i].toString(16).padStart(2, '0');
  }
  return out;
}
