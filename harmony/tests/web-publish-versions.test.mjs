import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import * as publishing from '../entry/src/main/ets/core/WebPublish.ts';

const read = path => readFileSync(new URL('../entry/src/main/' + path, import.meta.url), 'utf8');
const source = read('ets/components/WebPublishPage.ets');
const drafts = '/api/v1/artifact-drafts', sites = '/api/v1/artifacts';
const target = 'page/a &b';
const live = {artifact_id: target, title: 'Trail & picnic', summary: 'Lake → Hill', status: 'active',
  revision: 7, current_version: 2, expires_at: '2030-10-01T12:00:00Z', url: 'https://pages.example.test/s/trails/'};
const pending = {draft_id: 'draft-1', revision: 3, status: 'pending', content_sha256: 'body-3',
  title: live.title, summary: live.summary, target_artifact_id: target, suggested_expiry_days: -1,
  current_expires_at: live.expires_at, source_kind: 'owner_upload'};

test('binary draft options retain the encoded target, metadata and edited draft', () => {
  const path = publishing.webPublishUploadPath({title: live.title, summary: live.summary, targetId: target, draftId: 'd/1'});
  const url = new URL(path, 'https://example.test');
  assert.equal(url.pathname, drafts);
  assert.deepEqual(Object.fromEntries(url.searchParams), {title: live.title, summary: live.summary,
    target_artifact_id: target, draft_id: 'd/1'});
});

test('missing expiry on an update keeps the current lifetime, while zero means long-term', () => {
  const parse = publishing.parseWebPublishDraft;
  assert.equal(publishing.webPublishLifetimeDays('keep'), -1);
  assert.equal(publishing.initialWebPublishLifetime(parse({target_artifact_id: target})), 'keep');
  assert.equal(publishing.initialWebPublishLifetime(parse({...pending, suggested_expiry_days: 0})), 'long_term');
  assert.equal(publishing.initialWebPublishLifetime(parse({})), '7d');
  assert.equal(parse(pending).currentExpiresAt, live.expires_at);
});

test('inactive target has a specific conflict, separate from enrollment and ordinary failures', () => {
  assert.equal(publishing.mapWebPublishConflict({status: 409, code: 'not_active'}), 'web_publish_not_active');
  assert.equal(publishing.mapWebPublishConflict({status: 403, code: 'not_active'}), 'web_publish_action_failed');
});

const compile = text => stripTypeScriptTypes(text, {mode: 'transform'});
const wire = read('ets/models/Wire.ets');
const Wire = new Function('return ' + compile(wire.slice(wire.indexOf('class Wire {'), wire.indexOf('export class ImageLimits'))))();
const methods = source.slice(source.indexOf('  @Local private loading:'), source.indexOf('  @Builder originBanner'))
  .replace(/@Local\s+/g, '');
const listPath = sites + '/' + encodeURIComponent(target) + '/versions';
const preview = 'https://pages.example.test/p/check/';
const config = {enabled: true, public_origin: 'https://pages.example.test'};
const inactive = () => Object.assign(new Error('raw server text'), {status: 409, code: 'not_active'});
const file = new Uint8Array([60, 112, 62, 97, 60, 47, 112, 62]);
const sample = '  <!doctype html>\n<p>New version & café</p>  ';

async function mount() {
  const state = {page: {...live}, calls: [], errors: [], successes: [], closes: 0, uri:'document.HTML',
    draft: {...pending}, versions:[{version: 2, by_kind: 'owner'}, {version: 1, by_kind: 'owner'}]};
  const scope = {...publishing, Wire, tr: key => key, util: {generateRandomUUID: () => 'example'},
    picker: {DocumentSelectOptions: class {}, DocumentViewPicker: class { async select() {
      return state.pick ? state.pick() : [state.uri];
    }}},
    fileIo: {OpenMode: {}, openSync: () => ({fd: 1}), statSync: () => ({size: state.size ?? file.length}),
      readSync: (_,dest) => { new Uint8Array(dest).set(file);return state.read ?? file.length; },
      closeSync: () => { state.closes++; }},
    nativeEnvironment: {leaveTextInput() {}}, Haptics: {error() {}, success() {}, selection() {}},
    toastCenter: {error: text => state.errors.push(text), success: text => state.successes.push(text)}};
  const Page = new Function(...Object.keys(scope), 'return ' + compile('class Page {' + methods + '}'))(...Object.values(scope));
  const page = new Page();
  const reply = (path,method,body) => {
    if (path === sites + '/config') return config;
    if (path === sites) return {artifacts:[state.page]};
    if (path === drafts && method === 'GET') return {drafts:[]};
    if (path === listPath) return {versions:state.versions};
    if (path === drafts + '/draft-1/publish') {
      state.page = {...state.page,revision:8,current_version:3};
      state.versions.unshift({version:3,by_kind:'owner'});
      return {artifact:state.page};
    }
    if (path === sites + '/' + encodeURIComponent(target) + '/restore') {
      state.page = {...state.page,revision:9,current_version:4};
      return {artifact:state.page};
    }
    if (path.endsWith('/decline')) return {};
    return {draft:state.draft,preview_url:preview};
  };
  const repo = {
    async call(path,method='GET',body,op,admit) {
      if (admit) assert.ok(admit());
      state.calls.push({path,method,body});
      return state.respond ? state.respond(path,method,body,reply) : reply(path,method,body);
    },
    async uploadArtifactDraft(path,bytes,type) {
      state.calls.push({path,method:'POST',bytes,type});
      return state.upload ? state.upload() : reply(path,'POST');
    }
  };
  page.model = {connected:true,viewerRole:'full',generation:1,profile:{baseUrl:'https://app.example.test'},repo:()=>repo,
    scope:()=> 'owner',connectionGeneration() {return this.generation;},owns(gen,key){return gen===this.generation && key===this.scope();}};
  page.getUIContext=()=>({getHostContext:()=>({}),showAlertDialog:dialog=>{state.dialog=dialog;}});
  page.mounted=true;
  await page.loadAll();
  state.calls=[];
  return {page,state,repo};
}

for (const [uri,type] of [['document.HTML','text/html'],['folder/site.ZIP','application/zip']]) {
  test('updating from '+type+' uses the existing ID and exact bytes, with an explicit empty summary',async()=>{
    const {page,state}=await mount();state.uri=uri;
    page.startUpload(page.artifacts[0]);
    assert.equal(page.uploadTarget.id,target);
    assert.equal(page.uploadTitle,live.title);assert.equal(page.uploadSummary,live.summary);
    page.uploadSummary='';
    await page.uploadLocalBundle();
    assert.equal(state.calls.length,1);assert.equal(state.closes,1);
    const request=state.calls[0],url=new URL(request.path,'https://app.example.test');
    assert.equal(request.type,type);assert.deepEqual(new Uint8Array(request.bytes),file);
    assert.equal(url.pathname,drafts);assert.deepEqual(Object.fromEntries(url.searchParams),
      {target_artifact_id:target,title:live.title,summary:''});
    assert.equal(page.draftLifetime,'keep');assert.equal(page.activeDraft.targetArtifactId,target);
    assert.equal(page.previewAddress(page.activeDraft),preview);assert.equal(page.busy,false);
  });
}

test('paste, publish, history and confirmed rollback keep one page and the same public link',async()=>{
  const {page,state}=await mount();page.startUpload(page.artifacts[0]);page.uploadHtml=sample;
  await page.uploadLocalBundle(true);
  assert.deepEqual(state.calls,[{path:drafts,method:'POST',body:{target_artifact_id:target,title:live.title,summary:live.summary,html:sample}}]);
  assert.equal(page.draftLifetime,'keep');
  await Promise.all([page.publishActiveDraft(),page.publishActiveDraft()]);
  const sends=state.calls.filter(c=>c.method==='POST');
  assert.equal(sends.length,2);
  assert.deepEqual(sends[1],{method:'POST',path:drafts+'/draft-1/publish',body:{
    expected_revision:3,confirmed:true,content_sha256:'body-3',expires_in_days:-1,auto_update:false}});
  assert.equal(page.artifacts.length,1);
  assert.equal(page.versionArtifact.id,target);
  assert.equal(page.versionArtifact.url,live.url);assert.equal(page.versionArtifact.expiresAt,live.expires_at);
  assert.equal(page.versionArtifact.currentVersion,3);assert.equal(page.versions[0].kind,'owner');
  assert.equal(state.calls.at(-1).path,listPath);
  page.confirmRestore(page.versionArtifact,page.versions[0]);assert.equal(state.dialog,undefined);
  page.confirmRestore(page.versionArtifact,page.versions[2]);assert.ok(state.dialog);
  assert.equal(state.calls.at(-1).path,listPath);
  state.dialog.secondaryButton.action();
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(state.calls.filter(c=>c.method==='POST').at(-1),{method:'POST',path:sites+'/'+encodeURIComponent(target)+'/restore',
    body:{version:1,expected_revision:8}});
  assert.equal(page.artifacts[0].url,live.url);
  assert.equal(page.artifacts[0].currentVersion,4);
});

test('Back reuses the pending upload across paste and file modes, cancellation declines only that draft',async()=>{
  const {page,state}=await mount();page.startUpload(page.artifacts[0]);page.uploadHtml=sample;
  await page.uploadLocalBundle(true);
  page.backFromReview();assert.ok(page.uploadOpen);assert.equal(page.uploadHtml,sample);
  state.draft={...pending,revision:4,content_sha256:'body-4'};
  await page.uploadLocalBundle();
  assert.equal(new URL(state.calls[1].path,'https://example.test').searchParams.get('draft_id'),pending.draft_id);
  page.backFromReview();
  state.draft={...pending,revision:5,content_sha256:'body-5'};
  await page.uploadLocalBundle(true);
  assert.equal(state.calls[2].body.draft_id,pending.draft_id);
  page.backFromReview();await page.cancelUpload();
  assert.deepEqual(state.calls[3],{path:drafts+'/draft-1/decline',method:'POST',body:{expected_revision:5}});
  page.startUpload();
  assert.equal(page.uploadHtml,'');assert.equal(page.uploadTitle,'');
  assert.equal(page.uploadTarget,undefined);
  assert.equal(page.uploadDraft,undefined);
});

test('new pages stay untargeted with a seven-day default',async()=>{
  const {page,state}=await mount();state.draft={...pending,target_artifact_id:'',suggested_expiry_days:7};
  page.startUpload();page.uploadHtml=sample;
  await page.uploadLocalBundle(true);
  assert.deepEqual(state.calls[0].body,{html:sample});
  assert.equal(page.draftLifetime,'7d');
  await page.publishActiveDraft();
  assert.equal(state.calls[1].body.expires_in_days,7);
  assert.equal(state.calls.some(c=>c.path===listPath),false);
});

test('publishing does not wait for preview detail and a late detail cannot revive the review',async()=>{
  const {page,state}=await mount();const detail=Promise.withResolvers();
  state.respond=(path,method,body,respond)=>{
    if (path===drafts && method==='POST') return {draft:pending};
    if (path===drafts+'/draft-1')return detail.promise;
    return respond(path,method,body);
  };
  page.startUpload(page.artifacts[0]);page.uploadHtml=sample;
  const uploading=page.uploadLocalBundle(true);
  await new Promise(resolve=>setImmediate(resolve));
  assert.ok(page.draftReady(page.activeDraft));assert.ok(page.canManage());
  page.draftLifetime='30d';
  await page.publishActiveDraft();
  detail.resolve({draft:pending,preview_url:preview});await uploading;
  assert.equal(page.activeDraft,undefined);assert.equal(page.versionArtifact.currentVersion,3);
  assert.equal(state.calls.find(c=>c.path.endsWith('/publish')).body.expires_in_days,30);
});

for (const operation of ['upload','publish','restore']) {
  test('409 not_active during '+operation+' retires stale controls and never retries to a new target', async()=>{
    const {page,state}=await mount();
    const row=page.artifacts[0];
    if(operation!=='restore') {page.startUpload(row);page.uploadHtml=sample;}
    if(operation==='publish')await page.uploadLocalBundle(true);
    state.calls=[];
    state.respond=(path,method,body,reply)=>{
      if(method==='POST') {state.page={...live,status:'revoked'};throw inactive();}
      return reply(path,method,body);
    };
    if(operation==='restore')await page.restoreVersion(row,{version:1});
    else if(operation==='publish')await page.publishActiveDraft();
    else await page.uploadLocalBundle(true);
    assert.equal(state.calls.filter(c=>c.method==='POST').length,1);
    assert.equal(page.activeDraft,undefined);assert.equal(page.uploadTarget,undefined);assert.equal(page.uploadOpen,false);
    assert.equal(page.versionArtifact,undefined);assert.equal(page.errorText,'web_publish_not_active');
    assert.equal(page.artifacts[0].effectiveStatus,'revoked');
    assert.deepEqual(state.errors,['web_publish_not_active']);
    page.startUpload(page.artifacts[0]);assert.equal(page.uploadOpen,false);
    await page.restoreVersion(row,{version:1});
    assert.equal(state.calls.filter(c=>c.method==='POST').length,1);
  });
}

test('inactive, stale and foreign page controls cannot start an update',async()=>{
  const {page,state}=await mount();
  for(const row of [{...live,status:'revoked'},{...live,expired:true},{...live,status:'unknown'},
    {...live,expires_at:'2020-01-01T10:00:00Z'},{...live,revision:2},{...live,artifact_id:'other'}]){
    page.startUpload(publishing.parseWebPublishArtifact(row));assert.equal(page.uploadOpen,false);
  }
  page.model.viewerRole='readonly';page.startUpload(page.artifacts[0]);assert.equal(page.uploadOpen,false);
  page.model.viewerRole='full';page.model.demo=true;page.startUpload(page.artifacts[0]);assert.equal(page.uploadOpen,false);
  page.model.demo=false;page.model.generation++;page.startUpload(page.artifacts[0]);assert.equal(page.uploadOpen,false);
  assert.equal(state.calls.length,0);
});

test('an old file picker result cannot cross accounts, role changes, disconnect or form cancellation',async()=>{
  for(const change of [p=>p.model.generation++,p=>p.model.viewerRole='readonly',
    p=>p.model.connected=false,p=>p.clearUpload(),p=>p.aboutToDisappear()]){
    const {page,state}=await mount();const pick=Promise.withResolvers();
    state.pick=()=>pick.promise;
    page.startUpload(page.artifacts[0]);
    const sending=page.uploadLocalBundle();change(page);
    pick.resolve(['test.zip']);await sending;
    assert.equal(state.calls.length,0);assert.equal(state.closes,0);
    assert.equal(page.activeDraft,undefined);assert.equal(page.busy,false);
  }
});

test('a delayed upload and a superseded detail cannot rebind the review',async()=>{
  const {page,state}=await mount();const late=Promise.withResolvers();
  state.respond=()=>late.promise;
  page.startUpload(page.artifacts[0]);page.uploadHtml=sample;
  const sending=page.uploadLocalBundle(true);
  page.model.generation++;
  late.resolve({draft:pending,preview_url:preview});await sending;
  assert.equal(page.activeDraft,undefined);assert.equal(state.successes.length,0);
  const next=await mount();const detail=Promise.withResolvers();
  next.state.respond=()=>detail.promise;
  const open=next.page.openDraftReview(publishing.parseWebPublishDraft(pending));
  next.page.backFromReview();
  const newer={...pending,revision:4,content_sha256:'new'};
  await next.page.openDraftReview(publishing.parseWebPublishDraft(newer,preview),true);
  detail.resolve({draft:pending,preview_url:preview});await open;
  assert.equal(next.page.activeDraft.revision,4);
});

test('a response missing or changing the target never enables a publish',async()=>{
  for(const id of ['', 'other']){
    const {page,state}=await mount();state.draft={...pending,target_artifact_id:id};
    page.startUpload(page.artifacts[0]);page.uploadHtml=sample;
    await page.uploadLocalBundle(true);await page.publishActiveDraft();
    assert.equal(page.activeDraft,undefined);assert.equal(page.errorText,'web_publish_unconfirmed');
    assert.equal(state.calls.length,1);
  }
});

test('an empty paste, invalid extension, short read and oversized bundle are rejected before dispatch',async()=>{
  const {page,state}=await mount();page.startUpload(page.artifacts[0]);page.uploadHtml='  ';
  await page.uploadLocalBundle(true);
  state.uri='notes.txt';await page.uploadLocalBundle();
  state.uri='notes.html';state.read=1;await page.uploadLocalBundle();
  state.size=33*1024*1024;await page.uploadLocalBundle();
  assert.equal(page.errorText,'web_publish_too_large');
  assert.equal(state.closes,2);assert.deepEqual(state.calls,[]);
});

test('a failed or untrusted preview leaves the same revision available for immediate publication',async()=>{
  const {page,state}=await mount();
  const summary=publishing.parseWebPublishDraft(pending);
  state.respond=()=>{throw new Error('preview unavailable');};
  await page.openDraftReview(summary);
  assert.equal(page.previewAddress(page.activeDraft),'');assert.ok(page.draftReady(page.activeDraft));
  for(const value of ['https://app.example.test/p/view/','https://other.example.test/p/view/','https://pages.example.test/s/view/']){
    assert.equal(page.previewAddress({...summary,previewUrl:value}),'');
  }
  assert.equal(page.previewAddress({...summary,previewUrl:preview}),preview);
  assert.equal(page.canManage(),true);
});

test('the UI keeps a single publish step, an isolated preview and active-only update and restore controls',()=>{
  assert.match(source,/if \(canUpdateWebPage\(item\)\)[\s\S]+?this\.startUpload\(item\)/);
  assert.match(source,/this\.versionArtifact && canUpdateWebPage\(this\.versionArtifact\)/);
  assert.match(source,/WebPublishPreview\(\{ address: address \}\)/);
  assert.doesNotMatch(source,/Checkbox\(/);
  const widget=read('ets/components/WebPublishPreview.ets');
  for(const phrase of ['incognitoMode: true','.javaScriptAccess(false)','.fileAccess(false)',
    '.domStorageAccess(false)','.onPermissionRequest(','.onSslErrorEventReceive(','.onLoadIntercept('])assert.ok(widget.includes(phrase));
  assert.doesNotMatch(widget,/javaScriptProxy|\.repo\(|publishActiveDraft/);
  const all=['base','en_US','zh_CN','ja_JP'].map(locale=>{
    const catalog=JSON.parse(read('resources/'+locale+'/element/web_publish_versions.json')).string;
    assert.equal(catalog.length,new Set(catalog.map(s=>s.name)).size);
    assert.ok(catalog.every(row=>row.value.trim()&&!/member hub|home hub|成员 Hub|主 Hub|メンバーハブ/i.test(row.value)));
    return catalog.map(s=>[s.name,(s.value.match(/\{[^}]+\}/g)||[]).sort()]);
  });
  for(const keys of all)assert.deepEqual(keys,all[0]);
});

test('an update can opt into each new lifetime without changing its target or requiring preview', async()=>{
  for (const [choice,days] of [['1d',1],['7d',7],['30d',30],['long_term',0]]){
    const {page,state}=await mount();page.startUpload(page.artifacts[0]);page.uploadHtml=sample;
    await page.uploadLocalBundle(true);
    page.draftLifetime=choice;
    await page.publishActiveDraft();
    assert.equal(state.calls[1].body.expires_in_days,days);
    assert.equal(state.calls[0].body.target_artifact_id,target);
  }
});

test('stale confirmations and reentered uploads cannot write on the new connection',async()=>{
  const {page,state}=await mount();
  await page.openVersions(page.artifacts[0]);
  page.confirmRestore(page.versionArtifact,page.versions[1]);
  page.model.generation++;
  state.dialog.secondaryButton.action();
  assert.equal(state.calls.length,1);
  const next=await mount();const gate=Promise.withResolvers();
  next.state.upload=()=>gate.promise;
  next.page.startUpload(next.page.artifacts[0]);
  const first=next.page.uploadLocalBundle();
  await next.page.uploadLocalBundle();
  assert.equal(next.state.calls.length,1);
  next.page.model.viewerRole='answer_only';gate.resolve({draft:pending,preview_url:preview});
  await first;assert.equal(next.page.activeDraft,undefined);
  await next.page.publishActiveDraft();assert.equal(next.state.calls.length,1);
});

test('a draft conflict refreshes without acknowledging or posting the changed revision',async()=>{
  const {page,state}=await mount();page.startUpload(page.artifacts[0]);
  await page.uploadLocalBundle();
  state.respond=(path,method,body,reply)=>{
    if(path.endsWith('/publish'))throw Object.assign(new Error('changed'),{status:409,code:'draft_changed'});
    return reply(path,method,body);
  };
  await page.publishActiveDraft();
  assert.equal(page.activeDraft,undefined);assert.equal(page.errorText,'web_publish_draft_changed');
  assert.equal(state.calls.filter(c=>c.path.endsWith('/publish')).length,1);
  assert.equal(state.successes.length,0);
});

test('preview detail for another target is ignored and a pending draft preserves its previous expiry',async()=>{
  const {page,state}=await mount();
  const draft=publishing.parseWebPublishDraft({...pending,current_expiry_long_term:true,current_expires_at:''});
  assert.equal(draft.currentExpiryLongTerm,true);assert.equal(draft.currentExpiresAt,'');
  state.respond=()=>({draft:{...pending,target_artifact_id:'foreign'},preview_url:preview});
  await page.openDraftReview(draft);
  assert.equal(page.activeDraft,draft);
  assert.equal(page.draftLifetime,'keep');
  assert.equal(page.previewAddress(page.activeDraft),'');
  assert.equal(publishing.parseWebPublishVersion({version:5}).kind,'unknown');
});

test('outgoing review controls keep their receipt after publishing, declining or leaving',()=>{
  const start=source.indexOf('@Builder reviewDraft(');
  assert.ok(start>0);
  const view=source.slice(start,source.indexOf('@Builder uploadForm()',start));
  assert.doesNotMatch(view,/this\.activeDraft\./);
  assert.match(view,/this\.draftReady\(draft\)/);
  assert.match(view,/this\.activeDraft === draft\) void this\.publishActiveDraft/);
  assert.match(source,/this\.reviewDraft\(draft\)/);
  assert.match(source,/\.attributeModifier\(ScrollStyles\.form\)/);
});

test('the expiry explanation observes the same live lifetime as the selected button', async()=>{
  const {page}=await mount();
  page.startUpload(page.artifacts[0]);
  await page.uploadLocalBundle();
  for(const choice of ['keep','30d','long_term','keep']){
    page.draftLifetime=choice;
    assert.equal(page.expiryText(page.activeDraft), choice==='keep'?'web_publish_keep_detail':'web_publish_change_detail');
  }
  // A string argument to a nested ArkUI builder captures the first value and goes stale.
  assert.ok(source.includes('Text(this.expiryText(draft))'));
});
