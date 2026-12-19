/**
 * Pure domain logic for Fleet Terminals Directory:
 * `GET /api/v1/machines/{mid}/panes`, `POST .../panes`, `POST .../panes/close`,
 * `POST .../panes/close_finished` (dry-run `preview: true` + execute), `POST .../tabs/rename`.
 *
 * Aligns with `server/internal/hub/panes.go`, `server/internal/proto/panes.go`,
 * and `apple/Persona/Views/Chats/TerminalsView.swift`.
 * Zero ArkUI or platform dependencies so host `node --test` suites can import directly.
 */

export const TERMINAL_PANES_FEATURE = 'terminal_panes';
export const PANE_NEW_SPACE_FEATURE = 'pane_new_space';
export const TERMINALS_REFRESH_MS = 4000;

export interface PaneAbilities {
  readonly rename: boolean;
  readonly close_pane: boolean;
  readonly split: boolean;
  readonly close_tab: boolean;
  readonly git: boolean;
  readonly run_here: boolean;
}

export interface PaneSpace {
  readonly id: string;
  readonly label: string;
  readonly number: number;
  readonly cwd: string;
  readonly branch: string;
  readonly kind: string;
}

export interface PaneTab {
  readonly id: string;
  readonly workspace_id: string;
  readonly label: string;
  readonly number: number;
}

export interface PaneItem {
  readonly pane: string;
  readonly terminal: string;
  readonly tab_id: string;
  readonly workspace_id: string;
  readonly agent: string;
  readonly status: string;
  readonly title: string;
  readonly cwd: string;
  readonly session_id: string;
  readonly foreground: string;
  readonly agent_session: string;
}

export interface PaneHost {
  readonly kind: string;
  readonly stream: boolean;
  readonly control: boolean;
  readonly new_tab: boolean;
  readonly worktree: boolean;
  readonly abilities: PaneAbilities;
  readonly workspaces: PaneSpace[];
  readonly tabs: PaneTab[];
  readonly panes: PaneItem[];
}

export interface PanesResponse {
  readonly hosts: PaneHost[];
}

export interface FinishedTerminal {
  readonly pane: string;
  readonly session_id: string;
}

export interface FinishedPanesResponse {
  readonly closed: FinishedTerminal[];
  readonly kept: FinishedTerminal[];
  readonly preview: boolean;
}

export type TerminalRowKind = 'agent' | 'finished' | 'plain';

export interface TerminalDirectoryRow {
  readonly id: string;
  readonly kind: TerminalRowKind;
  readonly host: string;
  readonly abilities: PaneAbilities;
  readonly pane: PaneItem;
  readonly openSessionId: string;
  readonly tabLabel: string;
  readonly canClose: boolean;
  readonly canRenameTab: boolean;
}

export interface TabRenameTarget {
  readonly machineId: string;
  readonly host: string;
  readonly tabId: string;
  readonly currentName: string;
}

function asObj(raw: Object | undefined | null): Record<string, Object> {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {};
  return raw as Record<string, Object>;
}

function asStr(obj: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = obj[key];
  return typeof value === 'string' ? value : fallback;
}

function asBool(obj: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = obj[key];
  return typeof value === 'boolean' ? value : fallback;
}

function asInt(obj: Record<string, Object>, key: string, fallback: number = 0): number {
  const value = obj[key];
  return typeof value === 'number' && Number.isFinite(value) ? Math.trunc(value) : fallback;
}

function defaultAbilitiesForHost(kind: string): PaneAbilities {
  const modifiable = kind !== 'botmux';
  return {
    rename: modifiable,
    close_pane: modifiable,
    split: kind === 'herdr' || kind === 'tern' || kind === 'tmux',
    close_tab: modifiable,
    git: modifiable,
    run_here: kind === 'herdr' || kind === 'tern' || kind === 'tmux'
  };
}

function parseAbilities(raw: Object | undefined, kind: string): PaneAbilities {
  const obj = asObj(raw);
  if (!Object.keys(obj).length) return defaultAbilitiesForHost(kind);
  return {
    rename: asBool(obj, 'rename', false),
    close_pane: asBool(obj, 'close_pane', false),
    split: asBool(obj, 'split', false),
    close_tab: asBool(obj, 'close_tab', false),
    git: asBool(obj, 'git', false),
    run_here: asBool(obj, 'run_here', false)
  };
}

export function machinePanesPath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent(machineId) + '/panes';
}

export function machinePaneClosePath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent(machineId) + '/panes/close';
}

export function machinePaneCloseFinishedPath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent(machineId) + '/panes/close_finished';
}

export function machineTabRenamePath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent(machineId) + '/tabs/rename';
}

export function buildClosePaneBody(pane: string): Record<string, Object> {
  return { pane };
}

export function buildCloseFinishedPreviewBody(): Record<string, Object> {
  return { preview: true };
}

export function buildCloseFinishedConfirmBody(panes: readonly string[]): Record<string, Object> {
  const clean = panes.map((p: string): string => p.trim()).filter((p: string): boolean => !!p);
  if (!clean.length) return {};
  return { panes: clean.join(',') };
}

export function buildNewTerminalBody(space: PaneSpace): Record<string, Object> {
  const body: Record<string, Object> = space.id
    ? { workspace_id: space.id }
    : { cwd: '~', new_space: true };
  if (space.kind) body['kind'] = space.kind;
  return body;
}

export function parsePanesResponse(raw: Record<string, Object> | undefined | null): PanesResponse {
  const obj = asObj(raw);
  const rawHosts = Array.isArray(obj['hosts']) ? (obj['hosts'] as Object[]) : [];
  const hosts: PaneHost[] = [];
  for (const entry of rawHosts) {
    const h = asObj(entry);
    const kind = asStr(h, 'kind', 'herdr');
    const abilities = parseAbilities(h['abilities'], kind);
    const rawSpaces = Array.isArray(h['workspaces']) ? (h['workspaces'] as Object[]) : [];
    const workspaces: PaneSpace[] = [];
    for (const wsRaw of rawSpaces) {
      const ws = asObj(wsRaw);
      const id = asStr(ws, 'id');
      if (!id) continue;
      workspaces.push({
        id,
        label: asStr(ws, 'label') || id,
        number: asInt(ws, 'number', 0),
        cwd: asStr(ws, 'cwd'),
        branch: asStr(ws, 'branch'),
        kind
      });
    }
    const rawTabs = Array.isArray(h['tabs']) ? (h['tabs'] as Object[]) : [];
    const tabs: PaneTab[] = [];
    for (const tabRaw of rawTabs) {
      const t = asObj(tabRaw);
      const id = asStr(t, 'id');
      if (!id) continue;
      tabs.push({
        id,
        workspace_id: asStr(t, 'workspace_id'),
        label: asStr(t, 'label'),
        number: asInt(t, 'number', 0)
      });
    }
    const rawPanes = Array.isArray(h['panes']) ? (h['panes'] as Object[]) : [];
    const panes: PaneItem[] = [];
    for (const paneRaw of rawPanes) {
      const p = asObj(paneRaw);
      const paneId = asStr(p, 'pane');
      const terminalId = asStr(p, 'terminal') || (paneId ? 'pane:' + paneId : '');
      if (!paneId && !terminalId) continue;
      panes.push({
        pane: paneId,
        terminal: terminalId,
        tab_id: asStr(p, 'tab_id'),
        workspace_id: asStr(p, 'workspace_id'),
        agent: asStr(p, 'agent'),
        status: asStr(p, 'status'),
        title: asStr(p, 'title'),
        cwd: asStr(p, 'cwd'),
        session_id: asStr(p, 'session_id'),
        foreground: asStr(p, 'foreground'),
        agent_session: asStr(p, 'agent_session')
      });
    }
    hosts.push({
      kind,
      stream: asBool(h, 'stream', false),
      control: asBool(h, 'control', false),
      new_tab: asBool(h, 'new_tab', false),
      worktree: asBool(h, 'worktree', false),
      abilities,
      workspaces,
      tabs,
      panes
    });
  }
  return { hosts };
}

function parseFinishedList(raw: Object | undefined): FinishedTerminal[] {
  if (!Array.isArray(raw)) return [];
  const out: FinishedTerminal[] = [];
  for (const item of raw as Object[]) {
    const obj = asObj(item);
    const pane = asStr(obj, 'pane');
    if (!pane) continue;
    out.push({ pane, session_id: asStr(obj, 'session_id') });
  }
  return out;
}

export function parseCloseFinishedResponse(raw: Record<string, Object> | undefined | null): FinishedPanesResponse {
  const obj = asObj(raw);
  return {
    closed: parseFinishedList(obj['closed']),
    kept: parseFinishedList(obj['kept']),
    preview: asBool(obj, 'preview', false)
  };
}

export function terminalFolderLeaf(cwd: string): string {
  const clean = (cwd || '').trim().replace(/[\\/]+$/, '');
  if (!clean) return '';
  if (clean === '/') return '/';
  const sep = Math.max(clean.lastIndexOf('/'), clean.lastIndexOf('\\'));
  return sep >= 0 ? clean.slice(sep + 1) : clean;
}

export function listTerminalRows(response: PanesResponse): TerminalDirectoryRow[] {
  const rows: TerminalDirectoryRow[] = [];
  for (const host of response.hosts) {
    const tabById = new Map<string, PaneTab>();
    for (const t of host.tabs) {
      tabById.set(t.id, t);
    }
    for (const pane of host.panes) {
      const kind: TerminalRowKind = pane.session_id
        ? 'agent'
        : pane.agent_session
          ? 'finished'
          : 'plain';
      const openSessionId = kind === 'agent'
        ? pane.session_id
        : kind === 'finished'
          ? (pane.agent_session || pane.terminal)
          : pane.terminal;
      const tab = pane.tab_id ? tabById.get(pane.tab_id) : undefined;
      const tabLabel = tab?.label || pane.title || terminalFolderLeaf(pane.cwd) || pane.foreground || 'Terminal';
      rows.push({
        id: `${host.kind}:${pane.pane || pane.terminal}`,
        kind,
        host: host.kind,
        abilities: host.abilities,
        pane,
        openSessionId,
        tabLabel,
        canClose: kind !== 'agent' && host.abilities.close_pane && !!pane.pane,
        canRenameTab: kind === 'plain' && host.abilities.rename && !!pane.tab_id
      });
    }
  }
  return rows;
}

export function listTerminalSpaces(response: PanesResponse, allowNewSpace: boolean = true): PaneSpace[] {
  const spaces: PaneSpace[] = [];
  for (const host of response.hosts) {
    if (!host.new_tab) continue;
    for (const ws of host.workspaces) {
      spaces.push(ws);
    }
  }
  if (spaces.length > 0) return spaces;
  if (allowNewSpace) {
    for (const host of response.hosts) {
      if (host.new_tab) {
        return [{ id: '', label: '~', number: 1, cwd: '~', branch: '', kind: host.kind }];
      }
    }
  }
  return [];
}

export function hasFinishedTerminals(response: PanesResponse): boolean {
  return response.hosts.some((host: PaneHost): boolean =>
    host.panes.some((pane: PaneItem): boolean => !!pane.agent_session && !pane.session_id)
  );
}

export const TAB_LABEL_MAX_RUNES = 80;

export function cleanTabName(raw: string): string {
  return raw.replace(/\s+/g, ' ').trim();
}

export function tabLabelRuneCount(text: string): number {
  return Array.from(text).length;
}

export function canSaveTabName(nextRaw: string, current: string): boolean {
  const next = cleanTabName(nextRaw);
  const count = tabLabelRuneCount(next);
  return count > 0 && count <= TAB_LABEL_MAX_RUNES && next !== cleanTabName(current);
}

export function buildTabRenameBody(target: TabRenameTarget, nextName: string): Record<string, Object> {
  const body: Record<string, Object> = {
    tab_id: target.tabId,
    label: cleanTabName(nextName)
  };
  if (target.host) body['kind'] = target.host;
  return body;
}
