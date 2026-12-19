import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import {
  MAX_PROFILES,
  MAX_TIERS,
  FORBIDDEN_CREDENTIAL_KEYS,
  isValidProfileId,
  isValidTierName,
  isValidProfileValue,
  suggestProfileId,
  validateNewProfile,
  validateProfileDraft,
  parseModelProfilesCatalog,
  parseTier,
  tierPolicyTags,
  computeApplyDrift,
  shouldConfirmApply,
  profileToDraft,
  profileEffortOptions,
  profilePurposeEffortOptions,
  draftToSaveInput,
  isDraftDirty,
  buildCaptureInput,
  parseProfileChange,
  describeProfileChange,
  hubSupportsPermissionMode,
  showsPurposePermissionMode,
  showsTierPermissionMode,
  cloneProfileDraft
} from '../entry/src/main/ets/core/ModelProfiles.ts';

const stubs = new Map([
  ['mp-stub:transport', `
    export class EndpointConfig {
      constructor(baseUrl, hubId, token, pin, managerId = '') {
        Object.assign(this, { baseUrl, hubId, token, pin, managerId });
      }
    }
    export class HttpFailure extends Error {
      constructor(status, code, resultUnknown = false, resultPending = false) {
        super(code || 'request_failed'); this.status = status; this.code = code;
        this.resultUnknown = resultUnknown; this.resultPending = resultPending;
      }
    }
    export class HubTransport {
      constructor(config) { this.config = config; }
      async request() { throw new Error('transport_must_not_be_used'); }
      async requestBytes() { throw new Error('transport_must_not_be_used'); }
      send() { throw new Error('transport_must_not_be_used'); }
      close() {}
    }
  `],
  ['mp-stub:local-store', 'export class LocalStore {}'],
  ['mp-stub:mutation-store', 'export class MutationRecord {} export class MutationStore { static shared() { throw new Error("demo_mutation_store_must_not_be_used"); } }'],
  ['mp-stub:arkts', 'export const util = { TextDecoder: { create: () => ({ decodeToString: () => "" }) } };']
]);

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.endsWith('/Compatibility.ets') && specifier === '../core/ChatForwardWire') {
      return { url: new URL('../core/ChatForwardWire.ts', context.parentURL).href, shortCircuit: true };
    }
    if (specifier === '../platform/HubTransport') return { url: 'mp-stub:transport', shortCircuit: true };
    if (specifier === '../platform/LocalStore') return { url: 'mp-stub:local-store', shortCircuit: true };
    if (specifier === './MutationStore') return { url: 'mp-stub:mutation-store', shortCircuit: true };
    if (specifier === '@kit.ArkTS') return { url: 'mp-stub:arkts', shortCircuit: true };
    if (context.parentURL?.endsWith('.ets') && specifier.startsWith('.')) {
      const etsUrl = new URL(specifier.endsWith('.ets') || specifier.endsWith('.ts') ? specifier : specifier + '.ets', context.parentURL);
      if (existsSync(etsUrl)) return { url: etsUrl.href, shortCircuit: true };
      const tsUrl = new URL(specifier + '.ts', context.parentURL);
      if (existsSync(tsUrl)) return { url: tsUrl.href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (stubs.has(url)) return { format: 'module', source: stubs.get(url), shortCircuit: true };
    if (url.endsWith('.ets')) {
      const source = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*/g, '').replace(/@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(source), shortCircuit: true };
    }
    return next(url, context);
  }
});

const { DemoRepository } = await import('../entry/src/main/ets/models/DemoRepository.ets');

function collectKeys(obj, out = new Set()) {
  if (!obj || typeof obj !== 'object') return out;
  if (Array.isArray(obj)) {
    for (const item of obj) collectKeys(item, out);
    return out;
  }
  for (const [k, v] of Object.entries(obj)) {
    out.add(k);
    collectKeys(v, out);
  }
  return out;
}

test('ModelProfiles.ts contains zero any/unknown type annotations', () => {
  const src = readFileSync(new URL('../entry/src/main/ets/core/ModelProfiles.ts', import.meta.url), 'utf8');
  assert.doesNotMatch(src, /:\s*(any|unknown)\b|<any>|<unknown>|\bas\s+(any|unknown)\b/);
  assert.equal(MAX_PROFILES, 20);
  assert.equal(MAX_TIERS, 12);
});

test('ID, tier name, and value limits match server and iOS rules', () => {
  assert.equal(isValidProfileId('performance'), true);
  assert.equal(isValidProfileId('0-fast_1'), true);
  assert.equal(isValidProfileId('rollback'), false);
  assert.equal(isValidProfileId('-leading-dash'), false);
  assert.equal(isValidProfileId('Upper'), false);
  assert.equal(isValidProfileId('a'.repeat(32)), true);
  assert.equal(isValidProfileId('a'.repeat(33)), false);

  assert.equal(isValidTierName('core'), true);
  assert.equal(isValidTierName('dev_2-fast'), true);
  assert.equal(isValidTierName('0core'), false);
  assert.equal(isValidTierName('Core'), false);
  assert.equal(isValidTierName('a'.repeat(24)), true);
  assert.equal(isValidTierName('a'.repeat(25)), false);

  assert.equal(isValidProfileValue('claude-sonnet-4'), true);
  assert.equal(isValidProfileValue(' leading'), false);
  assert.equal(isValidProfileValue('line1\nline2'), false);
  assert.equal(isValidProfileValue('a'.repeat(200)), true);
  assert.equal(isValidProfileValue('a'.repeat(201)), false);
  assert.equal(isValidProfileValue('中'.repeat(66)), true);
  assert.equal(isValidProfileValue('中'.repeat(67)), false);
});

test('suggestProfileId and validateNewProfile avoid reserved and duplicate IDs', () => {
  assert.equal(suggestProfileId('Fast Mode!', []), 'fast-mode');
  assert.equal(suggestProfileId('Performance', ['performance']), 'performance-2');
  assert.equal(suggestProfileId('Rollback', []), 'rollback-2');
  assert.equal(suggestProfileId('Deactivate', []), 'deactivate-2');
  assert.equal(suggestProfileId('中文方案', []), 'profile-1');
  assert.equal(suggestProfileId('中文方案', ['profile-1']), 'profile-2');

  const ok = validateNewProfile(' Economy ', ' economy ', ' Daily driver ', ['performance']);
  assert.equal(ok.ok, true);
  assert.equal(ok.id, 'economy');
  assert.equal(ok.name, 'Economy');
  assert.equal(ok.description, 'Daily driver');

  const dup = validateNewProfile('Performance', 'performance', '', ['performance']);
  assert.equal(dup.ok, false);
  assert.ok(dup.idError);

  const reserved = validateNewProfile('Rollback', 'rollback', '', []);
  assert.equal(reserved.ok, false);
  assert.ok(reserved.idError);

  const badName = validateNewProfile('   ', 'valid-id', '', []);
  assert.equal(badName.ok, false);
  assert.ok(badName.nameError);
});

test('parseModelProfilesCatalog decodes catalog, drift, rollback, and resolved bindings', () => {
  const catalog = parseModelProfilesCatalog({
    revision: 4,
    active: 'performance',
    rollback: { id: '1', to: 'economy', at: '2026-12-01T10:00:00Z', changes: ['assistant'] },
    profiles: [
      {
        id: 'performance',
        name: 'Performance',
        description: 'Fast models',
        active: true,
        changes: ['assistant', 'gw.small_model'],
        purposes: { assistant: { provider: 'launcher.gw', model: 'opus-4' } },
        launchers: { gw: { model: 'opus-4', small_model: 'haiku-4' } },
        tiers: { core: { launcher: 'gw', model: 'opus-4', description: 'Hard tasks' } }
      },
      {
        id: 'economy',
        name: 'Economy',
        active: false,
        changes: ['assistant', 'kb'],
        purposes: { assistant: { provider: 'launcher.gw', model: 'sonnet-4' }, kb: {} },
        tiers: { dev: { launcher: 'gw', model: 'sonnet-4', speed: 'standard' } }
      }
    ],
    events: [{ action: 'switch', from: 'economy', to: 'performance', by: { kind: 'device', name: 'Phone' } }]
  });
  assert.ok(catalog);
  assert.equal(catalog.revision, 4);
  assert.equal(catalog.active, 'performance');
  assert.equal(catalog.profiles.length, 2);
  assert.equal(catalog.rollback?.to, 'economy');
  assert.equal(catalog.events.length, 1);

  const [perf, econ] = catalog.profiles;
  const drift = computeApplyDrift(econ, perf);
  assert.deepEqual(drift.targetChanges, ['assistant', 'kb']);
  assert.deepEqual(drift.activeDrift, ['assistant', 'gw.small_model']);
  assert.equal(drift.hasDrift, true);
  assert.equal(drift.hasActiveDrift, true);
  assert.equal(drift.canCaptureActiveFirst, true);
  assert.equal(shouldConfirmApply(econ, perf), true);

  const cleanTarget = { ...econ, changes: [] };
  const cleanActive = { ...perf, changes: [] };
  assert.equal(shouldConfirmApply(cleanTarget, cleanActive), false);
});

test('draftToSaveInput omits standard speed, blank optionals, and forbidden credential keys', () => {
  const profile = {
    id: 'compat',
    name: ' Compat ',
    description: '  ',
    purposes: {
      assistant: { provider: 'launcher.claude', model: 'sonnet-4', effort: '', runtime: 'cli', permission_mode: '' },
      kb: {}
    },
    launchers: {
      gw: { model: 'sonnet-4', small_model: '' }
    },
    tiers: {
      standard: { launcher: 'claude', model: 'sonnet-4', speed: 'standard', permission_mode: '  ' },
      quick: { launcher: 'claude', speed: 'fast', permission_mode: 'plan' }
    },
    purposes_resolved: {},
    tiers_resolved: {},
    active: false,
    changes: []
  };

  const draft = profileToDraft(profile);
  assert.equal(isDraftDirty(draft, draft), false);
  const input = draftToSaveInput(draft, 9);
  assert.equal(input.revision, 9);
  assert.equal(input.name, 'Compat');
  assert.equal(Object.hasOwn(input, 'description'), false);
  assert.equal(Object.hasOwn(input, 'capture'), false);
  assert.deepEqual(input.purposes.assistant, { provider: 'launcher.claude', model: 'sonnet-4' });
  assert.deepEqual(input.purposes.kb, {});
  assert.deepEqual(input.launchers.gw, { model: 'sonnet-4', small_model: '' });
  assert.equal(Object.hasOwn(input.tiers.standard, 'speed'), false);
  assert.equal(Object.hasOwn(input.tiers.standard, 'permission_mode'), false);
  assert.equal(input.tiers.quick.speed, 'fast');
  assert.equal(input.tiers.quick.permission_mode, 'plan');

  const keys = collectKeys(input);
  for (const forbidden of FORBIDDEN_CREDENTIAL_KEYS) {
    assert.equal(keys.has(forbidden), false, `Must never emit forbidden credential key: ${forbidden}`);
  }

  const cap = buildCaptureInput(7, ' Performance ', '  Fast  ');
  assert.deepEqual(cap, {
    revision: 7,
    name: 'Performance',
    description: 'Fast',
    capture: true,
    pin_resolved: true
  });
  const capNoDesc = buildCaptureInput(2, 'Economy', '  ');
  assert.deepEqual(capNoDesc, {
    revision: 2,
    name: 'Economy',
    capture: true,
    pin_resolved: true
  });
});

test('tiers decode delegation mode, read-only and ordered policy without changing older records', () => {
  const modern = parseTier({
    launcher: 'claude', candidate_policy: 'ordered', delegation_mode: 'always', readonly: true,
    candidates: [{ launcher: 'claude' }, { launcher: 'codex' }]
  });
  assert.equal(modern.candidate_policy, 'ordered');
  assert.equal(modern.delegation_mode, 'always');
  assert.equal(modern.readonly, true);
  assert.deepEqual(tierPolicyTags(modern), ['readonly', 'always', 'ordered']);
  const legacy = parseTier({ launcher: 'claude' });
  assert.equal(legacy.delegation_mode, undefined);
  assert.equal(legacy.readonly, undefined);
  assert.deepEqual(tierPolicyTags(legacy), []);
  const orderedOnly = parseTier({ launcher: 'claude', candidate_policy: 'ordered' });
  assert.deepEqual(tierPolicyTags(orderedOnly), []);
  const oneCandidate = parseTier({ launcher: 'claude', candidate_policy: 'ordered', candidates: [{ launcher: 'claude' }] });
  assert.deepEqual(tierPolicyTags(oneCandidate), []);
});

test('validateProfileDraft checks limits, tier names, effort, speed, and legacy tier models', () => {
  const draft = {
    name: '  ',
    description: 'a'.repeat(301),
    purposeOrder: ['assistant'],
    purposes: {
      assistant: { included: true, provider: '', model: '', effort: 'bogus', permissionMode: 'invalid' }
    },
    launchers: {},
    tiers: [
      { id: '1', name: 'BadName', launcher: '', model: 'bad model!', effort: '', permissionMode: '', speed: 'warp', description: '' },
      { id: '2', name: 'fast', launcher: 'claude', model: 'sonnet-4', effort: '', permissionMode: '', speed: '', description: '' },
      { id: '3', name: 'fast', launcher: 'claude', model: '', effort: '', permissionMode: '', speed: '', description: '' }
    ]
  };
  const problems = validateProfileDraft(draft);
  assert.ok(problems.some((p) => p.includes('Profile name is required')));
  assert.ok(problems.some((p) => p.includes('Description must be at most')));
  assert.ok(problems.some((p) => p.includes('thinking effort')));
  assert.ok(problems.some((p) => p.includes('permission mode is invalid')));
  assert.ok(problems.some((p) => p.includes('Preset name')));
  assert.ok(problems.some((p) => p.includes('Duplicate preset name')));
  assert.ok(problems.some((p) => p.includes('needs a launcher')));
  assert.ok(problems.some((p) => p.includes('invalid model ID')));
  assert.ok(problems.some((p) => p.includes('unsupported speed')));

  const legacyProfile = {
    id: 'legacy',
    name: 'Legacy',
    purposes: {},
    launchers: {},
    tiers: { core: { launcher: 'claude', model: 'legacy$model' } },
    purposes_resolved: {},
    tiers_resolved: {},
    active: false,
    changes: []
  };
  const legacyDraft = profileToDraft(legacyProfile);
  assert.deepEqual(validateProfileDraft(legacyDraft), []);
});

test('profile drafts preserve supported Codex efforts and reject wrong launcher or arbitrary levels', () => {
  const providers = [
    { id: 'launcher.custom', name: 'Custom', kind: 'launcher', agent: 'codex' },
    { id: 'launcher.codex', name: 'Custom Claude', kind: 'launcher', agent: 'claude' }
  ];
  const draft = profileToDraft({
    id: 'work', name: 'Work',
    purposes: { assistant: { provider: 'launcher.custom', effort: 'minimal' }, kb: { provider: 'api.test', effort: 'off' } },
    launchers: { custom: { effort: 'ultra' } },
    tiers: { dev: { launcher: 'custom', effort: 'ultra' } }
  });
  assert.deepEqual(validateProfileDraft(draft, providers), []);
  assert.deepEqual(validateProfileDraft(draft), []);
  const input = draftToSaveInput(draft, 2);
  assert.equal(input.purposes.assistant.effort, 'minimal');
  assert.equal(input.purposes.kb.effort, 'off');
  assert.equal(input.launchers.custom.effort, 'ultra');
  assert.equal(input.tiers.dev.effort, 'ultra');

  draft.purposes.assistant.provider = 'launcher.codex';
  draft.tiers[0].launcher = 'claude';
  assert.equal(validateProfileDraft(draft, providers).length, 2);
  draft.purposes.assistant.provider = 'launcher.custom';
  draft.tiers[0].launcher = 'custom';
  draft.tiers[0].effort = 'bogus';
  assert.equal(validateProfileDraft(draft, providers).length, 1);
});

test('profile effort choices follow the selected or inherited launcher', () => {
  const base = ['low', 'medium', 'high', 'xhigh', 'max'];
  const codex = ['minimal', ...base, 'ultra'];
  const providers = [{ id: 'launcher.custom', name: 'Custom', kind: 'launcher', agent: 'codex' }];
  assert.deepEqual(profileEffortOptions('launcher.custom', providers, ''), codex);
  assert.deepEqual(profileEffortOptions('launcher.unknown', [], 'ultra'), [...base, 'ultra']);
  assert.deepEqual(profileEffortOptions('launcher.unknown', [], 'bogus'), base);
  assert.deepEqual(profileEffortOptions('launcher.claude', [], 'ultra'), base);
  assert.deepEqual(profilePurposeEffortOptions('assistant', { provider: '', effort: '' }, {
    id: 'assistant', name: 'Main chat', kind: 'launcher', effective: { provider: 'launcher.custom' }
  }, providers), codex);
});

test('parseProfileChange and describeProfileChange handle dotted launcher names and permission visibility', () => {
  assert.deepEqual(parseProfileChange('assistant'), { kind: 'purpose', id: 'assistant', raw: 'assistant' });
  assert.deepEqual(parseProfileChange('relay.example.com.effort'), {
    kind: 'launcher',
    launcher: 'relay.example.com',
    field: 'effort',
    raw: 'relay.example.com.effort'
  });
  assert.deepEqual(parseProfileChange('custom.unknown_field'), { kind: 'other', raw: 'custom.unknown_field' });

  const profile = {
    id: 'econ',
    name: 'Economy',
    purposes: {
      assistant: { provider: 'launcher.gw', model: 'sonnet-4', effort: 'high' },
      kb: {}
    },
    launchers: { gw: { small_model: '' } },
    tiers: {},
    purposes_resolved: {},
    tiers_resolved: {},
    active: false,
    changes: []
  };
  const purposes = [{ id: 'assistant', name: 'Main Chat', kind: 'launcher', fields: ['provider', 'model'] }];
  const providers = [{ id: 'launcher.gw', name: 'Team gateway', kind: 'launcher' }];

  const d1 = describeProfileChange('assistant', profile, purposes, providers);
  assert.equal(d1.label, 'Main Chat');
  assert.ok(d1.target?.includes('Team gateway'));

  const d2 = describeProfileChange('gw.small_model', profile, purposes, providers);
  assert.ok(d2.label.includes('Team gateway'));
  assert.equal(d2.target, 'Clear (use default)');

  assert.equal(hubSupportsPermissionMode(purposes), false);
  assert.equal(showsPurposePermissionMode('assistant', '', purposes[0], false), false);
  assert.equal(showsPurposePermissionMode('assistant', 'plan', purposes[0], false), true);
  assert.equal(showsTierPermissionMode('', false), false);
  assert.equal(showsTierPermissionMode('auto', false), true);
});

test('DemoRepository supports full stateful /api/v1/model-profiles lifecycle', async () => {
  const repo = new DemoRepository();
  const initial = parseModelProfilesCatalog(await repo.call('/api/v1/model-profiles'));
  assert.ok(initial);
  assert.equal(initial.active, 'performance');
  assert.equal(initial.profiles.length, 2);

  // Rejects forbidden credential keys
  await assert.rejects(
    repo.call('/api/v1/model-profiles/economy', 'PUT', { revision: initial.revision, name: 'Economy', api_key: 'sk-secret' }),
    { status: 400 }
  );

  // Rejects stale revision with 409 conflict
  await assert.rejects(
    repo.call('/api/v1/model-profiles/economy', 'PUT', { revision: 999, name: 'Economy' }),
    { status: 409 }
  );

  // Create new profile via capture
  const createdCatalog = parseModelProfilesCatalog(
    await repo.call('/api/v1/model-profiles/custom-fast', 'PUT', buildCaptureInput(initial.revision, 'Custom Fast', 'Captured'))
  );
  assert.ok(createdCatalog);
  assert.equal(createdCatalog.profiles.length, 3);

  // Apply economy -> populates rollback
  const applied = parseModelProfilesCatalog(await repo.call('/api/v1/model-profiles/economy/apply', 'POST', {}));
  assert.equal(applied.active, 'economy');
  assert.ok(applied.rollback);
  assert.equal(applied.rollback.to, 'performance');

  // Rollback -> restores performance
  const rolledBack = parseModelProfilesCatalog(await repo.call('/api/v1/model-profiles/rollback', 'POST', {}));
  assert.equal(rolledBack.active, 'performance');

  // Deactivate -> active becomes ''
  const deactivated = parseModelProfilesCatalog(await repo.call('/api/v1/model-profiles/deactivate', 'POST', {}));
  assert.equal(deactivated.active, '');

  // Delete with stale revision -> 409, with current revision -> 200
  await assert.rejects(repo.call('/api/v1/model-profiles/custom-fast?revision=1', 'DELETE', {}), { status: 409 });
  const deleted = parseModelProfilesCatalog(
    await repo.call(`/api/v1/model-profiles/custom-fast?revision=${deactivated.revision}`, 'DELETE', {})
  );
  assert.equal(deleted.profiles.length, 2);
});

test('ModelProfilesSection UI IDs, SettingsPage wiring, and 4-locale resources are complete', () => {
  const sectionSrc = readFileSync(new URL('../entry/src/main/ets/components/ModelProfilesSection.ets', import.meta.url), 'utf8');
  const settingsSrc = readFileSync(new URL('../entry/src/main/ets/components/SettingsPage.ets', import.meta.url), 'utf8');

  assert.match(settingsSrc, /ModelProfilesSection\(/);
  assert.doesNotMatch(sectionSrc, /#[0-9a-fA-F]{3,8}\b/);

  for (const requiredId of [
    'model-profile-row-',
    'model-profile-rollback',
    'model-profile-deactivate',
    'model-profile-new-button',
    'model-profiles-action-error',
    'model-profiles-retry',
    'model-profile-capture-button',
    'model-profile-edit-button',
    'model-profile-apply-button',
    'model-profile-detail-deactivate',
    'model-profile-detail-delete',
    'model-profile-delete-confirm',
    'model-profile-apply-confirm',
    'model-profile-capture-and-apply',
    'model-profile-apply-direct',
    'model-profile-confirm-cancel',
    'model-profile-editor',
    'model-profile-name-field',
    'model-profile-description-field',
    'model-profile-purpose-toggle-',
    'model-profile-add-tier',
    'model-profile-save-and-apply-button',
    'model-profile-save-button',
    'model-profile-reload-button',
    'create-profile-name-field',
    'create-profile-id-field',
    'create-profile-description-field',
    'create-profile-submit-button'
  ]) {
    assert.ok(sectionSrc.includes(requiredId), `Missing ID ${requiredId} in ModelProfilesSection.ets`);
  }

  const usedKeys = [...sectionSrc.matchAll(/tr\('([a-z0-9_]+)'\)/g)].map((m) => m[1]).filter((k) => k.startsWith('mp_'));
  assert.ok(usedKeys.length > 20);

  for (const locale of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
    const json = JSON.parse(
      readFileSync(new URL(`../entry/src/main/resources/${locale}/element/model_profiles.json`, import.meta.url), 'utf8')
    );
    const names = new Set(json.string.map((entry) => entry.name));
    for (const k of usedKeys) {
      assert.ok(names.has(k), `${locale}/element/model_profiles.json missing key ${k}`);
    }
    for (const k of ['mp_tier_policy_readonly', 'mp_tier_policy_always', 'mp_tier_policy_ordered']) {
      assert.ok(names.has(k), `${locale}/element/model_profiles.json missing key ${k}`);
    }
  }
  assert.match(sectionSrc, /tierPolicyTags\(/);

  // Review regression guards: 409 conflict reload updates editRevision, top-level @Local draft reassignment, and onWillDismiss clears errors
  assert.match(sectionSrc, /const token = `\$\{this\.profile\.id\}:\$\{this\.revision\}:\$\{this\.syncKey\}`/);
  assert.match(sectionSrc, /private loadEditDraft\([\s\S]*?this\.editRevision = this\.revision;/);
  assert.doesNotMatch(sectionSrc, /this\.draft\.(name|description|purposes|tiers)\s*=/);
  assert.match(sectionSrc, /onWillDismiss:[\s\S]*?this\.clearErrors\(\)/);
  assert.doesNotMatch(sectionSrc, /\}\s*\)\s*\.bindSheet\(/, 'ModelProfilesSection must not chain two .bindSheet() modifiers on the same ArkUI node');

  const baseDraft = {
    name: 'A',
    description: 'B',
    purposeOrder: ['assistant'],
    purposes: { assistant: { included: true, provider: '', model: '', effort: '', permissionMode: '' } },
    launchers: {},
    tiers: []
  };
  const updatedDraft = cloneProfileDraft(baseDraft, { name: 'A2' });
  assert.notEqual(updatedDraft, baseDraft);
  assert.equal(updatedDraft.name, 'A2');
  assert.equal(baseDraft.name, 'A');
});
