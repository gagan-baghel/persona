/**
 * Pure domain logic for `home-terminal-space` (`pane_home_space`, #25055 / #25161 / #24764)
 * plus background command stall timing helpers (`#25012`).
 *
 * Zero ArkUI / @kit dependencies so every resolution, availability, ordering, and
 * shell-management transition can be verified directly under host Node tests.
 */

export const PANE_HOME_SPACE_FEATURE = 'pane_home_space';
export const TERMINAL_PANES_FEATURE = 'terminal_panes';

export interface HomeTerminalMachine {
  readonly id: string;
  readonly name: string;
  readonly online: boolean;
  readonly kind: string;
  readonly os: string;
  readonly group: string;
  readonly manager: string;
  readonly engine?: string;
}

export type HomeTerminalAvailabilityKind =
  | 'available'
  | 'noEngine'
  | 'otherEngine'
  | 'offline'
  | 'nodeOutdated'
  | 'unsupported';

export interface HomeTerminalAvailability {
  readonly kind: HomeTerminalAvailabilityKind;
  readonly reasonKey: string;
  readonly detail: string;
}

export interface HomeTerminalShell {
  readonly id: string;
  readonly tabId: string;
  readonly paneId: string;
  readonly title: string;
  readonly foreground: string;
  readonly command: string;
  readonly status: string;
  readonly tabNumber: number;
  readonly paneNumber: number;
  readonly workingDir: string;
  readonly home: boolean;
  readonly kind: string;
  readonly agent: string;
  readonly agentSession: string;
}

export interface HomeTerminalSavedCommand {
  readonly id: string;
  readonly title: string;
  readonly command: string;
  readonly shell: string;
  readonly machineId: string;
  readonly cwd: string;
}

export interface HomeTerminalSpace {
  readonly available: boolean;
  readonly reasonKey: string;
  readonly workspaceId: string;
  readonly hostKind: string;
  readonly shells: readonly HomeTerminalShell[];
  readonly canNewTab: boolean;
  readonly canCloseTab: boolean;
  readonly canClosePane: boolean;
  readonly canRenameTab: boolean;
  readonly savedCommands: readonly HomeTerminalSavedCommand[];
}

export interface HomeTerminalResolution {
  readonly computer: HomeTerminalMachine | undefined;
  readonly computers: readonly HomeTerminalMachine[];
  readonly availability: HomeTerminalAvailability;
  readonly space: HomeTerminalSpace;
}

export interface HomeTerminalResolveOptions {
  readonly features?: readonly string[];
  readonly isDemo?: boolean;
  readonly nodeOutdated?: boolean;
  readonly engineOnline?: boolean;
  readonly engineName?: string;
  readonly savedCommands?: readonly HomeTerminalSavedCommand[];
}

export interface HomeShellOpenPayload {
  readonly home: true;
  readonly reuse: boolean;
  readonly cwd?: string;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function asArray(value: Object | undefined | null): Object[] {
  return Array.isArray(value) ? value : [];
}

function readText(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = rec[key];
  if (typeof value === 'string') return value.trim();
  if (typeof value === 'number' && Number.isFinite(value)) return String(value);
  return fallback;
}

function readBool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = rec[key];
  if (typeof value === 'boolean') return value;
  return fallback;
}

function readNumber(rec: Record<string, Object>, key: string, fallback: number = 0): number {
  const value = rec[key];
  if (typeof value === 'number' && Number.isFinite(value)) return value;
  if (typeof value === 'string' && value.trim()) {
    const parsed = Number(value.trim());
    if (Number.isFinite(parsed)) return parsed;
  }
  return fallback;
}

export function supportsHomeTerminal(features: readonly string[], isDemo: boolean = false): boolean {
  return !!isDemo || features.includes(PANE_HOME_SPACE_FEATURE);
}

export function supportsTerminalsDirectory(features: readonly string[], isDemo: boolean = false): boolean {
  return !!isDemo || features.includes(PANE_HOME_SPACE_FEATURE) || features.includes(TERMINAL_PANES_FEATURE);
}

export function isPlainHomeShellRecord(raw: Record<string, Object>): boolean {
  const agent = readText(raw, 'agent');
  const sessionId = readText(raw, 'session_id');
  const agentSession = readText(raw, 'agent_session');
  return !agent && !sessionId && !agentSession;
}

export function parseHomeTerminalShell(raw: Object, tabRec?: Record<string, Object>): HomeTerminalShell {
  const rec = asRecord(raw);
  const tab = tabRec || {};
  const paneId = readText(rec, 'pane_id') || readText(rec, 'id');
  const tabId = readText(rec, 'tab_id') || readText(tab, 'id') || paneId;
  const tabNumber = readNumber(rec, 'tab_number', readNumber(tab, 'tab_number', 0));
  const paneNumber = readNumber(rec, 'pane_number', 0);
  const status = readText(rec, 'status', readText(rec, 'state'));
  const foreground = readText(rec, 'foreground');
  const title = readText(rec, 'title') || readText(tab, 'title') || readText(rec, 'command') || 'Terminal';
  return {
    id: readText(rec, 'id') || paneId || tabId,
    tabId,
    paneId,
    title,
    foreground,
    command: readText(rec, 'command'),
    status,
    tabNumber,
    paneNumber,
    workingDir: readText(rec, 'working_dir') || readText(rec, 'cwd') || '~',
    home: readBool(rec, 'home', true),
    kind: readText(rec, 'kind', 'shell'),
    agent: readText(rec, 'agent'),
    agentSession: readText(rec, 'agent_session') || readText(rec, 'session_id')
  };
}

export function sortHomeShells(shells: readonly HomeTerminalShell[]): HomeTerminalShell[] {
  return shells.slice().sort((a: HomeTerminalShell, b: HomeTerminalShell): number => {
    if (a.tabNumber !== b.tabNumber) return a.tabNumber - b.tabNumber;
    if (a.tabId !== b.tabId) return a.tabId.localeCompare(b.tabId);
    if (a.paneNumber !== b.paneNumber) return a.paneNumber - b.paneNumber;
    return a.id.localeCompare(b.id);
  });
}

const PLAIN_SHELL_PROGRAMS: readonly string[] = ['zsh', 'bash', 'fish', 'sh', 'pwsh', 'cmd'];

export function homeShellProgramName(foreground: string | undefined): string {
  const firstWord = (foreground || '').trim().split(/\s+/)[0] || '';
  const tail = firstWord.split('/').pop() || '';
  return tail.replace(/^-/, '').toLowerCase();
}

export function isPlainShellRunning(shell: HomeTerminalShell): boolean {
  if (shell.agent || shell.agentSession) return true;
  const fg = homeShellProgramName(shell.foreground);
  if (!fg) return true;
  return !PLAIN_SHELL_PROGRAMS.includes(fg);
}

export function homeTerminalAvailability(
  machine: HomeTerminalMachine | undefined,
  opts: HomeTerminalResolveOptions = {},
  panesPayload?: Object
): HomeTerminalAvailability {
  if (!machine || !machine.id) {
    return { kind: 'offline', reasonKey: 'home_terminal_no_computer', detail: '' };
  }
  if (!machine.online) {
    return { kind: 'offline', reasonKey: 'home_terminal_offline', detail: machine.name || machine.id };
  }
  if (opts.nodeOutdated) {
    return { kind: 'nodeOutdated', reasonKey: 'home_terminal_node_outdated', detail: machine.name || machine.id };
  }
  if (opts.engineOnline === false) {
    return { kind: 'noEngine', reasonKey: 'home_terminal_no_engine', detail: opts.engineName || '' };
  }
  const supported = supportsHomeTerminal(opts.features || [], !!opts.isDemo);
  if (!supported) {
    return { kind: 'unsupported', reasonKey: 'home_terminal_unsupported', detail: machine.name || machine.id };
  }
  if (panesPayload !== undefined) {
    const hosts = asArray(asRecord(panesPayload)['hosts']);
    if (hosts.length > 0) {
      const hasHome = hosts.some((h: Object) => asRecord(asRecord(h)['abilities'])['home_space'] === true);
      if (hasHome) {
        return { kind: 'available', reasonKey: '', detail: '' };
      }
      const tabHosts = hosts.filter((h: Object) => asRecord(h)['new_tab'] === true);
      if (tabHosts.some((h: Object) => {
        const k = readText(asRecord(h), 'kind').toLowerCase();
        return k === '' || k === 'herdr';
      })) {
        return { kind: 'nodeOutdated', reasonKey: 'home_terminal_node_outdated', detail: machine.name || machine.id };
      }
      if (tabHosts.length > 0) {
        return { kind: 'otherEngine', reasonKey: 'home_terminal_other_engine', detail: readText(asRecord(tabHosts[0]), 'kind') };
      }
      return { kind: 'noEngine', reasonKey: 'home_terminal_no_engine', detail: machine.name || machine.id };
    }
  }
  return { kind: 'available', reasonKey: '', detail: '' };
}

export const DEFAULT_HOME_SAVED_COMMANDS: readonly HomeTerminalSavedCommand[] = [
  { id: 'builtin-ls', title: 'ls -la', command: 'ls -la', shell: '', machineId: '', cwd: '~' },
  { id: 'builtin-home', title: 'cd ~', command: 'cd ~', shell: '', machineId: '', cwd: '~' },
  { id: 'builtin-status', title: 'git status', command: 'git status', shell: '', machineId: '', cwd: '~' },
  { id: 'builtin-pull', title: 'git pull', command: 'git pull', shell: '', machineId: '', cwd: '~' },
  { id: 'builtin-df', title: 'df -h', command: 'df -h', shell: '', machineId: '', cwd: '~' }
];

export function homeShellPostPath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent(machineId.trim()) + '/panes';
}

export function homeTabClosePath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent(machineId.trim()) + '/tabs/close';
}

export function buildHomeTabCloseBody(tabId: string, hostKind: string = ''): Record<string, Object> {
  const body: Record<string, Object> = { tab_id: tabId };
  const cleanKind = (hostKind || '').trim();
  if (cleanKind) body['kind'] = cleanKind;
  return body;
}

export function sessionKeysInputPath(machineId: string, sessionId: string): string {
  return '/api/v1/sessions/' + encodeURIComponent(machineId.trim()) + '/' + encodeURIComponent(sessionId.trim()) + '/keys';
}

export function buildSavedCommandKeysBody(command: string): Record<string, Object> {
  const clean = (command || '').replace(/[\r\n]+$/g, '');
  return { keys: [], text: clean };
}

export function homePaneNumber(rawPaneId: string): number {
  const match = /(\d+)$/.exec((rawPaneId || '').trim());
  if (!match) return Number.MAX_SAFE_INTEGER;
  const n = Number(match[1]);
  return Number.isFinite(n) ? n : Number.MAX_SAFE_INTEGER;
}

export function parseHomeTerminalSpace(
  panesPayload: Object | undefined,
  savedCommands: readonly HomeTerminalSavedCommand[] = DEFAULT_HOME_SAVED_COMMANDS
): HomeTerminalSpace {
  const root = asRecord(panesPayload);
  const hosts = asArray(root['hosts']);

  if (hosts.length > 0) {
    let chosenHostRec: Record<string, Object> | undefined = undefined;
    for (const rawHost of hosts) {
      const hostRec = asRecord(rawHost);
      const abilities = asRecord(hostRec['abilities']);
      if (abilities['home_space'] === true) {
        chosenHostRec = hostRec;
        break;
      }
    }
    if (!chosenHostRec) {
      return {
        available: false,
        reasonKey: 'home_terminal_unsupported',
        workspaceId: '',
        hostKind: '',
        shells: [],
        canNewTab: false,
        canCloseTab: false,
        canClosePane: false,
        canRenameTab: false,
        savedCommands: savedCommands.slice()
      };
    }

    const abilities = asRecord(chosenHostRec['abilities']);
    const hostKind = readText(chosenHostRec, 'kind', 'herdr') || 'herdr';
    const workspaces = asArray(chosenHostRec['workspaces']);
    const homeWs = workspaces.find((ws: Object) => readText(asRecord(ws), 'role') === 'home');
    const homeWsId = homeWs ? readText(asRecord(homeWs), 'id') : '';
    const canRenameTab = abilities['rename'] === true;
    const canCloseTab = abilities['close_tab'] === true;
    const canClosePane = abilities['close_pane'] === true;
    const hostShells: HomeTerminalShell[] = [];

    if (homeWsId) {
      const tabMap = new Map<string, Record<string, Object>>();
      for (const rawTab of asArray(chosenHostRec['tabs'])) {
        const tabRec = asRecord(rawTab);
        const tabWs = readText(tabRec, 'workspace_id');
        if (tabWs && tabWs !== homeWsId) continue;
        const tid = readText(tabRec, 'id');
        if (tid && !tabMap.has(tid)) tabMap.set(tid, tabRec);
      }

      for (const rawPane of asArray(chosenHostRec['panes'])) {
        const paneRec = asRecord(rawPane);
        const pWs = readText(paneRec, 'workspace_id');
        if (pWs !== homeWsId) continue;
        if (!isPlainHomeShellRecord(paneRec)) continue;
        const tabId = readText(paneRec, 'tab_id');
        const tabRec = tabId ? tabMap.get(tabId) : undefined;
        const parsed = parseHomeTerminalShell(paneRec, tabRec);
        const paneNum = parsed.paneNumber || homePaneNumber(parsed.paneId || readText(paneRec, 'pane'));
        const tabNum = parsed.tabNumber || (tabRec ? readNumber(tabRec, 'number', 0) : 0);
        const title = readText(tabRec || {}, 'label') || parsed.title;
        hostShells.push({
          id: readText(paneRec, 'terminal') || parsed.id,
          tabId: parsed.tabId,
          paneId: readText(paneRec, 'pane') || parsed.paneId,
          title,
          foreground: parsed.foreground,
          command: parsed.command || parsed.foreground,
          status: parsed.status || (readBool(paneRec, 'exited', false) ? 'exited' : 'running'),
          tabNumber: tabNum,
          paneNumber: paneNum,
          workingDir: parsed.workingDir,
          home: true,
          kind: hostKind,
          agent: '',
          agentSession: ''
        });
      }
    }

    return {
      available: true,
      reasonKey: '',
      workspaceId: homeWsId,
      hostKind,
      shells: sortHomeShells(hostShells),
      canNewTab: readBool(chosenHostRec, 'new_tab', true),
      canCloseTab,
      canClosePane,
      canRenameTab,
      savedCommands: savedCommands.slice()
    };
  }

  const abilities = asRecord(root['abilities']);
  const homeSpaceAbility = abilities['home_space'] === true;
  const canRenameTab = abilities['rename'] === true;
  const canCloseTab = abilities['close_tab'] === true;
  const canClosePane = abilities['close_pane'] === true;
  const spaces = asArray(root['spaces']);

  const collected: HomeTerminalShell[] = [];
  let foundHomeSpace = false;

  for (const rawSpace of spaces) {
    const spaceRec = asRecord(rawSpace);
    const role = readText(spaceRec, 'role');
    if (role !== 'home') continue;
    foundHomeSpace = true;
    const tabs = asArray(spaceRec['tabs']);
    for (const rawTab of tabs) {
      const tabRec = asRecord(rawTab);
      const panes = asArray(tabRec['panes']);
      if (panes.length > 0) {
        for (const rawPane of panes) {
          const paneRec = asRecord(rawPane);
          if (isPlainHomeShellRecord(paneRec)) {
            collected.push(parseHomeTerminalShell(paneRec, tabRec));
          }
        }
      } else if (isPlainHomeShellRecord(tabRec)) {
        collected.push(parseHomeTerminalShell(tabRec, tabRec));
      }
    }
  }

  if (!foundHomeSpace) {
    const directPanes = asArray(root['panes']);
    for (const rawPane of directPanes) {
      const paneRec = asRecord(rawPane);
      if (readBool(paneRec, 'home', false) && isPlainHomeShellRecord(paneRec)) {
        collected.push(parseHomeTerminalShell(paneRec));
      }
    }
  }

  return {
    available: homeSpaceAbility,
    reasonKey: homeSpaceAbility ? '' : 'home_terminal_unsupported',
    workspaceId: '',
    hostKind: 'herdr',
    shells: sortHomeShells(collected),
    canNewTab: homeSpaceAbility,
    canCloseTab,
    canClosePane,
    canRenameTab,
    savedCommands: savedCommands.slice()
  };
}

export function pickHomeTerminalComputer(
  computers: readonly HomeTerminalMachine[],
  preferredId: string = ''
): HomeTerminalMachine | undefined {
  if (preferredId) {
    const onlinePreferred = computers.find((m: HomeTerminalMachine) => m.id === preferredId && m.online);
    if (onlinePreferred) return onlinePreferred;
    const preferred = computers.find((m: HomeTerminalMachine) => m.id === preferredId);
    if (preferred) return preferred;
  }
  return computers.find((m: HomeTerminalMachine) => m.online) || computers[0];
}

export function resolveHomeTerminal(
  computers: readonly HomeTerminalMachine[],
  preferredId: string,
  panesPayload: Object | undefined,
  opts: HomeTerminalResolveOptions = {}
): HomeTerminalResolution {
  const computer = pickHomeTerminalComputer(computers, preferredId);
  const availability = homeTerminalAvailability(computer, opts, panesPayload);
  const space = parseHomeTerminalSpace(panesPayload, opts.savedCommands || []);
  return {
    computer,
    computers: computers.slice(),
    availability,
    space: availability.kind === 'available' && !space.available
      ? {
          available: false,
          reasonKey: space.reasonKey,
          workspaceId: space.workspaceId,
          hostKind: space.hostKind,
          shells: space.shells,
          canNewTab: false,
          canCloseTab: space.canCloseTab,
          canClosePane: space.canClosePane,
          canRenameTab: space.canRenameTab,
          savedCommands: space.savedCommands
        }
      : space
  };
}

export function buildHomeShellOpenRequest(
  reuse: boolean,
  cwd: string = ''
): HomeShellOpenPayload {
  const cleanCwd = (cwd || '').trim();
  if (cleanCwd) {
    return {
      home: true,
      reuse: !!reuse,
      cwd: cleanCwd
    };
  }
  return {
    home: true,
    reuse: !!reuse
  };
}

export function closedShellIDs(
  shells: readonly HomeTerminalShell[],
  closingId: string,
  closeTab: boolean = true
): string[] {
  const removed = shells.find((item: HomeTerminalShell) =>
    item.id === closingId || item.paneId === closingId || item.tabId === closingId
  );
  if (!removed) return [closingId];
  if (closeTab && removed.tabId) {
    const ids: string[] = [];
    for (const s of shells) {
      if (s.tabId === removed.tabId && !ids.includes(s.id)) {
        ids.push(s.id);
      }
    }
    if (ids.length > 0) return ids;
  }
  return [removed.id];
}

export function nextShellAfterClosing(
  shells: readonly HomeTerminalShell[],
  closingId: string,
  closeTab: boolean = true
): HomeTerminalShell | undefined {
  const idx = shells.findIndex((item: HomeTerminalShell) =>
    item.id === closingId || item.paneId === closingId || item.tabId === closingId
  );
  if (idx < 0) return shells[shells.length - 1];
  const closedSet = new Set<string>(closedShellIDs(shells, closingId, closeTab));
  for (let i = idx; i < shells.length; i++) {
    if (!closedSet.has(shells[i].id)) return shells[i];
  }
  for (let i = idx - 1; i >= 0; i--) {
    if (!closedSet.has(shells[i].id)) return shells[i];
  }
  return undefined;
}

export function mapHomeTerminalHttpFailure(error: Object | undefined | null): string {
  const rec = asRecord(error);
  const status = readNumber(rec, 'status', 0);
  const code = readText(rec, 'code', readText(rec, 'message')).toLowerCase();
  if (code === 'node_outdated' || (status === 409 && code.includes('outdated'))) {
    return 'home_terminal_node_outdated';
  }
  if (code === 'offline' || code === 'machine_offline' || status === 503) {
    return 'home_terminal_offline';
  }
  if (code === 'no_engine' || code === 'engine_unavailable') {
    return 'home_terminal_no_engine';
  }
  if (code === 'unsupported' || status === 403 || status === 404 || status === 501) {
    return 'home_terminal_unsupported';
  }
  return 'home_terminal_open_failed';
}

export function parseSavedCommands(raw: Object | undefined | null): HomeTerminalSavedCommand[] {
  const list = Array.isArray(raw) ? raw : asArray(asRecord(raw)['commands']);
  const out: HomeTerminalSavedCommand[] = [];
  for (const item of list) {
    const rec = asRecord(item);
    const id = readText(rec, 'id');
    const command = readText(rec, 'command');
    if (!id || !command) continue;
    out.push({
      id,
      title: readText(rec, 'title') || command,
      command,
      shell: readText(rec, 'shell'),
      machineId: readText(rec, 'machine_id'),
      cwd: readText(rec, 'cwd') || '~'
    });
  }
  return out;
}

// ============================================================================
// Background Command Stall Timing Helpers (#25012 `4a92acf2df`)
// ============================================================================

export function parseMeaningfulTimestampMs(raw: string | undefined | null): number {
  const trimmed = (raw || '').trim();
  if (!trimmed || trimmed.startsWith('0001-01-01')) return 0;
  const parsed = Date.parse(trimmed);
  if (!Number.isFinite(parsed) || parsed <= 0) return 0;
  return parsed;
}

export function resolveBackgroundCommandStallSinceMs(sessionData: Record<string, Object>): number {
  const waiting = sessionData['background_waiting'] === true;
  if (waiting) return 0;
  return parseMeaningfulTimestampMs(readText(sessionData, 'background_stalled_since'));
}

export function isBackgroundTaskStalled(kind: string, stalledSinceMs: number): boolean {
  if (stalledSinceMs <= 0) return false;
  const normalized = (kind || '').trim().toLowerCase();
  return normalized === 'shell' || normalized === 'monitor';
}

export function formatBackgroundCommandElapsed(startMs: number, nowMs: number = Date.now()): string {
  const seconds = Math.max(0, Math.floor((nowMs - startMs) / 1000));
  if (seconds < 60) return `${seconds} s`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m ${seconds % 60}s`;
  const hours = Math.floor(seconds / 3600);
  const mins = Math.floor((seconds % 3600) / 60);
  return `${hours}h ${mins}m`;
}

export interface BackgroundStallQuietText {
  readonly key: 'bg_stall_quiet_min' | 'bg_stall_quiet_hr' | 'bg_stall_quiet_days';
  readonly value: number;
}

export function resolveBackgroundStallQuiet(stalledSinceMs: number, nowMs: number = Date.now()): BackgroundStallQuietText {
  const rawMinutes = Math.floor((nowMs - stalledSinceMs) / 60_000);
  const minutes = Math.max(1, Number.isFinite(rawMinutes) ? rawMinutes : 1);
  if (minutes < 60) return { key: 'bg_stall_quiet_min', value: minutes };
  if (minutes < 2880) return { key: 'bg_stall_quiet_hr', value: Math.floor(minutes / 60) };
  return { key: 'bg_stall_quiet_days', value: Math.floor(minutes / 1440) };
}

export interface BackgroundStallPresentation {
  readonly stalled: boolean;
  readonly quiet: BackgroundStallQuietText | undefined;
  readonly activeElapsed: string;
}

export function extractBackgroundTaskRows(sessionData: Record<string, Object>): Record<string, Object>[] {
  const raw = sessionData['background'];
  const list = Array.isArray(raw) && raw.length > 0 ? raw : asArray(sessionData['background_tasks']);
  const out: Record<string, Object>[] = [];
  for (const item of list) {
    if (item && typeof item === 'object' && !Array.isArray(item)) {
      out.push(item as Record<string, Object>);
    }
  }
  return out;
}

export function resolveBackgroundStallPresentation(
  sessionData: Record<string, Object>,
  nowMs: number = Date.now()
): BackgroundStallPresentation {
  const stallMs = resolveBackgroundCommandStallSinceMs(sessionData);
  const bgWorking = sessionData['background_working'] === true;
  const tasks = extractBackgroundTaskRows(sessionData);
  const hasStalledTask = stallMs > 0 && tasks.some((t: Record<string, Object>) =>
    isBackgroundTaskStalled(readText(t, 'kind'), stallMs)
  );
  if (stallMs > 0 && (bgWorking || hasStalledTask)) {
    return {
      stalled: true,
      quiet: resolveBackgroundStallQuiet(stallMs, nowMs),
      activeElapsed: ''
    };
  }
  const activeTask = tasks.find((t: Record<string, Object>) => {
    const startedMs = parseMeaningfulTimestampMs(readText(t, 'started_at'));
    return startedMs > 0 && !isBackgroundTaskStalled(readText(t, 'kind'), stallMs);
  });
  if (activeTask) {
    const startedMs = parseMeaningfulTimestampMs(readText(activeTask, 'started_at'));
    return {
      stalled: false,
      quiet: undefined,
      activeElapsed: formatBackgroundCommandElapsed(startedMs, nowMs)
    };
  }
  return { stalled: false, quiet: undefined, activeElapsed: '' };
}
