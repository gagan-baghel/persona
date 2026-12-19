import { ClientModel } from './ClientModel';
import { Wire } from './Wire';
import { segment } from './HubRepository';
import { HARMONY_VIEW_UI_VERSION } from '../core/SurfaceStream';

const INBOX_SOURCE_OPTIONS_ENDPOINT: string = '/api/v1/inbox/sources';

export interface InboxSourceVisibility {
  lark: boolean;
  mail: boolean;
}

/** Canonical wire option parsed from `GET /api/v1/inbox/sources` (`source_options`). */
export class InboxSourceChoiceEntry {
  source: string;
  sourceLabel: string;
  name: string;

  constructor(source: string, sourceLabel: string = '', name: string = '') {
    this.source = (source || '').trim();
    this.sourceLabel = (sourceLabel || '').trim();
    this.name = (name || '').trim();
  }

  key(): string {
    return this.source + '\u0000' + this.sourceLabel;
  }

  displayLabel(): string {
    return this.name || this.sourceLabel || this.source;
  }

  matches(source: string, sourceLabel: string = ''): boolean {
    return this.source === (source || '').trim() && this.sourceLabel === (sourceLabel || '').trim();
  }
}

/** Core-computed retained item presence parsed from `stored_sources` (`presence.json`). */
export class InboxStoredSourcesState {
  known: boolean;
  lark: boolean;
  mail: boolean;

  constructor(known: boolean, lark: boolean, mail: boolean) {
    this.known = known;
    this.lark = lark;
    this.mail = mail;
  }
}

/** Parses `source_options` items while retaining entries with omitted `source_label` or `name`. */
function parseInboxSourceChoiceEntries(raw: Record<string, Object> | undefined): InboxSourceChoiceEntry[] {
  if (!raw) return [];
  const rows = Wire.rows(raw, 'source_options');
  const out: InboxSourceChoiceEntry[] = [];
  const seen = new Set<string>();
  for (const row of rows) {
    const entry = new InboxSourceChoiceEntry(
      Wire.text(row, 'source'),
      Wire.text(row, 'source_label'),
      Wire.text(row, 'name')
    );
    if (!entry.source) continue;
    const dedupeKey = entry.key();
    if (!seen.has(dedupeKey)) {
      seen.add(dedupeKey);
      out.push(entry);
    }
  }
  return out;
}

/** Parses `stored_sources` field; omitted/null defaults to `known: false` (preserving older-hub visibility). */
function parseInboxStoredSourcesState(raw: Record<string, Object> | undefined): InboxStoredSourcesState {
  if (!raw || !Wire.has(raw, 'stored_sources')) {
    return new InboxStoredSourcesState(false, true, true);
  }
  const inner = raw['stored_sources'];
  if (!inner || typeof inner !== 'object' || Array.isArray(inner)) {
    return new InboxStoredSourcesState(false, true, true);
  }
  const obj = inner as Record<string, Object>;
  return new InboxStoredSourcesState(true, Wire.bool(obj, 'lark'), Wire.bool(obj, 'mail'));
}

/** Combines live connector offers and `stored_sources` presence matching `spec/fixtures/inbox-sources/presence.json`. */
export function inboxStoredSourceVisibility(
  offers: InboxSourceVisibility,
  stored: InboxStoredSourcesState
): InboxSourceVisibility {
  if (!stored.known) {
    return { lark: true, mail: true };
  }
  return {
    lark: Boolean(offers.lark || stored.lark),
    mail: Boolean(offers.mail || stored.mail)
  };
}

export class InboxSourcesFrame {
  serial:number;
  graph:boolean;
  state:string;
  title:string;
  constructor(serial:number,graph:boolean,state:string,title:string) { this.serial=serial; this.graph=graph; this.state=state; this.title=title; }
}

/** The settings toolbar and system Back use the same stack as the manager-drawn pages. */
@ObservedV2
export class InboxSourcesNavigation {
  @Trace frames: InboxSourcesFrame[] = [];
  @Trace title: string = '';
  private serial: number = 0;

  reset(): void { this.frames = []; this.title = ''; this.push('', ''); }
  push(state:string, title:string, graph:boolean = false): void {
    if (this.frames.length >= 24) return;
    this.frames = this.frames.concat(new InboxSourcesFrame(++this.serial, graph, state, title));
    this.title = title;
  }
  current(): InboxSourcesFrame | undefined { return this.frames[this.frames.length-1]; }
  setTitle(serial:number,title:string):void {
    const top=this.current();
    if (!top || top.serial!==serial || !title || this.title===title) return;
    this.frames=this.frames.slice(0,-1).concat(new InboxSourcesFrame(serial,top.graph,top.state,title)); this.title=title;
  }
  back():boolean {
    if (this.frames.length < 2) return false;
    this.frames=this.frames.slice(0,-1); this.title=this.current()!.title; return true;
  }
}

export class InboxSourceGroup {
  entry:Record<string,Object>;
  sources:Record<string,Object>[];
  constructor(entry:Record<string,Object>,sources:Record<string,Object>[]) { this.entry=entry; this.sources=sources; }
}

@ObservedV2
export class InboxSourcesGraph {
  @Trace data: Record<string,Object> = {};
  @Trace filter: string = 'all';
  @Trace selected: string = '';
  @Trace loading: boolean = false;
  @Trace error: string = '';
  @Trace sourceOptions: InboxSourceChoiceEntry[] = [];
  @Trace storedSources: InboxStoredSourcesState = new InboxStoredSourcesState(false, true, true);
  private revision: number = 0;

  clear():void {
    this.revision++;
    this.data={};
    this.selected='';
    this.filter='all';
    this.loading=false;
    this.error='';
    this.sourceOptions=[];
    this.storedSources = new InboxStoredSourcesState(false, true, true);
  }
  sources():Record<string,Object>[] { return Wire.rows(this.data,'sources'); }
  item(kind:string,id:string):Record<string,Object> {
    return Wire.rows(this.data,kind).find((entry:Record<string,Object>)=>Wire.text(entry,'id')===id) || {};
  }
  destinations(row:Record<string,Object>):string[] { return Wire.strings(row,'to'); }
  matches(row:Record<string,Object>,filter:string):boolean {
    return filter==='all' || (filter==='idle' ? !Wire.bool(row,'reading') : this.destinations(row).includes(filter));
  }
  count(filter:string):number { return this.sources().filter((row:Record<string,Object>)=>this.matches(row,filter)).length; }
  groups():InboxSourceGroup[] {
    const owners=new Map<string,string>();
    for (const read of Wire.rows(this.data,'reads')) {
      const key=Wire.text(read,'id'); if (!owners.has(key)) owners.set(key,Wire.text(read,'extension'));
    }
    const groups:InboxSourceGroup[]=[], byOwner=new Map<string,InboxSourceGroup>();
    for (const entry of Wire.rows(this.data,'extensions')) {
      const group=new InboxSourceGroup(entry,[]); groups.push(group); byOwner.set(Wire.text(entry,'id'),group);
    }
    for (const source of this.sources()) {
      if (this.matches(source,this.filter)) byOwner.get(owners.get(Wire.text(source,'read')) || '')?.sources.push(source);
    }
    return groups.filter((group:InboxSourceGroup)=>group.sources.length>0);
  }
  async load(model:ClientModel):Promise<void> {
    const revision=++this.revision, generation=model.connectionGeneration(),scope=model.scope();
    const current=():boolean=>revision===this.revision && model.owns(generation,scope);
    this.error='';
    if (!model.connected || !model.features.includes('inbox_sources_graph')) { this.error='extension_ui_offline';return; }
    this.loading=true;
    try {
      const manager=model.profile.manager, suffix=manager ? '&manager='+segment(manager) : '';
      const next=await model.repo().call('/api/v1/subscriptions/-/graph?ui_version='+String(HARMONY_VIEW_UI_VERSION)+suffix);
      if (!current()) return;
      this.data=next;
      if (Wire.has(next, 'stored_sources')) {
        this.storedSources = parseInboxStoredSourcesState(next);
      }
      if (this.selected && !this.sources().some((source:Record<string,Object>)=>Wire.text(source,'id')===this.selected)) this.selected='';
    } catch (failure) {
      if (current() && !Object.keys(this.data).length) this.error='failed';
    } finally { if (current()) this.loading=false; }
  }

  async loadSourceOptions(model: ClientModel): Promise<InboxSourceChoiceEntry[]> {
    const revision = this.revision;
    const generation = model.connectionGeneration();
    const scope = model.scope();
    const current = (): boolean => revision === this.revision && model.owns(generation, scope);
    if (!model.connected) return [];
    try {
      const manager = model.profile.manager;
      const suffix = manager ? '?manager=' + segment(manager) : '';
      const raw = await model.repo().call(INBOX_SOURCE_OPTIONS_ENDPOINT + suffix);
      if (!current()) return [];
      const parsed = parseInboxSourceChoiceEntries(raw);
      this.sourceOptions = parsed;
      if (Wire.has(raw, 'stored_sources')) {
        this.storedSources = parseInboxStoredSourcesState(raw);
      }
      return parsed;
    } catch (_) {
      return [];
    }
  }
}
