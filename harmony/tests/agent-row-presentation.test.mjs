import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { herdrTabName } from '../entry/src/main/ets/core/SessionNaming.ts';
import { sessionNeedsYouTime } from '../entry/src/main/ets/core/NeedsYouTime.ts';

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.includes('/entry/src/main/ets/core/') && specifier.startsWith('./') && !/\.[a-z]+$/i.test(specifier))
      return { url: new URL(specifier + '.ts', context.parentURL).href, shortCircuit: true };
    if (context.parentURL?.includes('/entry/src/main/ets/models/') && specifier.startsWith('./') && !/\.[a-z]+$/i.test(specifier))
      return { url: new URL(specifier + '.ets', context.parentURL).href, shortCircuit: true };
    return next(specifier, context);
  },
  load(url, context, next) {
    if (!url.endsWith('.ets')) return next(url, context);
    const code = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*/g, '').replace(/@Trace\s+/g, '');
    return { format: 'module', source: stripTypeScriptTypes(code), shortCircuit: true };
  }
});
const { viewPhase, viewReason, viewStatusKey } = await import('../entry/src/main/ets/models/AgentViews.ets');
// The rows below carry the manager's view (Session.view); a row written without one reads as the hub's simplest
// translation of its state, standing in for the core fallback these source-level tests do not load.
const stubViews = { needs_you: { phase: 'needs_you', reason: { kind: 'terminal_dialog' }, counted: true, rank: 10 },
  working: { phase: 'working', reason: { kind: 'turn' }, rank: 30 }, idle: { phase: 'idle', reason: { kind: 'seen' }, rank: 40 } };
const displayView = (row) => {
  const data = JSON.parse(row.raw);
  if (data.view) return data.view;
  if (data.background_waiting) return { phase:'working', reason:{ kind:'background', waiting:true }, rank:22 };
  if (row.state === 'unread') return { phase:'done', reason:{ kind:'unread' }, rank:30 };
  return stubViews[row.state || data.state || data.status] || stubViews.idle;
};

const source = readFileSync(new URL('../entry/src/main/ets/components/AgentListPage.ets', import.meta.url), 'utf8');
const rowBindingSource = readFileSync(new URL('../entry/src/main/ets/models/RowBinding.ets', import.meta.url), 'utf8');
const rowBindingCode = stripTypeScriptTypes(rowBindingSource.replace(/@ObservedV2\s*/g, '').replace(/@Trace\s*/g, '').replace(/\bexport\s+/g, ''));
const { reconcileBoundRows } = new Function(rowBindingCode + '\nreturn { reconcileBoundRows };')();
const { agentFamilySummary, agentRowPreview, agentRowTone, runningSubagents } = await import('../entry/src/main/ets/core/AgentRowPreview.ts');
const { resolveAgentRowBrand, resolveDriverDisplayTitle } = await import('../entry/src/main/ets/core/DriverDescriptor.ts');

function block(start, name) {
  const body = source.indexOf('{', start);
  assert.ok(body >= 0, name + ' body');
  let depth = 1, quote = '', escaped = false, end = body + 1;
  for (; end < source.length && depth; end++) {
    const char = source[end];
    if (quote) {
      if (escaped) escaped = false;
      else if (char === '\\') escaped = true;
      else if (char === quote) quote = '';
    } else if (char === '"' || char === "'" || char === '`') quote = char;
    else if (char === '{') depth++;
    else if (char === '}') depth--;
  }
  assert.equal(depth, 0, name + ' closes');
  return source.slice(start, end);
}

function classCode(name) {
  const start = source.indexOf('@ObservedV2\nclass ' + name + ' {');
  assert.ok(start >= 0, name);
  return block(start, name).replace(/@ObservedV2\s*/g, '').replace(/@Trace\s*/g, '');
}

function methodCode(name) {
  const start = source.indexOf('  private ' + name + '(');
  assert.ok(start >= 0, name);
  return block(start, name);
}

const AgentRowPresentation = new Function('return ' + stripTypeScriptTypes(classCode('AgentRowPresentation')) + ';')();
const BoundAgentRow = new Function('AgentRowPresentation', 'return ' + stripTypeScriptTypes(classCode('BoundAgentRow')) + ';')(AgentRowPresentation);
const BoundAgentGroup = new Function('return ' + stripTypeScriptTypes(classCode('BoundAgentGroup')) + ';')();

function pageClass(wire, translate) {
  const familyClass = stripTypeScriptTypes(block(source.indexOf('class BoundAgentFamily {'), 'BoundAgentFamily'));
  const BoundAgentFamily = new Function('return ' + familyClass)();
  return new Function('BoundAgentRow', 'AgentRowPresentation', 'BoundAgentGroup', 'BoundAgentFamily', 'Wire', 'tr', 'Colors', 'reconcileBoundRows', 'sessionNeedsYouTime',
    'agentRowPreview', 'agentRowTone', 'runningSubagents', 'herdrTabName', 'agentFamilySummary', 'viewPhase', 'viewReason', 'viewStatusKey',
    'resolveAgentRowBrand', 'resolveDriverDisplayTitle',
    stripTypeScriptTypes('class Page {\n' + ['isRowSelected','syncRowBindings','syncFamilyBindings', 'bindAgentRows', 'updateAgentRowPresentation', 'rowTime', 'rowStatus', 'rowStatusColor', 'needsStatusLabel', 'rowPlace','rowSpoken','subagentLine','rowTitle']
      .map(methodCode).join('\n') + '\n}\n') + '\nreturn Page;')(
        BoundAgentRow, AgentRowPresentation, BoundAgentGroup, BoundAgentFamily, wire, translate,
        { needs: 'needs', working: 'working', unread: 'unread', danger: 'danger', secondary: 'secondary' }, reconcileBoundRows, sessionNeedsYouTime,
        agentRowPreview, agentRowTone, runningSubagents, herdrTabName, agentFamilySummary, viewPhase, viewReason, viewStatusKey,
        resolveAgentRowBrand, resolveDriverDisplayTitle);
}

function methodsClass(names, globals) {
  const keys = Object.keys(globals);
  return new Function(...keys, stripTypeScriptTypes('class Methods {\n' + names.map(methodCode).join('\n') + '\n}') + '\nreturn Methods;')(...keys.map((key) => globals[key]));
}

function row(raw, fields = {}) {
  const value = { raw: JSON.stringify(raw), detail: '', state: '', machine: '', path: '', manager: 'work', group: 'hub', kind: 'session', id: 's1', ...fields };
  value.key = () => JSON.stringify(value.group ? [value.group, value.kind, value.manager, value.machine, value.id] : [value.kind, value.manager, value.machine, value.id]);
  return value;
}

const family = {
  sessionDisplayView:displayView, familyView:displayView, relations: {root:()=>undefined,children:()=>[]},
  foldFamilies:()=>true, foldedChildren:()=>[], isPinned:()=>false, familyExpanded:()=>false, displayRows:group=>group.rows, familyState:row=>row.state
};
function fixture() {
  let parseCount = 0;
  const translations = { language: 'en', en: { just: 'just now', minute: 'm', hour: 'h', day: 'd' }, zh: { just: '现在', minute: '分', hour: '时', day: '天' } };
  const wire = {
    parse(raw) { parseCount++; return JSON.parse(raw); },
    text(data, key, fallback = '') { return typeof data[key] === 'string' ? data[key] : fallback; }
  };
  const translate = key => {
    const words = translations[translations.language];
    return key === 'agent_time_just_now' ? words.just : key === 'agent_time_minute_suffix' ? words.minute :
      key === 'agent_time_hour_suffix' ? words.hour : key === 'agent_time_day_suffix' ? words.day : key;
  };
  const page = new (pageClass(wire, translate))();
  page.workspace = { ...family, isMuted: () => false };
  page.mixedHubs = false;
  page.model = {
    directoryOwnerFor: () => ({ machineName: id => 'Computer ' + id }),
    groupName: () => 'Hub',
    shortPath: path => path.replace(/\\/g, '/').split('/').filter(Boolean).slice(-2).join('/')
  };
  return { page, translations, get parseCount() { return parseCount; } };
}

test('identity changes refresh selection without decoding an unchanged payload', () => {
  const context = fixture(), { page } = context;
  const value = row({ machine_id: 'raw-machine', session_id: 'raw-session', last_text: 'Same payload' });
  const bound = { identity: 'retained-binding', key: 'retained-key', value };
  const bindings = page.bindAgentRows([], [bound], true), binding = bindings[0];
  page.selectionVisible = true;
  page.workspace = { ...family, isMuted: () => false, selectedKey: binding.presentation.selectionKey };
  assert.equal(page.isRowSelected(binding), true);
  for (const [field, replacement] of [['group', 'other-hub'], ['kind', 'conversation'],
    ['manager', 'other-manager'], ['machine', 'other-machine'], ['session', 'other-session']]) {
    value[field] = replacement;
    assert.equal(page.bindAgentRows(bindings, [bound], true)[0], binding);
    const machine = value.machine || 'raw-machine', session = value.session || 'raw-session';
    assert.equal(binding.presentation.selectionKey, JSON.stringify([value.group, value.kind, value.manager, machine, session]));
    assert.equal(page.isRowSelected(binding), false, field + ' retires the old highlight');
    page.workspace.selectedKey = binding.presentation.selectionKey;
    assert.equal(page.isRowSelected(binding), true);
  }
  assert.equal(context.parseCount, 1);
  value.group = '';value.raw = '{}';value.session = '';
  page.bindAgentRows(bindings, [bound], true);
  page.workspace.selectedKey = binding.presentation.selectionKey;
  value.id = 'fallback-session';page.bindAgentRows(bindings, [bound], true);
  assert.equal(binding.presentation.selectionKey, JSON.stringify([value.kind,value.manager,value.machine,value.id]));
  assert.equal(page.isRowSelected(binding), false);
  assert.equal(context.parseCount, 2, 'changing only the fallback id does not decode again');
});
test('row binding resolves each displayed group once and derives place labels from the rows on screen', () => {
  const { page } = fixture();
  const first = row({}, { id: 'one', machine: 'first' });
  const peer = row({}, { id: 'two', machine: 'second' });
  const group = { id: 'state/working', rows: [] };
  let shown = [first, peer], calls = 0;
  page.workspace = { ...family, groups: [group], groupingMode: 'state', isMuted: () => false,
    displayRows: () => { calls++; return shown; } };
  Object.assign(page, { groupBindings: [], groupBindingSequence: 0 });
  Object.assign(page.model, { profile: { id: 'hub', manager: 'work' }, scope: () => 'hub/work' });
  page.syncRowBindings();
  assert.deepEqual([calls, page.mixedMachines, page.mixedHubs], [1, true, false]);
  shown = [first, row({}, { id: 'three', group: 'another', machine: 'first' })];
  page.syncRowBindings();
  assert.deepEqual([calls, page.mixedMachines, page.mixedHubs], [2, true, true]);
  shown = [];
  page.syncRowBindings();
  assert.deepEqual([calls, page.mixedMachines, page.mixedHubs], [3, false, false]);
});

test('same-key session changes move the native highlight through iOS group reconciliation',()=>{
 for(const groupingMode of ['state','machine','space']){
  const context=fixture(),{page}=context;
  const value=row({machine_id:'m1',session_id:'s1',last_text:'Same payload'},{machine:'m1',session:'s1'});
  const group={id:'machines',rows:[value]},workspace={...family,isMuted:()=>false,groupingMode,selectedKey:JSON.stringify(['hub','session','work','m1','s1']),
   groups:[group],visibleRows(){return this.groups.flatMap(item=>item.rows);}};
  Object.assign(page,{workspace,selectionVisible:true,groupBindings:[],rowBindingOwner:undefined,rowBindingScope:'',groupBindingSequence:0});
  page.model.profile={id:'hub',manager:'work'};page.model.scope=()=> 'hub/work';
  page.syncRowBindings();const binding=page.groupBindings[0].rows[0];
  assert.equal(page.isRowSelected(binding),true);assert.equal(context.parseCount,1);
  group.rows=[row(JSON.parse(value.raw),{machine:'m1',session:'s2'})];
  page.syncRowBindings();const refreshed=page.groupBindings[0].rows[0];
  assert.equal(refreshed,binding);assert.equal(page.isRowSelected(refreshed),false);
  workspace.selectedKey=JSON.stringify(['hub','session','work','m1','s2']);assert.equal(page.isRowSelected(refreshed),true);
  assert.equal(context.parseCount,1);
 }
});

test('projection decodes once, keeps BoundRow identity, and refreshes display fields for same-key raw updates', () => {
  const context = fixture(), { page } = context;
  const firstRow = row({ machine_id: 'm1', repo_root: '/work/persona', status: 'working', last_text: 'First',
    updated_at: new Date(Date.now() - 5 * 60_000).toISOString(), space_name: 'space' });
  const bound = { identity: '["session/m1/s1",0]', key: 'stable-bound-key', value: firstRow };
  const initial = page.bindAgentRows([], [bound], true);
  const presentationBinding = initial[0];
  const projection = presentationBinding.presentation;

  assert.equal(context.parseCount, 1);
  assert.equal(presentationBinding.bound, bound);
  assert.equal(presentationBinding.key, 'stable-bound-key');
  assert.equal(projection.recentContent, 'First');
  assert.equal(projection.status, 'working');
  assert.equal(projection.spaceName, 'space');
  assert.deepEqual(projection.metadata, ['Hub', 'Computer m1', 'work/persona', 'working', 'First']);
  assert.equal(projection.place, 'Computer m1', 'one Hub: the place line names only the computer');

  bound.value = row({ machine_id: 'm1', repo_root: '/other/project', status: 'needs_you', last_text: 'Changed',
    updated_at: new Date(Date.now() - 60_000).toISOString(), space_name: 'new-space' });
  const refreshed = page.bindAgentRows(initial, [bound], true);

  assert.equal(refreshed[0], presentationBinding);
  assert.equal(refreshed[0].bound, bound);
  assert.equal(refreshed[0].key, 'stable-bound-key');
  assert.equal(refreshed[0].presentation, projection);
  assert.equal(context.parseCount, 2);
  assert.equal(projection.recentContent, 'Changed');
  assert.equal(projection.status, 'needs_you');
  assert.equal(projection.spaceName, 'new-space');
  assert.deepEqual(projection.metadata, ['Hub', 'Computer m1', 'other/project', 'needs_you', 'Changed']);
  assert.equal(page.rowStatus(projection), 'needs_you');
  assert.equal(page.rowStatusColor(projection), 'needs');
});

test('time formatting reads the projected timestamp, follows locale changes, and does not decode raw data', () => {
  const context = fixture(), { page, translations } = context;
  const bound = { identity: 's1', key: 'stable-key', value: row({ status: 'unread', updated_at: new Date(Date.now() - 5 * 60_000).toISOString() }) };
  const binding = page.bindAgentRows([], [bound], true)[0];

  assert.equal(context.parseCount, 1);
  assert.equal(page.rowTime(binding.presentation), '5m');
  translations.language = 'zh';
  assert.equal(page.rowTime(binding.presentation), '5分');
  assert.equal(context.parseCount, 1);
});

test('full row binding decodes missing machine and session once and updates across iOS group changes', () => {
  const context = fixture(), { page } = context;
  const initialRow = row({ machine_id: 'm1', session_id: 's1', status: 'working', last_text: 'Current' });
  const group = { id: 'machines', rows: [initialRow] };
  const workspace = { ...family,
    isMuted: () => false, groupingMode: 'state', selectedKey: JSON.stringify(['hub', 'session', 'work', 'm1', 's1']),
    groups: [group], visibleRows() { return this.groups.flatMap(item => item.rows); }
  };
  page.model = {
    profile: { id: 'hub', manager: 'work' }, scope: () => 'hub/work',
    directoryOwnerFor: () => ({ machineName: id => 'Computer ' + id }),
    groupName: () => 'Hub', shortPath: path => path
  };
  page.workspace = workspace;
  page.groupBindings = [];
  page.groupBindings = [];
  page.rowBindingOwner = undefined;
  page.rowBindingScope = '';
  page.groupBindingSequence = 0;

  page.syncRowBindings();
  assert.equal(context.parseCount, 1, 'the active core group projects each row once');
  const flatProjection = page.groupBindings[0].rows[0].presentation;
  assert.equal(flatProjection.selectionKey, workspace.selectedKey);
  assert.equal(flatProjection.selectionKey, JSON.stringify(['hub', 'session', 'work', 'm1', 's1']));
  assert.equal(workspace.selectedKey === flatProjection.selectionKey, true);

  workspace.groupingMode = 'machine';
  page.syncRowBindings();
  assert.equal(context.parseCount, 1, 'switching groups preserves the existing projected row');
  const groupBinding = page.groupBindings[0].rows[0];
  assert.equal(groupBinding.presentation.selectionKey, workspace.selectedKey);
  assert.equal(workspace.selectedKey === groupBinding.presentation.selectionKey, true);

  group.rows = [row({ machine_id: 'm1', session_id: 's1', status: 'needs_you', last_text: 'Refreshed' })];
  page.syncRowBindings();
  assert.equal(context.parseCount, 2, 'same-key row data updates are projected once in the active mode');
  assert.equal(page.groupBindings[0].rows[0].presentation.selectionKey, workspace.selectedKey);
  assert.equal(page.groupBindings[0].rows[0].presentation.status, 'needs_you');

  workspace.groupingMode = 'space';
  page.syncRowBindings();
  assert.equal(context.parseCount, 2, 'switching back does not decode unchanged row data');
  assert.equal(page.groupBindings[0].rows[0].presentation.selectionKey, workspace.selectedKey);
  assert.equal(page.groupBindings[0].rows[0].presentation.recentContent, 'Refreshed');
  assert.equal(workspace.selectedKey === page.groupBindings[0].rows[0].presentation.selectionKey, true);
});

test('row rendering reads the projection instead of parsing ResourceRow data or recomputing workspace metadata', () => {
  const start = source.indexOf('  @Builder agentRow(');
  const end = source.indexOf('  @Builder searchControl()', start);
  assert.ok(start >= 0 && end > start);
  const render = source.slice(start, end);

  assert.match(render, /binding\.presentation\.place/);
  assert.match(render, /this\.rowSpoken\(binding\)/);
  assert.match(render, /binding\.presentation\.recentContent/);
  assert.match(render, /this\.rowTime\(binding\.presentation\)/);
  assert.match(render, /this\.isRowSelected\(binding\)/);
  const selection = methodCode('isRowSelected');
  assert.match(selection, /this\.workspace\.selectedKey === binding\.presentation\.selectionKey/);
  assert.doesNotMatch(selection, /\.data\(\)|Wire\.parse|workspace\.isSelected\(/);
  assert.doesNotMatch(render, /workspace\.isSelected\(/);
  assert.doesNotMatch(render, /\.data\(\)|Wire\.parse|rowMetadata\(/);

  const menuStart = source.indexOf('  @Builder rowMenu(');
  const menuEnd = source.indexOf('  @Builder groupHeader(', menuStart);
  const menu = source.slice(menuStart, menuEnd);
  assert.match(menu, /binding\.presentation\.spaceName/);
  assert.doesNotMatch(menu, /\.data\(\)|Wire\.parse/);
});

test('idle status uses the same localized words for the row and its spoken label',()=>{
 for(const [locale,label] of [['base','Seen'],['en_US','Seen'],['zh_CN','已看'],['ja_JP','確認済み']]){
  const catalog=JSON.parse(readFileSync(new URL('../entry/src/main/resources/'+locale+'/element/string.json',import.meta.url),'utf8'));
  const labels=new Map(catalog.string.map(item=>[item.name,item.value]));const Page=pageClass({},key=>labels.get(key)||key);const page=new Page();
  assert.equal(page.rowStatus({status:'agent_group_idle'}),label);
 }
});

test('phase section headers replace repeated status words, while machine and space sections retain each Agent’s state',()=>{
 const {page}=fixture();
 for(const group of ['pinned','state/needs','state/error','state/working','state/done','state/idle']) assert.equal(page.needsStatusLabel(group),false);
 for(const group of ['machine/home','space/project']) assert.equal(page.needsStatusLabel(group),true);
 page.mixedMachines=true;page.workspace={groupingMode:'state'};
 const display={brand:'claude',provider:'claude',spaceName:'login-form',metadata:['Hub','MacBook']};
 assert.equal(page.rowPlace(display),'Claude · MacBook · login-form');
 page.workspace.groupingMode='machine';assert.equal(page.rowPlace(display),'Claude · login-form');
 const row=source.slice(source.indexOf('  @Builder agentRow('),source.indexOf('  @Builder rowContext('));
 assert.match(row,/\.accessibilityText\(this\.rowSpoken\(binding\)\)/);
  assert.match(methodCode('rowSpoken'), /this.rowTitle\(binding\)/);
});

test('phone search starts folded, reveals only from a downward top pull, and a saved query survives leaving',()=>{
 const TouchType={Down:0,Move:1,Up:2};
 const Motion={layout:()=>undefined,run:(_ui,_p,fn)=>fn()};
 const Search=new Function('TouchType','Motion','return '+stripTypeScriptTypes('class Search {'+
   ['searchVisible','setSearchEditing','resetSearchReveal','trackPull','refreshAgents'].map(methodCode).join('\n')+'}'))(TouchType,Motion);
 const page=new Search(); page.refreshGroupingSupport=()=>{};page.reloadDecisions=()=>{};page.refreshPersonalAgents=()=>Promise.resolve();
 let top=0,refreshes=0;
 page.workspace={search:'',setReadingDetail(){},refresh(){refreshes++;return Promise.resolve();},isBoundTo(){return true;}};
 page.directoryPlacement={visibility:new Map([['core/agents.directory-search','more']])};
 page.agentScroller={currentOffset:()=>({yOffset:top})};page.compactRoot=true;page.active=true;page.onSearchMode=()=>{};page.resetSearchReveal();
 const gesture=(x,y)=>{page.trackPull({type:0,touches:[{windowX:0,windowY:10}]});page.trackPull({type:1,touches:[{windowX:x,windowY:10+y}]});};
 assert.equal(page.searchVisible(),false);
 top=180;gesture(0,80);assert.equal(page.searchVisible(),false);
 top=0;gesture(90,55);assert.equal(page.searchVisible(),false);
 gesture(0,30);assert.equal(page.searchVisible(),false);
 gesture(1,60);assert.equal(page.searchVisible(),true);page.refreshAgents();assert.equal(refreshes,0);
 page.trackPull({type:0,touches:[{windowX:0,windowY:10}]});page.refreshAgents();assert.equal(refreshes,1);
 page.searchOpen=true;gesture(0,-60);assert.equal(page.searchVisible(),false,'scrolling the empty resting field folds it');
 page.searchOpen=true;page.searchEditing=true;gesture(0,-60);assert.equal(page.searchVisible(),true,'the active editor stays available');
 page.workspace.search='login';page.resetSearchReveal();assert.equal(page.searchVisible(),true);
 gesture(0,-100);assert.equal(page.searchVisible(),true,'an unfocused query remains visible while scrolling');
 page.workspace.search='';page.compactRoot=false;
 page.directoryPlacement.visibility.set('core/agents.directory-search','pinned');
 assert.equal(page.searchVisible(),true);
 assert.match(source,/accessibilityCustomActions\(this\.directoryPlacement[\s\S]*?\[\{name:tr\('search_sessions'\),onAction:\(\)=>this.activateSearch\(\)\}\]\)/);
 assert.match(source,/item\.id === 'core\/agents\.directory-search'\) \{\s*MenuItem\(\{content:item\.label\}\).*id\('agents.search_reveal'\)/);
});

test('choosing an Agents group keeps the resting header, active query, and list position', () => {
  const start = source.indexOf('@Builder groupingMenu()');
  const groupRows = source.slice(start, source.indexOf(".id('agents.grouping.'+key)", start));
  const action = groupRows.match(/\.onClick\(([^\n]+)\)/)[1];
  const pick = new Function('key', 'return (' + action + ')');
  const Menu = new Function('return (' + stripTypeScriptTypes('class Menu {' + methodCode('selectGrouping') + '}') + ')')();
  for (const [revealed, editing, query] of [[false,false,''], [true,false,''], [true,true,'weather']]) {
    const page = new Menu();
    page.availableGroupings = ['repo','state'];
    page.searchOpen = revealed;
    page.searchEditing = editing;
    page.workspace = { groupingMode: 'repo', search: query, setGroupingMode(key) { this.groupingMode = key; } };
    const scrollRequests = [];
    page.agentScroller = { scrollToIndex(index) { scrollRequests.push(index); } };
    page.resetSearchReveal = () => { page.searchOpen = false; page.searchEditing = false; };
    for (const index of [0,1,1]) {
      pick.call(page,page.availableGroupings[index])();
      assert.equal(page.workspace.groupingMode,page.availableGroupings[index]);
      assert.deepEqual([page.searchOpen,page.searchEditing,page.workspace.search],[revealed,editing,query]);
      assert.deepEqual(scrollRequests,[]);
    }
  }
});

test('visible selection can clear on Home without changing the cached selected Agent',()=>{
 const Page=pageClass({},key=>key),page=new Page(),binding={presentation:{selectionKey:'agent'}};page.workspace={selectedKey:'agent'};page.selectionVisible=true;assert.equal(page.isRowSelected(binding),true);page.selectionVisible=false;assert.equal(page.isRowSelected(binding),false);assert.equal(page.workspace.selectedKey,'agent');page.selectionVisible=true;assert.equal(page.isRowSelected(binding),true);
});

test('rows name the Hub and computer, never the manager ID, on screen and when spoken', () => {
  const context = fixture(), { page } = context;
  page.mixedHubs = true;
  const binding = page.bindAgentRows([], [{ identity: 's1', key: 'k', value: row({ machine_id: 'm1', status: 'idle' }, { manager: 'mgr-raw-id' }) }], true)[0];
  assert.equal(binding.presentation.place, 'Hub · Computer m1');
  assert.ok(!binding.presentation.metadata.slice(0, 2).join(' ').includes('mgr-raw-id'));
  const render = source.slice(source.indexOf('  @Builder agentRow('), source.indexOf('  @Builder searchControl()'));
  assert.doesNotMatch(render, /\.manager\)? ?[,\]].*join/);
  assert.match(methodCode('rowSpoken'), /metadata\.slice\(0, 2\)/);
  assert.doesNotMatch(methodCode('updateAgentRowPresentation'), /\[this\.model\.groupName\(row\), row\.manager\]/);
  assert.doesNotMatch(methodCode('machineSelectOptions'), /row\.manager/);
});

test('row times read the page clock and a row newer than the last tick reads just now', () => {
  const context = fixture(), { page } = context;
  const binding = page.bindAgentRows([], [{ identity: 's1', key: 'k', value: row({ status: 'idle', updated_at: new Date(Date.now() - 90 * 60_000).toISOString() }) }], true)[0];
  page.clock = Date.now();
  assert.equal(page.rowTime(binding.presentation), '1h');
  page.clock = Date.now() + 3 * 3600_000;
  assert.equal(page.rowTime(binding.presentation), '4h', 'the 30 s tick moves the time without new row data');
  const fresh = page.bindAgentRows([], [{ identity: 's2', key: 'k2', value: row({ status: 'idle', updated_at: new Date(Date.now() + 20_000).toISOString() }) }], true)[0];
  page.clock = Date.now();
  assert.equal(page.rowTime(fresh.presentation), 'just now');
  assert.equal(context.parseCount, 2);
  assert.match(source, /setInterval\(\(\) => \{ this\.clock = Date\.now\(\); \}, ROW_TIME_REFRESH_MS\)/);
  assert.match(source, /const ROW_TIME_REFRESH_MS: number = 30000;/);
  assert.match(methodCode('stopClock'), /clearInterval/);
});

test('a muted row keeps Needs you but drops other marks and the bold unread title', () => {
  const context = fixture(), { page } = context;
  let muted = false;
  page.workspace = { ...family, isMuted: () => muted };
  const bound = { identity: 's1', key: 'k', value: row({ status: 'unread', last_text: 'Done.' }, { state: 'unread' }) };
  const binding = page.bindAgentRows([], [bound], true)[0];
  assert.equal(binding.presentation.tone, 'done');
  assert.equal(binding.presentation.muted, false);
  muted = true;
  page.bindAgentRows([binding], [bound], true);
  assert.equal(binding.presentation.tone, '', 'a mute change applies without new row data');
  assert.equal(binding.presentation.muted, true);
  bound.value = row({ status: 'needs_you', attention_reason: 'Approve the plan' }, { state: 'needs_you' });
  page.bindAgentRows([binding], [bound], true);
  assert.equal(binding.presentation.tone, 'needs_you');
  assert.equal(binding.presentation.recentContent, 'Approve the plan');
  const render = source.slice(source.indexOf('  @Builder agentRow('), source.indexOf('  @Builder searchControl()'));
  assert.match(render, /status === 'agent_group_unread' && !binding\.presentation\.muted \? FontWeight\.Bold : FontWeight\.Medium/);
  assert.match(render, /Symbols\.muted/);
  assert.match(render, /opacity\(binding\.presentation\.muted \? Tokens\.mutedOpacity : 1\)/);
  assert.match(render, /binding\.presentation\.tone === 'needs_you' && this\.active && !this\.environment\.reduceMotion[\s\S]*NeedsYouPulseDot\(/);
});

test('background waiting shows its own word instead of the working capsule', () => {
  const context = fixture(), { page } = context;
  const binding = page.bindAgentRows([], [{ identity: 's1', key: 'k', value: row({ status: 'working', background_waiting: true }, { state: 'working' }) }], true)[0];
  assert.equal(binding.presentation.tone, 'background');
  assert.equal(page.rowStatus(binding.presentation), 'agent_group_background');
  assert.equal(page.rowStatusColor(binding.presentation), 'working');
});

test('parent rows count their running subagents', () => {
  const context = fixture(), { page } = context;
  const binding = page.bindAgentRows([], [{ identity: 's1', key: 'k', value: row({ status: 'working', session_id: 'p',
    subagents: [{ id: 'a', running: true }, { id: 'b', running: false }, { id: 'c', session_id: 'p@c', running: true }] }, { state: 'working' }) }], true)[0];
  assert.equal(binding.presentation.subagents, 2);
  assert.match(methodCode('subagentLine'), /agent_subagents_running/);
});

test('the horizontal filter retains the selection as live counts disappear and reappear', () => {
  const getter = block(source.indexOf('  @Computed get shownQuickFilters'), 'shownQuickFilters').replace('@Computed ', '');
  const keys = ['all','needsYou','unread','working','backgroundWaiting','feishu','terminal'];
  const View = new Function('QUICK_FILTERS','Wire','return '+stripTypeScriptTypes('class Filters {'+getter+'}'))(keys,
    {number:(counts,key) => counts[key] || 0});
  const page = new View();
  page.workspace = {quickFilter:'working', quickCountsKnown:()=>false, filterCounts:{}};
  assert.deepEqual(page.shownQuickFilters,keys);
  page.workspace.quickCountsKnown=()=>true;
  const zero = {needsYou:0, unread:0, working:0, backgroundWaiting:0, feishu:0, terminal:0};
  page.workspace.filterCounts={...zero, working:2, unread:1};
  assert.deepEqual(page.shownQuickFilters,['all','unread','working']);
  page.workspace.filterCounts={...zero, terminal:1};
  assert.deepEqual(page.shownQuickFilters,['all','working','terminal']);
  page.workspace.quickFilter='all';
  page.workspace.filterCounts={feishu:0, terminal:0};
  assert.deepEqual(page.shownQuickFilters,['all','needsYou','unread','working','backgroundWaiting'],
    'a legacy core omits status totals even when working sessions are present');
  page.workspace.filterCounts=zero;
  assert.deepEqual(page.shownQuickFilters,['all'], 'every status and source is known to be empty');
});


test('group headers count what folds hide, in the Needs color, and Needs you never folds', () => {
  const Header = methodsClass(['groupTitle', 'groupTotal', 'groupNeeds', 'groupCounts'], { STATE_LABELS: { needs: 'needs_you', 'state/working': 'working' },
    STATE_TOTAL_GROUPS: ['pinned', 'needs'], Wire: { number: (value, key) => typeof value[key] === 'number' ? value[key] : 0 }, tr: (key) => key });
  const page = new Header();
  const machine = { id: 'machine/m1', machineName: 'Studio', folded: true, stateCounts: { needs_you: 2, working: 1 }, totalRowCount: 3, rows: [] };
  assert.equal(page.groupNeeds(machine), '2 needs_you');
  assert.equal(page.groupCounts(machine), '1 working');
  assert.equal(page.groupTotal(machine), '');
  assert.equal(page.groupTotal({ id: 'state/working', totalRowCount: 4 }), '4');
  assert.equal(page.groupTotal({ id: 'needs', totalRowCount: 2 }), '2');
  const header = block(source.indexOf('  @Builder groupHeader('),'groupHeader');
  assert.match(header,/binding\.value\.totalRowCount/);
  assert.match(header,/this\.toggleGroup\(binding\.value\.id\)/);
});

test('a parent row shows its family state and running count once, and a child says whose it is', () => {
  const context = fixture(), { page } = context;
  const parent = row({ status: 'idle', session_id: 'p', subagents: [{ id: 'a', running: true }] }, { state: 'idle', id: 'p' });
  const kids = [row({ status: 'working' }, { state: 'working', id: 'k1' }), row({ status: 'needs_you' }, { state: 'needs_you', id: 'k2' })];
  page.workspace = { ...family, isMuted: () => false, foldedChildren: (r) => r === parent ? kids : [],
    relations: { root: (r) => kids.includes(r) ? parent : undefined, children: () => kids, kind: (r) => r === kids[1] ? 'side' : 'subtask' },
    familyView: (r) => r === parent ? displayView(kids[1]) : displayView(r) };
  const binding = page.bindAgentRows([], [{ identity: 'p', key: 'p', value: parent }], true)[0];
  assert.equal(binding.presentation.status, 'needs_you');
  assert.equal(binding.presentation.tone, 'needs_you');
  assert.equal(binding.presentation.familySummary, 'relation_side_count · relation_task_count · relation_needs_count · relation_running_count');
  assert.equal(page.subagentLine(binding.presentation), '', 'the family line already counts what runs');
  assert.match(page.rowSpoken(binding), /relation_running_count/);
  const child = page.bindAgentRows([], [{ identity: 'k2', key: 'k2', value: kids[1] }], true)[0];
  assert.match(page.rowSpoken(child), /relation_side · relation_root/);
});

test('list actions tap on folds and filters, Interrupt taps once it is sent, and Mark all as read succeeds once', async () => {
  const feedback = [];
  const Actions = methodsClass(['toggleGroup', 'toggleFamilyRow', 'toggleIdle', 'foldAll', 'interruptRow', 'confirmMarkAllSeen'],
    { Haptics: { tap: () => feedback.push('tap'), success: () => feedback.push('success') }, tr: (key) => key, toastCenter: {success: () => {}}, nativeLiveView: {syncFromModel: async () => {}} });
  const page = new Actions(), calls = [];
  let dialog;
  page.getUIContext = () => ({showAlertDialog: value => { dialog = value; }});
  let interruptResult = true, markResult = 2, canFold = true;
  const authorized = new Set(['a', 'b']);
  page.filterSheetOpen = true;
  page.taskSections = [];
  page.workspace = {
    quickFilter: 'all', unread: ['a', 'b'],
    toggleFold: (id) => calls.push('fold ' + id), toggleFamily: (row) => calls.push('family ' + row.id), toggleIdleRows: (id) => calls.push('idle ' + id),
    canFoldAll: () => canFold, foldAll: (fold) => calls.push('all ' + fold),
    interrupt: async (row) => { calls.push('interrupt ' + row.id); return interruptResult; },
    unreadToMark() { return this.quickFilter === 'unread' ? this.unread : []; },
    actionTicket: row => () => authorized.has(row),
    markAllSeen: async rows => { calls.push(rows.join(',')); return Math.min(markResult, rows.length); }
  };
  page.toggleGroup('state/working'); page.toggleFamilyRow({ id: 'main' }); page.toggleIdle('state/idle'); page.toggleIdle('machine/m1');
  assert.deepEqual(calls.splice(0), ['fold state/working', 'family main', 'fold state/idle', 'idle machine/m1']);
  assert.deepEqual(feedback.splice(0), ['tap', 'tap', 'tap', 'tap']);

  canFold = false; page.foldAll(true);
  assert.deepEqual([calls.length, feedback.length, page.filterSheetOpen], [0, 0, true], 'nothing to fold: no tap and the sheet stays');
  canFold = true; page.foldAll(false);
  assert.deepEqual([calls.splice(0), feedback.splice(0), page.filterSheetOpen], [['all false'], ['tap'], false]);

  page.interruptRow({ id: 'run' }); await new Promise((resolve) => setTimeout(resolve));
  interruptResult = false; page.interruptRow({ id: 'gone' }); await new Promise((resolve) => setTimeout(resolve));
  assert.deepEqual([calls.splice(0), feedback.splice(0)], [['interrupt run', 'interrupt gone'], ['tap']]);

  page.confirmMarkAllSeen();
  assert.equal(dialog, undefined, 'only the unread filter offers the confirmation');
  page.workspace.quickFilter = 'unread';
  page.confirmMarkAllSeen();
  dialog.primaryButton.action();
  assert.deepEqual(calls, [], 'cancel sends no requests');
  page.confirmMarkAllSeen();
  authorized.delete('b');
  dialog.secondaryButton.action();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(calls.splice(0), ['a'], 'only rows from the confirmed owner are admitted');
  assert.deepEqual(feedback.splice(0), ['tap', 'tap', 'success']);
  markResult = 0;
  page.confirmMarkAllSeen();
  dialog.secondaryButton.action();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(feedback, ['tap'], 'a failed batch has no success feedback');
});

test('Interrupt, Mark all as read and Collapse / Expand all sit where iOS puts them, and haptics are touch vibration', () => {
  const source = readFileSync(new URL('../entry/src/main/ets/components/AgentListPage.ets', import.meta.url), 'utf8');
  const menu = source.slice(source.indexOf('  @Builder sessionMenu('), source.indexOf('  @Builder groupHeader('));
  assert.ok(menu.indexOf("tr('agent_interrupt')") > menu.indexOf(".slice(0, 1)"), 'after the first optional action, as iOS');
  assert.match(menu,/if \(this\.workspace\.canInterrupt\(row\)\) \{\s*MenuItem\(\{ content: tr\('agent_interrupt'\)/);
  const list = source.slice(source.indexOf('  build() {'));
  assert.ok(list.indexOf('this.markAllSeenRow()') < list.indexOf('ForEach(this.groupBindings'), 'Mark all as read heads the list');
  assert.equal((source.match(/\.id\('agents\.unread\.mark_all_seen'\)/g) || []).length, 1);
  const sheet = source.slice(source.indexOf('  @Builder filterSheet('), source.indexOf('  private isRowSelected('));
  assert.ok(sheet.includes('this.foldAllButton(true, false); this.foldAllButton(false, false)'));
  assert.ok(sheet.includes('this.environment.fontScale >= 1.5'), 'stacked with large text');
  assert.ok(source.includes('.enabled(this.workspace.canFoldAll(fold, this.taskSections))'));
  const haptics = readFileSync(new URL('../entry/src/main/ets/platform/Haptics.ets', import.meta.url), 'utf8');
  const tiers = readFileSync(new URL('../entry/src/main/ets/core/HapticTiers.ts', import.meta.url), 'utf8');
  assert.ok(haptics.includes('HapticTiers') && tiers.includes("haptic.effect.soft") && tiers.includes("usage: 'touch'"), 'the phone touch-vibration setting governs it');
  assert.ok(tiers.includes('haptic.notice.success'));
  const module = readFileSync(new URL('../entry/src/main/module.json5', import.meta.url), 'utf8');
  assert.ok(module.includes('"ohos.permission.VIBRATE"'));
});

test('Agents keeps its horizontal filter buttons keyed by status during a cold start', () => {
  const render = block(source.indexOf('  @Builder filters('), 'filters');
  assert.match(render, /ForEach\(this.shownQuickFilters/);
  assert.match(render, /\(key: string\) => key/);
  assert.match(render, /listDirection\(Axis.Horizontal\)/);
  assert.doesNotMatch(render, /CapsuleSegmentButtonV2|\bSelect\(/);
});

test('choosing an Agents filter fades its fill and reveals the actual chip by the shortest distance', () => {
  const View = methodsClass(['revealQuickFilter'], { ScrollAlign: { AUTO: 'nearest' } });
  const page = new View(), calls = [];
  page.environment = { reduceMotion: false };
  let rect = { x: 90, width: 84 };
  page.quickViewportWidth = 240;
  page.quickScroller = { getItemRect() { return rect; }, scrollToIndex(...args) { calls.push(args); } };
  page.shownQuickFilters = ['all','unread','working'];
  page.revealQuickFilter('unread');
  assert.deepEqual(calls, [], 'a fully visible tap never starts a native scroll transaction');
  rect = { x: 202, width: 64 };
  page.revealQuickFilter('working');
  page.environment.reduceMotion = true;
  page.shownQuickFilters = ['all','working'];
  rect = { x: -12, width: 64 };
  page.revealQuickFilter('working');
  page.revealQuickFilter('unread');
  assert.deepEqual(calls, [[2,true,'nearest'],[1,false,'nearest']]);

  const render = block(source.indexOf('  @Builder filters('), 'filters');
  const chips = render.slice(render.indexOf('ForEach(this.shownQuickFilters'), render.indexOf(".id('agents.quick')"));
  assert.doesNotMatch(chips, /animateTo|\.scale\(|FontWeight\.Bold/);
  assert.match(chips, /Motion\.geometryId\('agents\.quick', 'active'/);
  assert.match(chips, /Motion\.run\(/);
  assert.equal((chips.match(/\.animation\(/g) || []).length, 1, 'only the selection fill animates');
  assert.match(chips, /\.backgroundColor\(this\.workspace\.quickFilter === key \? Colors\.selection : this\.compactRoot \? Colors\.surface : Colors\.control\)/);
  assert.match(chips, /\.animation\(this\.workspace\.quickFilter === key \? Motion\.press\(this\.environment\.reduceMotion\) : undefined\)/);
  assert.match(chips, /\.fontFeature\(Tokens\.tabularNumerals\)/);
});


test('Needs You surfaces follow the visible oldest-first order as the decisions change', () => {
  const getter=block(source.indexOf('  @Computed get orderedNeedsRows'), 'orderedNeedsRows').replace('@Computed ', '');
  const methods=['displayRows','startsSurface','endsSurface','familySortRow'].map(methodCode).join('\n');
  const Page=new Function('return '+stripTypeScriptTypes('class Page {\n'+getter+'\n'+methods+'\n}'))();
  const page=new Page(), a={first:true,last:false,presentation:{indented:false},bound:{value:{waiting:20}}}, b={first:false,last:true,presentation:{indented:false},bound:{value:{waiting:10}}};
  const group={value:{id:'state/needs'},rows:[a,b]};
  page.groupBindings=[group];page.compactRoot=true;page.rail=false;
  page.decisions={waitingSince:(_,row)=>row.waiting};
  assert.deepEqual(page.displayRows(group),[b,a]);
  assert.equal(page.startsSurface(b,group.value.id),true);assert.equal(page.endsSurface(b,group.value.id),false);
  assert.equal(page.endsSurface(a,group.value.id),true);
  a.bound.value.waiting=5;
  assert.deepEqual(page.displayRows(group),[a,b]);
  assert.equal(page.startsSurface(a,group.value.id),true);assert.equal(page.endsSurface(b,group.value.id),true);
  group.rows=[b];
  assert.equal(page.startsSurface(b,group.value.id),true);assert.equal(page.endsSurface(b,group.value.id),true);
  page.rail=true;assert.equal(page.startsSurface(b,group.value.id),false);
  assert.equal(page.endsSurface(b,'state/working'),true);
});

test('herdrTabName is projected once per raw update and rowTitle toggles cleanly without extra Wire.parse calls', () => {
  const context = fixture(), { page } = context;
  const firstRow = row(
    { slot_id: 'slot-1', space_kind: 'herdr', slot_name: 'auth-refactor', last_text: 'Initial' },
    { title: 'Work on session 1a2b' }
  );
  const bound = { identity: '["session/m1/s1",0]', key: 'row-1', value: firstRow };
  const bindings = page.bindAgentRows([], [bound], true);
  const binding = bindings[0];

  assert.equal(context.parseCount, 1);
  assert.equal(binding.presentation.herdrTabName, 'auth-refactor');
  assert.equal(page.rowTitle(binding), 'Work on session 1a2b');

  page.model = { ...page.model, useHerdrTabName: true };
  assert.equal(page.rowTitle(binding), 'auth-refactor');
  assert.equal(context.parseCount, 1, 'toggling useHerdrTabName on does not re-parse raw');

  page.model = { ...page.model, useHerdrTabName: false };
  assert.equal(page.rowTitle(binding), 'Work on session 1a2b');
  assert.equal(context.parseCount, 1, 'toggling useHerdrTabName off does not re-parse raw');

  page.bindAgentRows(bindings, [bound], true);
  assert.equal(context.parseCount, 1, 'unchanged raw does not re-parse');

  bound.value = row(
    { slot_id: 'slot-1', space_kind: 'herdr', slot_name: 'renamed-tab', last_text: 'Updated' },
    { title: 'Work on session 1a2b' }
  );
  page.bindAgentRows(bindings, [bound], true);
  assert.equal(context.parseCount, 2, 'raw change parses once');
  assert.equal(binding.presentation.herdrTabName, 'renamed-tab');

  page.model = { ...page.model, useHerdrTabName: true };
  assert.equal(page.rowTitle(binding), 'renamed-tab');

  // Directory owner preference overrides root model preference when present.
  page.model = { ...page.model, useHerdrTabName: true, directoryOwnerFor: () => ({ useHerdrTabName: false }) };
  assert.equal(page.rowTitle(binding), 'Work on session 1a2b');
  page.model = { ...page.model, useHerdrTabName: false, directoryOwnerFor: () => ({ useHerdrTabName: true }) };
  assert.equal(page.rowTitle(binding), 'renamed-tab');
  page.model = { ...page.model, useHerdrTabName: true, directoryOwnerFor: () => ({ machineName: id => 'Computer ' + id }) };

  bound.value = row({ slot_id: 'slot-1', space_kind: 'orca', slot_name: 'ignored' }, { title: '' });
  page.bindAgentRows(bindings, [bound], true);
  assert.equal(context.parseCount, 3);
  assert.equal(binding.presentation.herdrTabName, '');
  assert.equal(page.rowTitle(binding), 'agent_untitled');

  const needsCardsBlock = source.slice(source.indexOf('  @Builder needsYouCards('), source.indexOf('  @Computed get orderedNeedsRows'));
  assert.match(needsCardsBlock, /this\.rowTitle\(binding\)/);
  assert.doesNotMatch(needsCardsBlock, /binding\.bound\.value\.title/);

  const railBlock = source.slice(source.indexOf('  @Builder railAvatar('), source.indexOf('  @Builder resultList('));
  assert.match(railBlock, /this\.rowTitle\(binding\)/);
  assert.doesNotMatch(railBlock, /binding\.bound\.value\.title/);
});


test('disclosing one family projects only its new children and preserves unrelated group bindings', () => {
  const { page } = fixture();
  const sessions = Array.from({length: 1200}, (_, i) => row({title: 'Session ' + i}, {id: String(i)}));
  const parent = sessions[0], child = row({title: 'Child'}, {id:'child'});
  const groups = [{id:'space/a', rows:sessions.slice(0,600)}, {id:'space/b', rows:sessions.slice(600)}];
  const workspace = { ...family, groups, expandedFamilies:new Set(), isMuted:()=>false, visibleRows:()=>sessions,
    groupingMode:'space', expandedChildren(r) { return this.expandedFamilies.has(r.key()) ? this.foldedChildren(r) : []; },
    foldedChildren:r=>r===parent ? [child] : [], relations:{root:r=>r===child ? parent : undefined, kind:()=> 'subtask'},
    displayRows(group) { return group===groups[0] && this.expandedFamilies.has(parent.key())
      ? [parent,child,...group.rows.slice(1)] : group.rows; } };
  page.workspace=workspace;
  Object.assign(page.model,{scope:()=> 'test',profile:{id:'test',manager:'local'}});
  page.groupBindings=[]; page.groupBindingSequence=0; page.taskRowsByKey=new Map();
  const projected=[];
  const project=page.updateAgentRowPresentation.bind(page);
  page.updateAgentRowPresentation=(view,r)=>{projected.push(r);project(view,r);};
  page.syncRowBindings();
  const [affected,unrelated]=page.groupBindings, originalParent=affected.rows[0], stableRows=unrelated.rows;
  projected.length=0;
  workspace.expandedFamilies=new Set([parent.key()]);
  page.syncFamilyBindings();
  assert.deepEqual(projected,[child]);
  assert.equal(affected.rows[0],originalParent);
  assert.equal(affected.rows[1].bound.value,child);
  projected.length=0;
  workspace.expandedFamilies=new Set();
  page.syncFamilyBindings();
  assert.deepEqual(projected,[]);
  assert.equal(affected.rows.length,600);
  assert.equal(unrelated.rows,stableRows);
});


test('the computer filter shows the live or remembered name while its roster loads',()=>{
  const Page=methodsClass(['machineLabel'],{tr:key=>key});
  const v=new Page();
  v.workspace={machineFilter:JSON.stringify(['hub','manager','computer-key']),machineFilterName:''};
  v.selectedMachineName='';
  assert.equal(v.machineLabel(),'machine');
  v.workspace.machineFilterName='Notebook';assert.equal(v.machineLabel(),'Notebook');
  v.selectedMachineName='New name';assert.equal(v.machineLabel(),'New name');
  v.workspace.machineFilter='';assert.equal(v.machineLabel(),'agent_filter_all_machines');
});

test('several directory updates during a drag apply once when scrolling settles',()=>{
  const start=source.indexOf('  catalogChanged(): void {');
  const method=block(start,'catalogChanged');
  const Page=new Function('return '+stripTypeScriptTypes('class Page {'+method+methodCode('finishListScroll')+'}'))();
  let updates=0,decisions=0,bindings=0;
  const v=Object.assign(new Page(),{active:true,listMoving:true,workspace:{update(){updates++;},selectExternal(){}},
    reloadDecisions(){decisions++;},syncRowBindings(){bindings++;}});
  for(let i=0;i<5;i++)v.catalogChanged();
  assert.equal(updates,0);
  v.finishListScroll();v.finishListScroll();
  assert.deepEqual([updates,decisions,bindings],[1,1,0]);
});

test('space list keeps one idle heading, scoped row identities and each project disclosure', () => {
  const Line = new Function('return '+stripTypeScriptTypes(block(source.indexOf('class SpaceListLine {'),'SpaceListLine')))();
  const getter = name => block(source.indexOf('get '+name+'()'),name);
  const Directory = new Function('SpaceListLine','return '+stripTypeScriptTypes('class Directory {'+
    [getter('spaceListLines'),getter('quietSpaceGroups'),methodCode('hasGroupOverflow')].join('\n')+'}'))(Line);
  const page = Object.assign(new Directory(), {spaceLineCache:new Map(), displayRows:group=>group.rows});
  const group = (key,parent,rows,folded=false) => ({
    key, rows, value:{parent,folded,rows,totalRowCount:rows.length,capped:false}
  });
  const open=group('active','',[{key:'session/A'}]);
  const q1=group('q1','quiet',[],true), q2=group('q2','quiet',[],true);
  page.groupBindings=[open,q1,q2];
  const collapsed=page.spaceListLines;
  assert.deepEqual(collapsed.map(item=>item.kind),['header','session','quiet','header','header']);
  q1.rows=q1.value.rows=[{key:'session/B'}];q1.value.folded=false;q1.value.totalRowCount=3;
  const expanded=page.spaceListLines;
  assert.deepEqual(expanded.map(item=>item.kind),['header','session','quiet','header','session','more','header']);
  assert.equal(expanded[4].group,q1);assert.equal(expanded[4].row,q1.rows[0]);
  assert.equal(expanded[6],collapsed[4]);assert.equal(expanded[2],collapsed[2]);
  assert.equal(new Set(expanded.map(item=>item.key)).size,expanded.length);
  q1.rows=q1.value.rows=[];q1.value.folded=true;
  assert.deepEqual(page.spaceListLines,collapsed);
  page.groupBindings=[open];assert.deepEqual(page.spaceListLines.map(item=>item.kind),['header','session']);
});

test('row brand keeps source-kind precedence over the agent field', () => {
  const { page } = fixture();
  const brand = (raw) => { const presentation = new AgentRowPresentation(); page.updateAgentRowPresentation(presentation, row(raw)); return presentation.brand; };
  assert.equal(brand({ source_kind: 'codex_app_server', agent: 'claude' }), 'codex');
  assert.equal(brand({ source_kind: 'codex_history', agent_type: 'claude' }), 'codex');
  assert.equal(brand({ agent_label: 'OpenAI Codex' }), 'codex');
  assert.equal(brand({ agent: 'claude' }), 'claude');
  assert.equal(brand({ agent: 'agy' }), 'agy');
  assert.equal(brand({ agent: 'traex' }), 'traex');
  assert.equal(brand({ agent: 'pi' }), '');
  assert.equal(brand({ agent: 'my-claude-notes' }), '');
  assert.equal(brand({}), 'claude');
});
