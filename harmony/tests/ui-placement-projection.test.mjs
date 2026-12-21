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

const { nativeActionOrder, placementMovePatch, projectUIPlacements } = await import('../entry/src/main/ets/core/UIPlacementProjection.ts');
const { composerModelEditor, deviceChatToolRows, composerModelVariant, composerModelVariantPatch,
  conversationActionLayout, conversationHeaderLayout, conversationHeaderPatch, conversationHeaderRows,
  conversationPlacementPatch, conversationPlacementReset, conversationPlacementRows } =
  await import('../entry/src/main/ets/core/ConversationPlacements.ts');
const { cases } = JSON.parse(readFileSync(new URL('../../spec/fixtures/ui-placements/upgrades.json', import.meta.url), 'utf8'));
const tasks = 'core/conversation.tasks';
const voice = 'module/voice/open';
const header = {
  id: 'core/conversation.header',
  entries: [tasks, voice, 'core/conversation.find'],
  variants: ['standard', 'spacious', 'dense', 'slim'],
};

test('Harmony inherits only its form factor in the shared three-layer upgrade fixture', () => {
  const { input, expected } = cases.find(row => row.name === 'three_layers_resolve_each_sheet_before_applying_the_next');
  const compact = expected.views.find(view => view.host === 'harmony');
  for (const recommendation of [input.before, input.after]) {
    const projected = projectUIPlacements(input.layout, recommendation, header, 'compact');
    const shared = compact.projection[0];
    assert.deepEqual(projected, {
      ...shared,
      entries: shared.entries.map(entry => ({ ...entry, binding: { ...entry.binding, hosts: ['harmony'] } })),
    });
    assert.deepEqual(projected.entries.filter(entry => entry.visibility !== 'hidden'), compact.visible);
    const regular = projectUIPlacements(input.layout, recommendation, header, 'regular');
    assert.equal(regular.entries[0].visibility, 'more');
    assert.equal(regular.limit, 5);
    assert.equal(regular.variant, 'spacious');
  }
});

test('the whole accepted baseline precedes overrides and the Harmony scope applies last in each sheet', () => {
  const { input } = cases.find(row => row.name === 'three_layers_resolve_each_sheet_before_applying_the_next');
  const layout = structuredClone(input.layout);
  layout.baseline.unshift({
    scope: 'harmony:compact', region_id: header.id, entries: [{ id: tasks, visibility: 'pinned' }],
    variant: 'dense', limit: 7,
  });
  const project = () => projectUIPlacements(layout, input.after, header, 'compact');
  assert.equal(project().entries[0].visibility, 'hidden', 'global override supersedes client baseline');
  assert.equal(project().variant, 'dense', 'absent override inherits the client baseline variant');
  layout.overrides.unshift({
    scope: 'harmony:compact', region_id: header.id, entries: [{ id: tasks, visibility: 'more' }], limit: 0,
  });
  assert.equal(project().entries[0].visibility, 'more');
  assert.equal(project().limit, 0, 'an explicit zero survives scope resolution');
});

test('an upgraded recommendation never activates an entry or a new host on its own', () => {
  const { input } = cases.find(row => row.name === 'existing_id_gets_its_first_phone_implementation');
  const region = {
    id: 'core/library.toolbar', entries: ['core/library.open', 'core/library.choose'], variants: ['standard'],
  };
  for (const recommendation of [input.before, input.after]) {
    assert.deepEqual(projectUIPlacements(input.layout, recommendation, region, 'compact').entries, []);
  }
  const threeLayers = cases.find(row => row.name === 'three_layers_resolve_each_sheet_before_applying_the_next').input;
  assert.deepEqual(
    projectUIPlacements(threeLayers.layout, threeLayers.after, header, 'regular'),
    projectUIPlacements(threeLayers.layout, threeLayers.before, header, 'regular'),
  );
});

test('the shared upgrade fixture keeps accepted order, grouping, and variant for a bound native host', () => {
  const { input, expected } = cases.find(row => row.name === 'frozen_visibility_order_group_and_variant');
  const layout = structuredClone(input.layout);
  const recommendations = structuredClone([input.before, input.after]);
  // Give this host the same accepted binding as the fixture's two existing hosts.
  for (const sheet of [layout.baseline, ...recommendations.map(value => value.baseline)]) {
    for (const bucket of sheet) {
      for (const entry of bucket.entries ?? []) {
        if (entry.binding?.hosts.includes('ios')) entry.binding.hosts.push('harmony');
      }
    }
  }
  const expectedView = expected.views.find(view => view.host === 'ios');
  for (const recommendation of recommendations) {
    const projection = projectUIPlacements(layout, recommendation, header, 'compact');
    assert.deepEqual(projection.entries.map(entry => ({
      region_id: projection.region_id, id: entry.id, visibility: entry.visibility,
      group: entry.binding.group, variant: projection.variant,
    })), expectedView.visible);
  }
});

test('unknown IDs, visibility values, variants, and scopes leave the inherited projection intact', () => {
  const { input } = cases.find(row => row.name === 'three_layers_resolve_each_sheet_before_applying_the_next');
  const layout = structuredClone(input.layout);
  layout.overrides.push(
    { scope: 'harmony:future', region_id: header.id, limit: 1, variant: 'dense' },
    { scope: 'harmony:regular', region_id: header.id, variant: 'future', order: ['core/future'],
      entries: [{ id: 'core/future', visibility: 'pinned' }, { id: tasks, visibility: 'future' }] },
  );
  assert.deepEqual(
    projectUIPlacements(layout, input.after, header, 'regular'),
    projectUIPlacements(input.layout, input.after, header, 'regular'),
  );
});

const conversation = 'core/conversation.';
const names = ['new-chat', 'share', 'ask-on-side', 'export', 'topics', 'files', 'terminal'];
const headerEntries = names.map((name, index) => ({
  id: conversation + name, visibility: index === 0 ? 'pinned' : 'more', binding: { hosts: ['harmony'] },
}));
const headerRecommendation = {
  digest: 'current-catalog',
  baseline: [
    { scope: 'global', region_id: header.id, entries: headerEntries.slice(0, 5), limit: 4 },
    { scope: 'harmony:compact', region_id: header.id, entries: headerEntries.slice(5) },
  ],
};
const headerRead = (baseline = headerRecommendation.baseline, overrides = []) => ({
  layout: { owner: { kind: 'hub_public', hub_scope: 'example-hub', manager_id: 'carrier' },
    revision: 'accepted', baseline, overrides },
  recommendation: headerRecommendation,
});
const override = (scope, id, visibility) => ({ scope, region_id: header.id, entries: [{ id, visibility }] });

test('native header defaults match the Harmony recommendation on older, upgraded and fresh Hubs', () => {
  for (const scope of ['compact', 'regular']) {
    const expected = headerEntries.slice(0, scope === 'compact' ? 7 : 5).map(({ id, visibility }) => [id, visibility]);
    for (const read of [undefined, headerRead([]), headerRead()]) {
      const layout = conversationHeaderLayout(read, scope);
      assert.deepEqual([...layout.visibility], expected);
      assert.deepEqual(layout.pinned, [conversation + 'new-chat']);
    }
  }
});

test('accepted pins and hidden actions apply only to their form factor and known host bindings', () => {
  const topics = conversation + 'topics', files = conversation + 'files', share = conversation + 'share';
  const read = headerRead(undefined, [
    override('web:compact', share, 'hidden'),
    { ...override('harmony:compact', topics, 'hidden'), entries: [
      { id: topics, visibility: 'hidden' }, { id: files, visibility: 'pinned' },
    ] },
    { ...override('harmony:regular', topics, 'pinned'), entries: [
      { id: topics, visibility: 'pinned' }, { id: files, visibility: 'pinned' },
    ] },
  ]);
  const compact = conversationHeaderLayout(read, 'compact');
  assert.equal(compact.visibility.get(share), 'more');
  assert.equal(compact.visibility.get(topics), 'hidden');
  assert.ok(compact.pinned.includes(files));
  const regular = conversationHeaderLayout(read, 'regular');
  assert.ok(regular.pinned.includes(topics));
  assert.ok(!regular.visibility.has(files));
});

test('the first Harmony visibility edit adopts only the missing binding in the same conditional PATCH', () => {
  const read = headerRead([]);
  for (const [formFactor, count] of [['compact', 7], ['regular', 5]]) {
    for (const id of headerEntries.slice(0, count).map(entry => entry.id)) {
      const target = { scope: 'harmony:' + formFactor, region_id: header.id, id };
      assert.deepEqual(conversationHeaderPatch(read, formFactor, id, 'hidden'), {
        owner: read.layout.owner, revision: 'accepted', operations: [
          { op: 'adopt_recommendation', revision: 'accepted', recommendation_digest: headerRecommendation.digest,
            confirmed: [{ target, leaf: 'binding' }] },
          { op: 'set_visibility', target, visibility: 'hidden' },
        ],
      });
      assert.equal(conversationHeaderPatch(read, formFactor, id, 'restore'), undefined);
    }
  }
  assert.equal(conversationHeaderPatch(read, 'regular', conversation + 'terminal', 'pinned'), undefined);
  assert.deepEqual(read.layout.baseline, []);
});

test('existing bindings require one visibility edit and restore clears only a known local override', () => {
  const id = conversation + 'export';
  const target = { scope: 'harmony:compact', region_id: header.id, id };
  const read = headerRead(undefined, [override('web:compact', id, 'hidden'), override('harmony:regular', id, 'hidden')]);
  assert.deepEqual(conversationHeaderPatch(read, 'compact', id, 'pinned').operations, [
    { op: 'set_visibility', target, visibility: 'pinned' },
  ]);
  assert.equal(conversationHeaderPatch(read, 'compact', id, 'restore'), undefined);
  const local = override(target.scope, id, 'pinned');
  read.layout.overrides.push(local);
  assert.deepEqual(conversationHeaderPatch(read, 'compact', id, 'restore').operations, [
    { op: 'clear_override', target, leaf: 'visibility' },
  ]);
  local.entries[0].visibility = 'future';
  assert.equal(conversationHeaderPatch(read, 'compact', id, 'restore'), undefined);
});

test('layout settings retain acknowledged values during saves and downgrade', () => {
  const id = conversation + 'share';
  const read = headerRead(undefined, [override('harmony:compact', id, 'hidden')]);
  for (const status of ['saving', 'offline', 'unavailable', 'loading', 'legacy']) {
    const rows = conversationHeaderRows(read, 'compact', status);
    assert.equal(rows.find(row => row.id === id).visibility, 'hidden');
    assert.ok(rows.every(row => !row.canEdit && !row.canRestore));
  }
  const conflict = conversationHeaderRows(read, 'compact', 'conflict').find(row => row.id === id);
  assert.equal(conflict.visibility, 'hidden');
  assert.ok(conflict.canEdit && conflict.canRestore);
  assert.equal(conversationHeaderRows(read, 'regular', 'ready').length, 5);
});

const footerID = 'core/message.footer', composerID = 'core/composer.actions';
const copy = 'core/message.copy', useContext = 'core/message.use-as-context';
const translate = 'core/message.translate', usage = 'core/message.turn-usage';
const attach = 'core/composer.open-attachments', model = 'core/composer.model', local = 'core/composer.attach-local';
const bound = (id, visibility) => ({ id, visibility, binding: { hosts: ['web', 'harmony'] } });
const nativeRecommendation = {
  digest: 'phase-4',
  baseline: [
    { scope: 'global', region_id: footerID, entries: [
      bound(copy, 'pinned'), bound(translate, 'pinned'), bound(usage, 'pinned'), bound(useContext, 'more'),
      { id: 'core/message.delete', visibility: 'more', binding: { hosts: ['web'] } },
    ] },
    { scope: 'harmony:compact', region_id: footerID, entries: [{ id: copy, visibility: 'more' }] },
    { scope: 'harmony:regular', region_id: footerID, entries: [{ id: copy, visibility: 'more' }] },
    { scope: 'global', region_id: composerID, entries: [
      bound(attach, 'pinned'), bound(model, 'pinned'), bound(local, 'more'),
      { id: 'core/composer.send', visibility: 'hidden', binding: { hosts: ['harmony'] } },
    ] },
  ],
};
const nativeRead = (baseline = nativeRecommendation.baseline, overrides = []) =>
  ({ layout: { ...headerRead().layout, baseline, overrides }, recommendation: nativeRecommendation });
const placement = (scope, region_id, entries, order) => ({ scope, region_id, entries, order });

test('entry presentation inherits by leaf without treating unknown values as a region variant', () => {
  const read = nativeRead(undefined, [
    placement('global', composerID, [{ id: model, slot: 'future-slot', variant: 'compact' }]),
    placement('compact', composerID, [{ id: model, visibility: 'more' }]),
    placement('harmony:compact', composerID, [{ id: model, variant: 'future-style' }]),
  ]);
  const choice = { scope: 'harmony:compact', region_id: composerID, id: model,
    slots: ['future-slot'], variants: ['compact', 'future-style'] };
  read.recommendation = { ...nativeRecommendation, entry_choices: [choice, { ...choice, scope: 'web:compact' },
    { ...choice, scope: 'harmony:regular' }, { ...choice, region_id: footerID }, { ...choice, id: 'unregistered' }] };
  const region = { id: composerID, entries: [model], variants: [] };
  const projected = projectUIPlacements(read.layout, read.recommendation, region, 'compact');
  assert.deepEqual(projected.entry_choices, [choice]);
  assert.equal(projected.variant, undefined);
  assert.deepEqual(projected.entries[0], { id: model, visibility: 'more', binding: { group: undefined, hosts: ['harmony'] },
    slot: 'future-slot', variant: 'future-style' });
  assert.equal(projectUIPlacements(read.layout, read.recommendation, region, 'regular').entries[0].variant, 'compact');
});

const modelTarget = { scope: 'harmony:compact', region_id: composerID, id: model };
const modelChoices = { ...modelTarget, variants: ['full', 'future', 'compact'] };
function modelRead(leaf = {}, choices = [modelChoices]) {
  const read = nativeRead(undefined, [placement(modelTarget.scope, composerID, [{ id: model, ...leaf }])]);
  return { ...read, entryPresentation: true, recommendation: { ...nativeRecommendation, entry_choices: choices } };
}

test('both negotiated Harmony windows preview, switch and restore the model without editing slots or other scopes', () => {
  const choices = ['harmony:compact', 'harmony:regular'].map(scope => ({ ...modelTarget, scope,
    variants: ['full', 'compact'], visibilities: ['pinned', 'more', 'hidden'] }));
  for (const form of ['compact', 'regular']) {
    const scope = 'harmony:' + form, target = { ...modelTarget, scope };
    const read = modelRead({}, choices);
    read.layout.overrides = [placement(scope, composerID, [{ id: model, visibility: 'more', variant: 'compact' }]),
      placement('web:regular', composerID, [{ id: model, variant: 'full', slot: 'bottom-bar' }])];
    const editor = composerModelEditor(read, form);
    assert.deepEqual(editor.choices, ['full', 'compact', 'restore']);
    assert.equal(editor.variant, composerModelVariant(conversationActionLayout(read, form, 'composer')));
    assert.equal(editor.variant, 'compact');
    assert.deepEqual(composerModelVariantPatch(read, form, 'full').operations, [{ op: 'set_entry_variant', target, variant: 'full' }]);
    const clear = { op: 'clear_override', target, leaf: 'entry_variant' };
    assert.deepEqual(composerModelVariantPatch(read, form, 'restore').operations, [clear]);
    assert.deepEqual(conversationPlacementReset(read, form, 'composer').operations, [
      { op: 'clear_override', target, leaf: 'visibility' }, clear,
    ]);
    read.layout.overrides.shift();
    assert.deepEqual(composerModelEditor(read, form), { variant: 'full', choices: ['full', 'compact'] });
    assert.equal(conversationPlacementReset(read, form, 'composer'), undefined);
  }
  const narrowed = modelRead({ variant: 'compact' }, [{ ...modelTarget, variants: ['full'] }]);
  assert.equal(composerModelVariantPatch(narrowed, 'compact', 'restore'), undefined);
});

test('entry choices inherit per leaf in scope order, independent of recommendation order', () => {
  const region = { id: composerID, entries: [model, attach], variants: [] };
  const global = { ...modelTarget, scope: 'global', slots: ['inline'], variants: ['full'], visibilities: ['pinned'] };
  const compact = { ...modelTarget, scope: 'compact', variants: ['compact'], visibilities: ['more'] };
  const attachment = { ...modelTarget, scope: 'global', id: attach, slots: ['more'] };
  for (const leaf of ['slots', 'variants', 'visibilities']) {
    const read = modelRead({}, [{ ...modelTarget, [leaf]: [] }, compact, global, attachment]);
    const projected = projectUIPlacements(read.layout, read.recommendation, region, 'compact');
    assert.deepEqual(projected.entry_choices, [
      { ...global, ...compact, scope: modelTarget.scope, [leaf]: [] },
      { ...attachment, scope: modelTarget.scope },
    ]);
  }
});

test('the model editor uses inherited variants but writes only to the current Harmony scope', () => {
  const client = { ...modelTarget, slots: [], variants: undefined };
  const read = modelRead({}, [
    { ...modelChoices, scope: 'global' },
    { ...modelTarget, scope: 'compact', variants: ['compact'] },
    client,
  ]);
  assert.deepEqual(composerModelEditor(read, 'regular'), { variant: 'full', choices: ['full', 'compact'] });
  assert.deepEqual(composerModelEditor(read, 'compact'), { variant: 'full', choices: ['compact'] });
  assert.equal(composerModelVariantPatch(read, 'compact', 'full'), undefined);
  assert.deepEqual(composerModelVariantPatch(read, 'compact', 'compact').operations,
    [{ op: 'set_entry_variant', target: modelTarget, variant: 'compact' }]);
  client.variants = [];
  assert.equal(composerModelEditor(read, 'compact'), undefined);
  assert.equal(composerModelVariantPatch(read, 'compact', 'compact'), undefined);
});

test('the native picker defaults to full and only a negotiated accepted compact leaf shortens it', () => {
  const style = read => composerModelVariant(conversationActionLayout(read, 'compact', 'composer'));
  for (const read of [undefined, nativeRead(), modelRead(), modelRead({ variant: 'full' }),
    { ...modelRead({ variant: 'compact' }), entryPresentation: false }, modelRead({ variant: 'future' })]) {
    assert.equal(style(read), 'full');
  }
  const read = modelRead({ variant: 'compact', slot: 'future-slot' }, []);
  assert.equal(style(read), 'compact', 'slot fallback keeps the native position independently of the variant');
  const actions = conversationActionLayout(read, 'compact', 'composer');
  assert.equal(actions.visibility.get(model), 'pinned');
  assert.deepEqual(actions.orders, []);
  assert.equal(composerModelVariant(conversationActionLayout(read, 'regular', 'composer')), 'full');
  read.layout.baseline = [];
  assert.equal(style(read), 'full', 'an unaccepted binding cannot change the native picker');
});

test('the model style control and PATCH require negotiated choices for this window, region, entry and host', () => {
  for (const read of [nativeRead(), { ...nativeRead(), entryPresentation: true },
    { ...modelRead(), entryPresentation: false }, modelRead({}, []), modelRead({}, [modelTarget]),
    ...[{ scope: 'web:compact' }, { scope: 'regular' }, { scope: 'harmony:regular' }, { region_id: footerID },
      { id: local }, { variants: ['future'] }].map(fields => modelRead({}, [{ ...modelChoices, ...fields }]))]) {
    assert.equal(composerModelEditor(read, 'compact'), undefined);
    assert.equal(composerModelVariantPatch(read, 'compact', 'compact'), undefined);
    assert.equal(composerModelVariantPatch(read, 'compact', 'restore'), undefined);
  }
  const read = modelRead({}, [{ ...modelTarget, variants: ['compact'] }]);
  assert.deepEqual(composerModelEditor(read, 'compact'), { variant: 'full', choices: ['compact'] });
  assert.equal(composerModelVariantPatch(read, 'compact', 'full'), undefined);
  assert.equal(composerModelVariantPatch(read, 'compact', 'future'), undefined);
  read.recommendation.baseline = [];
  assert.equal(composerModelEditor(read, 'compact'), undefined);
});

test('setting and restoring the model variant touch only the local entry leaf, including first binding adoption', () => {
  const read = modelRead({ visibility: 'more', slot: 'future-slot', variant: 'compact' });
  const target = modelTarget;
  const set = { op: 'set_entry_variant', target, variant: 'full' };
  const clear = { op: 'clear_override', target, leaf: 'entry_variant' };
  assert.deepEqual(composerModelEditor(read, 'compact'), { variant: 'compact', choices: ['full', 'compact', 'restore'] });
  assert.deepEqual(composerModelVariantPatch(read, 'compact', 'full'), {
    owner: read.layout.owner, revision: read.layout.revision, operations: [set],
  });
  assert.deepEqual(composerModelVariantPatch(read, 'compact', 'restore').operations, [clear]);
  assert.deepEqual(conversationPlacementReset(read, 'compact', 'composer').operations,
    [{ op: 'clear_override', target, leaf: 'visibility' }, clear]);
  assert.deepEqual(conversationPlacementPatch(read, 'compact', 'composer', model, 'hidden').operations,
    [{ op: 'set_visibility', target, visibility: 'hidden' }]);
  assert.equal(composerModelVariantPatch(read, 'regular', 'restore'), undefined);
  read.layout.overrides[0].scope = 'global';
  assert.deepEqual(composerModelEditor(read, 'compact'), { variant: 'compact', choices: ['full', 'compact'] });
  assert.equal(composerModelVariantPatch(read, 'compact', 'restore'), undefined);
  read.layout.baseline = [];
  assert.deepEqual(composerModelVariantPatch(read, 'compact', 'full').operations, [
    { op: 'adopt_recommendation', revision: read.layout.revision, recommendation_digest: read.recommendation.digest,
      confirmed: [{ target, leaf: 'binding' }] }, set,
  ]);
  const future = modelRead({ slot: 'future-slot', variant: 'future' });
  assert.equal(conversationPlacementReset(future, 'compact', 'composer'), undefined);
  assert.deepEqual(future.layout.overrides[0].entries[0], { id: model, slot: 'future-slot', variant: 'future' });
});

test('fresh, upgraded and old Hubs retain native menu positions and existing tools', () => {
  for (const factor of ['compact', 'regular']) {
    for (const read of [undefined, nativeRead([]), nativeRead()]) {
      const messages = conversationActionLayout(read, factor, 'messages');
      assert.equal(messages.visibility.get(copy), 'more');
      assert.deepEqual([...messages.visibility].filter(([, position]) => position === 'pinned').map(([id]) => id),
        [translate, usage]);
      assert.ok(!messages.visibility.has('core/message.delete'));

      const composer = conversationActionLayout(read, factor, 'composer');
      assert.equal(composer.visibility.get(attach), 'pinned');
      assert.equal(composer.visibility.get(local), 'more');
      assert.ok(!composer.visibility.has('core/composer.send'));
    }
  }
});

test('a binding adopted on top of an older Web pin keeps the shortcut in the native menu until explicitly pinned', () => {
  const read = nativeRead(nativeRecommendation.baseline.filter(bucket => bucket.scope === 'global'));
  assert.equal(conversationActionLayout(read, 'compact', 'messages').visibility.get(copy), 'more');
  read.layout.overrides.push(placement('harmony:regular', footerID, [{ id: copy, visibility: 'pinned' }]));
  assert.equal(conversationActionLayout(read, 'regular', 'messages').visibility.get(copy), 'pinned');
  assert.equal(conversationActionLayout(read, 'compact', 'messages').visibility.get(copy), 'more');
  assert.equal(conversationPlacementRows(read, 'regular', 'ready', 'messages').find(row => row.id === copy).visibility, 'pinned');
  assert.equal(conversationPlacementRows(read, 'regular', 'ready', 'composer').find(row => row.id === attach).visibility, 'pinned');
});

test('the native order applies scoped order leaves without moving host-owned slots', () => {
  const read = nativeRead(undefined, [
    placement('harmony:compact', footerID, [{ id: copy, visibility: 'pinned' }], [useContext, copy]),
    placement('harmony:regular', composerID, [{ id: attach, visibility: 'hidden' }], [model, attach]),
    placement('ios:regular', footerID, [{ id: copy, visibility: 'hidden' }], [useContext, copy]),
  ]);
  const messageSlots = [copy, 'read-aloud', useContext];
  assert.deepEqual(nativeActionOrder(messageSlots, conversationActionLayout(read, 'compact', 'messages')),
    [useContext, 'read-aloud', copy]);
  assert.deepEqual(nativeActionOrder(messageSlots, conversationActionLayout(read, 'regular', 'messages')), messageSlots);
  const composerSlots = [attach, 'send', model];
  assert.deepEqual(nativeActionOrder(composerSlots, conversationActionLayout(read, 'regular', 'composer')),
    [model, 'send', attach]);
  assert.deepEqual(nativeActionOrder(composerSlots, conversationActionLayout(read, 'compact', 'composer')), composerSlots);
  assert.equal(conversationActionLayout(read, 'regular', 'composer').visibility.get(attach), 'hidden');
});

test('arrows swap neighbors in one visible destination and follow the acknowledged native order', () => {
  for (const form of ['compact', 'regular']) {
    const scope = 'harmony:' + form;
    const read = nativeRead();
    const composer = () => conversationPlacementRows(read, form, 'ready', 'composer');
    const move = (id, delta) => placementMovePatch(read, form, composer().find(row => row.id === id), delta);
    const target = { scope, region_id: composerID, id: model };
    const expected = { owner: read.layout.owner, revision: read.layout.revision,
      operations: [{ op: 'move_before', target, before_id: attach }] };
    assert.deepEqual(move(attach, 1), expected);
    assert.deepEqual(move(model, -1), expected);
    assert.equal(move(attach, -1), undefined);
    assert.equal(move(model, 1), undefined);
    assert.equal(move(local, -1), undefined);
    read.layout.overrides = [placement(scope, composerID, [], [model, attach])];
    assert.deepEqual(composer().slice(0, 2).map(row => row.id), [model, attach]);
    assert.deepEqual(move(attach, -1).operations, [{ op: 'move_before', target: { ...target, id: attach }, before_id: model }]);
    assert.deepEqual(conversationPlacementReset(read, form, 'composer').operations.map(op => op.leaf), ['order', 'order']);
    read.layout.overrides[0].entries = [{ id: model, visibility: 'hidden' }];
    assert.equal(move(attach, -1), undefined);
    assert.equal(move(model, 1), undefined);
    const messages = conversationPlacementRows(read, form, 'ready', 'messages');
    assert.equal(messages.find(row => row.id === copy).moveDown, useContext);
    assert.equal(messages.find(row => row.id === translate).moveDown, usage);
    for (const status of ['legacy', 'saving', 'offline']) {
      const locked = conversationPlacementRows(read, form, status, 'messages').find(row => row.id === usage);
      assert.equal(placementMovePatch(read, form, locked, -1), undefined);
    }
  }
});

test('first move adopts only the two required bindings, and fixed title actions have no arrows', () => {
  const read = nativeRead([]);
  const rows = conversationPlacementRows(read, 'regular', 'ready', 'composer');
  const operations = placementMovePatch(read, 'regular', rows[0], 1).operations;
  assert.deepEqual(operations.flatMap(op => op.confirmed ?? []).map(item => [item.target.id, item.leaf]),
    [[model, 'binding'], [attach, 'binding']]);
  assert.equal(operations.at(-1).op, 'move_before');
  const title = headerRead(undefined, [{ scope: 'harmony:regular', region_id: header.id, entries: [
    { id: conversation + 'topics', visibility: 'pinned' }, { id: conversation + 'share', visibility: 'pinned' }
  ] }]);
  const actions = conversationHeaderRows(title, 'regular', 'ready');
  assert.equal(actions[0].moveDown, undefined);
  assert.equal(actions.find(row => row.id === conversation + 'export').moveDown, undefined);
  assert.equal(actions.find(row => row.id === conversation + 'share').moveDown, conversation + 'topics');
});

test('saved shortcut moves stay with the current assistant and only reorder pinned prompts', async () => {
  const { savedPromptPlacementRows, savedPromptPlacementID } = await import('../entry/src/main/ets/core/SavedPromptPlacements.ts');
  const prompts = ['first', 'second', 'third'].map(id => ({ id, name: id }));
  const [first, second, third] = prompts.map(prompt => savedPromptPlacementID(prompt.id));
  const region_id = 'core/composer.saved-prompts', scope = 'harmony:regular';
  const baseline = [placement('global', region_id, [bound(first, 'pinned'), bound(second, 'more'), bound(third, 'pinned')])];
  const owner = { kind: 'assistant_private', manager_id: 'assistant', hub_scope: 'example' };
  const read = { layout: { owner, revision: 'saved', baseline, overrides: [placement(scope, region_id, [], [third, first])] },
    recommendation: { digest: 'prompt-list', baseline } };
  const rows = savedPromptPlacementRows(read, 'regular', 'ready', prompts);
  assert.deepEqual(rows.map(row => row.id), [third, second, first]);
  assert.deepEqual(placementMovePatch(read, 'regular', rows[2], -1), { owner, revision: 'saved', operations: [
    { op: 'move_before', target: { scope, region_id, id: first }, before_id: third }
  ] });
  assert.equal(rows[1].moveUp, undefined);
});

test('the first edit and section reset use only the registered region and current window scope', () => {
  for (const [form, section, region, id, position] of [
    ['compact', 'messages', footerID, copy, 'hidden'],
    ['regular', 'composer', composerID, local, 'pinned'],
  ]) {
    const read = nativeRead([]);
    const target = { scope: 'harmony:' + form, region_id: region, id };
    const edit = conversationPlacementPatch(read, form, section, id, position);
    assert.deepEqual(edit.operations, [
      { op: 'adopt_recommendation', revision: read.layout.revision, recommendation_digest: nativeRecommendation.digest,
        confirmed: [{ target, leaf: 'binding' }] },
      { op: 'set_visibility', target, visibility: position },
    ]);
    assert.equal(conversationPlacementReset(read, form, section), undefined);
    read.layout.overrides.push(placement(target.scope, region, [{ id, visibility: position }], [id, 'core/future']));
    assert.deepEqual(conversationPlacementReset(read, form, section).operations, [
      { op: 'clear_override', target, leaf: 'visibility' },
      { op: 'clear_override', target, leaf: 'order' },
    ]);
    assert.equal(conversationPlacementReset(read, form === 'compact' ? 'regular' : 'compact', section), undefined);
    for (const status of ['legacy', 'unavailable']) {
      assert.ok(conversationPlacementRows(read, form, status, section).every(row => !row.canEdit && !row.canRestore));
    }
  }
  assert.equal(conversationPlacementPatch(nativeRead(), 'compact', 'composer', 'core/composer.send', 'hidden'), undefined);
});

test('only shipped menus fall back to More before adoption, accepted defaults and scoped choices win', () => {
  const messages = ['core/message.ask-on-side', 'core/message.send-to-main'];
  const composer = ['core/composer.reference-knowledge', 'core/composer.reference-todo',
    'core/composer.reference-inbox', 'core/composer.ask-on-side', 'core/composer.mention'];
  for (const [section, region, ids] of [['messages', footerID, messages], ['composer', composerID, composer]]) {
    const unknown = 'core/future.action';
    const recommendation = placement('global', region, [...ids.map(id => bound(id, 'hidden')), bound(unknown, 'more')]);
    const read = nativeRead([]);
    read.recommendation = { ...nativeRecommendation, baseline: [recommendation] };
    const accepted = { ...read, layout: { ...read.layout, baseline: [recommendation],
      overrides: [placement('harmony:regular', region, ids.map(id => ({ id, visibility: 'more' })))] } };
    for (const form of ['compact', 'regular']) {
      const legacy = conversationActionLayout(undefined, form, section);
      const upgraded = conversationActionLayout(read, form, section);
      const current = conversationActionLayout(accepted, form, section);
      const rows = conversationPlacementRows(read, form, 'ready', section);
      for (const id of ids) {
        assert.equal(legacy.visibility.get(id), 'more');
        assert.equal(upgraded.visibility.get(id), 'more');
        assert.equal(current.visibility.get(id), form === 'compact' ? 'hidden' : 'more');
        const row = rows.find(candidate => candidate.id === id);
        assert.ok(row.canEdit);
        assert.equal(row.visibility, 'more');
        assert.equal(!!row.menuOnly, section === 'composer');
        assert.deepEqual(conversationPlacementPatch(read, form, section, id, 'hidden').operations.map(op => op.op),
          ['adopt_recommendation', 'set_visibility']);
      }
      assert.equal(current.visibility.has(unknown), false);
      assert.equal(conversationPlacementPatch(read, form, section, unknown, 'more'), undefined);
      for (const id of section === 'messages' ? ['read-aloud'] : ['ocr', 'doc_scan']) {
        assert.equal(legacy.visibility.get(id), 'more');
        assert.equal(conversationActionLayout(read, form, section, [id]).visibility.get(id), 'hidden');
        assert.equal(conversationPlacementPatch(read, form, section, id, 'more'), undefined);
      }
    }
  }
});

test('device rows offer only existing local choices and never create public placement edits', () => {
  const rows = deviceChatToolRows('compact', ['ocr'], true);
  assert.deepEqual(rows.map(row => [row.id, row.visibility]),
    [['read-aloud', 'more'], ['ocr', 'hidden'], ['doc_scan', 'more']]);
  for (const row of rows) {
    assert.ok(row.menuOnly && row.canEdit && !row.canRestore);
    assert.ok(!row.region.entries.includes(row.id));
  }
  assert.ok(deviceChatToolRows('regular', [], false).every(row => !row.canEdit));
});
