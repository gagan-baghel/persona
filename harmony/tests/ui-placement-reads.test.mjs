import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import { resolveArkTSImport } from './support/arkts-import.mjs';

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.includes('/entry/src/main/ets/') && specifier.startsWith('.')) {
      return resolveArkTSImport(specifier, context.parentURL);
    }
    return next(specifier, context);
  }
});

const { UIPlacementReads } = await import('../entry/src/main/ets/core/UIPlacementReads.ts');
const fixture = JSON.parse(readFileSync(new URL('../../spec/fixtures/ui-placements/wire.json', import.meta.url), 'utf8')).cases[0];
const { layout, recommendation } = fixture.input;
const { owner } = layout;
const feature = 'ui_placements_v1';
const presentation = 'ui_placements_entry_presentation_v1';
const hello = (identity = owner, features = [feature]) => ({
  hub_id: identity.hub_scope, ui_placements_owner: identity, features,
});
const response = (identity = owner, revision = layout.revision) => ({
  layout: { ...layout, owner: identity, revision }, recommendation,
});
const unavailable = async () => { throw Object.assign(new Error('offline'), { status: 503 }); };
const event = { type: 'ui_placements_changed', ...fixture.expected.invalidation };
const patch = (revision = layout.revision, identity = owner) => ({
  owner: identity, revision, operations: [{
    op: 'set_visibility', target: { scope: 'harmony:compact', region_id: 'core/conversation.header', id: 'core/conversation.topics' },
    visibility: 'hidden',
  }],
});

test('first paint uses bundled defaults while the first read is pending', async () => {
  let current, resolveRead;
  const reads = new UIPlacementReads(value => { current = value; });
  const reading = reads.connect(hello(), owner.hub_scope, () => new Promise(resolve => { resolveRead = resolve; }));
  assert.equal(current, undefined);
  resolveRead(response());
  await reading;
  assert.deepEqual(current, response());
});

test('the negotiated view follows reads and receipts, and never leaks into a downgraded connection', async () => {
  let current;
  const requests = [];
  const reads = new UIPlacementReads(value => { current = value; });
  const get = async view => { requests.push(['GET', view]); return response(); };
  const write = async (request, view) => { requests.push(['PATCH', view]); return response(owner, 'saved'); };
  const target = { scope: 'harmony:compact', region_id: 'core/composer.actions', id: 'core/composer.model' };
  const set = { op: 'set_entry_variant', target, variant: 'compact' };
  await reads.connect(hello(owner, [presentation]), owner.hub_scope, get, write);
  assert.deepEqual(requests, []);
  await reads.connect(hello(owner, [feature, presentation]), owner.hub_scope, get, write);
  assert.equal(current.entryPresentation, true);
  assert.ok(await reads.patch({ ...patch(), operations: [set] }));
  assert.equal(current.entryPresentation, true);
  assert.equal(current.layout.revision, 'saved');
  await reads.invalidate(event);
  await reads.connect(hello(), owner.hub_scope, unavailable, write);
  assert.ok(!current?.entryPresentation);
  await reads.connect(hello(), owner.hub_scope, get, write);
  for (const operation of [set, { op: 'set_slot', target, slot: 'in-composer' },
    { op: 'clear_override', target, leaf: 'entry_variant' }, { op: 'clear_override', target, leaf: 'slot' }]) {
    assert.equal(await reads.patch({ ...patch(), operations: [...patch().operations, operation] }), false);
  }
  assert.ok(await reads.patch(patch()));
  assert.deepEqual(requests, [['GET', presentation], ['PATCH', presentation], ['GET', presentation], ['GET', ''], ['PATCH', '']]);
});

test('older and unverified Hubs do not probe the route or reuse a snapshot', async () => {
  let current, gets = 0;
  const reads = new UIPlacementReads(value => { current = value; });
  const get = async () => { gets++; return response(); };
  await reads.connect(hello(), owner.hub_scope, get);
  assert.equal(gets, 1);
  for (const greeting of [
    { hub_id: owner.hub_scope, features: [] },
    { hub_id: owner.hub_scope, features: [feature] },
    hello({ ...owner, kind: 'future' }),
    { ...hello(), hub_id: 'unexpected-hub' },
  ]) {
    await reads.connect(greeting, owner.hub_scope, get);
    await reads.invalidate(event);
    assert.equal(gets, 1);
    assert.equal(current, undefined);
  }
});

test('503 and malformed replies only fall back to the same Hub and carrier', async () => {
  let current;
  const reads = new UIPlacementReads(value => { current = value; });
  await reads.connect(hello(), owner.hub_scope, unavailable);
  assert.equal(current, undefined, 'a cold failure uses the native default');
  await reads.connect(hello(), owner.hub_scope, async () => response());
  await reads.connect(hello(), owner.hub_scope, unavailable);
  assert.deepEqual(current, response());
  await reads.connect(hello(), owner.hub_scope, async () => ({ layout: { owner } }));
  assert.deepEqual(current, response());

  const otherCarrier = { ...owner, manager_id: 'other-carrier' };
  await reads.connect(hello(otherCarrier), owner.hub_scope, async () => response());
  assert.equal(current, undefined, 'a reply from the old carrier is discarded');
  const otherHub = { ...owner, hub_scope: 'other-hub' };
  await reads.connect(hello(otherHub), otherHub.hub_scope, unavailable);
  assert.equal(current, undefined, 'an identical Manager ID on a different Hub cannot hit the cache');

  let offlineReads = 0;
  const getWhileOffline = async () => { offlineReads++; return response(); };
  await reads.connect(hello(owner, []), owner.hub_scope, getWhileOffline);
  assert.deepEqual(current, response(), 'offline hello still names the unchanged carrier');
  reads.forgetHub(owner.hub_scope);
  await reads.connect(hello(owner, []), owner.hub_scope, getWhileOffline);
  assert.equal(current, undefined, 'forget removes matching cached values');
  assert.equal(offlineReads, 0);
});

test('the Hub roster can reenable reads when the announced carrier comes back', async () => {
  let current, gets = 0;
  const reads = new UIPlacementReads(value => { current = value; });
  await reads.connect(hello(owner, []), owner.hub_scope, async () => { gets++; return response(); });
  await reads.setCarrierAvailable('displayed-assistant', true);
  assert.equal(gets, 0);
  await reads.setCarrierAvailable(owner.manager_id, true);
  assert.equal(gets, 1);
  assert.deepEqual(current, response());
  await reads.setCarrierAvailable(owner.manager_id, false);
  await reads.invalidate(event);
  assert.equal(gets, 1);
  assert.deepEqual(current, response());
});

test('only a matching public invalidation rereads the route and bursts catch up after a pending read', async () => {
  const seen = [];
  let gets = 0, finishFirst;
  const reads = new UIPlacementReads(value => { if (value) seen.push(value.layout.revision); });
  const started = reads.connect(hello(), owner.hub_scope, async () => {
    gets++;
    if (gets === 1) return await new Promise(resolve => { finishFirst = resolve; });
    return response(owner, 'after-invalidation');
  });
  for (const other of [{ kind: 'assistant_private' }, { manager_id: 'other' }, { hub_scope: 'other-hub' }]) {
    await reads.invalidate({ ...event, owner: { ...owner, ...other } });
  }
  assert.equal(gets, 1);
  await reads.invalidate(event);
  await reads.invalidate(event);
  finishFirst(response());
  await started;
  assert.equal(gets, 2);
  assert.deepEqual(seen, ['after-invalidation']);
  await reads.invalidate(event);
  assert.equal(gets, 3);
});

test('a late completion after a Hub switch neither publishes nor populates the cache', async () => {
  let current, finishOld;
  const reads = new UIPlacementReads(value => { current = value; });
  const pending = reads.connect(hello(), owner.hub_scope, () => new Promise(resolve => { finishOld = resolve; }));
  const otherHub = { ...owner, hub_scope: 'other-hub' };
  await reads.connect(hello(otherHub), otherHub.hub_scope, async () => response(otherHub));
  finishOld(response());
  await pending;
  assert.deepEqual(current, response(otherHub));
  await reads.connect(hello(owner, []), owner.hub_scope, unavailable);
  assert.equal(current, undefined);
});

test('a pending PATCH leaves the last canonical layout visible and publishes only the matching new receipt', async () => {
  let current, status, finishPatch, writes = 0, gets = 0;
  const reads = new UIPlacementReads(value => { current = value; }, value => { status = value; });
  const get = async () => { gets++; return response(); };
  const write = request => {
    writes++;
    assert.deepEqual(request, patch());
    return new Promise(resolve => { finishPatch = resolve; });
  };
  const starting = reads.connect(hello(), owner.hub_scope, get, write);
  await reads.patch(patch());
  assert.equal(writes, 0, 'a greeting alone cannot authorize a write');
  await starting;
  await reads.patch(patch('stale'));
  await reads.patch(patch(layout.revision, { ...owner, manager_id: 'displayed-assistant' }));
  assert.equal(writes, 0, 'only the current public owner and its fresh revision can be edited');
  const saving = reads.patch(patch());
  assert.equal(status, 'saving');
  assert.deepEqual(current, response());
  await reads.patch(patch());
  assert.equal(writes, 1);
  finishPatch({ layout: response(owner, 'committed').layout });
  await saving;
  assert.equal(status, 'ready');
  assert.deepEqual(current, response(owner, 'committed'));
  assert.equal(gets, 1, 'a complete receipt can update the projection directly');
});

test('409 and placement conflict codes reread once and require a fresh user action', async () => {
  for (const error of [{ status: 409 }, { code: 'revision_conflict' }, { code: 'recommendation_conflict' },
    { code: 'anchor_unavailable' }, { status: 403, code: 'owner_mismatch' }]) {
    let current, status, gets = 0;
    const sent = [];
    const reads = new UIPlacementReads(value => { current = value; }, value => { status = value; });
    await reads.connect(hello(), owner.hub_scope, async () => response(owner, gets++ === 0 ? layout.revision : 'latest'),
      async request => {
        sent.push(request.revision);
        if (sent.length === 1) throw error;
        return { layout: response(owner, 'committed').layout };
      });
    await reads.patch(patch());
    assert.equal(status, 'conflict');
    assert.deepEqual(current, response(owner, 'latest'));
    assert.equal(gets, 2);
    await reads.patch(patch());
    assert.deepEqual(sent, [layout.revision]);
    await reads.patch(patch(current.layout.revision));
    assert.deepEqual(sent, [layout.revision, 'latest']);
    assert.equal(status, 'ready');
  }
});

test('503 and older Hubs block writes even when an old snapshot was editable', async () => {
  let current, status, gets = 0, writes = 0;
  const reads = new UIPlacementReads(value => { current = value; }, value => { status = value; });
  const get = async () => response(owner, gets++ === 0 ? layout.revision : 'recovered');
  const write = async () => { writes++; return unavailable(); };
  await reads.connect(hello(), owner.hub_scope, get, write);
  await reads.patch(patch());
  assert.equal(status, 'unavailable');
  assert.deepEqual(current, response());
  await reads.patch(patch());
  assert.equal(writes, 1);
  assert.equal(gets, 1);
  await reads.retry();
  assert.equal(status, 'ready');
  assert.deepEqual(current, response(owner, 'recovered'));
  await reads.connect(hello(owner, []), owner.hub_scope, get, write);
  assert.equal(status, 'offline');
  await reads.retry();
  await reads.patch(patch('recovered'));
  assert.equal(writes, 1);
  assert.equal(gets, 2);
  await reads.connect({ hub_id: owner.hub_scope, features: [] }, owner.hub_scope, get, write);
  assert.equal(status, 'legacy');
  assert.equal(current, undefined);
  await reads.patch(patch('recovered'));
  assert.equal(writes, 1);
  assert.equal(gets, 2);
});

test('an invalidation during a write reads after settlement, and a receipt from a retired connection is ignored', async () => {
  let current, finishPatch, gets = 0;
  const reads = new UIPlacementReads(value => { current = value; });
  const get = async () => response(owner, gets++ === 0 ? layout.revision : 'remote-after-save');
  const write = () => new Promise(resolve => { finishPatch = resolve; });
  await reads.connect(hello(), owner.hub_scope, get, write);
  const saving = reads.patch(patch());
  await reads.invalidate(event);
  assert.equal(gets, 1);
  finishPatch({ layout: response(owner, 'committed').layout });
  await saving;
  assert.equal(gets, 2);
  assert.equal(current.layout.revision, 'remote-after-save');

  const late = reads.patch(patch(current.layout.revision));
  const otherHub = { ...owner, hub_scope: 'other-hub' };
  await reads.connect(hello(otherHub), otherHub.hub_scope, async () => response(otherHub));
  finishPatch({ layout: response(owner, 'late').layout });
  await late;
  assert.deepEqual(current, response(otherHub));
  await reads.connect(hello(owner, []), owner.hub_scope, get, write);
  assert.equal(current.layout.revision, 'remote-after-save', 'late receipt must not poison the reconnect cache');
});
