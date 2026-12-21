import type { ClientModel } from './ClientModel';
import { ResourceRow, Wire } from './Wire';
import { memberKey, memberRowKey, reportedTags, sameTags, tagsStillMatch, withConversationTags } from './ConversationMembership';
import type { RosterMembershipRead } from './ConversationMembership';
import type { HubRepository } from './HubRepository';
import type { MutationRecord } from './MutationStore';
import { HttpFailure } from '../platform/HubTransport';
import { GROUP_COLORS, GROUPS_MAX, groupNameError, makeConversationGroup, movedConversationTags, readConversationGroups } from '../core/ConversationGroups.ts';
import type { ConversationGroup, GroupColor } from '../core/ConversationGroups.ts';
import {
  applyEndDirectionToSidebarConfig,
  applyMakeDirectionToSidebarConfig,
  applyPinChangeToSidebarConfig,
  conversationPinPath,
  conversationPinsOrthogonal,
  conversationPinsSupported,
  directionEndAndPinPath,
  directionEndPath,
  directionMakePath,
  isConversationPinned,
  isDirectionLeader,
  mapConversationPinErrorCode,
  removeConversationFromSidebarConfig
} from '../core/ConversationPins.ts';
import { generateClientUuidV4 } from '../core/PinnedProgressModel.ts';

export class ChatActionTarget {
  client: ClientModel;
  generation: number;
  scope: string;
  machine: string;
  session: string;
  readonly membership: string;
  key: string;
  constructor(client: ClientModel,row: ResourceRow) {
    this.client=client; this.generation=client.connectionGeneration(); this.scope=client.scope();
    this.membership=memberRowKey(client.profile.id, client.profile.manager || client.rosterDefaultId, row);
    this.machine=row.machine; this.session=row.session || row.id;
    this.key=JSON.stringify([this.scope,this.generation,this.machine,this.session]);
  }
}

export class ChatDirection {
  id: string;
  name: string;
  constructor(id: string,name: string) { this.id=id; this.name=name; }
}

class FilingUndo {
  target: ChatActionTarget;
  previous: string | null;
  constructor(target: ChatActionTarget,previous: string | null) {this.target=target; this.previous=previous;}
}

// The Hub owns each write. A held gesture or late response cannot act on another manager's rows.
@ObservedV2
export class AllChatActions {
  @Trace directions: ChatDirection[] = [];
  @Trace hidden: string[] = [];
  @Trace pending: string[] = [];
  @Trace notice: string = '';
  @Trace detail: string = '';
  @Trace failure: boolean = false;
  @Trace undo: FilingUndo | undefined = undefined;
  private client: ClientModel | undefined = undefined;
  private scope: string = '';
  private generation: number = -1;
  private treeInput: string = '';
  private missingRoutes: boolean = false;
  private readRevision: number = 0;
  private externalDirectionIds: Set<string> = new Set();
  @Trace private filedBySession: Map<string, string> = new Map();

  bind(client: ClientModel): void {
    if (this.client!==client || this.scope!==client.scope() || this.generation!==client.connectionGeneration()) {
      this.close(); this.client=client; this.scope=client.scope(); this.generation=client.connectionGeneration();
    }
    const input=JSON.stringify([client.connected,client.features.includes('direction_sessions'),Wire.strings(Wire.parse(client.sidebarConfig),'leaders')]);
    if (input!==this.treeInput) { this.treeInput=input; this.readDirections().catch(() => {}); }
  }

  close(): void {
    this.client=undefined; this.readRevision++; this.treeInput=''; this.missingRoutes=false; this.treeLoaded=false;
    this.externalDirectionIds=new Set();
    this.filedBySession=new Map();
    this.directions=[]; this.hidden=[]; this.pending=[]; this.clearNotice();
  }
  clearNotice(): void { this.notice=''; this.detail=''; this.failure=false; this.undo=undefined; }

  private current(target: ChatActionTarget): boolean {
    return this.client===target.client && this.scope===target.scope && this.generation===target.generation &&
      target.client.connected && !target.client.demo && target.client.owns(target.generation,target.scope);
  }

  private same(target: ChatActionTarget,row: ResourceRow): boolean {
    return (row.session || row.id)===target.session && row.machine===target.machine &&
      (!row.group || row.group===target.client.profile.id) && (!row.manager || row.manager===target.client.profile.manager);
  }

  row(target: ChatActionTarget): ResourceRow | undefined {
    if (!this.current(target) || !target.session) return undefined;
    const client=target.client, config=Wire.parse(client.sidebarConfig);
    if (target.session===Wire.text(config,'background_supervisor') ||
        target.session===client.mainId && (!client.mainMachineId || client.mainMachineId===target.machine)) return undefined;
    return client.conversations.find((row: ResourceRow) =>
      this.same(target, row) && (!Wire.bool(row.data(), 'archived') || this.hidden.includes(target.key))
    );
  }

  // Pin, direction and archive mutations are keyed by logical conversation ID in the active manager.
  canChangeChat(target: ChatActionTarget): boolean {
    return !!this.row(target) && !target.client.conversations.some((row: ResourceRow) =>
      (row.session || row.id)===target.session && row.machine!==target.machine &&
      (!row.group || row.group===target.client.profile.id) && (!row.manager || row.manager===target.client.profile.manager));
  }
  supportsConversationPins(client?: ClientModel): boolean {
    const owner = client || this.client;
    if (!owner) return false;
    return owner.demo || conversationPinsSupported(Wire.parse(owner.sidebarConfig));
  }
  supportsOrthogonalPins(client?: ClientModel): boolean {
    const owner = client || this.client;
    if (!owner) return false;
    return conversationPinsOrthogonal(Wire.parse(owner.sidebarConfig));
  }
  filedDirectionId(target: ChatActionTarget): string {
    const tracked = this.filedBySession.get(target.session);
    if (tracked !== undefined) return tracked;
    const row = this.row(target);
    return row ? Wire.text(row.readData(), 'direction_id') : '';
  }
  isDirection(target: ChatActionTarget): boolean {
    return isDirectionLeader(Wire.parse(target.client.sidebarConfig), target.session);
  }
  isExternalDirection(target: ChatActionTarget): boolean {
    const row = this.row(target);
    return this.externalDirectionIds.has(target.session) || (!!row && Wire.bool(row.data(), 'external'));
  }
  isPinnedConversation(target: ChatActionTarget): boolean {
    return isConversationPinned(Wire.parse(target.client.sidebarConfig), target.session);
  }
  private isOrdinaryEligible(target: ChatActionTarget): boolean {
    const row = this.row(target);
    if (!row || !this.canChangeChat(target)) return false;
    const data = row.readData();
    const origin = Wire.text(data, 'origin').trim();
    if (origin === 'aside' || Wire.bool(data, 'deleted') || Wire.bool(data, 'external') ||
      Wire.bool(data, 'is_subagent') || target.session.includes('@')) return false;
    return target.client.viewerRole === undefined || target.client.viewerRole === 'full';
  }
  canPinConversation(target: ChatActionTarget): boolean {
    const orthogonal = this.supportsOrthogonalPins(target.client);
    return this.supportsConversationPins(target.client) && this.isOrdinaryEligible(target) &&
      (orthogonal || !this.isDirection(target)) && !this.isPinnedConversation(target) && !this.isExternalDirection(target);
  }
  canUnpinConversation(target: ChatActionTarget): boolean {
    const orthogonal = this.supportsOrthogonalPins(target.client);
    return this.supportsConversationPins(target.client) && this.isOrdinaryEligible(target) &&
      (orthogonal || !this.isDirection(target)) && this.isPinnedConversation(target) && !this.isExternalDirection(target);
  }
  canMakeDirection(target: ChatActionTarget): boolean {
    return this.canChangeChat(target) && !this.isDirection(target);
  }
  canEndDirection(target: ChatActionTarget): boolean {
    return this.canChangeChat(target) && this.isDirection(target);
  }
  canEndDirectionAndPin(target: ChatActionTarget): boolean {
    if (this.supportsOrthogonalPins(target.client)) return false;
    return this.supportsConversationPins(target.client) && this.canChangeChat(target) &&
      this.isDirection(target) && !this.isExternalDirection(target) &&
      (target.client.viewerRole === undefined || target.client.viewerRole === 'full');
  }
  legacyMoveChoices(target: ChatActionTarget): ChatDirection[] {
    return this.supportsOrthogonalPins(target.client) ? [] : this.choices(target);
  }
  private permitted(target: ChatActionTarget,path: string): boolean {
    return this.current(target) && !this.pending.includes(target.key) && !target.client.operationBlocked(path);
  }

  hasFiling(): boolean { return !!this.client && this.client.features.includes('direction_sessions') && !this.missingRoutes && this.treeLoaded; }
  private treeLoaded: boolean = false;
  private async readDirections(): Promise<void> {
    const client=this.client, scope=this.scope, generation=this.generation, rev=++this.readRevision;
    if (!client || !client.connected || client.demo || this.missingRoutes || !client.features.includes('direction_sessions')) {
      this.directions=[]; this.externalDirectionIds=new Set(); this.filedBySession=new Map(); this.treeLoaded=false; return;
    }
    const valid=(): boolean => this.client===client && this.readRevision===rev && client.owns(generation,scope);
    try {
      const tree=await client.repo().call('/api/v1/assistant/directions/tree');
      if (!valid()) return;
      this.treeLoaded=Array.isArray(tree['directions']);
      const rows=Wire.rows(tree,'directions').filter((r:Record<string,Object>) => !!Wire.text(r,'id') && !Wire.bool(r,'secretary'));
      this.externalDirectionIds=new Set<string>(rows.filter((r:Record<string,Object>) => Wire.bool(r,'external')).map((r:Record<string,Object>) => Wire.text(r,'id')));
      const filed=new Map<string, string>();
      for (const r of rows) {
        const dirId=Wire.text(r,'id');
        for (const sess of Wire.rows(r,'sessions')) {
          const sid=Wire.text(sess,'session_id') || Wire.text(sess,'id');
          if (sid) filed.set(sid, dirId);
        }
      }
      this.filedBySession=filed;
      this.directions=rows.map((r:Record<string,Object>) => {
        const id=Wire.text(r,'id'), chat=client.conversations.find((s:ResourceRow) => (s.session || s.id)===id);
        return new ChatDirection(id,Wire.text(r,'name') || chat?.title || '');
      });
    } catch (_) { if (valid()) { this.directions=[]; this.externalDirectionIds=new Set(); this.filedBySession=new Map(); this.treeLoaded=false; } }
  }

  choices(target: ChatActionTarget,ownWrite: boolean=false): ChatDirection[] {
    const current=this.row(target), client=target.client;
    if (!current || !target.machine || !client.features.includes('direction_sessions') || this.missingRoutes ||
        (!ownWrite && this.pending.includes(target.key)) || this.isDirection(target) || this.directions.some((d:ChatDirection) => d.id===target.session)) return [];
    const followers=new Set<string>();
    for (const todo of client.todos) {
      const data=todo.data();
      if (Wire.text(data,'done_at') || !Wire.text(Wire.object(data,'supervision'),'supervisor')) continue;
      for (const agent of Wire.rows(data,'agents')) {
        if (!Wire.text(agent,'released_at') && !Wire.text(agent,'dismissed_at')) followers.add(Wire.text(agent,'machine_id')+'/'+Wire.text(agent,'session_id'));
      }
    }
    let session=target.session;
    for (let depth=0;depth<8 && session;depth++) {
      if (followers.has(target.machine+'/'+session)) return [];
      const row=client.sessions.find((r:ResourceRow) => r.machine===target.machine && (r.session || r.id)===session);
      const parent=Wire.text(row ? row.data() : session===target.session ? current.data() : {},'parent_session_id') || (session.includes('@') ? session.split('@')[0] : '');
      if (!parent || parent===session) break;
      session=parent;
    }
    return this.directions;
  }

  private targetManager(target: ChatActionTarget): string {
    return (target.client.profile.manager || target.client.rosterDefaultId || '').trim();
  }

  private async write(target: ChatActionTarget,path: string,method: string,body: Record<string,Object>,admit: () => boolean,
    acknowledge: (response: Record<string,Object>) => void,
    dispatch?: (admitCheck: () => boolean) => Promise<Record<string,Object>>): Promise<boolean> {
    if (!this.permitted(target,path) || !admit()) return false;
    this.pending=[...this.pending,target.key]; this.clearNotice();
    const manager = this.targetManager(target);
    const headers: Record<string, string> | undefined = manager ? { 'X-Persona-Manager': manager } : undefined;
    const isPinRoute = path.endsWith('/pin') || path.endsWith('/end-and-pin');
    try {
      const admitCheck = (): boolean => this.current(target) && admit();
      const result = dispatch
        ? await dispatch(admitCheck)
        : await target.client.repo().call(path, method, body, '', admitCheck, false, undefined, false, undefined, headers);
      if (this.current(target)) {
        acknowledge(result);
        return true;
      }
      if (target.client.connected && target.client.owns(target.generation,target.scope)) target.client.refresh().catch(() => {});
      return false;
    } catch (problem) {
      if (this.current(target)) {
        const error=problem as Error, data=error as Object as Record<string,Object>;
        const code=typeof data['code']==='string' ? String(data['code']) : error.message;
        const status=typeof data['status']==='number' ? Number(data['status']) : 0;
        if (path.endsWith('/direction') && [404,405].includes(status) && !['session_not_found','machine_not_found','direction_not_found'].includes(code)) {
          this.missingRoutes=true; this.directions=[]; this.notice='phone_chat_direction_unavailable';
        } else if (path.endsWith('/direction') && typeof data['userMessage']==='string' && String(data['userMessage']).length) {
          this.detail=String(data['userMessage']);this.notice='from_hub';
        } else if (data['resultUnknown']===true || data['resultPending']===true) {
          this.notice='result_unknown';
        } else {
          this.notice=mapConversationPinErrorCode(code, status, isPinRoute);
          if (this.notice==='phone_chat_pins_unavailable' || code==='configuration_conflict' || status===409) {
            target.client.refreshAssistantSettings?.().catch(() => {});
          }
        }
        this.failure=true;
      }
      return false;
    } finally { if (this.current(target)) this.pending=this.pending.filter((key:string) => key!==target.key); }
  }

  async archive(target: ChatActionTarget): Promise<void> {
    const path='/api/v1/assistant/conversations/'+encodeURIComponent(target.session)+'/archive';
    if (!this.canChangeChat(target) || !this.permitted(target,path)) return;
    this.hidden=[...this.hidden,target.key];
    let archivedOk=false;
    target.client.setConversationArchived?.(target.machine,target.session,true);
    try {
      await this.write(target,path,'POST',{},() => this.canChangeChat(target),(_result:Record<string,Object>) => {
        archivedOk=true;
        target.client.conversations=target.client.conversations.filter((r:ResourceRow) => !this.same(target,r));
        target.client.sidebarConfig=JSON.stringify(removeConversationFromSidebarConfig(Wire.parse(target.client.sidebarConfig), target.session));
        this.notice='phone_chat_archived'; target.client.refresh().catch(() => {});
      });
      if (!archivedOk && this.current(target)) {
        target.client.setConversationArchived?.(target.machine,target.session,false);
      }
    } finally { if (this.current(target)) this.hidden=this.hidden.filter((key:string) => key!==target.key); }
  }

  async pinConversation(target: ChatActionTarget): Promise<boolean> {
    const path = conversationPinPath(target.session);
    const manager = this.targetManager(target);
    const repo = target.client.repo();
    return this.write(target, path, 'POST', {}, () => this.canPinConversation(target), (_result: Record<string, Object>) => {
      const next = applyPinChangeToSidebarConfig(Wire.parse(target.client.sidebarConfig), target.session, target.machine, true);
      target.client.sidebarConfig = JSON.stringify(next);
      this.notice = 'phone_chat_pinned_ordinary';
      target.client.refreshAssistantSettings?.().catch(() => {});
      target.client.refresh().catch(() => {});
    }, typeof repo.pinConversation === 'function'
      ? (admitCheck: () => boolean): Promise<Record<string, Object>> => repo.pinConversation(target.session, manager, admitCheck)
      : undefined);
  }

  async unpinConversation(target: ChatActionTarget): Promise<boolean> {
    const path = conversationPinPath(target.session);
    const manager = this.targetManager(target);
    const repo = target.client.repo();
    return this.write(target, path, 'DELETE', {}, () => this.canUnpinConversation(target), (_result: Record<string, Object>) => {
      const next = applyPinChangeToSidebarConfig(Wire.parse(target.client.sidebarConfig), target.session, target.machine, false);
      target.client.sidebarConfig = JSON.stringify(next);
      this.notice = 'phone_chat_unpinned_ordinary';
      target.client.refreshAssistantSettings?.().catch(() => {});
      target.client.refresh().catch(() => {});
    }, typeof repo.unpinConversation === 'function'
      ? (admitCheck: () => boolean): Promise<Record<string, Object>> => repo.unpinConversation(target.session, manager, admitCheck)
      : undefined);
  }

  async makeDirection(target: ChatActionTarget): Promise<boolean> {
    const path = directionMakePath(target.session);
    const manager = this.targetManager(target);
    const repo = target.client.repo();
    return this.write(target, path, 'POST', {}, () => this.canMakeDirection(target), (_result: Record<string, Object>) => {
      const next = applyMakeDirectionToSidebarConfig(Wire.parse(target.client.sidebarConfig), target.session, target.machine);
      target.client.sidebarConfig = JSON.stringify(next);
      this.notice = 'phone_chat_pinned';
      target.client.refreshAssistantSettings?.().catch(() => {});
      target.client.refresh().catch(() => {});
    }, typeof repo.makeDirection === 'function'
      ? (admitCheck: () => boolean): Promise<Record<string, Object>> => repo.makeDirection(target.session, manager, admitCheck)
      : undefined);
  }

  async endDirection(target: ChatActionTarget): Promise<boolean> {
    const path = directionEndPath(target.session);
    const manager = this.targetManager(target);
    const repo = target.client.repo();
    return this.write(target, path, 'POST', {}, () => this.canEndDirection(target), (_result: Record<string, Object>) => {
      const next = applyEndDirectionToSidebarConfig(Wire.parse(target.client.sidebarConfig), target.session, false);
      target.client.sidebarConfig = JSON.stringify(next);
      this.notice = 'phone_chat_unpinned';
      target.client.refreshAssistantSettings?.().catch(() => {});
      target.client.refresh().catch(() => {});
    }, typeof repo.endDirection === 'function'
      ? (admitCheck: () => boolean): Promise<Record<string, Object>> => repo.endDirection(target.session, manager, admitCheck)
      : undefined);
  }

  // Strictly calls /end-and-pin and never falls back to legacy /end.
  async endDirectionAndPin(target: ChatActionTarget): Promise<boolean> {
    const path = directionEndAndPinPath(target.session);
    const manager = this.targetManager(target);
    const repo = target.client.repo();
    return this.write(target, path, 'POST', {}, () => this.canEndDirectionAndPin(target), (_result: Record<string, Object>) => {
      const next = applyEndDirectionToSidebarConfig(Wire.parse(target.client.sidebarConfig), target.session, true, target.machine);
      target.client.sidebarConfig = JSON.stringify(next);
      this.notice = 'phone_chat_converted_to_pin';
      target.client.refreshAssistantSettings?.().catch(() => {});
      target.client.refresh().catch(() => {});
    }, typeof repo.endDirectionAndPin === 'function'
      ? (admitCheck: () => boolean): Promise<Record<string, Object>> => repo.endDirectionAndPin(target.session, manager, admitCheck)
      : undefined);
  }

  async file(target: ChatActionTarget,choice: ChatDirection | undefined,undo: boolean=false): Promise<void> {
    const prior=this.undo, direction=undo && prior ? prior.previous : choice?.id || '';
    const path='/api/v1/assistant/sessions/'+encodeURIComponent(target.machine)+'/'+encodeURIComponent(target.session)+'/direction';
    // JSON null restores the absence of a filing. The empty string explicitly keeps a chat on its own.
    const body=direction===null ? Wire.parse('{"direction":null}') : Wire.payload(['direction'],[direction]);
    const choices=this.choices(target);
    if (!choices.length || (undo ? !prior || prior.target.key!==target.key : !!choice && !choices.some((c:ChatDirection) => c.id===choice.id))) return;
    await this.write(target,path,'PUT',body,() => this.choices(target,true).length>0 &&
      (undo || !choice || this.directions.some((c:ChatDirection) => c.id===choice.id)),(result:Record<string,Object>) => {
      const nextFiled=new Map<string, string>(this.filedBySession);
      if (direction) nextFiled.set(target.session, direction);
      else nextFiled.delete(target.session);
      this.filedBySession=nextFiled;
      if (undo) { this.notice='phone_chat_move_undone'; return; }
      const changed=Wire.bool(result,'changed');
      this.detail=choice?.name || '';
      this.notice=choice ? (changed ? 'phone_chat_moved' : 'phone_chat_already_moved') : (changed ? 'phone_chat_own_set' : 'phone_chat_own_already');
      if (changed && Wire.has(result,'previous')) this.undo=new FilingUndo(target,typeof result['previous']==='string' ? Wire.text(result,'previous') : null);
    });
  }

  async undoMove(): Promise<void> { const entry=this.undo; if (entry) await this.file(entry.target,undefined,true); }
}

/** Captured by each menu, sheet and Undo action. A reconnect creates a different owner. */
export class GroupOwner {
  readonly client: ClientModel;
  readonly generation: number;
  readonly scope: string;
  readonly manager: string;
  readonly repo: HubRepository;

  constructor(client: ClientModel) {
    this.client = client;
    this.generation = client.connectionGeneration();
    this.scope = client.scope();
    this.manager = client.profile.manager || client.rosterDefaultId;
    this.repo = client.repo();
  }

  active(): boolean {
    try {
      return this.client.connected && this.client.owns(this.generation, this.scope) &&
        this.client.repo() === this.repo && (this.client.profile.manager || this.client.rosterDefaultId) === this.manager;
    } catch (_) { return false; }
  }

  request(path: string, method: string, body: Record<string, Object>, admit: () => boolean,
    acknowledged?: (result: Record<string, Object>) => boolean, operationId: string = ''): Promise<Record<string, Object>> {
    const headers: Record<string, string> = {};
    if (this.manager) headers['X-Persona-Manager'] = this.manager;
    return this.repo.call(path, method, body, operationId, admit, false, acknowledged, false, undefined, headers);
  }
}

/** The immutable group list and Hub identity captured when a group gesture starts. */
export interface GroupActionSnapshot {
  readonly owner: GroupOwner;
  readonly groups: ConversationGroup[];
}

export function makeGroupActionSnapshot(owner: GroupOwner, groups: readonly ConversationGroup[]): GroupActionSnapshot {
  return {
    owner,
    groups: groups.map((group: ConversationGroup): ConversationGroup => makeConversationGroup(group.tag, group.color))
  };
}

export function recoloredGroupSnapshot(snapshot: GroupActionSnapshot, tag: string, color: GroupColor): GroupActionSnapshot {
  return { owner: snapshot.owner, groups: snapshot.groups.map((group): ConversationGroup =>
    group.tag === tag ? makeConversationGroup(tag, color) : group) };
}

export class GroupEditorTarget {
  readonly snapshot: GroupActionSnapshot;
  readonly tag: string;
  readonly chat?: ChatActionTarget;
  constructor(snapshot: GroupActionSnapshot, tag: string, chat?: ChatActionTarget) {
    this.snapshot = snapshot;
    this.tag = tag;
    this.chat = chat;
  }
}

const groupSettingsPath = '/api/v1/assistant';
const groupSettingsWritePath = '/api/v1/assistant/conversation-groups';
const groupRenamePath = '/api/v1/assistant/conversation-groups/rename';

function membershipKey(owner: GroupOwner, row: ResourceRow): string {
  return memberRowKey(owner.client.profile.id, owner.manager, row);
}

@ObservedV2
export class ConversationGroupActions {
  @Trace owner?: GroupOwner;
  @Trace groups: ConversationGroup[] = [];
  @Trace supported: boolean = false;
  @Trace busy: boolean = false;
  @Trace loadFailed: boolean = false;
  @Trace editor?: GroupEditorTarget;
  @Trace private pendingTags: Map<string, string[]> = new Map();
  private readSequence: number = 0;
  private seenRevision: number = -1;
  private indexedRows: readonly ResourceRow[] | undefined;
  private rowsBySession: Map<string, ResourceRow[]> = new Map();

  close(): void {
    this.readSequence++;
    this.owner = undefined;
    this.editor = undefined;
    this.groups = [];
    this.supported = false;
    this.busy = false;
    this.loadFailed = false;
    this.pendingTags = new Map();
    this.seenRevision = -1;
    this.indexedRows = undefined;
    this.rowsBySession = new Map();
  }

  /** Build the scoped session index once per immutable conversation snapshot for row-menu guards. */
  private indexRows(rows: readonly ResourceRow[]): void {
    if (rows === this.indexedRows) return;
    const bySession = new Map<string, ResourceRow[]>();
    const owner = this.owner;
    for (const row of rows) {
      const id = row.session || row.id;
      if (!owner || !membershipKey(owner, row)) continue;
      const matches = bySession.get(id);
      if (matches) matches.push(row);
      else bySession.set(id, [row]);
    }
    this.indexedRows = rows;
    this.rowsBySession = bySession;
  }

  bind(client: ClientModel): void {
    if (!client.connected || client.demo) { if (this.owner) this.close(); return; }
    if (!this.owner || this.owner.client !== client || !this.owner.active()) {
      this.close();
      this.owner = new GroupOwner(client);
    }
    this.indexRows(client.conversations);
    // Do not consume a settings event while an optimistic write is in flight. The sidebar binds again when busy clears.
    if (this.busy || this.seenRevision === client.assistantSettingsRevision) return;
    this.seenRevision = client.assistantSettingsRevision;
    void this.refresh(this.owner);
  }

  // Resolve only the three conditional group routes. Never replay a journal body.
  private async groupReceipts(owner: GroupOwner, valid: () => boolean): Promise<MutationRecord[]> {
    const journal = owner.repo.mutations;
    const unknown: MutationRecord[] = [];
    if (!journal || !owner.manager) return unknown;
    for (const record of journal.blocked()) {
      const groupRoute = record.method === 'POST' ? record.path === groupRenamePath :
        record.method === 'PUT' && (record.path === groupSettingsWritePath ||
          /^\/api\/v1\/assistant\/conversations\/[^/?#]+\/group$/.test(record.path));
      if (!groupRoute || (record.manager && record.manager !== owner.manager) ||
        (record.state !== 'unknown' && !record.confirmedPending)) continue;
      const current = (): boolean => valid() && journal.record(record.id) === record &&
        (record.state === 'unknown' || record.confirmedPending);
      if (!current()) continue;
      // Offline dispatch can leave no Hub row. A conditional profile read can
      // retire an uncertain local write, never an in-flight or confirmed pending one.
      const reviewable = (): boolean => current() && record.state === 'unknown' &&
        !record.confirmedPending && !record.requiresReceipt;
      if (!owner.client.features.includes('client_ops')) {
        if (reviewable()) unknown.push(record);
        continue;
      }
      try {
        const result = await owner.request('/api/v1/ops/' + encodeURIComponent(record.id), 'GET', {}, current);
        if (!current()) continue;
        const id = Wire.text(result, 'id');
        const query = Wire.text(Wire.object(result, 'target'), 'query');
        if ((id && id !== record.id) || (query && query !== 'manager=' + encodeURIComponent(owner.manager))) continue;
        const state = Wire.text(result, 'state');
        if (!['pending', 'unknown', 'done', 'failed'].includes(state)) continue;
        if (record.state !== state || (state === 'unknown' && record.requiresReceipt)) {
          await journal.finish(record, state, current);
        }
        if (state === 'unknown' && current()) unknown.push(record);
      } catch (error) {
        if (error instanceof HttpFailure && error.status === 404 && reviewable()) unknown.push(record);
      }
    }
    if (valid()) owner.client.unresolvedWrites = journal.blocked();
    return unknown;
  }

  async refresh(owner: GroupOwner): Promise<boolean> {
    if (!this.current(owner) || this.busy) return false;
    const seq = ++this.readSequence, roster = owner.client.rosterMembershipRead;
    roster?.trackPublications();
    const before = new Map<string, string>();
    for (const row of owner.client.conversations) {
      const key = membershipKey(owner, row);
      if (key) before.set(key, row.raw);
    }
    const valid = (): boolean => this.current(owner) && seq === this.readSequence;
    try {
      const unknown: MutationRecord[] = owner.repo.mutations?.blocked().length ? await this.groupReceipts(owner, valid) : [];
      if (!valid()) return false;
      const result = await owner.request(groupSettingsPath, 'GET', {}, valid);
      if (!valid()) return false;
      const manager = Wire.text(result, 'manager');
      if (manager && manager !== owner.manager) throw new Error('request_updated');
      const snapshot = readConversationGroups(result);
      if (owner.manager) this.acceptMembership(owner, before, result, snapshot.supported, roster);
      this.groups = snapshot.groups;
      this.supported = snapshot.supported;
      this.loadFailed = false;
      if (!snapshot.supported) this.editor = undefined;
      // This read follows the receipt check. It authorizes a new compare-and-set,
      // never a claim that the earlier mutation succeeded.
      const journal = owner.repo.mutations;
      if (journal && snapshot.supported && manager === owner.manager && unknown.length > 0) {
        for (const record of unknown) {
          if (!valid()) return false;
          await journal.acknowledge(record.id, () => valid() && journal.record(record.id) === record);
        }
        if (!valid()) return false;
        owner.client.unresolvedWrites = journal.blocked();
      }
      return true;
    } catch (_) {
      if (valid()) { this.loadFailed = true; this.supported = false; }
      return false;
    }
  }

  /** The group GET owns membership, not roster identity, order or any other conversation fields. */
  private acceptMembership(owner: GroupOwner, before: Map<string, string>, result: Record<string, Object>, complete: boolean,
    roster?: RosterMembershipRead): void {
    const membership = new Map<string, string[]>(), defaultMachine = Wire.text(result, 'machine_id');
    for (const item of Wire.rows(result, 'conversations')) {
      const manager = Wire.text(item, 'manager') || Wire.text(item, 'manager_id');
      const machine = Wire.text(item, 'machine_id') || defaultMachine, session = Wire.text(item, 'session_id');
      if (!machine || !session || (manager && manager !== owner.manager)) continue;
      const tags = reportedTags(item, complete);
      if (tags) membership.set(memberKey(owner.client.profile.id, owner.manager, machine, session), tags);
    }
    if (!membership.size) return;
    const client = owner.client, waiting = new Set(membership.keys());
    let changed = false;
    const rows = client.conversations.map(row => {
      const key = membershipKey(owner, row), next = membership.get(key), original = before.get(key);
      if (!next) return row;
      waiting.delete(key);
      // The overlapping roster may have published between dispatch and reply. That is not a later local edit.
      if (!roster?.didPublish(row) && (original === undefined ||
          !tagsStillMatch(row, original) && !sameTags(reportedTags(row.readData(), true), next))) return row;
      roster?.observe(key, next);
      const updated = withConversationTags(row, next);
      if (updated !== row) changed = true;
      return updated;
    });
    // A cold roster can still introduce this row. Remember its tags without creating or reviving the chat.
    if (roster) for (const key of waiting) roster.observe(key, membership.get(key)!);
    if (changed) client.conversations = rows;
  }

  current(owner: GroupOwner | undefined): boolean { return !!owner && owner === this.owner && owner.active(); }

  editable(owner: GroupOwner | undefined): boolean {
    return this.current(owner) && this.supported && !!owner?.manager && owner.client.viewerRole === 'full';
  }

  actionSnapshot(): GroupActionSnapshot | undefined {
    const owner = this.owner;
    return owner && this.editable(owner) && !this.busy ? makeGroupActionSnapshot(owner, this.groups) : undefined;
  }

  chatRow(owner: GroupOwner, target: ChatActionTarget): ResourceRow | undefined {
    if (!this.current(owner) || owner.client !== target.client || owner.generation !== target.generation ||
        owner.scope !== target.scope || !target.membership) return undefined;
    const client = owner.client, id = target.session, config = Wire.parse(client.sidebarConfig);
    if (id === client.mainId || id === Wire.text(config, 'background_supervisor') || Wire.strings(config, 'leaders').includes(id)) return undefined;
    this.indexRows(client.conversations);
    const matches = this.rowsBySession.get(id) || [];
    if (matches.length !== 1) return undefined;
    const row = matches[0], data = row.readData();
    return membershipKey(owner, row) === target.membership && !Wire.bool(data, 'archived') &&
      !Wire.bool(data, 'deleted') && Wire.text(data, 'origin').trim() !== 'aside' ? row : undefined;
  }

  tags(row: ResourceRow): string[] {
    const pending = this.owner && this.pendingTags.size ? this.pendingTags.get(membershipKey(this.owner, row)) : undefined;
    return pending || Wire.strings(row.readData(), 'tags');
  }

  private async write(snapshot: GroupActionSnapshot, path: string, method: string, body: Record<string, Object>,
    groups: ConversationGroup[], tags: Map<string, string[]>, admit: () => boolean): Promise<string> {
    const owner = snapshot.owner;
    if (!this.editable(owner) || this.busy || !admit()) return 'request_updated';
    if (owner.client.operationBlocked(path)) {
      // A pending receipt can turn unknown after the last sidebar bind. Recheck
      // on explicit intent, but never dispatch using the pre-refresh snapshot.
      if (owner.repo.mutations?.blocked().some((r: MutationRecord) => r.path === path &&
        (r.state === 'unknown' || r.confirmedPending))) {
        await this.refresh(owner);
        if (!this.current(owner) || !owner.client.operationBlocked(path)) return 'request_updated';
      }
      return 'pending_action';
    }
    // The pre-optimistic display is only a rollback target, never the write precondition.
    const previous = this.groups;
    const operationId = generateClientUuidV4();
    const originalRows = new Map<string, string>();
    if (tags.size) for (const row of owner.client.conversations) {
      const key = membershipKey(owner, row);
      if (tags.has(key)) originalRows.set(key, row.raw);
    }
    const requestSequence = ++this.readSequence;
    this.groups = groups;
    this.pendingTags = tags;
    this.busy = true;
    const valid = (): boolean => this.editable(owner) && this.readSequence === requestSequence && admit();
    try {
      const acknowledged = (result: Record<string, Object>): boolean =>
        result['ok'] === true && typeof result['changed'] === 'boolean' &&
        result['state'] !== 'pending' && result['state'] !== 'unknown' && result['delivered'] !== 'unknown';
      // Every route compares the exact ordered snapshot that produced the rendered action. Keep an explicit [] when empty.
      body['expected_conversation_groups'] = snapshot.groups;
      const answer = await owner.request(path, method, body, valid, acknowledged, operationId);
      if (!this.current(owner) || this.readSequence !== requestSequence) return 'request_updated';
      if (!acknowledged(answer)) throw new Error('result_unknown');
      if (tags.size || path === groupRenamePath) {
        // A receipt never supplies replacement tags for a roster read. Reconcile on the next bind, even for an
        // apparently empty rename: a peer may have tagged a chat we have not seen yet.
        this.seenRevision = -1;
        const roster = owner.client.rosterMembershipRead;
        if (roster) for (const key of tags.keys()) roster.forget(key);
        if (tags.size && answer['changed'] === true) {
          let changed = false;
          const rows = owner.client.conversations.map(row => {
            const key = membershipKey(owner, row), next = tags.get(key), original = originalRows.get(key);
            if (!next || original === undefined || !tagsStillMatch(row, original)) return row;
            const updated = withConversationTags(row, next);
            if (updated !== row) changed = true;
            return updated;
          });
          if (changed) owner.client.conversations = rows;
        }
      }
      return '';
    } catch (problem) {
      if (!this.current(owner) || this.readSequence !== requestSequence) return 'request_updated';
      this.groups = previous;
      const data = problem as Object as Record<string, Object>;
      const status = Wire.number(data, 'status');
      const code = Wire.text(data, 'code', (problem as Error).message);
      // A journal refusal happens before this request reaches the transport, even when the earlier result is unknown.
      if (code === 'pending_action') return 'pending_action';
      const uncertain = code === 'result_unknown' || data['resultUnknown'] === true || data['resultPending'] === true;
      const conflict = code === 'configuration_conflict' || code === 'groups_changed' || code === 'conversation_groups_changed';
      // Refresh the display on the next sidebar bind, never as input to this operation or an automatic retry.
      if (uncertain || conflict || status === 409 || status === 404) this.seenRevision = -1;
      if (uncertain) return 'result_unknown';
      if (status === 401 || status === 403) return 'permission_denied';
      if (code === 'request_updated' || conflict) return 'request_updated';
      if (status === 409) {
        const wire = Wire.parse(Wire.text(data, 'rawBody'));
        // Older services put both duplicate-name and snapshot refusals under the generic conflict code.
        const detail = Wire.text(wire, 'error') || Wire.text(data, 'userMessage');
        if (detail.toLowerCase().includes('conversation groups changed')) return 'request_updated';
        if (path === groupRenamePath && (code === 'group_exists' || code === 'conversation_group_exists' ||
            (code === 'conflict' && !!detail && detail.toLowerCase() !== 'conflict'))) return 'conversation_groups_name_taken';
        return 'request_updated';
      }
      if (path === groupRenamePath && status === 404) return 'conversation_groups_missing';
      return 'conversation_groups_save_failed';
    } finally {
      if (this.current(owner) && this.readSequence === requestSequence) {
        this.pendingTags = new Map();
        this.busy = false;
      }
    }
  }

  private save(snapshot: GroupActionSnapshot, groups: ConversationGroup[]): Promise<string> {
    return this.write(snapshot, groupSettingsWritePath, 'PUT', { 'conversation_groups': groups }, groups, new Map(), () => true);
  }

  async step(snapshot: GroupActionSnapshot, tag: string, delta: -1 | 1): Promise<string> {
    const index = snapshot.groups.findIndex(group => group.tag === tag), to = index + delta;
    if (index < 0 || to < 0 || to >= snapshot.groups.length) return 'request_updated';
    const next = snapshot.groups.slice();
    next.splice(to, 0, next.splice(index, 1)[0]);
    return this.save(snapshot, next);
  }

  async ungroup(snapshot: GroupActionSnapshot, tag: string): Promise<string> {
    if (!snapshot.groups.some(group => group.tag === tag)) return 'conversation_groups_missing';
    return this.save(snapshot, snapshot.groups.filter(group => group.tag !== tag));
  }

  /** Undo compares the exact post-Ungroup list and restores its original order/colors, not today's list. */
  async restore(original: GroupActionSnapshot, removed: string): Promise<string> {
    if (!original.groups.some(group => group.tag === removed)) return 'request_updated';
    const after = makeGroupActionSnapshot(original.owner, original.groups.filter(group => group.tag !== removed));
    return this.save(after, original.groups);
  }

  async recolor(snapshot: GroupActionSnapshot, tag: string, color: GroupColor): Promise<string> {
    if (!GROUP_COLORS.includes(color) || !snapshot.groups.some(group => group.tag === tag)) return 'conversation_groups_missing';
    return this.save(snapshot, recoloredGroupSnapshot(snapshot, tag, color).groups);
  }

  async move(snapshot: GroupActionSnapshot, target: ChatActionTarget, raw: string, newColor?: GroupColor): Promise<string> {
    const owner = snapshot.owner, row = this.chatRow(owner, target), tag = raw.trim();
    if (!row || !this.editable(owner)) return 'request_updated';
    const creating = newColor !== undefined;
    const exists = snapshot.groups.some(group => group.tag === tag);
    if (creating && exists) return 'conversation_groups_name_taken';
    if (creating && snapshot.groups.length >= GROUPS_MAX) return 'conversation_groups_full';
    if (creating && (!GROUP_COLORS.includes(newColor!) || groupNameError(tag))) return groupNameError(tag) || 'request_updated';
    if (!creating && tag && !exists) return 'conversation_groups_missing';
    const tags = movedConversationTags(this.tags(row), snapshot.groups, tag);
    if (!tags) return 'conversation_groups_tags_full';
    const next = creating ? snapshot.groups.concat([makeConversationGroup(tag, newColor!)]) : snapshot.groups;
    const body = Wire.payload(['group'], [tag]);
    if (creating) body['color'] = newColor!;
    const pending = new Map<string, string[]>();
    pending.set(membershipKey(owner, row), tags);
    return this.write(snapshot, groupSettingsPath + '/conversations/' + encodeURIComponent(target.session) + '/group',
      'PUT', body, next, pending, () => !!this.chatRow(owner, target));
  }

  async rename(snapshot: GroupActionSnapshot, from: string, raw: string): Promise<string> {
    const owner = snapshot.owner, to = raw.trim(), invalid = groupNameError(to);
    if (invalid) return invalid;
    if (!this.editable(owner)) return 'request_updated';
    if (!snapshot.groups.some(group => group.tag === from)) return 'conversation_groups_missing';
    if (from === to) return '';
    if (snapshot.groups.some(group => group.tag === to)) return 'conversation_groups_name_taken';
    const groups = snapshot.groups.map((group): ConversationGroup => group.tag === from ? makeConversationGroup(to, group.color) : group);
    const pending = new Map<string, string[]>();
    for (const row of owner.client.conversations) {
      const key = membershipKey(owner, row);
      if (!key) continue;
      const tags = this.tags(row);
      if (tags.includes(from)) pending.set(key, Array.from(new Set(tags.map(tag => tag === from ? to : tag))));
    }
    return this.write(snapshot, groupRenamePath, 'POST', Wire.payload(['from', 'to'], [from, to]), groups, pending, () => true);
  }

  async create(snapshot: GroupActionSnapshot, raw: string, color: GroupColor): Promise<string> {
    const tag = raw.trim(), invalid = groupNameError(tag);
    if (invalid) return invalid;
    if (!GROUP_COLORS.includes(color)) return 'request_updated';
    if (snapshot.groups.some(group => group.tag === tag)) return 'conversation_groups_name_taken';
    if (snapshot.groups.length >= GROUPS_MAX) return 'conversation_groups_full';
    return this.save(snapshot, snapshot.groups.concat([makeConversationGroup(tag, color)]));
  }
}
