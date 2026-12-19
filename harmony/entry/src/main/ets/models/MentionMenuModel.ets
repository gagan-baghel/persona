import {
  buildDirectionMentionContext,
  buildMentionRows,
  buildSessionMentionContext,
  buildWorkspaceMentionContext,
  detectMentionToken,
  extractUsedFilePaths,
  replaceMentionToken,
  resolveMentionBrowseTarget,
  resolveMentionEmptyState,
} from '../core/MentionMenu';
import { isDispatchRole, modelRoleSummary } from '../core/CollaborationRoles.ts';
import type { CollaborationRole } from '../core/CollaborationRoles.ts';
import type {
  MentionBuildLabels,
  MentionDirectionItem,
  MentionGroupKind,
  MentionContextLabels,
  MentionEmptyState,
  MentionFsEntry,
  MentionRowItem,
  MentionRoleItem,
  MentionSessionItem,
  MentionToken,
  MentionWorkspaceItem,
} from '../core/MentionMenu';
import type { AssistantLeaderInfo } from '../core/MultiComputerLaunch';
import { tr } from '../design/Strings';
import type { ClientModel } from './ClientModel';
import { segment } from './HubRepository';
import { ResourceRow, Wire } from './Wire';

const FS_DEBOUNCE_MS: number = 120;
const MAX_DIR_CACHE_ENTRIES: number = 32;

export interface MentionPickOutcome {
  readonly action: 'none' | 'insert' | 'browse' | 'context';
  readonly nextDraft?: string;
  readonly nextCaret?: number;
  readonly addedContext?: boolean;
}

function defaultLabels(): MentionBuildLabels {
  return {
    usedInSession: tr('mention_used_in_session'),
    sessionFolder: tr('mention_session_folder'),
    folder: tr('mention_folder'),
    asContextPill: tr('mention_as_context_pill'),
    untitled: tr('agent_untitled'),
  };
}

function defaultContextLabels(): MentionContextLabels {
  return {
    workspaceTitle: tr('mention_workspace_title'),
    workspaceMachine: tr('mention_workspace_machine'),
    quoteCwd: tr('mention_quote_cwd'),
    workspaceBranch: tr('mention_workspace_branch'),
    quoteSession: tr('mention_quote_session'),
    quoteDirection: tr('mention_quote_direction'),
    quoteLast: tr('mention_quote_last'),
    untitled: tr('agent_untitled'),
  };
}

function parseFsEntries(reply: Record<string, Object>): MentionFsEntry[] {
  const entries = Wire.rows(reply, 'entries');
  const out: MentionFsEntry[] = [];
  for (const row of entries) {
    const name = Wire.text(row, 'name');
    if (!name) continue;
    out.push({ name, dir: Wire.bool(row, 'dir') });
  }
  return out;
}

function parseWorkspaces(reply: Record<string, Object>): MentionWorkspaceItem[] {
  const rows = Wire.rows(reply, 'workspaces');
  const out: MentionWorkspaceItem[] = [];
  for (const row of rows) {
    const cwd = Wire.text(row, 'cwd');
    const machineId = Wire.text(row, 'machine_id');
    if (!cwd || !machineId) continue;
    out.push({
      id: Wire.text(row, 'id'),
      title: Wire.text(row, 'title'),
      machineId,
      cwd,
      branch: Wire.text(row, 'branch'),
      available: Wire.has(row, 'available') ? Wire.bool(row, 'available') : true,
    });
  }
  return out;
}

function toMentionSession(row: ResourceRow): MentionSessionItem | null {
  const data = row.data();
  const machineId = row.machine || Wire.text(data, 'machine_id');
  const sessionId = row.session || row.id || Wire.text(data, 'session_id');
  if (!machineId || !sessionId) return null;
  return {
    machineId,
    sessionId,
    title: row.title || Wire.text(data, 'title'),
    cwd: row.path || Wire.text(data, 'cwd'),
    agent: Wire.text(data, 'agent', Wire.text(data, 'launcher')),
    agentLabel: Wire.text(data, 'agent_label'),
    sourceKind: Wire.text(data, 'source_kind'),
    lastText: Wire.text(data, 'last_text'),
    updatedAt: Wire.text(data, 'updated_at'),
    assistant: row.kind === 'conversation' || Wire.bool(data, 'assistant'),
  };
}

@ObservedV2
export class MentionMenuModel {
  @Trace open: boolean = false;
  @Trace loading: boolean = false;
  @Trace rows: MentionRowItem[] = [];
  @Trace emptyState: MentionEmptyState = '';
  @Trace query: string = '';
  @Trace activeToken: MentionToken | null = null;
  @Trace isAssistant: boolean = false;
  @Trace hasBrowseTarget: boolean = false;

  private model: ClientModel | undefined = undefined;
  private epoch: number = 0;
  private ownerScope: string = '';
  private ownerGeneration: number = -1;
  private ownerTarget: string = '';
  private ownerMachine: string = '';
  private ownerCwd: string = '';
  private activeDirKey: string = '';
  private usedPathsSnapshot: string[] = [];
  private requestedRoles: boolean = false;
  private directionInfo?: AssistantLeaderInfo[];
  private readingDirections: boolean = false;
  private groups?: readonly MentionGroupKind[];

  private dirCache: Map<string, MentionFsEntry[] | null> = new Map();
  private workspacesCache: Map<string, MentionWorkspaceItem[]> = new Map();
  private workspacesLoadingKeys: Set<string> = new Set();
  private fsDebounceTimer: number = -1;
  private fsRequestEpoch: number = 0;
  private debounceMs: number = FS_DEBOUNCE_MS;
  private labelsProvider: () => MentionBuildLabels = defaultLabels;

  setDebounceMsForTests(ms: number): void {
    this.debounceMs = Math.max(0, ms);
  }

  setLabelsForTests(provider: () => MentionBuildLabels): void {
    this.labelsProvider = provider;
  }

  dirCacheSize(): number {
    return this.dirCache.size;
  }

  syncOwner(model: ClientModel, active: boolean): void {
    if (!active || !model.connected || !model.isChat()) {
      this.close();
      return;
    }
    const scope = model.scope();
    const gen = model.connectionGeneration();
    const target = model.target();
    if (
      this.model !== model ||
      this.ownerScope !== scope ||
      this.ownerGeneration !== gen ||
      this.ownerTarget !== target
    ) {
      this.close();
      this.dirCache.clear();
    }
  }

  onDraftChange(model: ClientModel, text: string, caret: number, groups?: readonly MentionGroupKind[]): void {
    if (!model.connected || !model.isChat()) {
      this.close();
      return;
    }
    const token = detectMentionToken(text, caret);
    if (!token) {
      this.close();
      return;
    }

    const scope = model.scope();
    const gen = model.connectionGeneration();
    const target = model.target();
    const sameSession =
      this.open &&
      this.model === model &&
      this.ownerScope === scope &&
      this.ownerGeneration === gen &&
      this.ownerTarget === target;

    if (!sameSession) {
      this.directionInfo = undefined;
      this.readingDirections = false;
      this.clearFsTimer();
      this.epoch++;
      this.fsRequestEpoch++;
      this.model = model;
      this.ownerScope = scope;
      this.ownerGeneration = gen;
      this.ownerTarget = target;
      this.ownerMachine = model.selected.machine;
      const selectedData = model.selected.data();
      this.ownerCwd = Wire.text(selectedData, 'cwd', model.selected.path);
      this.isAssistant = model.selected.kind === 'conversation' || Wire.bool(selectedData, 'assistant');
      this.usedPathsSnapshot = extractUsedFilePaths(model.transcriptItems() as readonly Object[]);
      this.open = true;
      if (this.isAssistant) {
        void this.ensureWorkspaces(model, scope, gen);
      }
    }

    if (groups || !sameSession || this.activeToken?.start !== token.start) this.groups = groups;
    this.activeToken = token;
    this.query = token.query;

    const browse = resolveMentionBrowseTarget(token.query, this.ownerCwd || undefined);
    this.hasBrowseTarget = browse !== null;
    const dir = browse ? browse.dir : this.ownerCwd;
    const cacheKey = this.ownerMachine && dir ? this.fsCacheKey(scope, gen, this.ownerMachine, dir, this.ownerCwd) : '';
    this.activeDirKey = cacheKey;

    if (cacheKey) {
      if (this.dirCache.has(cacheKey)) {
        this.clearFsTimer();
        this.fsRequestEpoch++;
        this.loading = false;
      } else {
        this.scheduleFsRead(model, this.ownerMachine, dir, this.ownerCwd, cacheKey, scope, gen, target);
      }
    } else {
      this.clearFsTimer();
      this.loading = false;
    }

    this.syncRoleCandidates();
  }

  private offersDirections(model: ClientModel): boolean {
    if (!this.isAssistant || this.hasBrowseTarget || (this.groups && !this.groups.includes('directions')) ||
      !model.sidebarConfig || !model.connected || model.viewerRole !== 'full' || !model.isChat()) return false;
    const selected = model.selected, data = selected.readData();
    const manager = model.profile.manager || model.rosterDefaultId;
    return (selected.kind === 'conversation' || Wire.bool(data, 'assistant')) && !Wire.text(data, 'space') &&
      (!selected.group || selected.group === model.profile.id) && (!selected.manager || selected.manager === manager) &&
      model.repo().isDefaultManager() && Wire.strings(Wire.parse(model.sidebarConfig), 'leaders').length > 0;
  }

  private async readDirections(model: ClientModel): Promise<void> {
    const epoch = this.epoch;
    this.readingDirections = true;
    let leaders: AssistantLeaderInfo[] = [];
    try {
      leaders = await model.fetchAssistantLeaders();
    } catch (_) {
      // The sidebar still knows the local conversations when names are unavailable.
    }
    if (epoch !== this.epoch || !this.open || model !== this.model) return;
    this.readingDirections = false;
    if (!model.owns(this.ownerGeneration, this.ownerScope) || model.target() !== this.ownerTarget) {
      this.close();
      return;
    }
    this.directionInfo = leaders;
    this.recompute();
  }

  private candidateDirections(model: ClientModel): MentionDirectionItem[] {
    if (!this.offersDirections(model)) return [];
    const config = Wire.parse(model.sidebarConfig);
    const manager = model.profile.manager || model.rosterDefaultId;
    const contacts = new Map<string, AssistantLeaderInfo>();
    for (const leader of this.directionInfo ?? []) contacts.set(leader.id, leader);
    const chats = new Map<string, ResourceRow>();
    const agents = new Map<string, ResourceRow>();
    const belongs = (row: ResourceRow): boolean => (!row.group || row.group === model.profile.id) &&
      (!row.manager || row.manager === manager);
    for (const chat of model.conversations) {
      if (belongs(chat)) chats.set(chat.session || chat.id, chat);
    }
    for (const row of model.sessions.concat(model.directorySessions)) {
      if (belongs(row) && row.kind === 'session') agents.set(row.machine + '/' + (row.session || row.id), row);
    }
    const skip = new Set<string>(['', model.mainId, Wire.text(config, 'main'), Wire.text(config, 'background_supervisor')]);
    const out: MentionDirectionItem[] = [];
    for (const id of Wire.strings(config, 'leaders')) {
      if (skip.has(id)) continue;
      skip.add(id);
      const info = contacts.get(id);
      if (info?.ended) continue;
      const external = info?.external === true;
      const chat = chats.get(id);
      const machineId = external ? info?.machine_id : chat?.machine;
      const sessionId = external ? info?.session_id : chat?.session || chat?.id;
      if (!machineId || !sessionId || (model.selected.machine === machineId &&
        (model.selected.session || model.selected.id) === sessionId)) continue;
      const target = external ? agents.get(machineId + '/' + sessionId) : chat;
      const data = target?.readData() || {};
      if (target && (!model.canReadMention(target) || (external && Wire.bool(data, 'assistant')))) continue;
      const title = (target?.title || info?.title || '').trim();
      const friendly = info?.name.trim() || '';
      const name = (friendly && friendly !== id ? friendly : title) || this.labelsProvider().untitled;
      out.push({ id, name, title, machineId, sessionId, manager, external,
        lastText: Wire.text(data, 'last_text') || Wire.text(data, 'summary') });
    }
    return out;
  }

  syncRoleCandidates(): void {
    const model = this.model;
    if (!this.open || !model) return;
    if (!this.directionInfo && !this.readingDirections && this.offersDirections(model)) void this.readDirections(model);
    if (!this.canMentionRoles(model)) this.requestedRoles = false;
    else if (!this.hasBrowseTarget && !this.requestedRoles) {
      this.requestedRoles = true;
      void model.loadCollaborationRoles();
    }
    this.recompute();
  }

  private canMentionRoles(model: ClientModel): boolean {
    return model.chatCollaborationRolesEnabled();
  }

  close(): void {
    this.clearFsTimer();
    this.epoch++;
    this.fsRequestEpoch++;
    this.open = false;
    this.loading = false;
    this.rows = [];
    this.emptyState = '';
    this.query = '';
    this.activeToken = null;
    this.activeDirKey = '';
    this.hasBrowseTarget = false;
    this.usedPathsSnapshot = [];
    this.requestedRoles = false;
    this.groups = undefined;
    this.directionInfo = undefined;
    this.readingDirections = false;
  }

  resetAllCaches(): void {
    this.close();
    this.dirCache.clear();
    this.workspacesCache.clear();
    this.workspacesLoadingKeys.clear();
  }

  async pickRow(
    model: ClientModel,
    row: MentionRowItem,
    currentDraft: string,
    contextLabels: MentionContextLabels = defaultContextLabels(),
  ): Promise<MentionPickOutcome> {
    const token = this.activeToken;
    if (!this.open || !token || this.model !== model) {
      return { action: 'none' };
    }
    const scope = model.scope();
    const gen = model.connectionGeneration();
    const target = model.target();
    if (scope !== this.ownerScope || gen !== this.ownerGeneration || target !== this.ownerTarget) {
      this.close();
      return { action: 'none' };
    }

    if (row.kind === 'role') {
      if (!this.canMentionRoles(model) || !row.insert ||
        !model.collaborationRoleCatalog?.roles.some((role: CollaborationRole) => isDispatchRole(role) && 'role:' + role.id === row.id) ||
        currentDraft.slice(token.start, token.end) !== '@' + token.query) return { action: 'none' };
      const replaced = replaceMentionToken(currentDraft, token, row.insert);
      this.close();
      return { action: 'insert', nextDraft: replaced.text, nextCaret: replaced.caret };
    }

    if (row.kind === 'file' && row.insert !== undefined) {
      const replaced = replaceMentionToken(currentDraft, token, row.insert);
      if (row.dir) {
        this.onDraftChange(model, replaced.text, replaced.caret);
        return { action: 'browse', nextDraft: replaced.text, nextCaret: replaced.caret };
      }
      this.close();
      return { action: 'insert', nextDraft: replaced.text, nextCaret: replaced.caret };
    }

    if (row.kind === 'direction' && row.direction) {
      const picked = row.direction;
      if (currentDraft.slice(token.start, token.end) !== '@' + token.query ||
        !this.rows.some((candidate: MentionRowItem) => candidate.id === row.id)) return { action: 'none' };
      const fresh = this.candidateDirections(model).find((d: MentionDirectionItem) => d.id === picked.id &&
        d.machineId === picked.machineId && d.sessionId === picked.sessionId && d.external === picked.external && d.manager === picked.manager);
      if (!fresh) { this.recompute(); return { action: 'none' }; }
      const next = replaceMentionToken(currentDraft, token, '');
      this.close();
      const added = await model.addMentionContext(buildDirectionMentionContext(fresh, contextLabels));
      if (!added || !model.owns(gen, scope) || model.target() !== target) return { action: 'none' };
      return { action: 'context', nextDraft: next.text, nextCaret: next.caret, addedContext: true };
    }

    const stripped = replaceMentionToken(currentDraft, token, '');
    this.close();

    if (row.kind === 'workspace' && row.workspace) {
      const payload = buildWorkspaceMentionContext(row.workspace, model.machineName(row.workspace.machineId), contextLabels);
      const added = await model.addMentionContext(payload);
      return { action: 'context', nextDraft: stripped.text, nextCaret: stripped.caret, addedContext: added };
    }

    if (row.kind === 'session' && row.session) {
      const payload = buildSessionMentionContext(row.session, contextLabels);
      const added = await model.addMentionContext(payload);
      return { action: 'context', nextDraft: stripped.text, nextCaret: stripped.caret, addedContext: added };
    }

    return { action: 'none' };
  }

  private fsCacheKey(scope: string, gen: number, machine: string, dir: string, cwd: string): string {
    return JSON.stringify([scope, gen, machine, dir, cwd]);
  }

  private hubWorkspaceKey(scope: string, gen: number): string {
    return JSON.stringify([scope, gen]);
  }

  private clearFsTimer(): void {
    if (this.fsDebounceTimer !== -1) {
      clearTimeout(this.fsDebounceTimer);
      this.fsDebounceTimer = -1;
    }
  }

  private cacheDirectory(key: string, entries: MentionFsEntry[] | null): void {
    if (this.dirCache.has(key)) {
      this.dirCache.delete(key);
    }
    this.dirCache.set(key, entries);
    while (this.dirCache.size > MAX_DIR_CACHE_ENTRIES) {
      const oldest = this.dirCache.keys().next().value as string | undefined;
      if (oldest === undefined) break;
      this.dirCache.delete(oldest);
    }
  }

  private scheduleFsRead(
    model: ClientModel,
    machine: string,
    dir: string,
    cwd: string,
    cacheKey: string,
    scope: string,
    gen: number,
    target: string,
  ): void {
    this.clearFsTimer();
    const epoch = this.epoch;
    const reqEpoch = ++this.fsRequestEpoch;
    this.loading = true;
    const execute = async (): Promise<void> => {
      if (!this.stillAdmitted(model, epoch, reqEpoch, scope, gen, target)) return;
      const path =
        '/api/v1/machines/' +
        segment(machine) +
        '/fs?path=' +
        encodeURIComponent(dir) +
        '&cwd=' +
        encodeURIComponent(cwd);
      try {
        const reply = await model.repo().call(
          path,
          'GET',
          {},
          '',
          (): boolean => this.stillAdmitted(model, epoch, reqEpoch, scope, gen, target),
        );
        if (!this.stillAdmitted(model, epoch, reqEpoch, scope, gen, target)) return;
        this.cacheDirectory(cacheKey, parseFsEntries(reply));
      } catch (_) {
        if (!this.stillAdmitted(model, epoch, reqEpoch, scope, gen, target)) return;
        this.cacheDirectory(cacheKey, null);
      } finally {
        if (this.epoch === epoch && this.fsRequestEpoch === reqEpoch) {
          this.loading = false;
          this.recompute();
        }
      }
    };

    if (this.debounceMs === 0) {
      void execute();
      return;
    }
    this.fsDebounceTimer = setTimeout(() => {
      this.fsDebounceTimer = -1;
      void execute();
    }, this.debounceMs);
  }

  private async ensureWorkspaces(model: ClientModel, scope: string, gen: number): Promise<void> {
    const key = this.hubWorkspaceKey(scope, gen);
    if (this.workspacesCache.has(key) || this.workspacesLoadingKeys.has(key)) return;
    this.workspacesLoadingKeys.add(key);
    try {
      const reply = await model.repo().call(
        '/api/v1/workspaces',
        'GET',
        {},
        '',
        (): boolean => model.owns(gen, scope),
      );
      if (!model.owns(gen, scope)) return;
      this.workspacesCache.set(key, parseWorkspaces(reply));
      if (this.open && this.model === model && this.ownerScope === scope && this.ownerGeneration === gen) {
        this.recompute();
      }
    } catch (_) {
      // Workspaces unavailable; files & sessions remain usable.
    } finally {
      this.workspacesLoadingKeys.delete(key);
    }
  }

  private stillAdmitted(
    model: ClientModel,
    epoch: number,
    reqEpoch: number,
    scope: string,
    gen: number,
    target: string,
  ): boolean {
    return (
      this.open &&
      this.epoch === epoch &&
      this.fsRequestEpoch === reqEpoch &&
      this.model === model &&
      model.owns(gen, scope) &&
      model.target() === target
    );
  }

  private candidateSessions(model: ClientModel): MentionSessionItem[] {
    const out: MentionSessionItem[] = [];
    const seen = new Set<string>();
    const collect = (rows: readonly ResourceRow[]): void => {
      for (const row of rows) {
        if (row.kind !== 'session') continue;
        const item = toMentionSession(row);
        if (!item) continue;
        const key = item.machineId + '/' + item.sessionId;
        if (seen.has(key)) continue;
        seen.add(key);
        out.push(item);
      }
    };
    collect(model.sessions);
    if (model.directorySessions.length > 0) {
      collect(model.directorySessions);
    }
    return out;
  }

  private recompute(): void {
    const model = this.model;
    if (!this.open || !model) {
      this.rows = [];
      this.emptyState = '';
      return;
    }
    const dirEntries = this.activeDirKey ? (this.dirCache.get(this.activeDirKey) ?? []) : [];
    const wsKey = this.hubWorkspaceKey(this.ownerScope, this.ownerGeneration);
    const workspaces = this.isAssistant ? (this.workspacesCache.get(wsKey) ?? []) : [];
    const selfSid = model.selected.session || model.selected.id;
    const selfKey = this.ownerMachine && selfSid ? this.ownerMachine + '/' + selfSid : '';
    const rolesEnabled = this.canMentionRoles(model);
    const roles = rolesEnabled ? (model.collaborationRoleCatalog?.roles ?? []).filter(isDispatchRole).map((role: CollaborationRole): MentionRoleItem => ({
      handle: role.id, displayName: role.displayName, description: role.description || '', modelSummary: modelRoleSummary(role)
    })) : [];
    const rows = buildMentionRows({
      query: this.query,
      cwd: this.ownerCwd || undefined,
      isAssistant: this.isAssistant,
      roles,
      directions: this.candidateDirections(model),
      selfKey,
      usedPaths: this.usedPathsSnapshot,
      dirEntries: dirEntries ?? [],
      workspaces,
      sessions: this.candidateSessions(model),
      machineName: (mid: string): string => model.machineName(mid),
      labels: this.labelsProvider(),
    }).filter((row: MentionRowItem) => !this.groups || this.groups.includes(row.group));
    this.rows = rows;
    const isDirLoading = this.loading && !(this.activeDirKey && this.dirCache.has(this.activeDirKey));
    const isWsLoading = this.isAssistant && this.workspacesLoadingKeys.has(wsKey);
    this.emptyState = rows.length === 0 && !this.hasBrowseTarget && rolesEnabled && model.collaborationRoleLoading &&
      !model.collaborationRoleCatalog ? 'reading_roles' :
      resolveMentionEmptyState(rows.length, isDirLoading || isWsLoading ||
        (this.readingDirections && this.offersDirections(model)), this.hasBrowseTarget);
  }
}
