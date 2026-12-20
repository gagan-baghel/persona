import { catalogModelName } from '../core/ModelDisplay';
import { normalizeDirectoryInput } from '../core/NewAgentStart';
import { launcherModelLabel } from '../core/ModelLabel';
import {
  CLAUDE_EFFORT_LEVELS,
  DRIVER_FAMILY_CODEX,
  DRIVER_FAMILY_TRAEX,
  extractDriverDescriptor,
  resolveDriver,
  resolveDriverDisplayTitle
} from '../core/DriverDescriptor';
import type { DriverDescriptorWire } from '../core/DriverDescriptor';
import type { ClientModel } from './ClientModel';
import type { HttpFailure } from '../platform/HubTransport';
import { Wire } from './Wire';

const START_EFFORTS: string[] = CLAUDE_EFFORT_LEVELS.slice();

export function typedAgentDirectory(input:string,current:string):string {
  const path = normalizeDirectoryInput(input);
  if (!path || path.startsWith('/') || path === '~' || path.startsWith('~/') || /^[A-Za-z]:[\\/]/.test(path) || path.startsWith('\\\\')) return path;
  if (!current) return '~/' + path;
  if (current.includes('\\') && !current.includes('/')) return current.replace(/\\+$/,'') + '\\' + path;
  return current.replace(/\/+$/,'') + '/' + path;
}

function startsNativeOmp(launcher: Record<string, Object>): boolean {
  const runtime = Wire.text(launcher,'agent_type') || Wire.text(launcher,'agent');
  const source = Wire.text(launcher,'source');
  return Wire.text(launcher,'name') === 'omp' && ['', 'zshrc', 'path', 'builtin'].includes(source) && (!runtime || runtime === 'omp');
}

// Providers with their own start modes can only offer efforts from the selected model.
export function providerStartModes(launcher: Record<string, Object>): boolean {
  const agent = Wire.text(launcher,'agent');
  return startsNativeOmp(launcher) || Wire.strings(launcher,'permission_modes').length > 0 ||
    Wire.text(launcher,'source') === 'paseo' && !!agent && !['claude','codex'].includes(agent);
}

export class LaunchChoice {
  aliases: string[] = [];
  isDefault: boolean = false;
  id: string;
  title: string;
  detail: string;
  disabled: boolean;
  description: string;
  constructor(id: string, title: string, detail: string = '', disabled: boolean = false, description: string = '', isDefault: boolean = false) {
    this.id = id; this.title = title; this.detail = detail; this.disabled = disabled; this.description = description; this.isDefault = isDefault;
  }
}
export function builtinLauncherTitle(
  name: string,
  displayName: string = '',
  descriptor?: DriverDescriptorWire | Record<string, Object>
): string {
  return resolveDriverDisplayTitle({
    launcher: name,
    displayName,
    driver: descriptor
  }, 'launcher');
}

export function launchModelName(id: string, name: string): string {
  return catalogModelName(id, name);
}

export function recentLaunchDirectories(value: Record<string,Object>): LaunchChoice[] {
  return Wire.rows(value,'recent').filter((item:Record<string,Object>) => !!Wire.text(item,'path'))
    .map((item:Record<string,Object>) => new LaunchChoice(Wire.text(item,'path'),
      Wire.text(item,'name') || Wire.text(item,'path').split('/').pop() || Wire.text(item,'path'),
      Wire.text(item,'path'),false,Wire.text(item,'last_used')));
}

export interface AgentSetupCoreHooks {
  projectRecents?: (input: string) => string;
}

let agentSetupCoreHooks: AgentSetupCoreHooks = {};

/** Binds optional native Rust projection hook (`coreProjectRecents`) into `AgentLaunchChoices`. */
export function bindAgentSetupCoreHooks(hooks: AgentSetupCoreHooks): void {
  const next: AgentSetupCoreHooks = {};
  if (hooks.projectRecents) next.projectRecents = hooks.projectRecents;
  agentSetupCoreHooks = next;
}

interface AgentSetupWireRecord {
  machine: string;
  cwd: string;
  launcher: string;
  model: string;
  agent_type: string;
  mode: string;
  effort: string;
  at: string;
}

interface AgentSetupRecordInput {
  before: AgentSetupWireRecord[];
  setup: AgentSetupWireRecord;
}

interface AgentSetupRecentsRequest {
  domain: string;
  operation: string;
  input: AgentSetupRecordInput;
}

function unwrapAgentSetupRecents(raw: string): Record<string, Object> | undefined {
  if (!raw) return undefined;
  let parsed: Object;
  try {
    parsed = JSON.parse(raw) as Object;
  } catch (_) {
    return undefined;
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return undefined;
  const record = parsed as Record<string, Object>;
  if (Wire.has(record, 'Err')) return undefined;
  if (Wire.has(record, 'Ok')) {
    const inner = record['Ok'];
    if (!inner || typeof inner !== 'object' || Array.isArray(inner)) return undefined;
    return inner as Record<string, Object>;
  }
  return record;
}

function toCoreRecentSetupPayload(item: RecentAgentSetup): AgentSetupWireRecord {
  return {
    machine: item.machine,
    cwd: item.cwd,
    launcher: item.launcher,
    model: item.model,
    agent_type: '',
    mode: item.tree,
    effort: item.effort,
    at: item.preset
  };
}

export class RecentAgentSetup {
  machine: string = '';
  cwd: string = '';
  tree: string = '';
  launcher: string = '';
  model: string = '';
  effort: string = '';
  preset: string = '';
  get key(): string { return JSON.stringify([this.machine,this.cwd,this.tree,this.launcher,this.model,this.effort]); }
}
export function loadAgentSetups(raw: string): RecentAgentSetup[] {
  return Wire.rows(Wire.parse(raw),'entries').slice(0,8).map((v:Record<string,Object>) => {
    const s = new RecentAgentSetup();
    s.machine = Wire.text(v,'machine'); s.cwd = Wire.text(v,'cwd'); s.tree = Wire.text(v,'tree');
    s.launcher = Wire.text(v,'launcher'); s.model = Wire.text(v,'model'); s.effort = Wire.text(v,'effort'); s.preset = Wire.text(v,'preset');
    return s;
  }).filter((s:RecentAgentSetup) => !!s.machine);
}
export function rememberAgentSetup(previous: RecentAgentSetup[], item: RecentAgentSetup): RecentAgentSetup[] {
  const hook = agentSetupCoreHooks.projectRecents;
  if (hook) {
    try {
      const request: AgentSetupRecentsRequest = {
        domain: 'recent_setups',
        operation: 'record',
        input: {
          before: previous.map(toCoreRecentSetupPayload),
          setup: toCoreRecentSetupPayload(item)
        }
      };
      const payload = JSON.stringify(request);
      const projected = unwrapAgentSetupRecents(hook(payload));
      if (projected && Array.isArray(projected['after'])) {
        const byKey = new Map<string, RecentAgentSetup>();
        for (let i = 0; i < previous.length; i++) {
          if (!byKey.has(previous[i].key)) byKey.set(previous[i].key, previous[i]);
        }
        const entries = projected['after'] as Object[];
        const result: RecentAgentSetup[] = [];
        for (let i = 0; i < entries.length && result.length < 8; i++) {
          if (i === 0) {
            result.push(item);
            continue;
          }
          const rec = Wire.record(entries[i]);
          const key = JSON.stringify([
            Wire.text(rec, 'machine'),
            Wire.text(rec, 'cwd'),
            Wire.text(rec, 'mode'),
            Wire.text(rec, 'launcher'),
            Wire.text(rec, 'model'),
            Wire.text(rec, 'effort')
          ]);
          const existing = byKey.get(key);
          if (existing) {
            result.push(existing);
          } else {
            const reconstructed = new RecentAgentSetup();
            reconstructed.machine = Wire.text(rec, 'machine');
            reconstructed.cwd = Wire.text(rec, 'cwd');
            reconstructed.tree = Wire.text(rec, 'mode');
            reconstructed.launcher = Wire.text(rec, 'launcher');
            reconstructed.model = Wire.text(rec, 'model');
            reconstructed.effort = Wire.text(rec, 'effort');
            reconstructed.preset = Wire.text(rec, 'at');
            result.push(reconstructed);
          }
        }
        return result;
      }
    } catch (_) {}
  }
  return [item].concat(previous.filter((v:RecentAgentSetup) => v.key !== item.key)).slice(0,8);
}

// The picker can outlive a machine change while the node is answering. Keep reads bound to
// their original machine, owner and connection generation; a delayed reply cannot repoint Start.
@ObservedV2
export class AgentLaunchChoices {
  @Trace loading: boolean = false;
  @Trace error: string = '';
  @Trace path: string = '';
  @Trace parent: string = '';
  @Trace directories: LaunchChoice[] = [];
  @Trace recentDirectories: LaunchChoice[] = [];
  @Trace attemptedFolder: string = '';
  private folderOwner: ClientModel | undefined = undefined;
  private folderContext: string = '';
  @Trace models: LaunchChoice[] = [];
  @Trace locked: string = '';
  @Trace acceptsTypedModel: boolean = false;
  @Trace effortNames: string[] = [];
  @Trace private effortListKnown: boolean = false;
  @Trace private modelData: Record<string,Object>[] = [];
  private revision: number = 0;

  clear(): void {
    this.folderOwner = undefined; this.folderContext = ''; this.attemptedFolder = '';
    this.revision++; this.loading = false; this.error = ''; this.path = ''; this.parent = '';
    this.directories = []; this.recentDirectories = []; this.models = []; this.locked = ''; this.effortNames = []; this.effortListKnown = false; this.modelData = []; this.acceptsTypedModel = false;
  }
  cancelRead(): void { this.revision++; this.loading = false; }
  private resetFolder():void { this.path = ''; this.parent = ''; this.directories = []; this.recentDirectories = []; }
  private folderAccessDenied(error:HttpFailure):boolean {
    return error.status === 401 || error.status === 403 || ['permission_denied','unauthorized','forbidden'].includes(error.code || error.message);
  }
  async folder(owner:ClientModel,machine:string,path:string): Promise<void> {
    const rev = ++this.revision, epoch = owner.connectionGeneration(), scope = owner.scope();
    const context = JSON.stringify([scope,epoch,machine]);
    const valid = (): boolean => this.revision === rev && owner.owns(epoch,scope);
    if (owner !== this.folderOwner || context !== this.folderContext) this.resetFolder();
    const requested = typedAgentDirectory(path,this.path);
    this.folderOwner = owner; this.folderContext = context; this.attemptedFolder = requested;
    this.loading = true; this.error = '';
    const read = (target:string):Promise<Record<string,Object>> =>
      owner.repo().call('/api/v1/machines/' + encodeURIComponent(machine) + '/dirs?path=' + encodeURIComponent(target.trim()));
    try {
      let value:Record<string,Object>;
      try {
        value = await read(requested);
      } catch (error) {
        if (!valid()) return;
        const status = (error as HttpFailure).status;
        this.error = 'phone_directory_read_failed';
        if (this.folderAccessDenied(error as HttpFailure)) { this.resetFolder(); return; }
        // If the initial saved folder is gone, ask the same machine for its home listing.
        if (this.path || !requested || ![400,404,422,500,502].includes(status)) return;
        value = await read('');
      }
      if (!valid()) return;
      const resolved = Wire.text(value,'path');
      if (!resolved) throw new Error('phone_directory_read_failed');
      this.path = resolved; this.parent = Wire.text(value,'parent');
      this.directories = Wire.rows(value,'entries').filter((v:Record<string,Object>) => !!Wire.text(v,'path'))
        .map((v:Record<string,Object>) => new LaunchChoice(Wire.text(v,'path'),Wire.text(v,'name') || Wire.text(v,'path'),Wire.bool(v,'is_git') ? 'Git' : ''));
      this.recentDirectories = recentLaunchDirectories(value);
    } catch (error) {
      if (valid()) {
        this.error = 'phone_directory_read_failed';
        if (this.folderAccessDenied(error as HttpFailure)) this.resetFolder();
      }
    } finally {
      if (this.revision === rev) {
        if (!owner.owns(epoch,scope)) this.resetFolder();
        this.loading = false;
      }
    }
  }
  async loadModels(owner:ClientModel,machine:string,launcher:string,refresh:boolean=false): Promise<void> {
    this.clear();
    if (!launcher) return;
    const rev = this.revision, scope = owner.scope(), epoch = owner.connectionGeneration();
    const valid = (): boolean => rev === this.revision && owner.owns(epoch,scope);
    this.loading = true;
    try {
      const value = await owner.repo().call('/api/v1/machines/' + encodeURIComponent(machine) + '/launchers/' +
        encodeURIComponent(launcher) + '/models?purpose=agent.new' + (refresh ? '&refresh=1' : ''));
      if (!valid()) return;
      this.locked = Wire.text(value,'locked');
      const modelDriver = extractDriverDescriptor(value);
      const modelPolicy = Wire.text(value, 'model_policy').trim().toLowerCase();
      const agent = Wire.text(value, 'agent');
      this.acceptsTypedModel = !this.locked && (
        modelPolicy === 'passthrough' ||
        (modelDriver ? (modelDriver.behaviors?.model_catalog === true || modelDriver.uses?.model_discovery === true) : false) ||
        ['claude','codex','pi','cursor','agy'].includes(agent)
      );
      this.modelData = Wire.rows(value,'models').filter((v:Record<string,Object>) => !!Wire.text(v,'id'));
      // Follow Default ("") stays first in the picker, while concrete default models (id !== "default")
      // remain individually pickable so users can pin a specific model across launcher default changes (#18912).
      this.models = this.modelData.filter((v:Record<string,Object>) => Wire.text(v,'id') !== 'default')
        .map((v:Record<string,Object>) => {
          const id = Wire.text(v,'id'), title = launchModelName(id,launcherModelLabel(v)), resolved = Wire.text(v,'resolved');
          const isDef = Wire.bool(v,'default') || Wire.bool(v,'is_default');
          const detail = [launcher, title !== id ? id : '', resolved && resolved !== id && resolved !== title ? '→ '+resolved : '']
            .filter((part:string) => !!part).join(' · ');
          const choice = new LaunchChoice(id,title,detail,false,Wire.text(v,'description'),isDef);
          choice.aliases = Wire.strings(v,'aliases');
          return choice;
        });
      this.updateEfforts('');
    } catch (_) { if (valid()) this.error = 'flow_models_offline'; }
    finally { if (valid()) this.loading = false; }
  }
  selectedModelId(id:string): string {
    return id === 'default' ? '' : id;
  }
  listsModel(id:string):boolean {
    return this.modelData.some((m:Record<string,Object>) => Wire.text(m,'id') === id || Wire.strings(m,'aliases').includes(id));
  }
  hasCatalogModel():boolean {
    return this.modelData.some((m:Record<string,Object>) => Wire.text(m,'id') !== 'default' && !Wire.bool(m,'custom'));
  }
  modelPresentation(picked: string, configured: string, launcher: Record<string,Object>, explicitlyChosen: boolean,
    word: (key:string) => string): LaunchChoice {
    const title = word('phone_start_default_model');
    if (this.locked) return new LaunchChoice('',title,this.locked);
    if (picked) {
      const model = this.modelData.find((item:Record<string,Object>) => Wire.text(item,'id') === picked);
      const display = launchModelName(picked,model ? launcherModelLabel(model) : picked);
      const resolved = model ? Wire.text(model,'resolved') : '';
      let detail = '';
      if (!model || Wire.bool(model,'custom')) {
        detail = !model && display !== picked ? word('phone_start_typed_model_id').replace('{id}',picked) : word('phone_start_typed_model');
      } else {
        detail = [display !== picked ? picked : '',resolved && resolved !== picked && resolved !== display ? '→ '+resolved : '']
          .filter((part:string) => !!part).join(' ');
      }
      return new LaunchChoice(picked,display,detail);
    }
    if (configured && (!explicitlyChosen || !startsNativeOmp(launcher))) {
      return new LaunchChoice('',title,word('phone_start_configured_model').replace('{model}',launchModelName(configured,configured)));
    }
    const def = this.modelData.find((item:Record<string,Object>) => Wire.bool(item,'is_default') || Wire.bool(item,'default'));
    if (!def) return new LaunchChoice('',title,word('flow_use_default'));
    const resolved = Wire.text(def,'resolved');
    return new LaunchChoice('',title,resolved ? launchModelName(resolved,resolved) : launchModelName(Wire.text(def,'id'),launcherModelLabel(def)));
  }
  defaultModelName():string {
    const model = this.modelData.find((m:Record<string,Object>) => Wire.bool(m,'is_default') || Wire.bool(m,'default'));
    return model ? launchModelName(Wire.text(model,'id'),Wire.text(model,'name')) : '';
  }
  updateEfforts(id:string): void {
    const model = id ? this.modelData.find((m:Record<string,Object>) => Wire.text(m,'id') === id) :
      this.modelData.find((m:Record<string,Object>) => Wire.bool(m,'is_default') || Wire.bool(m,'default'));
    this.effortListKnown = !!model && !Wire.bool(model,'custom');
    const reported = model ? Wire.strings(model,'efforts') : [];
    this.effortNames = START_EFFORTS.filter((level:string) => reported.includes(level));
  }
  startEfforts(launcher: Record<string,Object>): string[] {
    const runtime = Wire.text(launcher,'agent_type') || Wire.text(launcher,'agent');
    const driver = extractDriverDescriptor(launcher);
    const resolved = resolveDriver({ agent: runtime, launcher: Wire.text(launcher, 'name'), driver });
    if (startsNativeOmp(launcher) || resolved.family === DRIVER_FAMILY_TRAEX && ['', 'zshrc'].includes(Wire.text(launcher,'source'))) return [];
    if (resolved.family === DRIVER_FAMILY_CODEX && Wire.strings(launcher,'permission_modes').length === 0) return [];
    if (this.effortListKnown) return this.effortNames;
    if (driver) {
      if (resolved.effortLevels.length > 0) {
        return START_EFFORTS.filter((level: string) => (resolved.effortLevels as readonly string[]).includes(level));
      }
      return [];
    }
    return providerStartModes(launcher) ? [] : START_EFFORTS;
  }
}
