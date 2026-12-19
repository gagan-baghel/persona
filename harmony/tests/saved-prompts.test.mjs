import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { resolveArkTSImport } from './support/arkts-import.mjs';
import {
  BUILT_IN_QUICK_TEMPLATES,
  cleanSavedPromptName,
  decodeSavedPromptsCache,
  DEMO_SAVED_PROMPTS,
  encodeSavedPromptsCache,
  filterSavedPrompts,
  hasDisallowedControlChars,
  insertSavedPromptText,
  isAllowedSavedPromptName,
  matchComposerSlashPrompt,
  nextUniqueSavedPromptName,
  normalizeSavedPromptText,
  parseSavedPrompt,
  parseSavedPromptResponse,
  parseSavedPromptsResponse,
  SAVED_PROMPT_NAME_MAX,
  SAVED_PROMPT_TEXT_MAX,
  SAVED_PROMPTS_CACHE_KEY,
  SAVED_PROMPTS_MAX,
  SAVED_PROMPTS_PATH,
  savedPromptPreview,
  savedPromptsConcernsManager,
  swapSavedPromptOrder,
  validateSavedPromptName,
  validateSavedPromptText
} from '../entry/src/main/ets/core/SavedPrompts.ts';
import { buildQuickCommandGroups } from '../entry/src/main/ets/core/QuickCommandPalette.ts';
import { phoneSettingsRows, phoneSettingsSearchCatalog } from '../entry/src/main/ets/core/PhoneSettingsNavigation.ts';

function readEts(relPath) {
  return readFileSync(new URL(`../entry/src/main/ets/${relPath}`, import.meta.url), 'utf8');
}

function readResourceJson(locale, fileName) {
  return JSON.parse(
    readFileSync(new URL(`../entry/src/main/resources/${locale}/element/${fileName}`, import.meta.url), 'utf8')
  );
}

function placeholdersOf(text) {
  return Array.from(new Set(String(text).match(/\{[a-zA-Z0-9_]+\}/g) || [])).sort();
}

test('SavedPrompts constants, built-in templates, and demo prompts match Hub contract', () => {
  assert.equal(SAVED_PROMPTS_PATH, '/api/v1/assistant/saved-prompts');
  assert.equal(SAVED_PROMPT_NAME_MAX, 32);
  assert.equal(SAVED_PROMPT_TEXT_MAX, 8000);
  assert.equal(SAVED_PROMPTS_MAX, 100);
  assert.equal(SAVED_PROMPTS_CACHE_KEY, 'saved_prompts');

  assert.equal(BUILT_IN_QUICK_TEMPLATES.length, 5);
  assert.deepEqual(
    BUILT_IN_QUICK_TEMPLATES.map((t) => t.name),
    ['review', 'debug', 'summary', 'release-notes', 'handoff']
  );
  for (const tpl of BUILT_IN_QUICK_TEMPLATES) {
    assert.match(tpl.titleKey, /^quick_tpl_/);
    assert.match(tpl.textKey, /^quick_tpl_/);
    assert.equal(isAllowedSavedPromptName(tpl.name), true);
  }

  assert.equal(DEMO_SAVED_PROMPTS.length, 4);
  assert.deepEqual(
    DEMO_SAVED_PROMPTS.map((p) => p.name),
    ['review', 'standup', 'debug', 'release-notes']
  );
  for (const prompt of DEMO_SAVED_PROMPTS) {
    assert.equal(validateSavedPromptName(prompt.name).valid, true);
    assert.equal(validateSavedPromptText(prompt.text).valid, true);
  }
});

test('Hub validation helpers enforce name charset, 32/8000 code-point limits, control chars, and case-insensitive uniqueness', () => {
  assert.equal(cleanSavedPromptName('  /review  '), 'review');
  assert.equal(cleanSavedPromptName('///bad'), '//bad');
  assert.equal(isAllowedSavedPromptName('review_v2.1-alpha'), true);
  assert.equal(isAllowedSavedPromptName('发布说明'), true);
  assert.equal(isAllowedSavedPromptName('café\u0301'), true);
  assert.equal(isAllowedSavedPromptName('saved prompts'), false);
  assert.equal(isAllowedSavedPromptName('saved/x'), false);
  assert.equal(isAllowedSavedPromptName('@mention'), false);
  assert.equal(isAllowedSavedPromptName(''), false);

  const existing = [
    { id: 'sp1', name: 'Review', text: 'Check diff' },
    { id: 'sp2', name: 'debug', text: 'Inspect logs' }
  ];

  // Case-insensitive uniqueness, ignoring self when editing
  const taken = validateSavedPromptName('review', existing);
  assert.equal(taken.valid, false);
  assert.equal(taken.code, 'taken');
  assert.equal(taken.errorKey, 'saved_prompts_name_taken');

  const selfEdit = validateSavedPromptName('/review', existing, 'sp1');
  assert.equal(selfEdit.valid, true);
  assert.equal(selfEdit.value, 'review');

  // 32 Unicode code point limit (4-byte emoji is 1 code point, 2 UTF-16 code units)
  const thirtyTwoEmoji = '🚀'.repeat(32);
  assert.equal(isAllowedSavedPromptName(thirtyTwoEmoji), false); // emoji not \p{L}/\p{N}
  const thirtyTwoCjk = '文'.repeat(32);
  assert.equal(validateSavedPromptName(thirtyTwoCjk).valid, true);
  assert.equal(validateSavedPromptName(thirtyTwoCjk + '字').code, 'too_long');

  // Text normalization & control chars
  assert.equal(normalizeSavedPromptText('  line1\r\nline2\rline3  '), 'line1\nline2\nline3');
  assert.equal(hasDisallowedControlChars('ok\n\ttext'), false);
  assert.equal(hasDisallowedControlChars('bad\x00text'), true);
  assert.equal(hasDisallowedControlChars('bad\x1btext'), true);
  assert.equal(hasDisallowedControlChars('bad\rtext'), true);

  assert.equal(validateSavedPromptText('   \n\t  ').code, 'empty');
  assert.equal(validateSavedPromptText('a\x07b').code, 'control_chars');
  assert.equal(validateSavedPromptText('长'.repeat(8000)).valid, true);
  assert.equal(validateSavedPromptText('长'.repeat(8001)).code, 'too_long');
  assert.equal(validateSavedPromptText('line1\r\n\tline2').valid, true);

  // Preview and manager scope checks
  assert.equal(savedPromptPreview('  First line\n\nSecond line\nThird line  '), 'First line\nSecond line…');
  assert.equal(savedPromptsConcernsManager(undefined, 'work'), true);
  assert.equal(savedPromptsConcernsManager('', 'work'), true);
  assert.equal(savedPromptsConcernsManager('work', 'work'), true);
  assert.equal(savedPromptsConcernsManager('home', 'work'), false);
  assert.equal(savedPromptsConcernsManager('home', ''), false);
});

test('Codec helpers parse Hub responses and round-trip local cache safely', () => {
  const validPayload = {
    prompts: [
      { id: 'sp1', name: '/review', text: 'Check diff', created_at: '2026-12-01T00:00:00Z' },
      { id: '', name: 'missing-id', text: 'Ignored' },
      { id: 'sp2', name: 'empty-text', text: '   ' }
    ]
  };
  const parsedList = parseSavedPromptsResponse(validPayload);
  assert.equal(parsedList.length, 1);
  assert.deepEqual(parsedList[0], {
    id: 'sp1',
    name: 'review',
    text: 'Check diff',
    created_at: '2026-12-01T00:00:00Z',
    updated_at: undefined
  });

  const single = parseSavedPromptResponse({ prompt: { id: 'sp9', name: 'ship', text: 'Ship it' } });
  assert.equal(single?.id, 'sp9');
  assert.equal(single?.name, 'ship');
  assert.equal(parseSavedPrompt(null), undefined);

  const encoded = encodeSavedPromptsCache(DEMO_SAVED_PROMPTS);
  const decoded = decodeSavedPromptsCache(encoded);
  assert.equal(decoded.length, DEMO_SAVED_PROMPTS.length);
  assert.equal(decoded[0].id, DEMO_SAVED_PROMPTS[0].id);
  assert.deepEqual(decodeSavedPromptsCache('not-valid-json{{{'), []);
  assert.deepEqual(decodeSavedPromptsCache(''), []);
});

test('Slash matching, filtering, draft insertion, reorder, and unique naming work accurately', () => {
  const prompts = DEMO_SAVED_PROMPTS;

  assert.deepEqual(matchComposerSlashPrompt(prompts, '/').map((p) => p.name), ['review', 'standup', 'debug', 'release-notes']);
  assert.deepEqual(matchComposerSlashPrompt(prompts, '/re').map((p) => p.name), ['review', 'release-notes']);
  assert.deepEqual(matchComposerSlashPrompt(prompts, '/DEB').map((p) => p.name), ['debug']);
  assert.deepEqual(matchComposerSlashPrompt(prompts, '/review extra'), []);
  assert.deepEqual(matchComposerSlashPrompt(prompts, 'review'), []);

  assert.deepEqual(filterSavedPrompts(prompts, '/stan').map((p) => p.name), ['standup']);
  assert.deepEqual(filterSavedPrompts(prompts, 'stack trace').map((p) => p.name), ['debug']);

  // Draft insertion
  assert.equal(insertSavedPromptText('', 'Review this diff'), 'Review this diff');
  assert.equal(insertSavedPromptText('/rev', 'Review this diff'), 'Review this diff');
  assert.equal(insertSavedPromptText('Context above', 'Review this diff'), 'Context above\n\nReview this diff');
  assert.equal(insertSavedPromptText('Context above\n', 'Review this diff'), 'Context above\n\nReview this diff');
  assert.equal(insertSavedPromptText('Context above\n\n', 'Review this diff'), 'Context above\n\nReview this diff');

  // Reorder
  const movedUp = swapSavedPromptOrder(prompts, 'demo-sp-standup', -1);
  assert.deepEqual(movedUp.map((p) => p.name), ['standup', 'review', 'debug', 'release-notes']);
  const noopUp = swapSavedPromptOrder(prompts, 'demo-sp-review', -1);
  assert.deepEqual(noopUp.map((p) => p.name), prompts.map((p) => p.name));
  const movedDown = swapSavedPromptOrder(prompts, 'demo-sp-debug', 1);
  assert.deepEqual(movedDown.map((p) => p.name), ['review', 'standup', 'release-notes', 'debug']);

  // Unique copy name
  assert.equal(nextUniqueSavedPromptName('review', prompts), 'review-2');
  assert.equal(nextUniqueSavedPromptName('handoff', prompts), 'handoff');
});

test('QuickCommandPalette integrates prompts group and action:open_saved_prompts opt-in without breaking defaults', () => {
  const defaultGroups = buildQuickCommandGroups('', [], { showWorkbench: false, showLiveView: false });
  assert.equal(defaultGroups.some((g) => g.category === 'prompts'), false);
  assert.equal(
    defaultGroups.find((g) => g.category === 'actions').entries.some((e) => e.id === 'action:open_saved_prompts'),
    false
  );

  const withPrompts = buildQuickCommandGroups('', [], {
    showSavedPrompts: true,
    savedPrompts: DEMO_SAVED_PROMPTS
  });
  const promptGroup = withPrompts.find((g) => g.category === 'prompts');
  assert.ok(promptGroup);
  assert.equal(promptGroup.entries.length, 4);
  assert.equal(promptGroup.entries[0].title, '/review');
  assert.ok(promptGroup.entries[0].promptText);

  const actionIds = withPrompts.find((g) => g.category === 'actions').entries.map((e) => e.id);
  assert.ok(actionIds.includes('action:open_saved_prompts'));

  const slashGroups = buildQuickCommandGroups('/de', [], {
    showSavedPrompts: true,
    savedPrompts: DEMO_SAVED_PROMPTS
  });
  assert.deepEqual(
    slashGroups.find((g) => g.category === 'prompts').entries.map((e) => e.title),
    ['/debug']
  );
});

test('PhoneSettingsNavigation, UI sheets, and stores follow Wave 21/22 ArkUI compliance and zero-overlap wiring', () => {
  const core = ['assistant', 'device', 'hub'].flatMap((g) => phoneSettingsRows(false, g, true));
  assert.ok(core.length <= 10);
  assert.equal(core.includes('saved_prompts'), false);
  assert.equal(phoneSettingsRows(true, 'assistant', true).includes('saved_prompts'), true);
  assert.equal(phoneSettingsSearchCatalog.includes('saved_prompts'), true);

  const sheetSrc = readEts('components/SavedPromptsSheet.ets');
  const hexMatches = sheetSrc.match(/#[0-9A-Fa-f]{6,8}\b/g) || [];
  assert.deepEqual(hexMatches, [], `SavedPromptsSheet.ets contains hardcoded hex literals: ${hexMatches.join(', ')}`);
  assert.match(sheetSrc, /PersonaSheetHeader\(/);
  assert.match(sheetSrc, /PersonaStatusPill\(/);
  assert.match(sheetSrc, /Tokens\.tabularNumerals/);
  assert.match(sheetSrc, /ButtonStyles\.barTouchRegion/);
  assert.match(sheetSrc, /ButtonStyles\.touchRegion/);
  assert.match(sheetSrc, /showAlertDialog\(/);
  assert.match(sheetSrc, /Refresh\(/);
  assert.match(sheetSrc, /\.cachedCount\(5\)/);
  assert.match(sheetSrc, /constraintSize\(\{\s*minHeight:\s*140\s*\}\)/);
  assert.doesNotMatch(sheetSrc, /\.bindSheet\(/);

  const quickSheetSrc = readEts('components/QuickCommandSheet.ets');
  assert.match(quickSheetSrc, /SavedPromptsSheet\(/);
  assert.match(quickSheetSrc, /leadingMark:\s*'navigationBack'/);
  assert.match(quickSheetSrc, /canInsertToChat:\s*this\.model\.isChat\(\)/);

  const settingsDirSrc = readEts('components/SettingsDirectory.ets');
  assert.match(settingsDirSrc, /saved_prompts/);
  assert.match(settingsDirSrc, /\.bindSheet\(\$\$this\.savedPromptsOpen/);
  assert.match(settingsDirSrc, /SavedPromptsSheet\(/);

  const storeSrc = readEts('models/SavedPromptsStore.ets');
  assert.match(storeSrc, /captureView\(/);
  assert.match(storeSrc, /assistant_saved_prompts/);
  assert.match(storeSrc, /409/);
  assert.match(storeSrc, /pasteboard/);
  assert.match(sheetSrc, /toastCenter\.error\(/);
});

test('SavedPromptsStore fallback and draft insertion', async t => {
  const stringMap = new Map(
    readResourceJson('base', 'saved_prompts.json').string.map((entry) => [entry.name, entry.value])
  );
  const toasts = [];
  class MockHttpFailure extends Error {
    constructor(status, code = 'request_failed') {
      super(code);
      this.status = status;
      this.code = code;
      this.userMessage = '';
    }
  }
  const storeStubs = new Map([
    [
      '@kit.BasicServicesKit',
      'export const pasteboard = { MIMETYPE_TEXT_PLAIN: "text/plain", createData: (m, t) => ({ m, t }), getSystemPasteboard: () => ({ setData: async () => {} }) };'
    ],
    [
      '../design/Strings',
      `export const tr = (k) => (${JSON.stringify(Object.fromEntries(stringMap))}[k] || k);\nexport const trError = (k) => k;`
    ],
    [
      '../platform/Haptics',
      'export class Haptics { static tap() {} static selection() {} static success() {} static error() {} static attention() {} }'
    ],
    [
      '../platform/HubTransport',
      'export class HttpFailure extends Error { constructor(status, code = "request_failed") { super(code); this.status = status; this.code = code; this.userMessage = ""; } }'
    ],
    ['./HubRepository', 'export const segment = encodeURIComponent;'],
    [
      './ToastCenter',
      'export const toastCenter = { _log: [], success(m) { this._log.push(["success", m]); }, error(m) { this._log.push(["error", m]); }, show(m) { this._log.push(["info", m]); } };'
    ],
    ['./Wire', 'export class Wire { static parse(s) { try { return JSON.parse(s || "{}"); } catch (_) { return {}; } } static text(r, k) { return typeof r?.[k] === "string" ? r[k] : ""; } }']
  ]);

  registerHooks({
    resolve(spec, ctx, next) {
      if (spec.startsWith('.') && ['/SavedPromptPlacements.ts', '/UIPlacementProjection.ts'].some(
        path => ctx.parentURL?.endsWith(path))) {
        return resolveArkTSImport(spec, ctx.parentURL);
      }
      if (ctx.parentURL?.endsWith('/SavedPromptsStore.ets')) {
        if (storeStubs.has(spec)) {
          return { url: 'saved-prompts-stub:' + spec, shortCircuit: true };
        }
        if (spec.startsWith('.')) {
          const target = new URL(spec, ctx.parentURL);
          const ext = existsSync(new URL(target.href + '.ts')) ? '.ts' : '.ets';
          return { url: target.href + ext, shortCircuit: true };
        }
      }
      return next(spec, ctx);
    },
    load(url, ctx, next) {
      if (url.endsWith('/UIPlacementsWire.ets')) {
        return { format: 'module', source: stripTypeScriptTypes(readFileSync(new URL(url), 'utf8')), shortCircuit: true };
      }
      if (url.startsWith('saved-prompts-stub:')) {
        return { format: 'module', source: storeStubs.get(url.slice('saved-prompts-stub:'.length)), shortCircuit: true };
      }
      if (url.endsWith('/SavedPromptsStore.ets')) {
        const src = readFileSync(new URL(url), 'utf8')
          .replace(/@ObservedV2\s*/g, '')
          .replace(/@Trace\s+/g, '');
        return { format: 'module', source: stripTypeScriptTypes(src, { mode: 'transform' }), shortCircuit: true };
      }
      return next(url, ctx);
    }
  });

  const { savedPromptsFor, SavedPromptsStore } = await import('../entry/src/main/ets/models/SavedPromptsStore.ets');
  const { HttpFailure } = await import('../platform/HubTransport'.replace('../platform/HubTransport', 'saved-prompts-stub:../platform/HubTransport'));
  const { toastCenter } = await import('saved-prompts-stub:./ToastCenter');

  function makeMockModel(handler) {
    let cached = '';
    return {
      demo: false,
      connected: true,
      draft: '',
      profile: { id: 'hub-1', manager: 'default' },
      scope: () => 'hub-1:default',
      connectionGeneration: () => 1,
      owns: () => true,
      isChat: () => true,
      operationBlocked: () => false,
      updateDraft: () => {},
      observeEvents: () => () => {},
      captureView: () => ({
        valid: () => true,
        read: async () => cached,
        write: async (val) => { cached = val; },
        clearIfUnchanged: async () => {}
      }),
      repo: () => ({
        call: handler
      }),
      getCached: () => cached
    };
  }

  // 1. Validate text error interpolates {max} = 8000
  const storeErr = new SavedPromptsStore();
  const modelOk = makeMockModel(async () => ({ prompts: [] }));
  await storeErr.refresh(modelOk);
  const badSave = await storeErr.save(modelOk, undefined, 'validname', '   ');
  assert.equal(badSave, false);
  assert.equal(storeErr.error.includes('{max}'), false);
  assert.equal(storeErr.error.includes('8000'), true);

  // 2. 404 on POST save() falls back cleanly to local mode without isPending deadlock
  const storeSave404 = new SavedPromptsStore();
  const modelSave404 = makeMockModel(async (path, method) => {
    if (method === 'GET') return { prompts: [] };
    throw new HttpFailure(404, 'not_found');
  });
  await storeSave404.refresh(modelSave404);
  assert.equal(storeSave404.mode, 'hub');
  const saved404 = await storeSave404.save(modelSave404, undefined, 'review', 'Check diff');
  assert.equal(saved404, true);
  assert.equal(storeSave404.mode, 'local');
  assert.equal(storeSave404.prompts.length, 1);
  assert.equal(storeSave404.prompts[0].name, 'review');
  assert.equal(storeSave404.isPending('__new__'), false);

  // 3. 405 on PUT .../order move() falls back cleanly to local mode
  const storeMove405 = new SavedPromptsStore();
  const modelMove405 = makeMockModel(async (path, method) => {
    if (method === 'GET') {
      return {
        prompts: [
          { id: 'sp1', name: 'first', text: 'First text' },
          { id: 'sp2', name: 'second', text: 'Second text' }
        ]
      };
    }
    throw new HttpFailure(405, 'method_not_allowed');
  });
  await storeMove405.refresh(modelMove405);
  assert.equal(storeMove405.mode, 'hub');
  const moved405 = await storeMove405.move(modelMove405, 'sp2', -1);
  assert.equal(moved405, true);
  assert.equal(storeMove405.mode, 'local');
  assert.deepEqual(storeMove405.prompts.map((p) => p.id), ['sp2', 'sp1']);
  assert.equal(storeMove405.isPending('sp2'), false);

  // 4. 501 on DELETE remove() falls back cleanly to local mode
  const storeRemove501 = new SavedPromptsStore();
  const modelRemove501 = makeMockModel(async (path, method) => {
    if (method === 'GET') {
      return { prompts: [{ id: 'sp1', name: 'first', text: 'First text' }] };
    }
    throw new HttpFailure(501, 'not_implemented');
  });
  await storeRemove501.refresh(modelRemove501);
  assert.equal(storeRemove501.mode, 'hub');
  toastCenter._log.length = 0;
  const removed501 = await storeRemove501.remove(modelRemove501, 'sp1');
  assert.equal(removed501, true);
  assert.equal(storeRemove501.mode, 'local');
  assert.equal(storeRemove501.prompts.length, 0);
  assert.equal(storeRemove501.isPending('sp1'), false);
  assert.equal(toastCenter._log.some(([kind]) => kind === 'error'), false);

  await t.test('pins fill only the current ready draft, and hidden or deleted prompts cannot fill it', async () => {
    const { pinnedSavedPrompts, quickCommandSavedPrompts, savedPromptPlacementProjection } =
      await import('../entry/src/main/ets/core/SavedPromptPlacements.ts');
    const id = 'sp1', region_id = 'core/composer.saved-prompts';
    const placementId = 'saved-prompt/fill_draft/' + id;
    const baseline = [{ scope: 'global', region_id, entries: [
      { id: placementId, visibility: 'more', binding: { hosts: ['harmony'] } },
      { id: 'saved-prompt/send/' + id, visibility: 'pinned', binding: { hosts: ['harmony'] } },
    ] }];
    const owner = { kind: 'assistant_private', hub_scope: 'hub-1', manager_id: 'default' };
    const state = {
      layout: { owner, revision: 'revision', baseline, overrides: [] },
      recommendation: { baseline, digest: 'recommended' },
    };
    const prompts = [{ id, name: 'Review', text: 'Review these decisions.' }];
    const calls = [];
    const model = makeMockModel(async (path, method) => {
      calls.push({ path, method });
      return method === 'GET' ? { prompts } : {};
    });
    let generation = 1, target = 'conversation-a';
    model.connectionGeneration = () => generation;
    model.composerPlacementTarget = () => generation + ':' + target;
    model.activePrivatePlacements = () => state;
    model.canCompose = () => true;
    model.draftLoading = false;
    model.updateDraft = text => { model.draft = text; };
    model.draft = 'Existing draft';
    const store = savedPromptsFor(model);
    assert.equal(savedPromptsFor(model), store);
    await store.refresh(model);
    const project = () => savedPromptPlacementProjection(state, 'compact');
    const captured = model.composerPlacementTarget();
    assert.deepEqual(pinnedSavedPrompts(project(), store.promptsFor(model)), []);
    assert.equal(store.fillPlacedDraft(model, 'compact', id, captured), false);

    const entry = { id: placementId, visibility: 'pinned' };
    state.layout.overrides.push({ scope: 'harmony:compact', region_id, entries: [entry] });
    assert.equal(store.fillPlacedDraft(model, 'compact', id, captured), true);
    assert.equal(model.draft, 'Existing draft\n\nReview these decisions.');
    assert.ok(calls.every(call => call.method === 'GET'), 'fill never issues a send or clipboard action');
    assert.equal(store.fillPlacedDraft(model, 'regular', id, captured), false);
    model.draftLoading = true;
    assert.equal(store.fillPlacedDraft(model, 'compact', id, captured), false);
    model.draftLoading = false;
    target = 'conversation-b';
    assert.equal(store.fillPlacedDraft(model, 'compact', id, captured), false);
    target = 'conversation-a';
    generation++;
    assert.equal(store.fillPlacedDraft(model, 'compact', id, captured), false);
    assert.deepEqual(store.promptsFor(model), []);
    await store.refresh(model);

    entry.visibility = 'hidden';
    assert.deepEqual(quickCommandSavedPrompts(project(), store.promptsFor(model)), []);
    assert.equal(store.promptsFor(model).length, 1, 'hide leaves the library entry intact');
    assert.equal(store.fillPlacedDraft(model, 'compact', id, model.composerPlacementTarget()), false);
    entry.visibility = 'pinned';
    assert.equal(await store.remove(model, id), true);
    assert.deepEqual(pinnedSavedPrompts(project(), store.promptsFor(model)), []);
    assert.equal(store.fillPlacedDraft(model, 'compact', id, model.composerPlacementTarget()), false);
  });
});

test('4-locale saved_prompts.json files share identical unique keys, placeholders, and non-empty translations', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const baseData = readResourceJson('base', 'saved_prompts.json');
  const baseKeys = baseData.string.map((item) => item.name);
  assert.equal(new Set(baseKeys).size, baseKeys.length, 'duplicate keys in base/element/saved_prompts.json');

  const stringJsonKeys = new Set(readResourceJson('base', 'string.json').string.map((item) => item.name));
  for (const key of baseKeys) {
    assert.equal(stringJsonKeys.has(key), false, `saved_prompts.json duplicates existing string.json key: ${key}`);
  }

  const baseMap = new Map(baseData.string.map((item) => [item.name, item.value]));

  for (const locale of locales) {
    const data = readResourceJson(locale, 'saved_prompts.json');
    const keys = data.string.map((item) => item.name);
    assert.equal(new Set(keys).size, keys.length, `duplicate keys in ${locale}/element/saved_prompts.json`);
    assert.deepEqual(keys.slice().sort(), baseKeys.slice().sort(), `key mismatch in ${locale}/element/saved_prompts.json`);
    for (const item of data.string) {
      assert.ok(String(item.value).trim().length > 0, `${locale} empty value for ${item.name}`);
      assert.deepEqual(
        placeholdersOf(item.value),
        placeholdersOf(baseMap.get(item.name)),
        `placeholder mismatch in ${locale} for ${item.name}`
      );
    }
  }

  for (const required of [
    'saved_prompts_title',
    'saved_prompts_new',
    'phone_search_alias_saved_prompts',
    'quick_palette_prompts',
    'quick_tpl_review_title',
    'quick_tpl_review_text',
    'quick_tpl_debug_title',
    'quick_tpl_debug_text',
    'quick_tpl_summary_title',
    'quick_tpl_summary_text',
    'quick_tpl_release_notes_title',
    'quick_tpl_release_notes_text',
    'quick_tpl_handoff_title',
    'quick_tpl_handoff_text'
  ]) {
    assert.ok(baseMap.has(required), `missing required key: ${required}`);
  }
});
