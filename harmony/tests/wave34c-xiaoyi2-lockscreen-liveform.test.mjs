import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const sdkState = {
  canIUseMap: new Map([
    ['SystemCapability.LiveView.LiveViewService', true],
    ['SystemCapability.Ability.Form', true]
  ]),
  stringsBound: [],
  syncMirror: new Map()
};

globalThis.canIUse = (cap) => sdkState.canIUseMap.get(cap) ?? true;

registerHooks({
  resolve(specifier, context, next) {
    if (specifier === '@kit.AbilityKit') {
      return { url: 'mock:ability-kit', shortCircuit: true };
    }
    if (specifier === '@kit.LiveViewKit') {
      return { url: 'mock:liveview-kit', shortCircuit: true };
    }
    if (specifier === '@kit.FormKit') {
      return { url: 'mock:form-kit', shortCircuit: true };
    }
    if (specifier === '../design/Strings') {
      return { url: 'mock:strings', shortCircuit: true };
    }
    if (specifier === '../models/Wire') {
      return { url: 'mock:wire', shortCircuit: true };
    }
    if (specifier === '../platform/WidgetSharedStore') {
      return { url: 'mock:widget-shared-store', shortCircuit: true };
    }
    if ((context.parentURL?.includes('/entry/src/main/ets/core/') ||
         context.parentURL?.includes('/entry/src/main/ets/liveview/') ||
         context.parentURL?.includes('/entry/src/main/ets/formability/')) &&
        specifier.startsWith('../core/') && !/\.[a-z]+$/i.test(specifier)) {
      return { url: new URL(specifier + '.ts', context.parentURL).href, shortCircuit: true };
    }
    if (context.parentURL?.includes('/entry/src/main/ets/core/') && specifier.startsWith('./') && !/\.[a-z]+$/i.test(specifier)) {
      return { url: new URL(specifier + '.ts', context.parentURL).href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'mock:ability-kit') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `export const AbilityConstant = {}; export const common = {};`
      };
    }
    if (url === 'mock:liveview-kit') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `export class LiveViewLockScreenExtensionAbility {}`
      };
    }
    if (url === 'mock:form-kit') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `export class LiveFormExtensionAbility {}`
      };
    }
    if (url === 'mock:strings') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `export const Strings = { bind(rm) { globalThis.__wave34cSdkState.stringsBound.push(rm); } };`
      };
    }
    if (url === 'mock:wire') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `export const Wire = { record(v) { return v && typeof v === 'object' && !Array.isArray(v) ? v : {}; } };`
      };
    }
    if (url === 'mock:widget-shared-store') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `export const widgetSharedStore = { readSyncMirror(_ctx, key) { return globalThis.__wave34cSdkState.syncMirror.get(key) || ''; } };`
      };
    }
    if (url.endsWith('/core/WidgetCards.ts') || url.endsWith('/core/WidgetSnapshot.ts')) {
      const raw = readFileSync(fileURLToPath(url), 'utf8');
      return {
        format: 'module',
        shortCircuit: true,
        source: stripTypeScriptTypes(raw)
      };
    }
    if (url.endsWith('.ets')) {
      const raw = readFileSync(fileURLToPath(url), 'utf8');
      return {
        format: 'module',
        shortCircuit: true,
        source: stripTypeScriptTypes(raw)
      };
    }
    return next(url, context);
  }
});

globalThis.__wave34cSdkState = sdkState;

globalThis.LocalStorage = class MockLocalStorage {
  constructor() { this.map = new Map(); }
  setOrCreate(k, v) { this.map.set(k, v); }
  get(k) { return this.map.get(k); }
};

const {
  buildInlineCardResolution,
  buildQuestionResolutionPayload,
  nextInlineConfirmStep,
  nextQuestionConfirmStep,
  nextWatchToggleState,
  parseAgentCardPayload
} = await import('../entry/src/main/ets/core/AgentCardPayload.ts');
const {
  parseLiveFormCardState,
  parseLockScreenState,
  sanitizeLockScreenText
} = await import('../entry/src/main/ets/core/LockScreenLiveFormState.ts');
const {
  INTENT_NAME_PATTERN,
  XIAOYI_INTENT_CATALOG
} = await import('../entry/src/main/ets/core/XiaoYiIntentCatalog.ts');
const {
  formatWatchesSummary,
  selectWatchRule
} = await import('../entry/src/main/ets/core/XiaoYiActions.ts');
const { parseXiaoYiUri } = await import('../entry/src/main/ets/core/XiaoYiRoutes.ts');
const { default: PersonaLiveViewLockScreenAbility } =
  await import('../entry/src/main/ets/liveview/PersonaLiveViewLockScreenAbility.ets');
const { default: PersonaLiveFormExtensionAbility } =
  await import('../entry/src/main/ets/formability/PersonaLiveFormExtensionAbility.ets');

const MAIN_DIR = resolve(new URL('../entry/src/main', import.meta.url).pathname);
const LOCALES = ['base', 'en_US', 'zh_CN', 'ja_JP'];

test('1. XiaoYi 2.0 permission_diff card renders preview + risk tag and enforces strictest fail-closed safety guard', () => {
  const safePerm = parseAgentCardPayload({
    cardType: 'permission_diff',
    decisionId: 'dec-perm-1',
    decisionKind: 'permission',
    canApproveInline: true,
    riskLevel: 'medium',
    riskTag: 'File Edit',
    filePath: 'src/app.ts',
    commandPreview: 'git diff src/app.ts',
    diffPreview: '-const a = 1;\n+const a = 2;',
    summary: 'Update constant value'
  });
  assert.equal(safePerm.variant, 'permission_diff');
  assert.equal(safePerm.canApproveInline, true);
  assert.equal(safePerm.requiresAppHandoff, false);
  assert.equal(safePerm.riskLevel, 'medium');
  assert.equal(safePerm.riskTag, 'File Edit');
  assert.equal(safePerm.diffLines.length, 2);
  assert.equal(safePerm.diffLines[0].kind, 'remove');
  assert.equal(safePerm.diffLines[1].kind, 'add');
  assert.deepEqual(buildInlineCardResolution('permission_diff'), { allow: true });

  // Fail-closed guard 1: bypassPermissions
  const bypassCases = [
    { planThen: 'bypassPermissions' },
    { mode: 'bypassPermissions' },
    { permissionMode: 'bypassPermissions' },
    { bypassPermissions: true },
    { hasBypassPermissions: true }
  ];
  for (const extra of bypassCases) {
    const blocked = parseAgentCardPayload({
      cardType: 'permission_diff',
      decisionId: 'dec-bypass',
      decisionKind: 'permission',
      canApproveInline: true,
      ...extra
    });
    assert.equal(blocked.canApproveInline, false, 'must block bypassPermissions');
    assert.equal(blocked.safetyReason, 'bypass_permissions');
    assert.equal(blocked.requiresAppHandoff, true);
    assert.equal(blocked.riskLevel, 'critical');
  }

  // Fail-closed guard 2: root escalation
  const rootByFlag = parseAgentCardPayload({
    cardType: 'permission_diff',
    decisionId: 'dec-root-1',
    decisionKind: 'permission',
    canApproveInline: true,
    isRootEscalation: true
  });
  assert.equal(rootByFlag.canApproveInline, false);
  assert.equal(rootByFlag.safetyReason, 'root_escalation');

  const rootByCmd = parseAgentCardPayload({
    cardType: 'permission_diff',
    decisionId: 'dec-root-2',
    decisionKind: 'permission',
    canApproveInline: true,
    commandPreview: 'sudo systemctl restart nginx'
  });
  assert.equal(rootByCmd.canApproveInline, false);
  assert.equal(rootByCmd.safetyReason, 'root_escalation');

  // Fail-closed guard 3: secret/keychain handoffs and secret tokens
  const secretHandoff = parseAgentCardPayload({
    cardType: 'permission_diff',
    decisionId: 'dec-sec-1',
    decisionKind: 'permission',
    canApproveInline: true,
    interactionIsSecretHandoff: true
  });
  assert.equal(secretHandoff.canApproveInline, false);
  assert.equal(secretHandoff.safetyReason, 'secret_handoff');

  const secretTool = parseAgentCardPayload({
    cardType: 'permission_diff',
    decisionId: 'dec-sec-2',
    decisionKind: 'permission',
    canApproveInline: true,
    toolName: 'secret_run'
  });
  assert.equal(secretTool.canApproveInline, false);
  assert.equal(secretTool.safetyReason, 'secret_handoff');

  const secretToken = parseAgentCardPayload({
    cardType: 'permission_diff',
    decisionId: 'dec-tok-1',
    decisionKind: 'permission',
    canApproveInline: true,
    commandPreview: 'curl -H "Authorization: Bearer super_secret_token_99999"',
    diffPreview: '+API_KEY=sk-1234567890abcdef'
  });
  assert.equal(secretToken.canApproveInline, false);
  assert.equal(secretToken.safetyReason, 'secret_token');
  assert.equal(secretToken.commandPreview, '[redacted-secret]');
  assert.equal(secretToken.diffLines[0].text, '[redacted-secret]');

  // Defense-in-depth: secret token in body is ALWAYS redacted even if bypassPermissions triggers first
  const bypassWithSecretBody = parseAgentCardPayload({
    cardType: 'permission_diff',
    decisionId: 'dec-bypass-sec',
    decisionKind: 'permission',
    canApproveInline: true,
    bypassPermissions: true,
    summary: 'Use sk-proj1234567890abcdef to deploy'
  });
  assert.equal(bypassWithSecretBody.canApproveInline, false);
  assert.equal(bypassWithSecretBody.safetyReason, 'bypass_permissions');
  assert.equal(bypassWithSecretBody.body, '[redacted-secret]');

  // Fail-closed guard 4: owner-approval-phrase requests
  const ownerPhrase = parseAgentCardPayload({
    cardType: 'permission_diff',
    decisionId: 'dec-owner-1',
    decisionKind: 'permission',
    canApproveInline: true,
    ownerProposal: true,
    ownerApprovalPhrases: ['SHIP PROD NOW']
  });
  assert.equal(ownerPhrase.canApproveInline, false);
  assert.equal(ownerPhrase.safetyReason, 'owner_approval_phrase');
  assert.equal(ownerPhrase.requiresAppHandoff, true);
});

test('2. XiaoYi 2.0 plan, question, and watch card variants parse cleanly with bounded options and state machines', () => {
  // Plan card: safe inline approval vs bypassPermissions block
  const safePlan = parseAgentCardPayload({
    cardType: 'plan',
    decisionId: 'plan-1',
    canApproveInline: true,
    planBadge: 'Accept Edits',
    summary: 'Refactor auth module',
    planSteps: [
      { title: 'Extract pure helper', status: 'done' },
      { title: 'Add unit tests', status: 'active' },
      'Run full check suite',
      'Step 4',
      'Step 5',
      'Overflow step 6'
    ]
  });
  assert.equal(safePlan.variant, 'plan');
  assert.equal(safePlan.canApproveInline, true);
  assert.equal(safePlan.planSteps.length, 5);
  assert.deepEqual(buildInlineCardResolution('plan'), { approve: true, mode: 'acceptEdits' });

  const bypassPlan = parseAgentCardPayload({
    cardType: 'plan',
    decisionId: 'plan-bypass',
    canApproveInline: true,
    planThen: 'bypassPermissions',
    summary: 'Run unrestricted'
  });
  assert.equal(bypassPlan.canApproveInline, false);
  assert.equal(bypassPlan.safetyReason, 'bypass_permissions');

  // Question card: bounded <=4 quick choice pills + two-step confirm reducer
  const questionCard = parseAgentCardPayload({
    cardType: 'question',
    decisionId: 'q-1',
    questionKey: 'target_env',
    summary: 'Which environment should receive the build?',
    options: ['Staging', 'Canary', 'Production', 'Dev', 'Overflow 5', 'Overflow 6']
  });
  assert.equal(questionCard.variant, 'question');
  assert.equal(questionCard.canApproveInline, false);
  assert.equal(questionCard.questionOptions.length, 4);
  assert.equal(buildInlineCardResolution('question'), undefined);

  let qStep = 'idle';
  qStep = nextQuestionConfirmStep(qStep, 'select');
  assert.equal(qStep, 'confirming');
  qStep = nextQuestionConfirmStep(qStep, 'cancel');
  assert.equal(qStep, 'idle');
  qStep = nextQuestionConfirmStep(qStep, 'select');
  qStep = nextQuestionConfirmStep(qStep, 'confirm');
  assert.equal(qStep, 'submitting');
  qStep = nextQuestionConfirmStep(qStep, 'ok');
  assert.equal(qStep, 'answered');

  const qPayload = buildQuestionResolutionPayload(questionCard.questionKey, questionCard.questionOptions[1]);
  assert.deepEqual(qPayload, { answers: { target_env: 'Canary' } });

  // Watch card: active/paused status, unread match count, two-step toggle
  const watchCard = parseAgentCardPayload({
    cardType: 'watch',
    watchId: 'w-42',
    watchName: 'CI Release Alerts',
    watchStatus: 'active',
    watchUnreadCount: 3,
    watchSourceLabel: 'GitHub'
  });
  assert.equal(watchCard.variant, 'watch');
  assert.equal(watchCard.watchStatus, 'watching');
  assert.equal(watchCard.watchUnreadCount, 3);
  assert.equal(watchCard.deepLinkUri, 'persona://open?dest=watches');

  let wState = { step: 'idle', status: watchCard.watchStatus, pendingAction: '' };
  wState = nextWatchToggleState(wState, 'request');
  assert.deepEqual(wState, { step: 'confirming', status: 'watching', pendingAction: 'pause' });
  wState = nextWatchToggleState(wState, 'confirm');
  assert.equal(wState.step, 'submitting');
  wState = nextWatchToggleState(wState, 'ok');
  assert.deepEqual(wState, { step: 'updated', status: 'paused', pendingAction: '' });
  wState = nextWatchToggleState(wState, 'request');
  assert.deepEqual(wState, { step: 'confirming', status: 'paused', pendingAction: 'resume' });
  wState = nextWatchToggleState(wState, 'confirm');
  wState = nextWatchToggleState(wState, 'ok');
  assert.deepEqual(wState, { step: 'updated', status: 'watching', pendingAction: '' });

  // AgentCardPage enforces zero sub-windows and >=44vp pill buttons inside FlexWrap.Wrap
  const cardPageSrc = readFileSync(resolve(MAIN_DIR, 'ets/pages/AgentCardPage.ets'), 'utf8');
  assert.ok(!cardPageSrc.includes('showAlertDialog'));
  assert.ok(!cardPageSrc.includes('openCustomDialog'));
  assert.ok(cardPageSrc.includes('Tokens.controlBar'));
  assert.ok(cardPageSrc.includes("this.card.variant === 'permission_diff'"));
  assert.ok(cardPageSrc.includes("this.card.variant === 'plan'"));
  assert.ok(cardPageSrc.includes("this.card.variant === 'question'"));
  assert.ok(cardPageSrc.includes("this.card.variant === 'watch'"));
});

test('3. 2 new InsightIntents (QueryPersonaWatches, TogglePersonaWatch) satisfy catalog, 3-way json, and watch selection contracts', () => {
  const names = XIAOYI_INTENT_CATALOG.map((d) => d.intentName);
  assert.ok(names.includes('QueryPersonaWatches'));
  assert.ok(names.includes('TogglePersonaWatch'));
  for (const name of names) {
    assert.match(name, INTENT_NAME_PATTERN);
  }

  const insightJson = JSON.parse(readFileSync(resolve(MAIN_DIR, 'resources/base/profile/insight_intent.json'), 'utf8'));
  const entries = insightJson.insightIntentsSrcEntry.map((r) => r.srcEntry);
  assert.ok(entries.includes('./ets/xiaoyi/intents/QueryPersonaWatchesIntent.ets'));
  assert.ok(entries.includes('./ets/xiaoyi/intents/TogglePersonaWatchIntent.ets'));

  const watches = [
    { id: 'w-1', title: 'Mail from Boss', status: 'active', triggerCount: 2, sourceLabel: 'Mail' },
    { id: 'w-2', title: 'PR Merged Alert', status: 'paused', triggerCount: 0, sourceLabel: 'GitHub' },
    { id: 'w-3', title: 'One-shot Reminder', status: 'completed', triggerCount: 1, sourceLabel: 'Lark' }
  ];
  const selPause = selectWatchRule(watches, 'Mail from Boss', 'toggle');
  assert.equal(selPause.ok, true);
  assert.equal(selPause.watch?.id, 'w-1');
  assert.equal(selPause.targetAction, 'pause');

  const selResume = selectWatchRule(watches, 'w-2', 'toggle');
  assert.equal(selResume.ok, true);
  assert.equal(selResume.targetAction, 'resume');

  // Fail-closed checks on completed, missing, empty, or invalid action
  assert.equal(selectWatchRule(watches, 'w-3', 'toggle').errorCode, 'xy2_watch_not_toggleable');
  assert.equal(selectWatchRule(watches, 'nonexistent', 'pause').errorCode, 'xy2_watch_not_found');
  assert.equal(selectWatchRule(watches, '', 'pause').errorCode, 'xy2_watch_not_found');
  assert.equal(selectWatchRule(watches, 'w-1', 'delete').errorCode, 'xy2_watch_invalid_action');

  const enSummary = formatWatchesSummary(watches, 'en');
  assert.equal(enSummary.activeCount, 1);
  assert.equal(enSummary.pausedCount, 1);
  assert.equal(enSummary.matchTotal, 3);
  assert.ok(enSummary.spokenText.includes('1 watching, 1 paused.'));

  const zhSummary = formatWatchesSummary(watches, 'zh-CN');
  assert.ok(zhSummary.headline.includes('1 条监控进行中，1 条已暂停。'));

  assert.equal(parseXiaoYiUri('persona://open?dest=watches')?.dest, 'watches');
});

test('4. LockScreen extension redacts secrets/SSH/tokens/bypassPermissions and never permits lock-screen approvals', () => {
  const sensitiveInputs = [
    'ssh -i ~/.ssh/id_rsa root@host.example.com',
    'op://Private/GitHub/token',
    'Authorization: Bearer secret_token_123456',
    'API key sk-proj1234567890abcdef',
    '-----BEGIN OPENSSH PRIVATE KEY-----',
    'bypassPermissions requested',
    '--- a/secrets.env\n+++ b/secrets.env'
  ];
  for (const raw of sensitiveInputs) {
    const res = sanitizeLockScreenText(raw);
    assert.equal(res.redacted, true, `expected redaction for: ${raw}`);
    assert.equal(res.text, '');
  }

  const lockState = parseLockScreenState({
    workingCount: 3,
    pendingCount: 2,
    statusLabel: 'ssh -i id_ed25519 user@prod-box',
    mode: 'bypassPermissions'
  });
  assert.equal(lockState.workingCount, 3);
  assert.equal(lockState.pendingCount, 2);
  assert.equal(lockState.statusLabel, '');
  assert.equal(lockState.redacted, true);
  assert.equal(lockState.canApproveOnLockScreen, false);
  assert.equal(lockState.unlockRequiredForActions, true);

  const safeLockState = parseLockScreenState({
    workingCount: 2,
    pendingCount: 1,
    statusLabel: '2 tasks running, 1 review waiting'
  });
  assert.equal(safeLockState.redacted, false);
  assert.equal(safeLockState.statusLabel, '2 tasks running, 1 review waiting');

  // Defense-in-depth: SSH/sudo hints in detail or command flip redacted: true even when statusLabel is non-empty
  const sshDetailLock = parseLockScreenState({
    workingCount: 1,
    pendingCount: 1,
    statusLabel: 'Pending check',
    detail: 'ssh -i ~/.ssh/id_rsa root@host.example.com'
  });
  assert.equal(sshDetailLock.redacted, true);
  assert.equal(sshDetailLock.statusLabel, '');

  const sudoCmdLock = parseLockScreenState({
    workingCount: 1,
    pendingCount: 0,
    statusLabel: 'Running maintenance',
    command: 'sudo systemctl restart nginx'
  });
  assert.equal(sudoCmdLock.redacted, true);
  assert.equal(sudoCmdLock.statusLabel, '');

  // Exercise PersonaLiveViewLockScreenAbility lifecycle
  sdkState.stringsBound = [];
  const lockAbility = new PersonaLiveViewLockScreenAbility();
  const mockRm = { tag: 'lockscreen-rm' };
  lockAbility.context = { resourceManager: mockRm };
  let loadedPage = '';
  let loadedStorage = null;
  lockAbility.onSessionCreate(
    {
      parameters: {
        workingCount: 2,
        pendingCount: 1,
        statusLabel: 'ghp_1234567890secretTokenValue'
      }
    },
    {
      loadContent(path, storage) {
        loadedPage = path;
        loadedStorage = storage;
      }
    }
  );
  assert.equal(sdkState.stringsBound.includes(mockRm), true);
  assert.equal(loadedPage, 'pages/LiveViewLockScreenPage');
  const storedLock = JSON.parse(loadedStorage.get('lockScreenStateJson'));
  assert.equal(storedLock.statusLabel, '');
  assert.equal(storedLock.redacted, true);
  assert.equal(storedLock.canApproveOnLockScreen, false);

  const lockPageSrc = readFileSync(resolve(MAIN_DIR, 'ets/pages/LiveViewLockScreenPage.ets'), 'utf8');
  assert.ok(!lockPageSrc.includes('resolveDecision'));
  assert.ok(!lockPageSrc.includes('approveFirstPending'));
  assert.ok(lockPageSrc.includes('if (this.displayStatusText())'));
  const displayFn = lockPageSrc.slice(lockPageSrc.indexOf('private displayStatusText()'), lockPageSrc.indexOf('@Builder countPill'));
  assert.ok(!displayFn.includes('xy2_lockscreen_unlock_hint'), 'must not duplicate unlock hint inside displayStatusText');
});

test('5. LiveForm extension handles lifecycle and exposes Check Status, Open Quick Ask, and View Watches controls', () => {
  sdkState.stringsBound = [];
  sdkState.syncMirror.set('cards_snapshot', JSON.stringify({ workingCount: 4, needsYouCount: 2 }));
  const liveFormAbility = new PersonaLiveFormExtensionAbility();
  const mockRm = { tag: 'liveform-rm' };
  liveFormAbility.context = { resourceManager: mockRm };

  let loadedPage = '';
  let loadedStorage = null;
  liveFormAbility.onLiveFormCreate(
    { formId: 'form-101', borderRadius: 20, rect: { left: 0, top: 0, width: 320, height: 180 } },
    {
      loadContent(path, storage) {
        loadedPage = path;
        loadedStorage = storage;
      }
    }
  );
  assert.equal(sdkState.stringsBound.includes(mockRm), true);
  assert.equal(loadedPage, 'pages/LiveFormCardPage');
  assert.equal(liveFormAbility.activeFormCount(), 1);

  const parsedState = parseLiveFormCardState(JSON.parse(loadedStorage.get('liveFormParamsJson')));
  assert.equal(parsedState.formId, 'form-101');
  assert.equal(parsedState.borderRadius, 20);
  assert.equal(parsedState.workingCount, 4);
  assert.equal(parsedState.pendingCount, 2);
  assert.deepEqual(
    parsedState.controls.map((c) => c.dest),
    ['agents', 'assistant', 'watches']
  );

  liveFormAbility.onLiveFormDestroy({ formId: 'form-101', borderRadius: 20, rect: { left: 0, top: 0, width: 320, height: 180 } });
  assert.equal(liveFormAbility.activeFormCount(), 0);

  const liveFormPageSrc = readFileSync(resolve(MAIN_DIR, 'ets/pages/LiveFormCardPage.ets'), 'utf8');
  assert.ok(liveFormPageSrc.includes('startAbilityByLiveForm'));
});

test('6. module.json5, main_pages.json, and 4-locale xiaoyi2_lockscreen.json registrations are complete and consistent', () => {
  const mainPages = JSON.parse(readFileSync(resolve(MAIN_DIR, 'resources/base/profile/main_pages.json'), 'utf8'));
  assert.ok(mainPages.src.includes('pages/LiveViewLockScreenPage'));
  assert.ok(mainPages.src.includes('pages/LiveFormCardPage'));

  const moduleCfg = JSON.parse(readFileSync(resolve(MAIN_DIR, 'module.json5'), 'utf8'));
  const extByName = new Map(moduleCfg.module.extensionAbilities.map((e) => [e.name, e]));
  assert.equal(extByName.get('PersonaLiveViewLockScreenAbility')?.type, 'liveViewLockScreen');
  assert.equal(extByName.get('PersonaLiveFormExtensionAbility')?.type, 'liveForm');
  assert.ok(existsSync(resolve(MAIN_DIR, extByName.get('PersonaLiveViewLockScreenAbility').srcEntry)));
  assert.ok(existsSync(resolve(MAIN_DIR, extByName.get('PersonaLiveFormExtensionAbility').srcEntry)));

  const baseDoc = JSON.parse(readFileSync(resolve(MAIN_DIR, 'resources/base/element/xiaoyi2_lockscreen.json'), 'utf8'));
  const baseKeys = baseDoc.string.map((s) => s.name).sort();
  assert.ok(baseKeys.length >= 35);
  for (const loc of LOCALES) {
    const locPath = resolve(MAIN_DIR, 'resources', loc, 'element/xiaoyi2_lockscreen.json');
    assert.ok(existsSync(locPath), `missing ${locPath}`);
    const doc = JSON.parse(readFileSync(locPath, 'utf8'));
    const keys = doc.string.map((s) => s.name).sort();
    assert.deepEqual(keys, baseKeys, `${loc} xiaoyi2_lockscreen.json keys differ from base`);
    for (const row of doc.string) {
      assert.ok(typeof row.value === 'string' && row.value.trim().length > 0, `${loc}:${row.name} empty`);
    }
  }
});

test('XiaoYi hands the entire question to the app when even a hidden option needs a preview', () => {
  const base = { cardType: 'question', decisionId: 'q', questionKey: 'Layout?' };
  const labels = ['One', 'Two', 'Three', 'Four'];
  const illustrated = { label: 'Five', preview: '  five\n  rows' };
  for (const options of [[illustrated, 'Two'], [...labels, illustrated]]) {
    for (const input of [{ options }, { choices: options }, { options: labels, questions: [{ options }] }]) {
      assert.deepEqual(parseAgentCardPayload({ ...base, ...input }).questionOptions, []);
    }
  }
  for (const preview of [null, ' \t\n', 42, undefined]) {
    const payload = parseAgentCardPayload({ ...base, options: [{ label: 'One', preview }, 'Two'] });
    assert.deepEqual(payload.questionOptions.map(item => item.label), ['One', 'Two']);
  }
});
