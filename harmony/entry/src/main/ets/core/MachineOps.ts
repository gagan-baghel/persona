/**
 * Pure TypeScript models & parsers for Machine Detail Ops:
 * - Node Doctor (`GET /api/v1/machines/{mid}/doctor`, `POST /api/v1/machines/{mid}/doctor/fix`)
 * - Computer Cua/LCU Controls (`GET/PUT /api/v1/machines/{mid}/computer`, `POST .../computer/{action}`, `GET/DELETE .../computer/apps`)
 * - Clipboard Share (`GET/PUT /api/v1/machines/{mid}/clipboard`, `GET/PUT .../clipboard/settings`)
 * - Engine Picker (`PUT /api/v1/machines/{mid}/engine`, `GET/PUT .../botmux`)
 * - Per-Core CPU Bars (`latest.cores`)
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

import { parseScreenVideoAdvertise } from './ScreenVideoProtocol';
import type { ScreenVideoAdvertiseInfo } from './ScreenVideoProtocol';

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

function strings(rec: Record<string, Object>, key: string): string[] {
  const raw = rec[key];
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  for (const item of raw as Object[]) {
    if (typeof item === 'string') out.push(item);
  }
  return out;
}

function enc(id: string): string {
  return encodeURIComponent((id || '').trim());
}

// ---------- Per-Core CPU Bars ----------

export function parseCoreUsages(latest: Record<string, Object>): number[] {
  const raw = latest['cores'];
  if (!Array.isArray(raw)) return [];
  const out: number[] = [];
  for (const item of raw as Object[]) {
    if (typeof item === 'number' && Number.isFinite(item)) {
      out.push(Math.max(0, Math.min(100, item)));
    }
  }
  return out;
}

export function busiestCorePercent(cores: readonly number[]): number {
  let max = -1;
  for (const value of cores) {
    if (value > max) max = value;
  }
  return max;
}

// ---------- Node Doctor ----------

export type DoctorCheckStatus = 'ok' | 'warn' | 'fail';
export type NodeHealthFeatureState = 'ready' | 'partial' | 'broken' | 'off';
export type DoctorUnavailableKind = 'old_node' | 'old_hub' | 'offline' | 'forbidden' | '';

export interface DoctorCheckItem {
  readonly name: string;
  readonly status: DoctorCheckStatus;
  readonly state: string;
  readonly detail: string;
  readonly hint: string;
  readonly items: string[];
  readonly fixable: boolean;
}

export interface DoctorReportData {
  readonly ok: boolean;
  readonly dir: string;
  readonly checks: DoctorCheckItem[];
  readonly fixed: string[];
}

export interface NodeHealthFeature {
  readonly id: string;
  readonly nameKey: string;
  readonly detailKey: string;
  readonly state: NodeHealthFeatureState;
  readonly checks: DoctorCheckItem[];
  readonly note: string;
  readonly noteKey: string;
}

export interface NodeHealthSummary {
  readonly attention: number;
  readonly offFeatureKeys: string[];
}

interface FeatureSpec {
  readonly id: string;
  readonly nameKey: string;
  readonly detailKey: string;
  readonly checks: readonly string[];
  readonly optional: boolean;
  readonly neededForHerdr: boolean;
}

const INFO_CHECK_NAMES: readonly string[] = ['global-permission-hooks'];

const FEATURE_SPECS: readonly FeatureSpec[] = [
  {
    id: 'approvals',
    nameKey: 'doctor_feat_approvals',
    detailKey: 'doctor_feat_approvals_detail',
    checks: ['node.sock', 'claude-settings.json', 'claude-hooks', 'assistant-settings.json', 'assistant-hooks', 'command-paths'],
    optional: false,
    neededForHerdr: false
  },
  {
    id: 'status',
    nameKey: 'doctor_feat_status',
    detailKey: 'doctor_feat_status_detail',
    checks: ['node.sock', 'command-paths'],
    optional: false,
    neededForHerdr: false
  },
  {
    id: 'terminal',
    nameKey: 'doctor_feat_terminal',
    detailKey: 'doctor_feat_terminal_detail',
    checks: ['herdr'],
    optional: true,
    neededForHerdr: true
  },
  {
    id: 'mcp',
    nameKey: 'doctor_feat_mcp',
    detailKey: 'doctor_feat_mcp_detail',
    checks: ['node.sock', 'mcp.json', 'command-paths'],
    optional: false,
    neededForHerdr: false
  },
  {
    id: 'skills',
    nameKey: 'doctor_feat_skills',
    detailKey: 'doctor_feat_skills_detail',
    checks: ['agent-plugin', 'claude-version'],
    optional: false,
    neededForHerdr: false
  },
  {
    id: 'runtimes',
    nameKey: 'doctor_feat_runtimes',
    detailKey: 'doctor_feat_runtimes_detail',
    checks: ['runtime.sock'],
    optional: true,
    neededForHerdr: false
  }
];

export function machineDoctorPath(machineId: string): string {
  return '/api/v1/machines/' + enc(machineId) + '/doctor';
}

export function machineDoctorFixPath(machineId: string): string {
  return '/api/v1/machines/' + enc(machineId) + '/doctor/fix';
}

export function parseDoctorReport(raw: Record<string, Object>): DoctorReportData {
  const rawChecks = Array.isArray(raw['checks']) ? (raw['checks'] as Object[]) : [];
  const checks: DoctorCheckItem[] = [];
  for (const item of rawChecks) {
    const rec = asRecord(item);
    const name = str(rec, 'name');
    if (!name) continue;
    const rawStatus = str(rec, 'status', 'warn');
    const status: DoctorCheckStatus = rawStatus === 'ok' ? 'ok' : rawStatus === 'fail' ? 'fail' : 'warn';
    const state = str(rec, 'state');
    checks.push({
      name,
      status,
      state,
      detail: str(rec, 'detail'),
      hint: str(rec, 'hint'),
      items: strings(rec, 'items'),
      fixable: state === 'stale' || state === 'missing'
    });
  }
  return {
    ok: bool(raw, 'ok', checks.every((c: DoctorCheckItem) => c.status !== 'fail')),
    dir: str(raw, 'dir'),
    checks,
    fixed: strings(raw, 'fixed')
  };
}

function statusRank(s: DoctorCheckStatus): number {
  return s === 'ok' ? 0 : s === 'warn' ? 1 : 2;
}

function worstCheck(checks: readonly DoctorCheckItem[]): DoctorCheckItem | null {
  let worst: DoctorCheckItem | null = null;
  for (const c of checks) {
    if (c.status !== 'ok' && (!worst || statusRank(c.status) > statusRank(worst.status))) {
      worst = c;
    }
  }
  return worst;
}

function checkNote(check: DoctorCheckItem | null): { note: string; noteKey: string } {
  if (!check) return { note: '', noteKey: '' };
  if (check.state === 'stale') return { note: '', noteKey: 'doctor_note_stale' };
  if (check.state === 'missing') return { note: '', noteKey: 'doctor_note_missing' };
  return { note: check.hint || check.detail, noteKey: '' };
}

export function deriveNodeHealthFeatures(report: DoctorReportData, engine: string = 'herdr'): NodeHealthFeature[] {
  const byName = new Map<string, DoctorCheckItem>();
  for (const c of report.checks) {
    if (!byName.has(c.name)) byName.set(c.name, c);
  }
  const covered = new Set<string>(INFO_CHECK_NAMES);
  const out: NodeHealthFeature[] = [];
  for (const spec of FEATURE_SPECS) {
    const matched: DoctorCheckItem[] = [];
    for (const name of spec.checks) {
      covered.add(name);
      const found = byName.get(name);
      if (found) matched.push(found);
    }
    if (matched.length === 0) continue;
    const w = worstCheck(matched);
    let state: NodeHealthFeatureState = 'ready';
    if (w?.status === 'fail') {
      state = 'broken';
    } else if (w?.status === 'warn') {
      if (spec.optional) {
        const needed = spec.neededForHerdr && (engine === 'herdr' || engine === 'herdr-both' || !engine);
        state = needed ? 'broken' : 'off';
      } else {
        state = 'partial';
      }
    }
    const resolvedNote = checkNote(w);
    out.push({
      id: spec.id,
      nameKey: spec.nameKey,
      detailKey: spec.detailKey,
      state,
      checks: matched,
      note: resolvedNote.note,
      noteKey: resolvedNote.noteKey
    });
  }
  const rest = report.checks.filter((c: DoctorCheckItem) => !covered.has(c.name));
  const restWorst = worstCheck(rest);
  if (restWorst) {
    const resolvedNote = checkNote(restWorst);
    out.push({
      id: 'other',
      nameKey: 'doctor_feat_other',
      detailKey: 'doctor_feat_other_detail',
      state: restWorst.status === 'fail' ? 'broken' : 'partial',
      checks: rest,
      note: resolvedNote.note,
      noteKey: resolvedNote.noteKey
    });
  }
  return out;
}

export function summarizeNodeHealth(features: readonly NodeHealthFeature[]): NodeHealthSummary {
  let attention = 0;
  const offFeatureKeys: string[] = [];
  for (const f of features) {
    if (f.state === 'broken' || f.state === 'partial') attention++;
    else if (f.state === 'off') offFeatureKeys.push(f.nameKey);
  }
  return { attention, offFeatureKeys };
}

export function fixableDoctorChecks(report: DoctorReportData): DoctorCheckItem[] {
  return report.checks.filter((c: DoctorCheckItem) => c.fixable);
}

export function infoDoctorChecks(report: DoctorReportData): DoctorCheckItem[] {
  return report.checks.filter((c: DoctorCheckItem) => INFO_CHECK_NAMES.includes(c.name) && c.status !== 'ok');
}

export function classifyDoctorUnavailable(status: number, message: string): DoctorUnavailableKind {
  if (/unknown method/i.test(message || '')) return 'old_node';
  if (status === 404) return 'old_hub';
  if (status === 503) return 'offline';
  if (status === 403) return 'forbidden';
  return '';
}

// ---------- Computer Cua / LCU Controls ----------

export interface ComputerJobInfo {
  readonly kind: string;
  readonly state: string;
  readonly step: string;
  readonly error: string;
  readonly running: boolean;
}

export interface MachineComputerInfo {
  readonly enabled: boolean;
  readonly installed: boolean;
  readonly version: string;
  readonly daemon: boolean;
  readonly accessibility: string;
  readonly screen_recording: string;
  readonly desktop: string;
  readonly screen_sharing: boolean;
  readonly no_auto_lock: boolean;
  readonly screen_x264: boolean;
  readonly backend: string;
  readonly chatgpt: boolean;
  readonly ready: boolean;
  readonly note: string;
  readonly x264_ffmpeg: string;
  readonly screen_video: ScreenVideoAdvertiseInfo;
  readonly phone_screen_version: number;
  readonly phone_screen_permission: string;
  readonly job: ComputerJobInfo | null;
}

export interface ComputerApprovedApp {
  readonly bundle_id: string;
  readonly name: string;
  readonly at: string;
}

export interface ComputerAppsResponse {
  readonly apps: ComputerApprovedApp[];
  readonly manager: string;
}

export interface GrantGuideStep {
  readonly id: string;
  readonly done: boolean;
  readonly labelKey: string;
}

export function machineComputerPath(machineId: string): string {
  return '/api/v1/machines/' + enc(machineId) + '/computer';
}

export function machineComputerActionPath(machineId: string, action: 'install' | 'grant' | 'cancel' | 'lock' | 'unlocking'): string {
  return '/api/v1/machines/' + enc(machineId) + '/computer/' + action;
}

export function machineComputerClipboardPath(machineId: string): string {
  return '/api/v1/machines/' + enc(machineId) + '/computer/clipboard';
}

export function machineComputerAppsPath(machineId: string): string {
  return '/api/v1/machines/' + enc(machineId) + '/computer/apps';
}

export function machineComputerAppRemovePath(machineId: string, bundleId: string, expectedManager: string = ''): string {
  const cleanManager = (expectedManager || '').trim();
  if (cleanManager) {
    return '/api/v1/machines/' + enc(machineId) + '/computer/apps/revoke/' + enc(bundleId) +
      '?expected_manager=' + encodeURIComponent(cleanManager);
  }
  return '/api/v1/machines/' + enc(machineId) + '/computer/apps/' + enc(bundleId);
}

export function parseMachineComputer(raw: Record<string, Object>): MachineComputerInfo {
  const rawJob = asRecord(raw['job']);
  const jobKind = str(rawJob, 'kind');
  const jobState = str(rawJob, 'state');
  const job: ComputerJobInfo | null = jobKind || jobState
    ? {
      kind: jobKind,
      state: jobState,
      step: str(rawJob, 'step'),
      error: str(rawJob, 'error'),
      running: jobState === 'running'
    }
    : null;
  const screenVideo = parseScreenVideoAdvertise(raw['screen_video']);
  const phoneScreen = asRecord(raw['phone_screen']);
  return {
    enabled: bool(raw, 'enabled', false),
    installed: bool(raw, 'installed', false),
    version: str(raw, 'version'),
    daemon: bool(raw, 'daemon', false),
    accessibility: str(raw, 'accessibility'),
    screen_recording: str(raw, 'screen_recording'),
    desktop: str(raw, 'desktop'),
    screen_sharing: bool(raw, 'screen_sharing', false),
    no_auto_lock: bool(raw, 'no_auto_lock', false),
    screen_x264: bool(raw, 'screen_x264', false),
    backend: str(raw, 'backend') || 'cua',
    chatgpt: bool(raw, 'chatgpt', false),
    ready: bool(raw, 'ready', false),
    note: str(raw, 'note'),
    x264_ffmpeg: screenVideo.x264,
    screen_video: screenVideo,
    phone_screen_version: Math.floor(num(phoneScreen, 'version', 0)),
    phone_screen_permission: str(phoneScreen, 'permission'),
    job
  };
}

export function missingComputerPermissions(c: MachineComputerInfo): string[] {
  const out: string[] = [];
  if (c.accessibility && c.accessibility !== 'granted') out.push('accessibility');
  if (c.screen_recording && c.screen_recording !== 'granted') out.push('screen_recording');
  return out;
}

export function buildGrantGuideSteps(c: MachineComputerInfo): GrantGuideStep[] {
  const acc = c.accessibility === 'granted';
  const scr = c.screen_recording === 'granted';
  const done: GrantGuideStep[] = [];
  const todo: GrantGuideStep[] = [];
  if (acc) {
    done.push({ id: 'accessibility', done: true, labelKey: 'computer_grant_acc_done' });
  } else {
    todo.push({ id: 'accessibility', done: false, labelKey: 'computer_grant_acc_todo' });
  }
  if (scr) {
    done.push({ id: 'screen', done: true, labelKey: 'computer_grant_screen_done' });
  } else {
    todo.push({ id: 'screen', done: false, labelKey: 'computer_grant_screen_todo' });
  }
  todo.push({ id: 'recheck', done: false, labelKey: 'computer_grant_recheck' });
  return done.concat(todo);
}

export function parseComputerApps(raw: Record<string, Object>): ComputerAppsResponse {
  const rawApps = Array.isArray(raw['apps']) ? (raw['apps'] as Object[]) : [];
  const apps: ComputerApprovedApp[] = [];
  for (const item of rawApps) {
    const rec = asRecord(item);
    const bundleId = str(rec, 'bundle_id');
    if (!bundleId) continue;
    apps.push({
      bundle_id: bundleId,
      name: str(rec, 'name') || bundleId,
      at: str(rec, 'at')
    });
  }
  return { apps, manager: str(raw, 'manager') };
}

// ---------- Machine Clipboard Share ----------

export interface MachineClipboardState {
  readonly supported: boolean;
  readonly enabled: boolean;
  readonly reason: string;
  readonly reason_code: string;
  readonly usable: boolean;
}

export interface MachineClipboardContent {
  readonly kind: 'text' | 'image' | 'empty' | 'concealed';
  readonly text: string;
  readonly image_mime: string;
  readonly image_data: string;
}

export function machineClipboardPath(machineId: string): string {
  return '/api/v1/machines/' + enc(machineId) + '/clipboard';
}

export function machineClipboardSettingsPath(machineId: string): string {
  return '/api/v1/machines/' + enc(machineId) + '/clipboard/settings';
}

export function parseMachineClipboardState(raw: Object | undefined | null): MachineClipboardState {
  const rec = asRecord(raw);
  const supported = bool(rec, 'supported', false);
  const enabled = bool(rec, 'enabled', false);
  return {
    supported,
    enabled,
    reason: str(rec, 'reason'),
    reason_code: str(rec, 'reason_code'),
    usable: supported && enabled
  };
}

export function parseMachineClipboardContent(raw: Record<string, Object>): MachineClipboardContent {
  const rawKind = str(raw, 'kind', 'empty');
  const kind: 'text' | 'image' | 'empty' | 'concealed' =
    rawKind === 'text' ? 'text'
      : rawKind === 'image' ? 'image'
        : rawKind === 'concealed' ? 'concealed'
          : 'empty';
  const img = asRecord(raw['image']);
  return {
    kind,
    text: kind === 'text' ? str(raw, 'text') : '',
    image_mime: kind === 'image' ? str(img, 'mime') : '',
    image_data: kind === 'image' ? str(img, 'data') : ''
  };
}

// ---------- Machine Engine Picker & BotMux ----------

export interface MachineEngineOption {
  readonly id: string;
  readonly name: string;
  readonly available: boolean;
  readonly state: string;
  readonly version: string;
  readonly note: string;
}

export const NO_ENGINE_ID: string = '__none__';

const KNOWN_ENGINE_NAMES: Record<string, string> = {
  'herdr': 'herdr',
  'herdr-core': 'Herdr App',
  'herdr-both': 'herdr + Herdr App',
  'orca': 'Orca',
  'paseo': 'Paseo',
  'tern': 'Tern',
  'rex': 'Rex',
  'cindy': 'Cindy',
  't3code': 'T3 Code'
};

export function machineEnginePath(machineId: string): string {
  return '/api/v1/machines/' + enc(machineId) + '/engine';
}

export function machineBotmuxPath(machineId: string): string {
  return '/api/v1/machines/' + enc(machineId) + '/botmux';
}

export function machineEngineHosts(data: Record<string, Object>): string[] | null {
  if (!Array.isArray(data['engine_hosts'])) return null;
  return strings(data, 'engine_hosts');
}

export function isMachineEngineSet(data: Record<string, Object>): boolean {
  const hosts = machineEngineHosts(data);
  if (!hosts || hosts.length <= 1) return false;
  if (hosts.length === 2 && hosts.includes('herdr') && hosts.includes('herdr-core')) return false;
  return true;
}

export function currentMachineEngine(data: Record<string, Object>): string {
  const hosts = machineEngineHosts(data);
  if (hosts !== null && hosts.length === 0) return NO_ENGINE_ID;
  if (isMachineEngineSet(data)) {
    return str(data, 'engine_default') || (hosts && hosts[0]) || 'herdr';
  }
  return str(data, 'engine') || 'herdr';
}

export function parseMachineEngineOptions(data: Record<string, Object>): MachineEngineOption[] {
  const rawEngines = Array.isArray(data['engines']) ? (data['engines'] as Object[]) : [];
  const options: MachineEngineOption[] = [];
  for (const item of rawEngines) {
    const rec = asRecord(item);
    const id = str(rec, 'id') || str(rec, 'name');
    if (!id) continue;
    options.push({
      id,
      name: str(rec, 'name') || KNOWN_ENGINE_NAMES[id] || id,
      available: bool(rec, 'available', false),
      state: str(rec, 'state'),
      version: str(rec, 'version'),
      note: str(rec, 'note')
    });
  }
  if (options.length === 0) {
    for (const id of ['herdr', 'herdr-core', 'herdr-both', 'orca', 'paseo']) {
      options.push({
        id,
        name: KNOWN_ENGINE_NAMES[id] || id,
        available: false,
        state: '',
        version: '',
        note: ''
      });
    }
  }
  if (machineEngineHosts(data) !== null) {
    options.push({
      id: NO_ENGINE_ID,
      name: '',
      available: true,
      state: '',
      version: '',
      note: ''
    });
  }
  return options;
}

export function buildEngineSaveBody(selectedEngine: string, data: Record<string, Object>): Record<string, Object> {
  if (selectedEngine === NO_ENGINE_ID) {
    const body: Record<string, Object> = {};
    body['hosts'] = [];
    body['default'] = '';
    return body;
  }
  const hosts = machineEngineHosts(data);
  if (isMachineEngineSet(data) && hosts && hosts.includes(selectedEngine)) {
    const body: Record<string, Object> = {};
    body['hosts'] = hosts;
    body['default'] = selectedEngine;
    return body;
  }
  const body: Record<string, Object> = {};
  body['engine'] = selectedEngine;
  return body;
}
