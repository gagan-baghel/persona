import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

import {
  buildChannelPutBody,
  buildExtensionConfigPutBody,
  buildExtensionTrustPutBodyWithRevision,
  countForIntegrationFilter,
  degradedHarmonyIntegrationSources,
  filterHarmonyIntegrationItems,
  HARMONY_INTEGRATION_FILTERS,
  integrationsCatalogPath,
  integrationsDetailPath,
  integrationLegacyTargetForRef,
  isSettingsMovedConflict,
  parseHarmonyIntegrationCatalog,
  parseHarmonyIntegrationDetail,
  parseSettingsMovedConflict
} from '../entry/src/main/ets/core/IntegrationsV2.ts';

import {
  buildInboxFoldersConfigPayload,
  buildInboxFolderTree,
  buildInboxItemFolderPayload,
  countUnfiledInboxItems,
  flattenInboxFolderTree,
  INBOX_FOLDER_MAX_BYTES,
  INBOX_FOLDER_MAX_DEPTH,
  INBOX_FOLDER_MAX_SEGMENT_RUNES,
  INBOX_FOLDER_UNFILED,
  inboxFolderCrumbs,
  inboxFolderName,
  inboxFoldersPath,
  inboxItemFolderPath,
  itemFolderBy,
  itemFolderPath,
  knownInboxFolderPaths,
  matchesInboxFolderFilter,
  normalizeInboxFolderPath,
  parseInboxFoldersState,
  utf8ByteLength,
  validateInboxFolderPath
} from '../entry/src/main/ets/core/InboxFolders.ts';

import {
  assistantLeadersPath,
  buildAssistantConversationCreatePayload,
  buildConversationSwitchesPayload,
  conversationSwitchesPath,
  eligibleAssistantLaunchComputers,
  indexLeaderMachines,
  parseAssistantLeadersResponse,
  parseConversationSwitchReport
} from '../entry/src/main/ets/core/MultiComputerLaunch.ts';

import {
  buildClaudeForkFallbackPayload,
  buildClaudeTakeoverCommitPayload,
  canForkFallbackForClaudeTakeover,
  CLAUDE_TAKEOVER_CODE_CHANGED,
  CLAUDE_TAKEOVER_CODE_CONFIRM_REQUIRED,
  CLAUDE_TAKEOVER_CODE_EXPIRED,
  CLAUDE_TAKEOVER_CODE_FORK_ONLY,
  CLAUDE_TAKEOVER_CODE_UNSUPPORTED,
  claudeForkFallbackPath,
  claudeTakeoverPath,
  claudeTakeoverReasonMessageKey,
  classifyClaudeTakeoverError,
  extractClaudeTakeoverCapability,
  isClaudeTakeoverOffered,
  parseClaudeTakeoverPlan
} from '../entry/src/main/ets/core/ClaudeTakeover.ts';

import {
  buildCodeIntelFileQueryBody,
  buildCodeIntelPositionQueryBody,
  codeIntelQueryPath,
  codeIntelStatusPath,
  EVENT_CODE_INTELLIGENCE_CHANGED,
  extractCodeIntelContributionsFromExtension,
  extractCodeIntelligenceProviders,
  FEATURE_CODE_INTELLIGENCE,
  parseHarmonyCodeIntelHover,
  parseHarmonyCodeIntelLocations,
  parseHarmonyCodeIntelStatus,
  parseHarmonyCodeIntelSymbols,
  summarizeHarmonyCodeIntelStatus,
  supportsCodeIntelligenceFeature
} from '../entry/src/main/ets/core/CodeIntelligence.ts';


const stubs = new Map([
  ['w30a-stub:transport', `
    export class EndpointConfig {
      constructor(baseUrl, hubId, token, pin, managerId = '') {
        Object.assign(this, { baseUrl, hubId, token, pin, managerId });
      }
    }
    export class HttpFailure extends Error {
      constructor(status, code, resultUnknown = false, resultPending = false, userMessage = '', requestId = '', todoId = '', todoTitle = '', todoUrl = '', rawBody = '') {
        super(code || 'request_failed');
        this.status = status; this.code = code;
        this.resultUnknown = resultUnknown; this.resultPending = resultPending;
        this.userMessage = userMessage; this.rawBody = rawBody;
      }
    }
    export class HubTransport {
      constructor(config) { this.config = config; }
      async request() { throw new Error('transport_unused'); }
      async requestBytes() { throw new Error('transport_unused'); }
      send() {}
      close() {}
    }
  `],
  ['w30a-stub:local-store', 'export class LocalStore {}'],
  ['w30a-stub:mutation-store', 'export class MutationRecord {} export class MutationStore { static shared() { return undefined; } }'],
  ['w30a-stub:arkts', 'export const util = { TextDecoder: { create: () => ({ decodeToString: () => "" }) } };']
]);

registerHooks({
  resolve(specifier, context, next) {
    if (stubs.has(specifier)) return { url: specifier, shortCircuit: true };
    if (specifier === '../platform/HubTransport') return { url: 'w30a-stub:transport', shortCircuit: true };
    if (specifier === '../platform/LocalStore') return { url: 'w30a-stub:local-store', shortCircuit: true };
    if (specifier === './MutationStore') return { url: 'w30a-stub:mutation-store', shortCircuit: true };
    if (specifier === '@kit.ArkTS') return { url: 'w30a-stub:arkts', shortCircuit: true };
    if (specifier === '../core/DemoRichMediaFixtures' || specifier === '../core/BotmuxPresentation' || specifier === '../core/OutboundSenders' || specifier === '../core/ClientLocale' || specifier === '../core/SupervisionFleet' || specifier === '../core/DriverDescriptor') {
      return { url: new URL(specifier + '.ts', context.parentURL).href, shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ets') && specifier.startsWith('.')) {
      return { url: new URL(specifier.endsWith('.ets') ? specifier : specifier + '.ets', context.parentURL).href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (stubs.has(url)) return { format: 'module', source: stubs.get(url), shortCircuit: true };
    if (url.endsWith('.ets')) {
      let source = readFileSync(new URL(url), 'utf8');
      source = source.replace(/@ObservedV2\s*/g, '').replace(/@Trace\s+/g, '').replace(/@Computed\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(source, { mode: 'transform' }), shortCircuit: true };
    }
    return next(url, context);
  }
});

const { DemoRepository } = await import('../entry/src/main/ets/models/DemoRepository.ets');

function readEts(rel) {
  return readFileSync(new URL('../entry/src/main/ets/' + rel, import.meta.url), 'utf8');
}

// ============================================================================
// 1. integrations-v2 Unified Projection & expected_revision Optimistic Locking
// ============================================================================
test('integrations-v2: parses catalog & detail strictly scoped to owning manager, filters chips, and surfaces degraded sources', () => {
  assert.equal(integrationsCatalogPath(), '/api/v1/assistant/integrations');
  assert.equal(integrationsDetailPath('extension', 'git/hub'), '/api/v1/assistant/integrations/extension/git%2Fhub');
  assert.deepEqual(HARMONY_INTEGRATION_FILTERS, ['all', 'channels', 'data', 'tools']);

  const rawCatalog = {
    items: [
      {
        ref: { manager: 'mgr-1', kind: 'channel', id: 'feishu' },
        name: 'Feishu',
        origin: 'standalone_channel',
        capabilities: ['channels'],
        availability: { state: 'available' }
      },
      {
        ref: { manager: 'mgr-1', kind: 'extension', id: 'github' },
        name: 'GitHub',
        origin: 'installed_extension',
        capabilities: ['data', 'tools'],
        availability: { state: 'available' },
        subscription_alert: { count: 2, state: 'failing', label: 'PR Feed', message: '401 expired' }
      }
    ],
    counts: { all: 2, channels: 1, data: 1, tools: 1 },
    availability: [
      { source: 'extensions', availability: { state: 'available' } },
      { source: 'connectors', availability: { state: 'unavailable', reason: 'read_failed' } }
    ]
  };

  // Mismatched manager is strictly rejected
  assert.equal(parseHarmonyIntegrationCatalog(rawCatalog, 'mgr-other'), null);
  const catalog = parseHarmonyIntegrationCatalog(rawCatalog, 'mgr-1');
  assert.ok(catalog);
  assert.equal(catalog.items.length, 2);
  assert.equal(countForIntegrationFilter(catalog.counts, 'all'), 2);
  assert.equal(countForIntegrationFilter(catalog.counts, 'channels'), 1);
  assert.equal(countForIntegrationFilter(catalog.counts, 'data'), 1);
  assert.equal(countForIntegrationFilter(catalog.counts, 'tools'), 1);
  assert.equal(catalog.items[1].subscription_alert?.count, 2);

  assert.equal(filterHarmonyIntegrationItems(catalog.items, 'channels').length, 1);
  assert.equal(filterHarmonyIntegrationItems(catalog.items, 'tools').length, 1);
  assert.equal(filterHarmonyIntegrationItems(catalog.items, 'all', 'git').length, 1);
  assert.equal(degradedHarmonyIntegrationSources(catalog.availability).length, 1);
  assert.equal(degradedHarmonyIntegrationSources(catalog.availability)[0].source, 'connectors');

  // Detail resolution allows alias section ref (e.g., channel hosted by extension)
  const rawDetail = {
    item: rawCatalog.items[1],
    sections: [
      {
        kind: 'extension_configuration',
        ref: { manager: 'mgr-1', kind: 'extension', id: 'github' },
        availability: { state: 'available' },
        edit: 'settings',
        configuration_groups: ['connection', 'advanced'],
        credentials_read_only: true
      },
      {
        kind: 'inbox_and_sync',
        ref: { manager: 'mgr-1', kind: 'connector', id: 'github' },
        availability: { state: 'available' },
        edit: 'read_only'
      }
    ],
    availability: rawCatalog.availability
  };
  const detail = parseHarmonyIntegrationDetail(rawDetail, 'mgr-1', 'connector', 'github');
  assert.ok(detail);
  assert.equal(detail.sections.length, 2);
  assert.equal(detail.sections[0].credentials_read_only, true);
  assert.deepEqual(detail.sections[0].configuration_groups, ['connection', 'advanced']);
  assert.equal(parseHarmonyIntegrationDetail(rawDetail, 'mgr-1', 'channel', 'missing'), null);
  assert.deepEqual(integrationLegacyTargetForRef(detail.sections[0].ref), { page: 'extension_detail', id: 'github' });
});

test('integrations-v2: expected_revision payload builders and 409 settings_moved conflict parsing preserve drafts', () => {
  assert.deepEqual(buildExtensionConfigPutBody({ org: 'acme' }, 'rev-42'), {
    config: { org: 'acme' },
    expected_revision: 'rev-42'
  });
  assert.deepEqual(buildExtensionConfigPutBody({ org: 'acme' }, ''), {
    config: { org: 'acme' }
  });
  assert.deepEqual(buildChannelPutBody({ enabled: false }, 'chan-9'), {
    enabled: false,
    expected_revision: 'chan-9'
  });
  assert.deepEqual(buildExtensionTrustPutBodyWithRevision('third_party', ['health'], 'trust-7'), {
    trust: 'third_party',
    categories: ['health'],
    expected_revision: 'trust-7'
  });

  assert.equal(isSettingsMovedConflict(409, 'settings_moved'), true);
  assert.equal(isSettingsMovedConflict(409, 'extension_trust_moved'), true);
  assert.equal(isSettingsMovedConflict(500, 'settings_moved'), false);

  const raw409 = JSON.stringify({
    code: 'settings_moved',
    error: 'Settings changed on another device',
    current: { config: { org: 'remote-org' }, revision: 'rev-43' }
  });
  const conflict = parseSettingsMovedConflict('extension_config', 'github', 409, 'settings_moved', raw409);
  assert.ok(conflict);
  assert.equal(conflict.currentRevision, 'rev-43');
  assert.deepEqual(conflict.currentConfig, { org: 'remote-org' });
  assert.equal(conflict.message, 'Settings changed on another device');
});

// ============================================================================
// 2. inbox-folders: validation, tree building, filtering, move/unfile/auto
// ============================================================================
test('inbox-folders: path normalization & validation enforce max depth 6, 40 runes/segment, 200 UTF-8 bytes', () => {
  assert.equal(INBOX_FOLDER_MAX_DEPTH, 6);
  assert.equal(INBOX_FOLDER_MAX_SEGMENT_RUNES, 40);
  assert.equal(INBOX_FOLDER_MAX_BYTES, 200);

  assert.equal(normalizeInboxFolderPath('  work\\alerts // ./engine/../pr\t '), 'work/alerts/engine/pr');
  assert.equal(normalizeInboxFolderPath('a/b/c/d/e/f/g/h'), 'a/b/c/d/e/f');

  const longSeg = '字'.repeat(45);
  assert.equal(Array.from(normalizeInboxFolderPath(longSeg)).length, 40);
  assert.equal(validateInboxFolderPath(longSeg).ok, false);
  assert.equal(validateInboxFolderPath(longSeg).errorKey, 'inbox_folder_segment_too_long');

  assert.equal(validateInboxFolderPath('a/b/c/d/e/f/g').errorKey, 'inbox_folder_too_deep');
  assert.equal(validateInboxFolderPath('///..//.').errorKey, 'inbox_folder_invalid_empty');

  // 200 UTF-8 bytes limit (each 3-byte CJK char x 25 = 75 bytes; 3 levels = 225+2 = 227 > 200)
  const cjkSeg = '中'.repeat(25);
  const over200 = `${cjkSeg}/${cjkSeg}/${cjkSeg}`;
  assert.ok(utf8ByteLength(over200) > 200);
  assert.equal(validateInboxFolderPath(over200).errorKey, 'inbox_folder_too_long');
  assert.ok(utf8ByteLength(normalizeInboxFolderPath(over200)) <= 200);

  assert.equal(validateInboxFolderPath('work/alerts/engine').ok, true);
  assert.equal(inboxFolderName('work/alerts/engine'), 'engine');
  assert.deepEqual(inboxFolderCrumbs('work/alerts'), [
    { name: 'work', path: 'work' },
    { name: 'alerts', path: 'work/alerts' }
  ]);
});

test('inbox-folders: routes, payloads (move/unfile/auto), tree counts, and subtree filtering', () => {
  assert.equal(inboxFoldersPath(true, 'mgr-1'), '/api/v1/inbox/folders?sources=all&manager=mgr-1');
  assert.equal(inboxItemFolderPath('item 1', 'mgr-1'), '/api/v1/inbox/item%201/folder?manager=mgr-1');
  assert.deepEqual(buildInboxFoldersConfigPayload(true, 'Group alerts'), { enabled: true, rules: 'Group alerts' });
  assert.deepEqual(buildInboxItemFolderPayload('move', 'work/alerts'), { folder: 'work/alerts' });
  assert.deepEqual(buildInboxItemFolderPayload('unfile'), { folder: '' });
  assert.deepEqual(buildInboxItemFolderPayload('auto'), { folder: null });

  const state = parseInboxFoldersState({
    enabled: true,
    rules: 'Sort PRs',
    folders: [
      { path: 'work/alerts/pr', count: 3, open: 2 },
      { path: 'work/design', count: 1, open: 1 }
    ]
  });
  assert.equal(state.enabled, true);
  assert.equal(state.folders.length, 2);

  const tree = buildInboxFolderTree(state.folders);
  assert.equal(tree.length, 1);
  assert.equal(tree[0].path, 'work');
  assert.equal(tree[0].totalCount, 4);
  assert.equal(tree[0].totalOpen, 3);
  const flat = flattenInboxFolderTree(tree);
  assert.deepEqual(flat.map((n) => n.path), ['work', 'work/alerts', 'work/alerts/pr', 'work/design']);
  assert.deepEqual(knownInboxFolderPaths(state.folders), ['work', 'work/alerts', 'work/alerts/pr', 'work/design']);

  assert.equal(matchesInboxFolderFilter('work/alerts/pr', 'work'), true);
  assert.equal(matchesInboxFolderFilter('work/alerts/pr', 'work/alerts'), true);
  assert.equal(matchesInboxFolderFilter('work/design', 'work/alerts'), false);
  assert.equal(matchesInboxFolderFilter('', INBOX_FOLDER_UNFILED), true);
  assert.equal(matchesInboxFolderFilter('work', INBOX_FOLDER_UNFILED), false);
  assert.equal(itemFolderPath({ folder: 'work/alerts' }), 'work/alerts');
  assert.equal(itemFolderBy({ folder_by: 'user' }), 'user');
  assert.equal(itemFolderBy({ folder_by: 'model' }), 'model');
  assert.deepEqual(countUnfiledInboxItems([
    { folder: '', done: false },
    { folder: '', done: true },
    { folder: 'work', done: false }
  ]), { count: 2, open: 1 });
});

// ============================================================================
// 3. #21107 Multi-Computer Assistant Launch
// ============================================================================
test('#21107 multi-computer launch: eligible computers, create/switch payloads, and leader machine_id', () => {
  const computers = eligibleAssistantLaunchComputers([
    { id: 'mac-2', title: 'Mac Studio', manager: 'mgr-1', online: true, pending: false, os: 'darwin' },
    { id: 'mac-1', title: 'MacBook Pro', manager: 'mgr-1', online: true, pending: false, os: 'darwin' },
    { id: 'mac-off', title: 'Offline Linux', manager: 'mgr-1', online: false, pending: false, os: 'linux' },
    { id: 'mac-pend', title: 'Pending Box', manager: 'mgr-1', online: true, pending: true, os: 'linux' },
    { id: 'mac-other', title: 'Other Manager', manager: 'mgr-2', online: true, pending: false, os: 'darwin' }
  ], 'mgr-1', 'mac-2');
  assert.deepEqual(computers.map((c) => c.id), ['mac-2', 'mac-1']);
  assert.equal(computers[0].isDefault, true);
  assert.equal(computers[1].isDefault, false);

  assert.deepEqual(buildAssistantConversationCreatePayload({
    main: false,
    prompt: 'Hello',
    machineId: 'mac-1'
  }), {
    main: false,
    prompt: 'Hello',
    machine_id: 'mac-1'
  });

  assert.equal(assistantLeadersPath(), '/api/v1/assistant/leaders');
  const leaders = parseAssistantLeadersResponse({
    leaders: [
      { id: 'conv-1', title: 'Release', name: 'Release', machine_id: 'mac-2', external: false },
      { id: 'dir-ext', title: 'External', external: true, machine_id: 'mac-1', session_id: 'ext-1' }
    ]
  });
  assert.equal(leaders.length, 2);
  assert.deepEqual(indexLeaderMachines(leaders), { 'conv-1': 'mac-2', 'dir-ext': 'mac-1' });

  assert.equal(conversationSwitchesPath(), '/api/v1/assistant/conversation-switches');
  const batchReq = buildConversationSwitchesPayload({
    conversationIds: ['conv-1', 'conv-2'],
    sourceMachineId: 'mac-1',
    targetMachineId: 'mac-2',
    launcher: 'claude',
    preview: true
  });
  assert.deepEqual(batchReq, {
    conversation_ids: ['conv-1', 'conv-2'],
    machine_id: 'mac-1',
    target_machine_id: 'mac-2',
    launcher: 'claude',
    preview: true
  });
  const report = parseConversationSwitchReport({
    batch_id: 'batch-1',
    preview: true,
    settled: false,
    items: [
      {
        machine: 'mac-1',
        conversation_id: 'conv-1',
        expected_epoch: 2,
        before: { machine: 'mac-1', launcher: 'codex' },
        target: { machine: 'mac-2', launcher: 'claude' },
        outcome: 'ready',
        phase: ''
      },
      {
        machine: 'mac-1',
        conversation_id: 'conv-2',
        expected_epoch: 1,
        before: { machine: 'mac-1', launcher: 'codex' },
        target: { machine: 'mac-2', launcher: 'claude' },
        outcome: 'refused',
        phase: 'rejected',
        reason: 'target computer offline',
        code: 'machine_offline'
      }
    ]
  });
  assert.equal(report.batch_id, 'batch-1');
  assert.equal(report.items[0].machine_id, 'mac-1');
  assert.equal(report.items[0].target_machine_id, 'mac-2');
  assert.equal(report.items[0].status, 'ready');
  assert.equal(report.items[1].status, 'refused');
  assert.equal(report.items[1].error, 'target computer offline');
});

// ============================================================================
// 4. #21333 External Claude Fork / Takeover
// ============================================================================
test('#21333 external Claude takeover: capability discovery, prepare/commit, refusals, and fork fallback', () => {
  const runningSession = {
    agent: 'claude',
    can_fork: true,
    capabilities: { read: true, send: false, claude_takeover: { running: true, can_resume: true } }
  };
  const desktopSession = {
    agent: 'claude',
    can_fork: true,
    capabilities: { read: true, send: false, claude_takeover: { running: true, can_resume: false, reason: 'desktop' } }
  };

  assert.deepEqual(extractClaudeTakeoverCapability(runningSession), { running: true, can_resume: true, reason: '' });
  assert.equal(isClaudeTakeoverOffered(true, 'session', 'mac-1', false, runningSession), true);
  assert.equal(isClaudeTakeoverOffered(true, 'session', 'mac-1', true, runningSession), false);
  assert.equal(canForkFallbackForClaudeTakeover(desktopSession), true);

  assert.equal(claudeTakeoverPath('mac-1', 'sid/1'), '/api/v1/machines/mac-1/claude/sid%2F1/takeover');
  assert.equal(claudeForkFallbackPath('mac-1', 'sid/1'), '/api/v1/sessions/mac-1/sid%2F1/fork');

  assert.equal(parseClaudeTakeoverPlan({ running: true, can_resume: true }), null); // missing token
  const plan = parseClaudeTakeoverPlan({ running: true, can_resume: true, token: 'tok-1' });
  assert.deepEqual(plan, { running: true, can_resume: true, reason: '', token: 'tok-1' });
  const forkOnlyPlan = parseClaudeTakeoverPlan({ running: true, can_resume: false, reason: 'desktop' });
  assert.deepEqual(forkOnlyPlan, { running: true, can_resume: false, reason: 'desktop', token: '' });

  assert.deepEqual(buildClaudeTakeoverCommitPayload('tok-1', true), { token: 'tok-1', confirm_stop: true });
  assert.deepEqual(buildClaudeForkFallbackPayload('msg-5', false), { at: 'msg-5' });
  assert.deepEqual(buildClaudeForkFallbackPayload(), {});

  assert.equal(claudeTakeoverReasonMessageKey('desktop'), 'claude_takeover_reason_desktop');
  assert.equal(claudeTakeoverReasonMessageKey('writer_busy'), 'claude_takeover_reason_writer_busy');
  assert.equal(claudeTakeoverReasonMessageKey('unavailable'), 'claude_takeover_reason_unavailable');

  assert.equal(classifyClaudeTakeoverError(409, CLAUDE_TAKEOVER_CODE_FORK_ONLY).offerForkFallback, true);
  assert.equal(classifyClaudeTakeoverError(409, CLAUDE_TAKEOVER_CODE_EXPIRED).retryPrepare, true);
  assert.equal(classifyClaudeTakeoverError(409, CLAUDE_TAKEOVER_CODE_CHANGED).offerForkFallback, true);
  assert.equal(classifyClaudeTakeoverError(409, CLAUDE_TAKEOVER_CODE_CONFIRM_REQUIRED).kind, 'confirmation_required');
  assert.equal(classifyClaudeTakeoverError(409, CLAUDE_TAKEOVER_CODE_UNSUPPORTED).offerForkFallback, true);
  assert.equal(classifyClaudeTakeoverError(403, 'user_confirmation_required').kind, 'forbidden');
});

// ============================================================================
// 5. #20701 contributes.code_intelligence
// ============================================================================
test('#20701 code_intelligence: status, symbols, hover, locations, and extension contribution extraction', () => {
  assert.equal(supportsCodeIntelligenceFeature([FEATURE_CODE_INTELLIGENCE]), true);
  assert.equal(supportsCodeIntelligenceFeature(['extensions']), false);
  assert.equal(EVENT_CODE_INTELLIGENCE_CHANGED, 'code_intelligence_changed');
  assert.equal(codeIntelStatusPath('mac-1'), '/api/v1/machines/mac-1/code-intel/status');
  assert.equal(codeIntelQueryPath('mac-1', 'symbols'), '/api/v1/machines/mac-1/code-intel/symbols');
  assert.deepEqual(buildCodeIntelFileQueryBody('/repo/main.go', '/repo', 'rev1'), { path: '/repo/main.go', repo: '/repo', revision: 'rev1' });
  assert.deepEqual(buildCodeIntelPositionQueryBody('/repo/main.go', 10, 4), { path: '/repo/main.go', line: 10, col: 4 });

  const status = parseHarmonyCodeIntelStatus({
    available: true,
    extension: 'lsp-kit',
    contribution: 'lsp',
    name: 'Language Server Kit',
    capabilities: ['definition', 'hover', 'symbols', 'unknown_cap'],
    languages: [
      { lang: 'go', status: 'ok', binary: 'gopls' },
      { lang: 'rust', status: 'missing', binary: 'rust-analyzer' }
    ],
    roots: ['/repo']
  });
  assert.deepEqual(status.capabilities, ['definition', 'hover', 'symbols']);
  const summary = summarizeHarmonyCodeIntelStatus(status);
  assert.equal(summary.available, true);
  assert.equal(summary.readyLanguages, 1);
  assert.equal(summary.missingLanguages, 1);

  const symReply = parseHarmonyCodeIntelSymbols({
    symbols: [{ name: 'Server', kind: 'struct', line: 12, col: 6, depth: 0 }],
    warming: false
  });
  assert.equal(symReply.symbols.length, 1);
  assert.equal(symReply.symbols[0].name, 'Server');

  const locReply = parseHarmonyCodeIntelLocations({
    locations: [{ path: '/repo/a.go', line: 3, col: 1, preview: 'func main()' }],
    word: 'main'
  });
  assert.equal(locReply.locations[0].line, 3);
  const hoverReply = parseHarmonyCodeIntelHover({ text: '`func main()`', markdown: true, word: 'main' });
  assert.equal(hoverReply.markdown, true);

  assert.deepEqual(extractCodeIntelContributionsFromExtension({
    contributes: { code_intelligence: ['lsp'] },
    contributions: [{ point: 'code_intelligence', id: 'jetbrains' }]
  }), ['lsp', 'jetbrains']);

  const providers = extractCodeIntelligenceProviders([
    { id: 'github', name: 'GitHub', enabled: true },
    { id: 'lsp-kit', name: 'LSP Kit', enabled: true, contributes: { code_intelligence: ['lsp'] } }
  ]);
  assert.equal(providers.length, 1);
  assert.equal(providers[0].extensionId, 'lsp-kit');
});

// ============================================================================
// 6. DemoRepository End-to-End Route Parity
// ============================================================================
test('DemoRepository: exercises integrations-v2, expected_revision 409, inbox folders, multi-computer launch, Claude takeover, and code-intel', async () => {
  const repo = new DemoRepository();

  // Unified Integrations catalog & detail
  const rawCat = await repo.call('/api/v1/assistant/integrations');
  const cat = parseHarmonyIntegrationCatalog(rawCat, 'demo');
  assert.ok(cat && cat.items.length >= 3);
  const rawDet = await repo.call('/api/v1/assistant/integrations/extension/github');
  const det = parseHarmonyIntegrationDetail(rawDet, 'demo', 'extension', 'github');
  assert.ok(det && det.sections.length >= 2);

  // Extension config PUT expected_revision + 409 settings_moved with current snapshot
  const ext0 = await repo.call('/api/v1/extensions/github/-/');
  assert.ok(ext0.revision);
  await assert.rejects(
    repo.call('/api/v1/extensions/github/-/config', 'PUT', { config: { org: 'draft-org' }, expected_revision: 'stale-rev' }),
    (err) => {
      const parsed = parseSettingsMovedConflict('extension_config', 'github', err.status, err.code, err.rawBody);
      assert.ok(parsed && parsed.currentRevision === ext0.revision);
      return err.status === 409 && err.code === 'settings_moved';
    }
  );
  const extSaved = await repo.call('/api/v1/extensions/github/-/config', 'PUT', {
    config: { org: 'updated-org', poll_minutes: 10 },
    expected_revision: ext0.revision
  });
  assert.notEqual(extSaved.revision, ext0.revision);
  assert.equal(extSaved.config.org, 'updated-org');

  // Channel PUT expected_revision + 409 settings_moved
  const ch0 = await repo.call('/api/v1/channels/feishu');
  const chRev = ch0.channel.revision;
  assert.ok(chRev);
  await assert.rejects(
    repo.call('/api/v1/channels/feishu', 'PUT', { enabled: false, expected_revision: 'stale-chan' }),
    (err) => err.status === 409 && err.code === 'settings_moved'
  );
  const chSaved = await repo.call('/api/v1/channels/feishu', 'PUT', { enabled: false, expected_revision: chRev });
  assert.equal(chSaved.channel.enabled, false);
  assert.notEqual(chSaved.channel.revision, chRev);

  // Inbox Folders GET / PUT / item folder move, unfile, auto-classify
  const f0 = parseInboxFoldersState(await repo.call('/api/v1/inbox/folders?sources=all'));
  assert.equal(f0.enabled, true);
  assert.ok(f0.folders.some((f) => f.path === 'work/alerts/pr'));
  const fCfg = parseInboxFoldersState(await repo.call('/api/v1/inbox/folders?sources=all', 'PUT', {
    enabled: false,
    rules: 'Custom rules'
  }));
  assert.equal(fCfg.enabled, false);
  assert.equal(fCfg.rules, 'Custom rules');

  const moved = await repo.call('/api/v1/inbox/demo-inbox-mail/folder', 'PUT', { folder: 'work/design/review' });
  assert.equal(moved.folder, 'work/design/review');
  assert.equal(moved.folder_by, 'user');
  const unfiled = await repo.call('/api/v1/inbox/demo-inbox-mail/folder', 'PUT', { folder: '' });
  assert.equal(unfiled.folder, '');
  assert.equal(unfiled.folder_by, 'user');
  const auto = await repo.call('/api/v1/inbox/demo-inbox-mail/folder', 'PUT', { folder: null });
  assert.equal(auto.folder, '');
  assert.equal(auto.folder_by, '');

  // Multi-computer assistant launch, leaders, and conversation-switches
  const created = await repo.call('/api/v1/assistant/conversations', 'POST', {
    main: false,
    prompt: 'Run on secondary box',
    machine_id: 'demo-linux'
  });
  assert.equal(created.session.machine_id, 'demo-linux');
  const leaders = parseAssistantLeadersResponse(await repo.call('/api/v1/assistant/leaders'));
  assert.ok(leaders.every((l) => !!l.machine_id));
  const switchedRaw = await repo.call('/api/v1/assistant/conversation-switches', 'POST', {
    conversation_ids: [created.session.session_id],
    machine_id: 'demo-linux',
    target_machine_id: 'demo-mac',
    launcher: 'claude'
  });
  assert.equal(switchedRaw.items[0].machine, 'demo-linux');
  assert.equal(switchedRaw.items[0].target.machine, 'demo-mac');
  assert.equal(switchedRaw.items[0].outcome, 'switched');
  const switched = parseConversationSwitchReport(switchedRaw);
  assert.equal(switched.settled, true);
  assert.equal(switched.items[0].machine_id, 'demo-linux');
  assert.equal(switched.items[0].target_machine_id, 'demo-mac');
  assert.equal(switched.items[0].status, 'switched');

  // External Claude takeover prepare & commit + confirmation_required / expired refusals
  const plan = parseClaudeTakeoverPlan(await repo.call('/api/v1/machines/demo-mac/claude/demo-agent-review/takeover'));
  assert.ok(plan && plan.can_resume && plan.token);
  await assert.rejects(
    repo.call('/api/v1/machines/demo-mac/claude/demo-agent-review/takeover', 'POST', { token: plan.token, confirm_stop: false }),
    (err) => err.status === 409 && err.code === 'claude_takeover_confirmation_required'
  );
  const committed = await repo.call('/api/v1/machines/demo-mac/claude/demo-agent-review/takeover', 'POST', { token: plan.token, confirm_stop: true });
  assert.equal(committed.session.capabilities.send, true);
  await assert.rejects(
    repo.call('/api/v1/machines/demo-mac/claude/demo-agent-review/takeover', 'POST', { token: plan.token, confirm_stop: true }),
    (err) => err.status === 409 && err.code === 'claude_takeover_expired'
  );

  // Code intelligence status & symbols
  const ciStatus = parseHarmonyCodeIntelStatus(await repo.call('/api/v1/machines/demo-mac/code-intel/status'));
  assert.equal(ciStatus.available, true);
  assert.equal(ciStatus.extension, 'lsp-kit');
  const ciSyms = parseHarmonyCodeIntelSymbols(await repo.call('/api/v1/machines/demo-mac/code-intel/symbols', 'POST', {
    path: '/demo/ReleaseDesk/README.md'
  }));
  assert.ok(ciSyms.symbols.length >= 1);
});

// ============================================================================
// 7. 4-Locale i18n Integrity, ArkUI V2 Guardrails & Wire-Schema Zero-Collision
// ============================================================================
test('4-locale i18n parity & zero collisions for integrations_folders_launch.json', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const resRoot = new URL('../entry/src/main/resources/', import.meta.url);
  const maps = new Map();
  for (const loc of locales) {
    const dir = new URL(`${loc}/element/`, resRoot);
    const otherKeys = new Set();
    for (const file of readdirSync(dir)) {
      if (!file.endsWith('.json') || file === 'integrations_folders_launch.json') continue;
      const parsed = JSON.parse(readFileSync(new URL(file, dir), 'utf8'));
      for (const entry of (parsed.string || [])) otherKeys.add(entry.name);
    }
    const entries = JSON.parse(readFileSync(new URL('integrations_folders_launch.json', dir), 'utf8')).string;
    const map = new Map();
    for (const e of entries) {
      assert.equal(otherKeys.has(e.name), false, `Key collision in ${loc}: ${e.name}`);
      assert.equal(map.has(e.name), false, `Duplicate key in ${loc}: ${e.name}`);
      assert.ok(e.value.trim().length > 0, `Empty string in ${loc}: ${e.name}`);
      map.set(e.name, e.value);
    }
    maps.set(loc, map);
  }
  const baseMap = maps.get('base');
  const placeholders = (str) => [...str.matchAll(/\{[a-zA-Z0-9_]+\}/g)].map((m) => m[0]).sort().join(',');
  for (const loc of locales) {
    const map = maps.get(loc);
    assert.equal(map.size, baseMap.size, `Locale ${loc} size mismatch`);
    for (const [k, v] of baseMap.entries()) {
      assert.equal(map.has(k), true, `Locale ${loc} missing ${k}`);
      assert.equal(placeholders(map.get(k)), placeholders(v), `Placeholder mismatch for ${k} in ${loc}`);
    }
  }
});

test('ArkUI V2 static guardrails & zero wire-schema type collisions across Wave 30A files', () => {
  const pageSrc = readEts('components/IntegrationsV2Page.ets');
  assert.doesNotMatch(pageSrc, /\.bindSheet\([\s\S]*?\)\s*\.bindSheet\(/, 'No chained bindSheet');
  assert.doesNotMatch(pageSrc, /\.bindMenu\(\s*\(\)\s*=>/, 'No arrow wrapper in bindMenu');
  assert.doesNotMatch(pageSrc, /#[0-9a-fA-F]{3,8}\b/, 'No hardcoded hex colors in IntegrationsV2Page.ets');
  assert.doesNotMatch(pageSrc, /SymbolGlyph\([^)]*\)[\s\S]{0,80}\.fontSize\(\s*\d+\s*\)/, 'No bare numeric fontSize on SymbolGlyph');

  // Verify zero declarations of any type owned by schema/wire/integrations-projection.schema.json
  const schema = JSON.parse(readFileSync(new URL('../../schema/wire/integrations-projection.schema.json', import.meta.url), 'utf8'));
  const guardedNames = Object.keys(schema.$defs || {});
  const declRe = new RegExp(`(?:class|interface|enum|struct|type)\\s+(${guardedNames.join('|')})\\b`);
  const filesToCheck = [
    'core/IntegrationsV2.ts',
    'core/InboxFolders.ts',
    'core/MultiComputerLaunch.ts',
    'core/ClaudeTakeover.ts',
    'core/CodeIntelligence.ts',
    'components/IntegrationsV2Page.ets',
    'components/SettingsPage.ets',
    'components/LabsSettingsPage.ets',
    'models/ManagementModel.ets'
  ];
  for (const rel of filesToCheck) {
    const src = readEts(rel);
    const match = declRe.exec(src);
    assert.equal(match, null, `${rel} must not redeclare wire-schema name ${match?.[1]}`);
  }
});

// ============================================================================
// 8. Independent Review Regression Guards (B1-B6 & Polish #1-#6)
// ============================================================================
test('PR #22469 review regressions: B1 phoneSettings, B2 IntegrationsV2 reset, B3 InboxWorkspace reset, B5 code-intel isolation, B6 fork timeout', () => {
  // B1: Index.ets phoneSettings handles 'integrations' directly
  const indexSrc = readEts('pages/Index.ets');
  assert.match(indexSrc, /import\s*\{\s*IntegrationsV2Page\s*\}\s*from\s*'\.\.\/components\/IntegrationsV2Page'/);
  assert.match(indexSrc, /this\.phoneSettingsPage === 'integrations'[\s\S]{0,600}IntegrationsV2Page\(/);

  // B2: IntegrationsV2Page resets cross-hub state before !this.active early return
  const intPageSrc = readEts('components/IntegrationsV2Page.ets');
  assert.match(intPageSrc, /resetForOwnerChange\(\)/);
  assert.match(intPageSrc, /ownerChanged[\s\S]{0,200}this\.resetForOwnerChange\(\)[\s\S]{0,120}if \(!this\.mounted \|\| !this\.active\) return/);

  // B3: InboxWorkspace.open() clears folder state & foldersBusy
  const inboxWsSrc = readEts('models/InboxWorkspace.ets');
  assert.match(inboxWsSrc, /this\.foldersEnabled = false; this\.folderRules = ''; this\.folders = \[\]; this\.foldersSupported = false; this\.foldersBusy = false;/);

  // B5: SessionTools splits status/symbols seq, calls requestDirect(35000) with selectedFileRevision, resets on file change
  const toolsSrc = readEts('components/SessionTools.ets');
  assert.match(toolsSrc, /private codeIntelStatusSeq: number = 0;/);
  assert.match(toolsSrc, /private codeIntelSymbolsSeq: number = 0;/);
  assert.match(toolsSrc, /requestDirect\(codeIntelQueryPath\(machineId,\s*'symbols'\),\s*'POST',\s*body,\s*35000\)/);
  assert.match(toolsSrc, /this\.workspace\.selectedFileRevision/);
  assert.match(toolsSrc, /@Monitor\('workspace\.selectedFile'\)\s*selectedFileChanged/);

  // B6: HubRepository fork timeout >= 100000 and ClientModel passes op UUID + checks operationBlocked
  const hubRepoSrc = readEts('models/HubRepository.ets');
  assert.match(hubRepoSrc, /path\.endsWith\('\/fork'\)\s*\?\s*100000/);
  const clientSrc = readEts('models/ClientModel.ets');
  assert.match(clientSrc, /if \(this\.operationBlocked\(path\)\) throw new Error\('pending_action'\);/);
  assert.match(clientSrc, /repo\.forkSession\(row\.machine,\s*row\.session \|\| row\.id,\s*at,\s*side,\s*owner,\s*util\.generateRandomUUID\(\)\)/);

  // Polish #1-#6 spot checks
  const mgmtSrc = readEts('models/ManagementModel.ets');
  assert.match(mgmtSrc, /this\.extensionRevision = ''; this\.extensionConfigConflict = undefined;/);
  assert.match(mgmtSrc, /this\.channelRevision = ''; this\.channelConflict = undefined; this\.pendingChannelPatch = undefined;/);
  const swSrc = readEts('models/AssistantModelSwitch.ets');
  assert.match(swSrc, /setTargetMachine\(machineId: string, client\?: ClientModel, row\?: ResourceRow\)/);
  const dirSrc = readEts('components/DirectionsSheet.ets');
  assert.match(dirSrc, /onModelChanged\(\): void \{\s*this\.leaderMachines = \{\};/);
  const inboxPageSrc = readEts('components/InboxWorkspacePage.ets');
  assert.match(inboxPageSrc, /folderSettingsDirty/);
});
