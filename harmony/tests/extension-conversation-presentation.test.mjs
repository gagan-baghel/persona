import assert from 'node:assert/strict';
import test from 'node:test';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { testFixture } from './support/test-resources.mjs';

registerHooks({
  resolve(specifier, context, next) {
    if (specifier === '@kit.ArkTS') return { url: 'mock:arkts', shortCircuit: true };
    if (context.parentURL?.endsWith('/models/ExtensionUI.ets')) {
      if (specifier === './ClientModel') return { url: 'mock:client', shortCircuit: true };
      if (specifier === './HubRepository') return { url: 'mock:repository', shortCircuit: true };
      if (specifier === '../design/Strings') return { url: 'mock:strings', shortCircuit: true };
    }
    if (context.parentURL?.endsWith('/models/ExtensionNavigation.ets') && specifier === './ClientModel') {
      return { url: 'mock:client', shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ets') && specifier.startsWith('.') && !specifier.endsWith('.ts')) {
      const base = new URL(specifier, context.parentURL);
      return { url: base.href + (existsSync(new URL(base.href + '.ts')) ? '.ts' : '.ets'), shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'mock:arkts') {
      return {
        format: 'module',
        source: "export const url = { URL: { parseURL: value => new URL(value) } }; export const util = { TextEncoder: { create: () => ({ encodeInto: value => new TextEncoder().encode(value) }) }, generateRandomUUID: () => 'id-' + Math.random().toString(16).slice(2) };",
        shortCircuit: true
      };
    }
    if (url === 'mock:client') return { format: 'module', source: 'export class ClientModel {}', shortCircuit: true };
    if (url === 'mock:repository') return { format: 'module', source: 'export function segment(value) { return encodeURIComponent(value); }', shortCircuit: true };
    if (url === 'mock:strings') return { format: 'module', source: 'export function tr(value) { return value; }', shortCircuit: true };
    if (url.endsWith('.ets')) {
      const source = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*/g, '').replace(/@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(source), shortCircuit: true };
    }
    return next(url, context);
  }
});

const {
  ExtensionConversationPresenter,
  appendSuggestedStarter,
  createExtensionConversationPresenter,
  hasBoundExtensionSession,
  resolveConversationPresentation,
  resolveHostPresentation,
  sanitizeConversationContext
} = await import('../entry/src/main/ets/core/ExtensionConversationPresentation.ts');
const { hasAnyShellOverlayOpen, hasCompetingShellModalOverlay } = await import('../entry/src/main/ets/core/ShellRouteState.ts');
const { ExtensionConversationState } = await import('../entry/src/main/ets/models/ExtensionConversationState.ets');
const { ExtensionUIModel } = await import('../entry/src/main/ets/models/ExtensionUI.ets');
const createExtensionUI = testFixture(ExtensionUIModel, model => model.dispose());

const SAMPLE_ORIGIN = {
  profileId: 'profile-1',
  managerId: 'manager-1',
  extensionId: 'notes',
  uiId: 'workspace'
};

const SAMPLE_INTENT = {
  scope: 'checklist',
  object_ref: 'obj_7f2a',
  context_ref: 'ctx_91bd'
};

function makeVisit(overrides = {}) {
  let current = overrides.current ?? true;
  const openCalls = [];
  const visit = {
    origin: overrides.origin ?? SAMPLE_ORIGIN,
    intent: overrides.intent ?? SAMPLE_INTENT,
    draft: overrides.draft ?? '',
    isCurrent() {
      return current;
    },
    async openBoundSession(machine, session) {
      openCalls.push({ machine, session });
      if (!current) return false;
      if (overrides.openBoundSession) return overrides.openBoundSession(machine, session);
      return true;
    }
  };
  return {
    visit,
    openCalls,
    retire() {
      current = false;
    }
  };
}

function fixtureClient(options = {}) {
  const manager = options.manager || 'manager-1';
  const state = {
    handlers: [],
    sent: [],
    calls: [],
    connected: true,
    generation: 1,
    request: options.request || (async () => JSON.stringify({ view: { sections: [] } }))
  };
  const repository = {
    transport: {
      send(raw) { state.sent.push(JSON.parse(raw)); return true; },
      async request(path, method, body) { return state.request(path, method, body); },
      async requestBytes() { return { data: new ArrayBuffer(0), contentType: '' }; }
    },
    async call(path, method, body, op, admit) {
      state.calls.push({ path, method, body, op, admitted: admit ? admit() : true });
      return options.call ? options.call(path, method, body, op, admit) : {};
    }
  };
  const client = {
    profile: { id: 'profile-1', manager },
    get connected() { return state.connected; },
    features: options.features || [],
    connectionGeneration() { return state.generation; },
    scope() { return 'hub:' + manager; },
    owns(generation, scope) { return generation === state.generation && scope === 'hub:' + manager; },
    observeEvents(listener) {
      state.handlers.push(listener);
      return () => { state.handlers = state.handlers.filter(item => item !== listener); };
    },
    repo() { return repository; }
  };
  return { client, state, repository };
}

test('presentation mode prefers native Sheet on narrow sheet-capable viewports and degrades to full-screen page otherwise', () => {
  assert.equal(resolveHostPresentation(true, false), 'sheet');
  assert.equal(resolveHostPresentation(false, false), 'page');
  assert.equal(resolveHostPresentation(true, true), 'page');
  assert.equal(resolveHostPresentation(false, true), 'page');

  assert.equal(resolveConversationPresentation({ supportsSheet: true, wide: false, hostPresentation: 'sheet', requested: 'adaptive' }), 'sheet');
  assert.equal(resolveConversationPresentation({ supportsSheet: true, wide: false, hostPresentation: 'sheet', requested: 'sheet' }), 'sheet');
  assert.equal(resolveConversationPresentation({ supportsSheet: true, wide: false, hostPresentation: 'sheet', requested: 'panel' }), 'sheet');
  assert.equal(resolveConversationPresentation({ supportsSheet: true, wide: false, hostPresentation: 'sheet', requested: 'page' }), 'page');
  assert.equal(resolveConversationPresentation({ supportsSheet: false, wide: false, hostPresentation: 'sheet', requested: 'sheet' }), 'page');
  assert.equal(resolveConversationPresentation({ supportsSheet: true, wide: true, hostPresentation: 'sheet', requested: 'sheet' }), 'page');
  assert.equal(resolveConversationPresentation({ supportsSheet: true, wide: false, hostPresentation: 'page', requested: 'sheet' }), 'page');

  let supportsSheet = true;
  let wide = false;
  const presenter = createExtensionConversationPresenter({
    supportsSheet: () => supportsSheet,
    isWide: () => wide
  });
  const { visit } = makeVisit({ draft: 'Keep while rotating' });
  assert.equal(presenter.host.presentation, 'sheet');
  assert.equal(presenter.host.open(visit), true);
  assert.equal(presenter.snapshot().presentation, 'sheet');
  assert.equal(presenter.snapshot().draft, 'Keep while rotating');

  // Unfolding into wide mode degrades cleanly to full-screen page without dropping the draft.
  wide = true;
  assert.equal(presenter.host.presentation, 'page');
  presenter.syncViewport();
  assert.equal(presenter.snapshot().presentation, 'page');
  assert.equal(presenter.snapshot().draft, 'Keep while rotating');

  // Folding back restores native Sheet on narrow sheet-capable viewports.
  wide = false;
  presenter.syncViewport();
  assert.equal(presenter.snapshot().presentation, 'sheet');

  // Losing sheet capability degrades immediately to page.
  supportsSheet = false;
  presenter.syncViewport();
  assert.equal(presenter.snapshot().presentation, 'page');
});

test('five everyday-user states, honest local-draft fallback, and action dispatch preserve drafts safely', async () => {
  const presenter = new ExtensionConversationPresenter({
    resolveContext: () => ({
      title: 'Weekend checklist',
      focus: 'Packing notes',
      included: ['Selected checklist', '  ', 'Packing notes'],
      excluded: ['Other pages', '']
    })
  });

  // Without a server binding RPC, open defaults honestly to local-draft unsupported mode.
  const { visit, openCalls } = makeVisit();
  assert.equal(presenter.host.open(visit), true);
  let snap = presenter.snapshot();
  assert.equal(snap.visible, true);
  assert.equal(snap.binding.status, 'unsupported');
  assert.equal(snap.bound, false);
  assert.equal(snap.showComposerDock, true);
  assert.equal(snap.scopeExpanded, false);
  assert.equal(snap.headerTitle, 'Weekend checklist');
  assert.equal(snap.subtitle, 'Packing notes');
  assert.deepEqual(snap.includedItems, ['Selected checklist', 'Packing notes']);
  assert.deepEqual(snap.excludedItems, ['Other pages']);

  // Collapsible context scope summary toggles cleanly.
  presenter.toggleScopeDetails();
  assert.equal(presenter.snapshot().scopeExpanded, true);
  presenter.toggleScopeDetails();
  assert.equal(presenter.snapshot().scopeExpanded, false);

  // User writes a draft in unsupported mode; retrying without an action reports unavailability and keeps draft.
  presenter.setDraft('Should I pack a rain jacket?');
  assert.equal(visit.draft, 'Should I pack a rain jacket?');
  assert.equal(await presenter.retry(), false);
  assert.equal(presenter.snapshot().feedback?.tone, 'info');
  assert.equal(presenter.snapshot().feedback?.messageKey, 'ext_collab_action_unavailable');
  assert.equal(presenter.snapshot().draft, 'Should I pack a rain jacket?');

  // Transition to unbound state: draft is preserved; suggested starter appends cleanly.
  presenter.applyBinding({ status: 'unbound', suggestedPrompt: 'Compare lightweight options.' });
  assert.equal(presenter.snapshot().binding.status, 'unbound');
  assert.equal(presenter.snapshot().draft, 'Should I pack a rain jacket?');
  presenter.useSuggestedStarter('Compare lightweight options.');
  assert.equal(presenter.snapshot().draft, 'Should I pack a rain jacket?\nCompare lightweight options.');
  assert.equal(appendSuggestedStarter('', '  First question  '), 'First question');

  // Sending without a wired send handler gives honest local-draft feedback and never fakes success.
  assert.equal(await presenter.sendDraft(), false);
  snap = presenter.snapshot();
  assert.equal(snap.binding.status, 'unbound');
  assert.equal(snap.feedback?.tone, 'info');
  assert.equal(snap.feedback?.messageKey, 'ext_collab_send_not_connected');
  assert.equal(snap.draft, 'Should I pack a rain jacket?\nCompare lightweight options.');

  // Sending with a failing handler keeps the draft and surfaces an error alert.
  presenter.setActions({
    sendDraft: async () => { throw new Error('offline'); }
  });
  assert.equal(await presenter.sendDraft(), false);
  snap = presenter.snapshot();
  assert.equal(snap.binding.status, 'unbound');
  assert.equal(snap.feedback?.tone, 'error');
  assert.equal(snap.feedback?.messageKey, 'ext_collab_action_failed');
  assert.equal(snap.draft, 'Should I pack a rain jacket?\nCompare lightweight options.');

  // Sending with a wired handler returning active clears the sent draft and enters active bound mode.
  const sentPayloads = [];
  presenter.setActions({
    sendDraft: async (text) => {
      sentPayloads.push(text);
      return { status: 'active', machine: 'hub-1', session: 'conv-42', title: 'Trip packing' };
    }
  });
  assert.equal(await presenter.sendDraft(), true);
  assert.deepEqual(sentPayloads, ['Should I pack a rain jacket?\nCompare lightweight options.']);
  snap = presenter.snapshot();
  assert.equal(snap.binding.status, 'active');
  assert.equal(snap.bound, true);
  assert.equal(snap.showComposerDock, false);
  assert.equal(snap.draft, '');

  // Active full-screen handoff delegates strictly to C23 openBoundSession(machine, session).
  assert.equal(await presenter.openBoundSession(), true);
  assert.deepEqual(openCalls, [{ machine: 'hub-1', session: 'conv-42' }]);
  assert.equal(presenter.snapshot().visible, false);

  // Archived state supports both history handoff and starting a new discussion.
  assert.equal(presenter.reopen(), true);
  presenter.applyBinding({ status: 'archived', machine: 'hub-1', session: 'conv-42' });
  assert.equal(presenter.snapshot().binding.status, 'archived');
  assert.equal(presenter.snapshot().bound, true);
  assert.equal(await presenter.startNew(), false);
  assert.equal(presenter.snapshot().feedback?.messageKey, 'ext_collab_action_unavailable');

  presenter.setActions({
    startNew: async () => ({ status: 'unbound' }),
    reconnect: async (draft) => {
      assert.equal(draft, 'Keep across invalidated');
      return { status: 'active', machine: 'hub-1', session: 'conv-99' };
    },
    retry: async () => ({ status: 'unbound' })
  });
  assert.equal(await presenter.startNew(), true);
  assert.equal(presenter.snapshot().binding.status, 'unbound');

  // Invalidated and unsupported error states preserve user draft across switches and actions.
  presenter.setDraft('Keep across invalidated');
  presenter.applyBinding({ status: 'invalidated', reason: 'The item was renamed.' });
  assert.equal(presenter.snapshot().binding.status, 'invalidated');
  assert.equal(presenter.snapshot().binding.reason, 'The item was renamed.');
  assert.equal(presenter.snapshot().draft, 'Keep across invalidated');

  presenter.applyBinding({ status: 'unsupported', reason: 'Temporarily unavailable.' });
  assert.equal(presenter.snapshot().binding.status, 'unsupported');
  assert.equal(presenter.snapshot().binding.reason, 'Temporarily unavailable.');
  assert.equal(presenter.snapshot().draft, 'Keep across invalidated');
  assert.equal(await presenter.retry(), true);
  assert.equal(presenter.snapshot().binding.status, 'unbound');
  assert.equal(presenter.snapshot().draft, 'Keep across invalidated');

  presenter.applyBinding({ status: 'invalidated' });
  assert.equal(await presenter.reconnect(), true);
  assert.equal(presenter.snapshot().binding.status, 'active');
  assert.equal(presenter.snapshot().draft, 'Keep across invalidated');
});

test('incomplete active or archived bindings fail closed and never bypass openBoundSession verification', async () => {
  assert.equal(hasBoundExtensionSession({ status: 'active', machine: '', session: 'conv-1' }), false);
  assert.equal(hasBoundExtensionSession({ status: 'active', machine: 'hub-1', session: '   ' }), false);
  assert.equal(hasBoundExtensionSession({ status: 'archived', machine: 'hub-1', session: 'conv-1' }), true);
  assert.equal(hasBoundExtensionSession({ status: 'unbound', machine: 'hub-1', session: 'conv-1' }), false);

  const presenter = createExtensionConversationPresenter();
  const { visit, openCalls, retire } = makeVisit({
    openBoundSession: async () => false
  });
  presenter.host.open(visit);
  presenter.applyBinding({ status: 'active', machine: 'hub-1', session: '' });
  assert.equal(presenter.snapshot().binding.status, 'unsupported');
  assert.equal(await presenter.openBoundSession(), false);
  assert.equal(openCalls.length, 0);

  // When C23 openBoundSession returns false, presenter stays open with an honest error.
  presenter.applyBinding({ status: 'active', machine: 'hub-1', session: 'conv-1' });
  assert.equal(await presenter.openBoundSession(), false);
  assert.equal(openCalls.length, 1);
  assert.equal(presenter.snapshot().visible, true);
  assert.equal(presenter.snapshot().feedback?.tone, 'error');
  assert.equal(presenter.snapshot().feedback?.messageKey, 'ext_collab_open_failed');

  // Once the C23 visit is no longer current, every mutation and handoff is rejected and state clears.
  retire();
  assert.equal(await presenter.openBoundSession(), false);
  assert.equal(openCalls.length, 1);
  assert.equal(presenter.snapshot().hasVisit, false);
  assert.equal(presenter.snapshot().visible, false);
  assert.equal(presenter.reopen(), false);
});

test('a native Sheet without binding lookup and first send never opts in, even on a capable hub', async () => {
  for (const options of [{}, { resolveBinding: async () => ({ status: 'unbound' }) }, { actions: { sendDraft: async () => {} } }]) {
    const uiState = new ExtensionConversationState({ supportsSheet: () => true, canPresent: () => true, ...options });
    const model = createExtensionUI(), reads = [];
    const { client, state } = fixtureClient({ features: ['extension_ui_conversation_v1'],
      request: async (_path, _method, body) => { reads.push(JSON.parse(body)); return JSON.stringify({ view: { sections: [] } }); } });
    try {
      model.bind(client, 'notes', 'workspace', {}, undefined, false, () => {}, true, '', false, false, uiState.host);
      await new Promise(resolve => setImmediate(resolve));
      assert.equal(reads[0].context.conversation_presentations, undefined);
      client.features.push('extension_ui_stream_v1');
      model.connectionChanged();
      const request = state.sent[0].request;
      assert.equal(request.context.conversation_presentations, undefined);
      model.receive(JSON.stringify({ type: 'extension_ui_stream', kind: 'snapshot', request_id: request.request_id,
        snapshot: { protocol: 1, session: 'session-1', epoch: 'epoch-1', version: 1, root_key: 'root', view: { sections: [] } } }));
      assert.equal(model.isReady(), true);
    } finally {
      model.dispose();
      uiState.dispose();
    }
  }
});

test('C24 ExtensionConversationState integrates end-to-end with C23 ExtensionUIModel lifecycle, refresh, object switch, and revocation', async () => {
  const discussView = {
    title: 'Reading list',
    sections: [{ key: 'section', items: [{ type: 'button', key: 'discuss', title: 'Discuss', action: { id: 'discuss' } }] }]
  };
  let conversation = { ...SAMPLE_INTENT };
  let wide = false;
  const navigations = [];
  const boundRow = { kind: 'conversation', group: 'profile-1', manager: 'manager-1', machine: 'hub-1', session: 'conv-42' };

  const fixture = fixtureClient({
    features: ['extension_ui_conversation_v1'],
    call: async () => ({ conversation }),
    request: async () => JSON.stringify({ view: discussView })
  });
  fixture.client.resolveSessionByIds = async (machine, session, allowFallback) => {
    assert.deepEqual([machine, session, allowFallback], ['hub-1', 'conv-42', false]);
    return boundRow;
  };

  const uiState = new ExtensionConversationState({
    supportsSheet: () => true,
    isWide: () => wide,
    resolveBinding: async () => ({ status: 'unsupported' }),
    actions: { sendDraft: async () => assert.fail('opening a discussion must not send') },
    resolveContext: () => ({ title: 'Reading list' })
  });
  const model = createExtensionUI();
  model.setNavigationHandler(effect => navigations.push(effect));
  model.bind(fixture.client, 'notes', 'workspace', {}, discussView, false, () => {}, true, '', false, false, uiState.host);

  try {
    // Opening a discussion advertises 'sheet' on narrow screens and opens the reactive C24 state.
    await model.performAction('discuss', 'discuss');
    assert.deepEqual(fixture.state.calls[0].body.context.conversation_presentations, ['sheet']);
    assert.equal(uiState.visible, true);
    assert.equal(uiState.presentation, 'sheet');
    assert.equal(uiState.headerTitle, 'Reading list');
    assert.equal(uiState.binding.status, 'unsupported');

    // User types a local draft, closes the sheet visually, then reopens the SAME object via C23 -> draft survives!
    uiState.setDraft('Draft for chapter 3');
    uiState.dismiss();
    assert.equal(uiState.visible, false);
    assert.equal(uiState.draft, 'Draft for chapter 3');

    conversation = { ...SAMPLE_INTENT, context_ref: 'ctx_0000' };
    await model.performAction('discuss', 'discuss');
    assert.equal(uiState.visible, true);
    assert.equal(uiState.draft, 'Draft for chapter 3');

    // Switching to another object clears the draft strictly via C23.
    conversation = { ...SAMPLE_INTENT, object_ref: 'obj_0000' };
    await model.performAction('discuss', 'discuss');
    assert.equal(uiState.visible, true);
    assert.equal(uiState.draft, '');
    uiState.setDraft('Draft for second object');

    // Active binding handoff navigates through C23 boundConversationRow -> onNavigate.
    uiState.applyBinding({ status: 'active', machine: 'hub-1', session: 'conv-42' });
    assert.equal(await uiState.openBoundSession(), true);
    assert.equal(navigations.length, 1);
    assert.equal(navigations[0].kind, 'conversation');
    assert.equal(navigations[0].conversationRow, boundRow);
    assert.equal(uiState.visible, false);

    // Leaving the page (setVisible(false)) or revoking authorization clears visit and draft completely.
    assert.equal(uiState.reopen(), true);
    uiState.applyBinding({ status: 'unbound' });
    uiState.setDraft('Secret unsent note');
    model.setVisible(false);
    assert.equal(uiState.visible, false);
    assert.equal(uiState.hasVisit, false);
    assert.equal(uiState.draft, '');
    assert.equal(uiState.reopen(), false);

    // On wide viewports, host advertises 'page' and opens in full-screen page fallback mode.
    model.setVisible(true);
    wide = true;
    await model.performAction('discuss', 'discuss');
    assert.deepEqual(fixture.state.calls.at(-1).body.context.conversation_presentations, ['page']);
    assert.equal(uiState.visible, true);
    assert.equal(uiState.presentation, 'page');

    // Authorization revocation immediately tears down the open collaboration sheet/page.
    uiState.setDraft('Cleared on revoke');
    model.invalidateAuthorization();
    assert.equal(uiState.visible, false);
    assert.equal(uiState.hasVisit, false);
    assert.equal(uiState.draft, '');
  } finally {
    uiState.dispose();
    model.dispose();
  }
});

test('stale async binding resolution and actions from a closed visit never overwrite a newer visit', async () => {
  const firstDeferred = Promise.withResolvers();
  const secondDeferred = Promise.withResolvers();
  let callIndex = 0;

  const presenter = createExtensionConversationPresenter({
    resolveBinding: () => (++callIndex === 1 ? firstDeferred.promise : secondDeferred.promise)
  });

  const first = makeVisit({ intent: { scope: 'list', object_ref: 'obj_1111' } });
  const second = makeVisit({ intent: { scope: 'list', object_ref: 'obj_2222' } });

  presenter.host.open(first.visit);
  presenter.setDraft('First object draft');
  presenter.host.close(first.visit);
  first.retire();

  presenter.host.open(second.visit);
  presenter.setDraft('Second object draft');

  // Stale resolution for the first visit arrives late and must be ignored.
  firstDeferred.resolve({ status: 'active', machine: 'hub-1', session: 'stale-conv' });
  await Promise.resolve();
  await Promise.resolve();
  assert.equal(presenter.snapshot().binding.status, 'unsupported');
  assert.equal(presenter.snapshot().draft, 'Second object draft');

  // Current resolution for the second visit applies cleanly without dropping its draft.
  secondDeferred.resolve({ status: 'unbound', suggestedPrompt: 'Ask about item 2' });
  await Promise.resolve();
  await Promise.resolve();
  assert.equal(presenter.snapshot().binding.status, 'unbound');
  assert.equal(presenter.snapshot().binding.suggestedPrompt, 'Ask about item 2');
  assert.equal(presenter.snapshot().draft, 'Second object draft');
});

test('4-locale extension_conversation resources stay in parity with zero internal engineering jargon or business-specific terms', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const forbidden = [
    'manager',
    'scope',
    'object_ref',
    'context_ref',
    'prompt_id',
    'rpc',
    'memory_sources',
    'session_id',
    'machine_id',
    'extension_id',
    'ui_id',
    'steam',
    'boundconversation'
  ];

  const tables = new Map();
  for (const locale of locales) {
    const fileUrl = new URL(`../entry/src/main/resources/${locale}/element/extension_conversation.json`, import.meta.url);
    const parsed = JSON.parse(readFileSync(fileUrl, 'utf8'));
    assert.ok(Array.isArray(parsed.string) && parsed.string.length >= 35, `${locale} must define all C24 copy keys`);
    const map = new Map();
    for (const entry of parsed.string) {
      assert.equal(typeof entry.name, 'string');
      assert.equal(typeof entry.value, 'string');
      assert.ok(entry.value.trim().length > 0, `${locale}:${entry.name} must be non-empty`);
      assert.equal(map.has(entry.name), false, `${locale} duplicate key ${entry.name}`);
      const lower = entry.value.toLowerCase();
      for (const term of forbidden) {
        assert.equal(lower.includes(term), false, `${locale}:${entry.name} exposes forbidden term "${term}": ${entry.value}`);
      }
      map.set(entry.name, entry.value);
    }
    tables.set(locale, map);
  }

  const baseKeys = [...tables.get('base').keys()].sort();
  for (const locale of ['en_US', 'zh_CN', 'ja_JP']) {
    assert.deepEqual([...tables.get(locale).keys()].sort(), baseKeys, `${locale} key parity vs base`);
  }

  // Zero kana in Simplified Chinese strings.
  for (const [key, value] of tables.get('zh_CN').entries()) {
    assert.equal(/[\u3040-\u30ff]/.test(value), false, `zh_CN:${key} contains kana`);
  }
});

test('ExtensionConversationSheet, ExtensionPage, Index, and ShellRouteState preserve C24 structure, design tokens, and backward compatibility', () => {
  const sheetSrc = readFileSync(new URL('../entry/src/main/ets/components/ExtensionConversationSheet.ets', import.meta.url), 'utf8');
  const pageSrc = readFileSync(new URL('../entry/src/main/ets/components/ExtensionPage.ets', import.meta.url), 'utf8');
  const indexSrc = readFileSync(new URL('../entry/src/main/ets/pages/Index.ets', import.meta.url), 'utf8');

  // Component uses HarmonyOS design system tokens & normalized primitives, with zero hardcoded hex or side-question inheritance.
  assert.match(sheetSrc, /export struct ExtensionConversationSheet/);
  assert.match(sheetSrc, /PersonaSheetHeader\(/);
  assert.match(sheetSrc, /PersonaStatusPill\(/);
  assert.match(sheetSrc, /nativeSheetInset\(/);
  assert.doesNotMatch(sheetSrc, /#[0-9A-Fa-f]{6,8}\b/);
  assert.doesNotMatch(sheetSrc, /SideSessions|SideChat|SideFold|askOnTheSide/);
  assert.doesNotMatch(sheetSrc, /\bsteam\b/i);
  assert.doesNotMatch(sheetSrc, /intent\.scope|intent\.object_ref|intent\.context_ref|origin\.managerId|origin\.profileId/);

  // All 5 states, collapsible context summary, and docked composer are wired.
  for (const id of [
    'ext.collab.root',
    'ext.collab.close',
    'ext.collab.scope',
    'ext.collab.scope.toggle',
    'ext.collab.scope.details',
    'ext.collab.state.active',
    'ext.collab.state.archived',
    'ext.collab.state.unbound',
    'ext.collab.state.invalidated',
    'ext.collab.state.unsupported',
    'ext.collab.open_full',
    'ext.collab.view_history',
    'ext.collab.start_new',
    'ext.collab.reconnect',
    'ext.collab.retry',
    'ext.collab.dock',
    'ext.collab.draft.input',
    'ext.collab.send'
  ]) {
    assert.ok(sheetSrc.includes(id), `ExtensionConversationSheet missing ${id}`);
  }

  // ExtensionPage keeps conversationHost optional for 100% backward compatibility.
  assert.match(pageSrc, /@Param conversationHost:\s*ExtensionConversationHost \| undefined = undefined;/);

  // Index wires ExtensionConversationHostOverlay, conversationHost, overlay flags, and back dismissal while staying within line budget.
  assert.match(sheetSrc, /export struct ExtensionConversationHostOverlay/);
  assert.match(sheetSrc, /this\.state\.visible && this\.state\.presentation === 'sheet'/);
  assert.match(sheetSrc, /this\.state\.visible && this\.state\.presentation === 'page'/);
  assert.match(sheetSrc, /id\('ext\.collab\.fullscreen'\)/);
  assert.match(indexSrc, /conversationHost:\s*this\.extensionConversation\.host/);
  assert.match(indexSrc, /ExtensionConversationHostOverlay\(\{\s*state:\s*this\.extensionConversation/);
  assert.match(indexSrc, /extensionConversationOpen:\s*this\.extensionConversation\.visible/);
  assert.match(indexSrc, /if \(this\.extensionConversation\.visible\)\s*\{\s*this\.extensionConversation\.dismiss\(\);\s*return true;\s*\}/);
  assert.ok(indexSrc.split('\n').length < 7450, `Index.ets line count ${indexSrc.split('\n').length} must stay < 7450`);

  // ShellRouteState recognizes extensionConversationOpen while keeping legacy flag objects backward compatible.
  const baseFlags = {
    phoneSettingsShown: false, activityVisible: false, readerShown: false, directionPermissionsVisible: false,
    spacesShown: false, showSheet: false, chatSearchShown: false, quickPaletteOpen: false, shortcutHudOpen: false,
    agentSearching: false, projectSearching: false, chatForwardChoosing: false, starredSheetShown: false,
    exportSheetShown: false, archivedSheetShown: false, standingAuthSheetShown: false, fullSearchSheetShown: false,
    autoChatsSheetShown: false, spacesSheetShown: false, directionsSheetShown: false, weeklyReviewSheetShown: false,
    urgentCallOverlayVisible: false, pushInterceptsSheetShown: false, ownerApprovalSheetShown: false,
    storageUsageSheetShown: false, topicsSheetShown: false, closeSpaceSheetOpen: false, tokenUsageOpen: false,
    navigationOrderSheetShown: false, chatTitleMenuVisible: false, chatBodyMenuVisible: false,
    moduleMenuShown: false, messageLiftActive: false
  };
  assert.equal(hasAnyShellOverlayOpen(baseFlags), false);
  assert.equal(hasCompetingShellModalOverlay(baseFlags), false);
  assert.equal(hasAnyShellOverlayOpen({ ...baseFlags, extensionConversationOpen: true }), true);
  assert.equal(hasCompetingShellModalOverlay({ ...baseFlags, extensionConversationOpen: true }), true);
  assert.deepEqual(sanitizeConversationContext({ title: '  Plan  ', included: [' A ', ''] }), {
    title: 'Plan',
    focus: undefined,
    included: ['A'],
    excluded: []
  });
});
