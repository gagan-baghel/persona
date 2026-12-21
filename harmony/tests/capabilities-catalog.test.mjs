import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

import {
  assistantModulesPath,
  buildModuleSwitchPutBody,
  builtinModuleDescKey,
  builtinModuleIdForItem,
  builtinModuleTitleKey,
  CAPABILITY_CATALOG_V1,
  capabilitiesCatalogPath,
  capabilitiesDetailPath,
  capabilityContributionLabelKey,
  capabilityLegacyTargetForRef,
  capabilitySectionLabelKey,
  capabilityStateLabelKey,
  countHarmonyCapabilitySources,
  deriveModuleToggleOutcome,
  extractHarmonyManagerCapabilitiesEntry,
  filterHarmonyCapabilityItems,
  formatCapabilitySlugLabel,
  HARMONY_BUILTIN_MODULE_IDS,
  isCapabilityContributionInactive,
  isHarmonyAttentionCapability,
  isHarmonyBuiltinCapability,
  isHarmonyInstalledCapability,
  managerCapabilitiesFlag,
  managerRestartErrorKey,
  managerRestartPath,
  parseHarmonyAssistantModulesView,
  parseHarmonyCapabilityCatalog,
  parseHarmonyCapabilityDetail,
  parseHarmonyIntegrationCatalog,
  partitionHarmonyCapabilityItems,
  resolveHarmonyCategoryIconToken,
  shouldCollapseAdvancedBuiltins,
  supportsHarmonyCapabilitiesCatalog,
  visibleCapabilityCategories
} from '../entry/src/main/ets/core/IntegrationsV2.ts';

const stubs = new Map([
  ['cap-stub:transport', `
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
  ['cap-stub:local-store', 'export class LocalStore {}'],
  ['cap-stub:mutation-store', 'export class MutationRecord {} export class MutationStore { static shared() { return undefined; } }'],
  ['cap-stub:arkts', 'export const util = { TextDecoder: { create: () => ({ decodeToString: () => "" }) } };']
]);

registerHooks({
  resolve(specifier, context, next) {
    if (stubs.has(specifier)) return { url: specifier, shortCircuit: true };
    if (specifier === '../platform/HubTransport') return { url: 'cap-stub:transport', shortCircuit: true };
    if (specifier === '../platform/LocalStore') return { url: 'cap-stub:local-store', shortCircuit: true };
    if (specifier === './MutationStore') return { url: 'cap-stub:mutation-store', shortCircuit: true };
    if (specifier === '@kit.ArkTS') return { url: 'cap-stub:arkts', shortCircuit: true };
    if (['../core/DemoRichMediaFixtures', '../core/BotmuxPresentation', '../core/OutboundSenders', '../core/RequestSource', '../core/ClientLocale', '../core/SupervisionFleet', '../core/DriverDescriptor'].includes(specifier)) {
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

function readJson(relFromHarmonyTests) {
  return JSON.parse(readFileSync(new URL(relFromHarmonyTests, import.meta.url), 'utf8'));
}

function readEts(rel) {
  return readFileSync(new URL('../entry/src/main/ets/' + rel, import.meta.url), 'utf8');
}

// ============================================================================
// 1. Shared Fixtures (`spec/fixtures/capabilities-catalog/views.json`)
// ============================================================================
test('capabilities-catalog: decodes all shared spec/fixtures/capabilities-catalog/views.json cases', () => {
  const fixture = readJson('../../spec/fixtures/capabilities-catalog/views.json');
  assert.ok(Array.isArray(fixture.cases) && fixture.cases.length >= 4);

  let catalogCases = 0;
  let detailCases = 0;
  for (const tc of fixture.cases) {
    const exp = tc.expected;
    if (exp.catalog) {
      catalogCases++;
      const decoded = parseHarmonyCapabilityCatalog(exp.catalog, 'm-example');
      assert.ok(decoded, `Failed to decode catalog fixture: ${tc.name}`);
      assert.equal(decoded.total, exp.catalog.total);
      assert.equal(decoded.items.length, exp.catalog.items.length);
      assert.equal(decoded.categories.length, exp.catalog.categories.length);

      // Zero-count categories are hidden in visible chips while preserving server order.
      const visibleCats = visibleCapabilityCategories(decoded.categories);
      assert.deepEqual(
        visibleCats.map((c) => c.id),
        ['data', 'models_engines', 'study-notes']
      );
      assert.equal(resolveHarmonyCategoryIconToken(visibleCats[2].icon), 'generic');

      // Foreign manager strictly rejected.
      assert.equal(parseHarmonyCapabilityCatalog(exp.catalog, 'm-other'), null);

      // Switched-off built-in module remains visible and folds into advanced built-ins in default All view.
      const offBuiltin = decoded.items.find((it) => it.ref.id === 'execution-pools');
      assert.ok(offBuiltin);
      assert.equal(offBuiltin.availability.state, 'module_off');
      assert.equal(offBuiltin.tier, 'advanced');
      assert.equal(offBuiltin.module_lifecycle?.enabled, false);
      assert.equal(offBuiltin.module_lifecycle?.compiled, true);

      const defaultPart = partitionHarmonyCapabilityItems(
        decoded.items,
        shouldCollapseAdvancedBuiltins('all', '', '')
      );
      assert.equal(defaultPart.primary.length, 1);
      assert.equal(defaultPart.advanced.length, 1);
      assert.equal(defaultPart.advanced[0].ref.id, 'execution-pools');
    }

    if (exp.detail) {
      detailCases++;
      const ref = exp.detail.item.ref;
      const decoded = parseHarmonyCapabilityDetail(exp.detail, ref.manager, ref.kind, ref.id);
      assert.ok(decoded, `Failed to decode detail fixture: ${tc.name}`);
      assert.equal(decoded.item.ref.kind, ref.kind);
      assert.equal(decoded.item.ref.id, ref.id);
      assert.equal(decoded.sections.length, exp.detail.sections.length);
      assert.equal(parseHarmonyCapabilityDetail(exp.detail, 'm-other', ref.kind, ref.id), null);

      if (exp.detail.item.ref.id === 'example-notes') {
        assert.equal(decoded.item.contributions.length, 1);
        assert.deepEqual(decoded.item.contributions[0].names, ['Notes library']);
        assert.equal(decoded.sections[0].credentials_edit, 'read_only');
        // Alias section ref also matches detail identity.
        const bySection = parseHarmonyCapabilityDetail(exp.detail, ref.manager, 'connector', 'notes-library');
        assert.ok(bySection);
      }
      if (exp.detail.item.relationship_issue === 'owner_unavailable') {
        assert.equal(decoded.item.relationship_issue, 'owner_unavailable');
        assert.equal(isHarmonyAttentionCapability(decoded.item), true);
      }
    }
  }
  assert.ok(catalogCases >= 1);
  assert.ok(detailCases >= 3);
});

// ============================================================================
// 2. Forward-Compatible Tolerant Decoding (Unknown kind/origin/tier/category/icon/source ref)
// ============================================================================
test('capabilities-catalog: tolerates unknown kind, origin, tier, custom category/icon, and unknown source refs without dropping items', () => {
  const futurePayload = {
    categories: [
      { id: 'robotics', label: 'Robotics Lab', order: 0, count: 2, icon: 'rocket_future_icon' },
      { id: 'empty_future', label: 'Empty Future', order: 1, count: 0, icon: 'nonexistent' }
    ],
    items: [
      {
        ref: { manager: 'mgr-a', kind: 'future_widget', id: 'arm-ctl' },
        name: 'Arm Controller',
        description: 'Controls lab actuators.',
        origin: 'partner_marketplace',
        categories: ['robotics', 'unlisted-custom'],
        tier: 'experimental',
        availability: { state: 'warming_up', reason: 'calibrating' },
        relationship_issue: 'future_conflict',
        contributions: [{ point: 'robot_actuators', count: 3, names: ['grip', 'lift', 'pan'] }]
      },
      {
        ref: { manager: 'mgr-a', kind: 'builtin_module', id: 'briefing' },
        name: 'Daily Briefing',
        origin: 'builtin_module',
        categories: ['robotics'],
        tier: 'featured',
        availability: { state: 'available' },
        module_lifecycle: {
          module_id: 'briefing',
          enabled: true,
          loaded: true,
          compiled: true,
          restart_required: false,
          hot_reload: true
        }
      }
    ],
    // Even if an optional legacy-style availability entry has an unknown ref.kind, the catalog does not fail.
    availability: [
      { source: 'future_source', ref: { manager: 'mgr-a', kind: 'future_widget', id: 'arm-ctl' }, availability: { state: 'available' } }
    ],
    total: 2
  };

  const catalog = parseHarmonyCapabilityCatalog(futurePayload, 'mgr-a');
  assert.ok(catalog);
  assert.equal(catalog.items.length, 2);
  assert.equal(catalog.items[0].ref.kind, 'future_widget');
  assert.equal(catalog.items[0].origin, 'partner_marketplace');
  assert.equal(catalog.items[0].tier, 'experimental');
  assert.deepEqual(catalog.items[0].categories, ['robotics', 'unlisted-custom']);
  assert.equal(catalog.items[0].availability.state, 'warming_up');
  assert.equal(catalog.items[0].availability.reason, 'calibrating');
  assert.equal(resolveHarmonyCategoryIconToken(catalog.categories[0].icon), 'generic');
  assert.deepEqual(visibleCapabilityCategories(catalog.categories).map((c) => c.id), ['robotics']);
  assert.equal(formatCapabilitySlugLabel('robot_actuators'), 'Robot actuators');
  assert.equal(capabilityContributionLabelKey('robot_actuators'), '');
  assert.equal(capabilitySectionLabelKey('future_section'), '');
  assert.equal(capabilityStateLabelKey('warming_up'), 'integrations_v2_state_available');

  // Detail with unknown item kind, unknown section kind, and unknown section ref kind succeeds.
  const futureDetail = {
    item: futurePayload.items[0],
    sections: [
      {
        kind: 'future_section',
        ref: { manager: 'mgr-a', kind: 'future_sub_resource', id: 'arm-sub' },
        availability: { state: 'available' },
        edit: 'read_only'
      }
    ]
  };
  const decodedDetail = parseHarmonyCapabilityDetail(futureDetail, 'mgr-a', 'future_widget', 'arm-ctl');
  assert.ok(decodedDetail);
  assert.equal(decodedDetail.sections.length, 1);
  assert.equal(decodedDetail.sections[0].kind, 'future_section');
  assert.equal(decodedDetail.sections[0].ref.kind, 'future_sub_resource');

  // Foreign manager in optional availability or detail section is still strictly rejected.
  const foreignAvail = {
    ...futurePayload,
    availability: [{ source: 'extensions', ref: { manager: 'mgr-b', kind: 'extension', id: 'x' }, availability: { state: 'available' } }]
  };
  assert.equal(parseHarmonyCapabilityCatalog(foreignAvail, 'mgr-a'), null);

  const foreignSectionDetail = {
    item: futurePayload.items[0],
    sections: [
      {
        kind: 'connection',
        ref: { manager: 'mgr-b', kind: 'connector', id: 'evil' },
        availability: { state: 'available' },
        edit: 'settings'
      }
    ]
  };
  assert.equal(parseHarmonyCapabilityDetail(foreignSectionDetail, 'mgr-a', 'future_widget', 'arm-ctl'), null);
});

// ============================================================================
// 3. All-Modules-Off Resilience & Legacy Fallback Compatibility
// ============================================================================
test('capabilities-catalog: all-modules-off catalog stays valid and visible, and legacy parser stays intact', () => {
  const allOff = {
    categories: [
      { id: 'apps', label: 'Apps & Workspaces', order: 2, count: 2, icon: 'byApp' },
      { id: 'models_engines', label: 'Models & Engines', order: 5, count: 1, icon: 'model' }
    ],
    items: [
      {
        ref: { manager: 'mgr-1', kind: 'builtin_module', id: 'briefing' },
        name: 'Daily Briefing',
        origin: 'builtin_module',
        categories: ['apps'],
        tier: 'featured',
        availability: { state: 'module_off' },
        module_lifecycle: { module_id: 'briefing', enabled: false, loaded: false, compiled: true, restart_required: false, hot_reload: true }
      },
      {
        ref: { manager: 'mgr-1', kind: 'builtin_module', id: 'personal-todos' },
        name: 'Personal To-dos',
        origin: 'builtin_module',
        categories: ['apps'],
        tier: 'featured',
        availability: { state: 'module_off' },
        module_lifecycle: { module_id: 'personal-todos', enabled: false, loaded: false, compiled: true, restart_required: false, hot_reload: true }
      },
      {
        ref: { manager: 'mgr-1', kind: 'builtin_module', id: 'execution-pools' },
        name: 'Execution Pools',
        origin: 'builtin_module',
        categories: ['models_engines'],
        tier: 'advanced',
        availability: { state: 'module_off' },
        module_lifecycle: { module_id: 'execution-pools', enabled: false, loaded: false, compiled: true, restart_required: false, hot_reload: false }
      }
    ],
    total: 3
  };

  const parsed = parseHarmonyCapabilityCatalog(allOff, 'mgr-1');
  assert.ok(parsed);
  assert.equal(parsed.items.length, 3);
  assert.equal(isCapabilityContributionInactive(parsed.items[0]), true);

  // All 3 switched-off modules remain visible and discoverable.
  const allVisible = filterHarmonyCapabilityItems(parsed.items, 'all', '', '');
  assert.equal(allVisible.length, 3);
  const partition = partitionHarmonyCapabilityItems(allVisible, shouldCollapseAdvancedBuiltins('all', '', ''));
  assert.equal(partition.primary.length, 2);
  assert.equal(partition.advanced.length, 1);

  // Switching to Built-in, selecting category, or searching expands advanced items inline.
  assert.equal(shouldCollapseAdvancedBuiltins('builtin', '', ''), false);
  assert.equal(shouldCollapseAdvancedBuiltins('all', 'models_engines', ''), false);
  assert.equal(shouldCollapseAdvancedBuiltins('all', '', 'pool'), false);
  assert.equal(partitionHarmonyCapabilityItems(allVisible, false).advanced.length, 0);

  // Empty catalog is also valid (not null/error).
  const emptyCat = parseHarmonyCapabilityCatalog({ categories: [], items: [], total: 0 }, 'mgr-1');
  assert.ok(emptyCat);
  assert.equal(emptyCat.items.length, 0);
  assert.equal(emptyCat.total, 0);

  // Legacy parser still works for older Managers without capabilities_catalog_v1.
  const legacyRaw = {
    items: [
      {
        ref: { manager: 'mgr-old', kind: 'channel', id: 'feishu' },
        name: 'Feishu',
        origin: 'standalone_channel',
        capabilities: ['channels'],
        availability: { state: 'available' }
      }
    ],
    counts: { all: 1, channels: 1, data: 0, tools: 0 },
    availability: [{ source: 'channels', availability: { state: 'available' } }]
  };
  const legacyParsed = parseHarmonyIntegrationCatalog(legacyRaw, 'mgr-old');
  assert.ok(legacyParsed);
  assert.equal(legacyParsed.items.length, 1);
});

// ============================================================================
// 4. Dual-Manager Roster Negotiation, Paths & Official Extension Preservation
// ============================================================================
test('capabilities-catalog: negotiates capabilities_catalog_v1 strictly per target Manager and preserves official extension origin', () => {
  const roster = [
    extractHarmonyManagerCapabilitiesEntry('mgr-new', { name: 'Home', online: true, capabilities_catalog_v1: true }),
    extractHarmonyManagerCapabilitiesEntry('mgr-old', { name: 'Legacy', online: true }),
    extractHarmonyManagerCapabilitiesEntry('mgr-off', { name: 'Offline', online: false, capabilities_catalog_v1: true }),
    extractHarmonyManagerCapabilitiesEntry('mgr-arr', { name: 'ArrayCap', online: true, capabilities: [CAPABILITY_CATALOG_V1] })
  ];

  assert.equal(supportsHarmonyCapabilitiesCatalog(roster, 'mgr-new'), true);
  assert.equal(supportsHarmonyCapabilitiesCatalog(roster, 'mgr-old'), false);
  assert.equal(supportsHarmonyCapabilitiesCatalog(roster, 'mgr-off'), false);
  assert.equal(supportsHarmonyCapabilitiesCatalog(roster, 'mgr-arr'), true);
  assert.equal(supportsHarmonyCapabilitiesCatalog(roster, 'mgr-missing'), false);
  assert.equal(supportsHarmonyCapabilitiesCatalog(roster, ''), false);
  assert.equal(managerCapabilitiesFlag({ capabilities_catalog_v1: true }), true);
  assert.equal(managerCapabilitiesFlag({ capabilities: ['capabilities_catalog_v1'] }), true);
  assert.equal(managerCapabilitiesFlag({}), false);

  assert.equal(capabilitiesCatalogPath('zh-Hans'), '/api/v1/assistant/capabilities?lang=zh-Hans');
  assert.equal(capabilitiesCatalogPath(''), '/api/v1/assistant/capabilities');
  assert.equal(
    capabilitiesDetailPath('builtin_module', 'execution-pools', 'ja'),
    '/api/v1/assistant/capabilities/builtin_module/execution-pools?lang=ja'
  );
  assert.equal(assistantModulesPath(), '/api/v1/assistant/modules');
  assert.equal(managerRestartPath('mgr/1'), '/api/v1/managers/mgr%2F1/restart');

  // Official extension taking over a built-in module keeps installed_extension origin & extension_detail route (uninstall right).
  const officialTakeover = {
    ref: { manager: 'mgr-new', kind: 'extension', id: 'official-voice' },
    name: 'Official Voice Pack',
    description: 'Managed extension',
    origin: 'installed_extension',
    categories: ['voice_media'],
    tier: 'featured',
    availability: { state: 'available' },
    relationship_issue: '',
    module_lifecycle: {
      module_id: 'voice',
      enabled: true,
      loaded: true,
      compiled: true,
      restart_required: false,
      hot_reload: false,
      reason: ''
    },
    contributions: []
  };
  assert.equal(isHarmonyInstalledCapability(officialTakeover), true);
  assert.equal(isHarmonyBuiltinCapability(officialTakeover), false);
  assert.equal(builtinModuleIdForItem(officialTakeover), '');
  assert.deepEqual(capabilityLegacyTargetForRef(officialTakeover.ref), { page: 'extension_detail', id: 'official-voice' });

  const counts = countHarmonyCapabilitySources([officialTakeover]);
  assert.deepEqual(counts, { all: 1, installed: 1, builtin: 0, attention: 0 });
});

// ============================================================================
// 5. Hot/Cold/Uncompiled Lifecycle Receipts & Manager Restart Error Mapping
// ============================================================================
test('capabilities-catalog: hot, cold, and uncompiled module lifecycle outcomes and restart error keys', () => {
  assert.deepEqual(buildModuleSwitchPutBody('briefing', true), { module: 'briefing', state: 'enabled' });
  assert.deepEqual(buildModuleSwitchPutBody('briefing', false), { module: 'briefing', state: 'disabled' });

  // Hot-reload module: immediate live apply, zero restart prompt.
  const hotBase = {
    module_id: 'briefing',
    enabled: false,
    loaded: false,
    compiled: true,
    restart_required: false,
    hot_reload: true,
    reason: ''
  };
  const hotReceipt = parseHarmonyAssistantModulesView({
    enabled: ['briefing'],
    disabled: [],
    opt_in: [],
    loaded: ['briefing'],
    restart_required: false
  });
  assert.ok(hotReceipt);
  const hotOutcome = deriveModuleToggleOutcome(hotBase, true, hotReceipt);
  assert.deepEqual(hotOutcome, { enabled: true, loaded: true, restartRequired: false, appliedLive: true });

  // Cold-reload module: saved on, not yet loaded -> pending restart prompt.
  const coldBase = {
    module_id: 'execution-pools',
    enabled: false,
    loaded: false,
    compiled: true,
    restart_required: false,
    hot_reload: false,
    reason: ''
  };
  const coldReceipt = parseHarmonyAssistantModulesView({
    enabled: ['execution-pools'],
    disabled: [],
    opt_in: ['execution-pools'],
    loaded: [],
    restart_required: true
  });
  assert.ok(coldReceipt);
  const coldOutcome = deriveModuleToggleOutcome(coldBase, true, coldReceipt);
  assert.deepEqual(coldOutcome, { enabled: true, loaded: false, restartRequired: true, appliedLive: false });

  // Uncompiled module (`compiled: false`): never suggests restarting.
  const uncompiledBase = {
    module_id: 'volc',
    enabled: false,
    loaded: false,
    compiled: false,
    restart_required: true,
    hot_reload: false,
    reason: 'Not included in build'
  };
  const uncompiledOutcome = deriveModuleToggleOutcome(uncompiledBase, true, coldReceipt);
  assert.equal(uncompiledOutcome.restartRequired, false);
  assert.equal(uncompiledOutcome.appliedLive, false);

  assert.equal(managerRestartErrorKey(409, 'not_supervised'), 'capabilities_restart_err_not_supervised');
  assert.equal(managerRestartErrorKey(409, 'restart_unsupported'), 'capabilities_restart_err_restart_unsupported');
  assert.equal(managerRestartErrorKey(404, ''), 'capabilities_restart_err_restart_unsupported');
  assert.equal(managerRestartErrorKey(503, 'manager_quiesced'), 'capabilities_restart_err_quiesced');
  assert.equal(managerRestartErrorKey(503, 'assistant_offline'), 'capabilities_restart_err_offline');
  assert.equal(managerRestartErrorKey(500, 'internal_error'), '');
});

// ============================================================================
// 6. DemoRepository End-to-End Capabilities Catalog, Module Toggle & Restart
// ============================================================================
test('capabilities-catalog: DemoRepository exercises capabilities catalog, hot/cold toggles, and manager restart', async () => {
  const repo = new DemoRepository();

  const rosterRaw = await repo.call('/api/v1/managers');
  const roster = rosterRaw.managers.map((m) => extractHarmonyManagerCapabilitiesEntry(m.id, m));
  assert.equal(supportsHarmonyCapabilitiesCatalog(roster, 'demo'), true);

  const catRaw = await repo.call(capabilitiesCatalogPath('en'));
  const cat = parseHarmonyCapabilityCatalog(catRaw, 'demo');
  assert.ok(cat);
  assert.ok(cat.items.some((i) => i.ref.kind === 'builtin_module' && i.ref.id === 'briefing'));
  assert.ok(cat.items.some((i) => i.ref.kind === 'builtin_module' && i.ref.id === 'execution-pools' && i.availability.state === 'module_off'));

  // Hot-reload toggle (`briefing`): takes effect immediately without restart_required.
  const hotOff = parseHarmonyAssistantModulesView(
    await repo.call(assistantModulesPath(), 'PUT', buildModuleSwitchPutBody('briefing', false))
  );
  assert.ok(hotOff);
  assert.equal(hotOff.loaded.includes('briefing'), false);
  assert.equal(hotOff.restart_required, false);

  // Cold-reload toggle (`execution-pools`): marks restart_required until restart runs.
  const coldOn = parseHarmonyAssistantModulesView(
    await repo.call(assistantModulesPath(), 'PUT', buildModuleSwitchPutBody('execution-pools', true))
  );
  assert.ok(coldOn);
  assert.equal(coldOn.enabled.includes('execution-pools'), true);
  assert.equal(coldOn.loaded.includes('execution-pools'), false);
  assert.equal(coldOn.restart_required, true);

  const detBefore = parseHarmonyCapabilityDetail(
    await repo.call(capabilitiesDetailPath('builtin_module', 'execution-pools', 'en')),
    'demo',
    'builtin_module',
    'execution-pools'
  );
  assert.ok(detBefore && detBefore.item.module_lifecycle?.restart_required === true);

  // Restart applies pending cold module switch.
  const restartResp = await repo.call(managerRestartPath('demo'), 'POST', {}, '', undefined, false, undefined, true);
  assert.equal(restartResp.ok, true);

  const detAfter = parseHarmonyCapabilityDetail(
    await repo.call(capabilitiesDetailPath('builtin_module', 'execution-pools', 'en')),
    'demo',
    'builtin_module',
    'execution-pools'
  );
  assert.ok(detAfter);
  assert.equal(detAfter.item.module_lifecycle?.loaded, true);
  assert.equal(detAfter.item.module_lifecycle?.restart_required, false);
  assert.equal(detAfter.item.availability.state, 'available');
});

// ============================================================================
// 7. 4-Locale i18n Parity (All 22 Modules + Controls), Zero Collisions & Wire Guards
// ============================================================================
test('capabilities-catalog: 4-locale i18n parity, all 22 built-in modules, zero collisions, and zero wire-schema collisions', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const resRoot = new URL('../entry/src/main/resources/', import.meta.url);
  const maps = new Map();

  for (const loc of locales) {
    const dir = new URL(`${loc}/element/`, resRoot);
    const otherKeys = new Set();
    for (const file of readdirSync(dir)) {
      if (!file.endsWith('.json') || file === 'capabilities_catalog.json') continue;
      const parsed = JSON.parse(readFileSync(new URL(file, dir), 'utf8'));
      for (const entry of (parsed.string || [])) otherKeys.add(entry.name);
    }
    const entries = JSON.parse(readFileSync(new URL('capabilities_catalog.json', dir), 'utf8')).string;
    const map = new Map();
    for (const e of entries) {
      assert.equal(otherKeys.has(e.name), false, `Key collision in ${loc}: ${e.name}`);
      assert.equal(map.has(e.name), false, `Duplicate key in ${loc}: ${e.name}`);
      assert.ok(e.value.trim().length > 0, `Empty value in ${loc}: ${e.name}`);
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

  // Verify all 22 built-in modules have both title and desc keys in all 4 locales.
  assert.equal(HARMONY_BUILTIN_MODULE_IDS.length, 22);
  for (const modId of HARMONY_BUILTIN_MODULE_IDS) {
    const tKey = builtinModuleTitleKey(modId);
    const dKey = builtinModuleDescKey(modId);
    assert.ok(tKey, `Missing title key mapping for ${modId}`);
    assert.ok(dKey, `Missing desc key mapping for ${modId}`);
    for (const loc of locales) {
      assert.ok(maps.get(loc).has(tKey), `Locale ${loc} missing ${tKey}`);
      assert.ok(maps.get(loc).has(dKey), `Locale ${loc} missing ${dKey}`);
    }
  }

  // Verify zero declarations of any type owned by capabilities-catalog.schema.json or integrations-projection.schema.json.
  const schemas = [
    readJson('../../schema/wire/capabilities-catalog.schema.json'),
    readJson('../../schema/wire/integrations-projection.schema.json')
  ];
  const guardedNames = [...new Set(schemas.flatMap((s) => Object.keys(s.$defs || {})))];
  const declRe = new RegExp(`(?:class|interface|enum|struct|type)\\s+(${guardedNames.join('|')})\\b`);
  for (const rel of [
    'core/IntegrationsV2.ts',
    'components/IntegrationsV2Page.ets',
    'models/ClientModel.ets',
    'models/DemoRepository.ets'
  ]) {
    const src = readEts(rel);
    const match = declRe.exec(src);
    assert.equal(match, null, `${rel} must not redeclare wire-schema name ${match?.[1]}`);
  }
});
