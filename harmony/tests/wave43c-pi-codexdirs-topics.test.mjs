import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

const TESTS_DIR = dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = join(TESTS_DIR, '../..');
const HARMONY_ROOT = join(TESTS_DIR, '..');
const ETS_ROOT = join(HARMONY_ROOT, 'entry/src/main/ets');
const RES_ROOT = join(HARMONY_ROOT, 'entry/src/main/resources');

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.endsWith('.ts') && specifier.startsWith('.') && !specifier.endsWith('.ts')) {
      return { url: new URL(specifier + '.ts', context.parentURL).href, shortCircuit: true };
    }
    return next(specifier, context);
  }
});

const composerIdentityMod = await import('../entry/src/main/ets/core/ComposerIdentity.ts');
const blockedCodexDirsMod = await import('../entry/src/main/ets/core/BlockedCodexDirs.ts');
const startDefaultsMod = await import('../entry/src/main/ets/core/StartDefaults.ts');
const topicsMod = await import('../entry/src/main/ets/core/ConversationTopics.ts');

function readEts(relPath) {
  return readFileSync(join(ETS_ROOT, relPath), 'utf8');
}

function readJson(absPath) {
  return JSON.parse(readFileSync(absPath, 'utf8'));
}

function readResJson(locale, file) {
  return readJson(join(RES_ROOT, locale, 'element', file));
}

// ============================================================================
// 1. Pi Live Model Catalog, Thinking Effort Switching & 42B1 Picker Polish
// ============================================================================

test('ComposerIdentity parses Pi sessions, efforts, models capability, and default permission mode rule', () => {
  const piSession = {
    agent: 'pi',
    agent_label: 'Pi',
    launcher: 'pi',
    model: 'openai/gpt-5',
    effort: 'medium',
    efforts: ['low', 'medium', 'high', 'xhigh', 'low'],
    permission_mode: 'default',
    status: 'idle',
    capabilities: { models: true, modes: true }
  };

  assert.equal(composerIdentityMod.isPiSessionRow(piSession), true);
  assert.deepEqual(composerIdentityMod.parseSessionEfforts(piSession), ['low', 'medium', 'high', 'xhigh']);
  assert.equal(composerIdentityMod.sessionHasModelsCapability(piSession), true);
  assert.equal(composerIdentityMod.isPiEffortSwitchingAllowed(piSession), true);
  assert.deepEqual(composerIdentityMod.piAllowedPermissionModes(false), ['default']);
  assert.deepEqual(composerIdentityMod.piAllowedPermissionModes(true), ['default', 'bypassPermissions']);

  const identity = composerIdentityMod.sessionComposerIdentity(piSession);
  assert.deepEqual(
    { ...identity },
    { agent: 'Pi', model: 'GPT-5', brand: 'pi', effort: 'medium', speed: '' }
  );

  // Non-default permission mode on terminal Pi disallows RPC model/effort switching
  assert.equal(composerIdentityMod.isPiEffortSwitchingAllowed({ ...piSession, permission_mode: 'plan' }), false);
  assert.equal(composerIdentityMod.isPiEffortSwitchingAllowed({ ...piSession, permission_mode: 'bypassPermissions' }), false);
  // Assistant Pi allows bypassPermissions
  assert.equal(
    composerIdentityMod.isPiEffortSwitchingAllowed({ ...piSession, assistant: true, permission_mode: 'bypassPermissions' }),
    true
  );
  // Offline Pi blocks effort switching
  assert.equal(composerIdentityMod.isPiEffortSwitchingAllowed({ ...piSession, status: 'offline' }), false);
});

test('SessionComposerModes deduplicates ComposerIdentity helpers and handles Pi provider/id catalog, default: true, and errors', () => {
  const composerModes = readEts('models/SessionComposerModes.ets');
  assert.ok(composerModes.includes('sessionDisplayModel as resolvePreTranscriptDisplayModel'));
  assert.ok(composerModes.includes('shouldSkipPreTranscriptModelPick as shouldSkipPreTranscriptPick'));
  assert.equal(composerModes.includes('function resolvePreTranscriptDisplayModel'), false);
  assert.equal(composerModes.includes('function shouldSkipPreTranscriptPick'), false);

  assert.ok(composerModes.includes('isPiSessionRow('));
  assert.ok(composerModes.includes('isPiEffortSwitchingAllowed('));
  assert.ok(composerModes.includes('piAllowedPermissionModes('));
  assert.ok(composerModes.includes('catalogEntryMatchesModel('));
  assert.ok(composerModes.includes('findCatalogEntry('));
  // Handles "<provider>/<model.id>" matching bare session row model & preserves concrete default: true Pi rows
  assert.ok(composerModes.includes("id.slice(slash + 1) === clean"));
  assert.ok(composerModes.includes("Wire.text(c, 'id').trim() !== 'default'"));
  assert.ok(composerModes.includes("'pi_mode_busy'"));
  assert.ok(composerModes.includes("'pi_session_not_running'"));
  assert.ok(composerModes.includes("'pi_mode_unsupported'"));
  assert.ok(composerModes.includes("'pi_mode_invalid'"));
});

test('AssistantModelSwitch & Sheet handle live Pi active default: true, tab-scoped efforts, and fallback enabled gate', () => {
  const switchModel = readEts('models/AssistantModelSwitch.ets');
  const modelSheet = readEts('components/AssistantModelSheet.ets');

  assert.ok(switchModel.includes('isLivePiCatalog'));
  assert.match(switchModel, /isDefault: id === 'default',/);
  assert.match(switchModel, /launcherDefault: Wire.bool\(raw, 'default'\)/);
  assert.ok(switchModel.includes('isInspectedLauncherPi()'));
  assert.ok(switchModel.includes('findSelectedModelOption()'));
  assert.ok(switchModel.includes('activeEffortsForSheet()'));
  assert.ok(switchModel.includes('canSwitchEffortOnRow('));
  assert.ok(switchModel.includes('chooseEffort('));
  assert.ok(switchModel.includes('mapAssistantSwitchError('));

  // Verify fallback button has .enabled(...this.activeLauncherEligible()) near assistant.model.fallback
  const fbIdx = modelSheet.indexOf(".id('assistant.model.fallback')");
  assert.ok(fbIdx > 0);
  const fbSlice = modelSheet.slice(Math.max(0, fbIdx - 600), fbIdx);
  assert.ok(fbSlice.includes('.enabled(!this.controller.saving && this.activeLauncherEligible())'));

  // Effort chips and Pi default permission mode note
  assert.ok(modelSheet.includes("'assistant.model.effort.' + (level || 'default')"));
  assert.ok(modelSheet.includes("tr('pi_effort_default_mode_required')"));
  assert.ok(modelSheet.includes("id('assistant.model.effort.pi_mode_hint')"));
});

// ============================================================================
// 2. Per-Machine agents.blocked_codex_dirs (#25688, #25789) & 5.8 Time Rule
// ============================================================================

test('BlockedCodexDirs validates patterns, rejects catch-alls including ~/**, and matches multi-level ** globs', () => {
  // Valid patterns via validateCodexDirPatternInput
  for (const ok of [
    '~/multica_workspaces_*/**/codex-home/',
    '/opt/codex/*',
    '*workspaces*',
    '~/x/*',
    '~/a/**/b/codex-home'
  ]) {
    const res = blockedCodexDirsMod.validateCodexDirPatternInput(ok, [], '/home/alice');
    assert.equal(res.valid, true, `expected valid pattern: ${ok}`);
    assert.equal(res.normalized, ok.replace(/\/+$/, ''));
  }

  // Catch-alls & invalid patterns MUST fail
  for (const bad of ['', '   ', 'relative/dir', '*', '**', '/*', '/**', '~', '~/', '~/**', '~/*/**', '~/..', '~/[unclosed', '~/trailing\\']) {
    const res = blockedCodexDirsMod.validateCodexDirPatternInput(bad, [], '/home/alice');
    assert.equal(res.valid, false, `expected rejected pattern: ${bad}`);
  }

  // Duplicate pattern detection
  const dup = blockedCodexDirsMod.validateCodexDirPatternInput('~/x/*', ['~/x/*'], '/home/alice');
  assert.equal(dup.valid, false);
  assert.equal(dup.reason, 'duplicate');

  // Multi-level ** matching & ancestor/basename blocking via parseBlockedCodexDirsState
  const state = blockedCodexDirsMod.parseBlockedCodexDirsState('m1', {
    home: '/home/alice',
    live: true,
    blocked: ['~/multica_workspaces_*/**/codex-home', '*workspaces*'],
    dirs: [
      { path: '/home/alice/multica_workspaces_1/team/sub/codex-home/sessions', source: 'found', running: 1, sessions: 4 },
      { path: '/home/alice/multica_workspaces_1/codex-home', source: 'found', running: 0, sessions: 2 },
      { path: '/home/alice/other/codex-home', source: 'found', running: 0, sessions: 1 },
      { path: '/tmp/my_workspaces_test/.codex', source: 'found', running: 0, sessions: 1 }
    ]
  });
  assert.equal(state.dirs[0].blocked, true);
  assert.equal(state.dirs[0].blockedBy, '~/multica_workspaces_*/**/codex-home');
  assert.equal(state.dirs[1].blocked, true);
  assert.equal(state.dirs[2].blocked, false);
  assert.equal(state.dirs[3].blocked, true);
  assert.equal(state.dirs[3].blockedBy, '*workspaces*');

  const rules = blockedCodexDirsMod.summarizeBlockedCodexDirRules(state.blocked, state.dirs, state.home);
  assert.equal(rules[0].matchedCount, 2);
  assert.equal(rules[1].matchedCount, 3);
  assert.equal(blockedCodexDirsMod.mapBlockedCodexDirsError(403, 'read_only', ''), 'codex_dirs_read_only');
  assert.equal(blockedCodexDirsMod.mapBlockedCodexDirsError(400, 'bad_request', ''), 'codex_dirs_invalid_pattern');
});

test('BlockedCodexDirs protects ~/.codex and legacy_home default dir and handles block/unblock glob stripping', () => {
  // Attempting to block default ~/.codex or legacy_home is rejected with default_protected
  for (const def of ['~/.codex', '/home/alice/.codex', '~/legacy-codex']) {
    const check = blockedCodexDirsMod.validateCodexDirPatternInput(def, [], '/home/alice', '~/legacy-codex');
    assert.equal(check.valid, false, `expected protected default for ${def}`);
    assert.equal(check.reason, 'default_protected');

    const toggle = blockedCodexDirsMod.toggleCodexDirBlocked([], def, '/home/alice', true, '~/legacy-codex');
    assert.equal(toggle.rejectedReason, 'default_protected');
    assert.deepEqual(toggle.nextBlocked, []);
  }

  // Even if server payload somehow sets blocked=true on default row, parser keeps default protected
  const parsed = blockedCodexDirsMod.parseBlockedCodexDirsState('m1', {
    home: '/home/alice',
    live: true,
    blocked: ['~/workspaces_*/**/codex-home'],
    dirs: [
      { path: '~/.codex', default: true, blocked: true, source: 'default', running: 2, sessions: 10 },
      { path: '~/workspaces_1/a/codex-home', source: 'found', running: 1, sessions: 3 },
      { path: '~/isolated-codex', source: 'config', running: 0, sessions: 0 }
    ]
  });
  assert.equal(parsed.dirs[0].isDefault, true);
  assert.equal(parsed.dirs[0].blocked, false);
  assert.equal(parsed.dirs[0].blockedBy, '');
  assert.equal(parsed.dirs[1].blocked, true);
  assert.equal(parsed.dirs[1].blockedBy, '~/workspaces_*/**/codex-home');
  assert.equal(parsed.dirs[2].blocked, false);

  // Unblocking ~/workspaces_1/a/codex-home removes the matching glob rule and reports it
  const unblock = blockedCodexDirsMod.toggleCodexDirBlocked(parsed.blocked, parsed.dirs[1].path, parsed.home, false);
  assert.deepEqual(unblock.nextBlocked, []);
  assert.deepEqual(unblock.removedPatterns, ['~/workspaces_*/**/codex-home']);

  assert.equal(blockedCodexDirsMod.codexDirsGetPath('m/1'), '/api/v1/machines/m%2F1/codex-dirs');
  assert.equal(blockedCodexDirsMod.codexDirsBlockedPutPath('m/1'), '/api/v1/machines/m%2F1/codex-dirs/blocked');
  assert.deepEqual(blockedCodexDirsMod.buildBlockedCodexDirsPayload([' ~/a/ ', '', '~/**', '~/a']), { blocked: ['~/a'] });
});

test('MachineDirectory migrates from relativeActivityDate to phoneWhenText (5.8) and hosts guard sheet lifecycle cleanly', () => {
  const machineDir = readEts('components/MachineDirectory.ets');
  const adminPage = readEts('components/AdminWorkspacePage.ets');
  const devicePages = readEts('components/PhoneSettingsDevicePages.ets');
  const codexSheet = readEts('components/BlockedCodexDirsSheet.ets');

  // Design System 5.8 Time Rule in MachineDirectory.ets
  assert.equal(machineDir.includes('relativeActivityDate'), false);
  assert.ok(machineDir.includes("import { phoneWhenText } from '../core/PhoneDate';"));
  assert.ok(machineDir.includes('phoneWhenText(stamp, this.chartEnd * 1000, locale)'));

  // BlockedCodexDirsSheet lifecycle guards & defaultLegacyHome
  assert.ok(codexSheet.includes('aboutToDisappear(): void'));
  assert.ok(codexSheet.includes('!this.mounted || seq !== this.saveSeq'));
  assert.ok(codexSheet.includes('defaultLegacyHome()'));

  // Host unmount/machine-change resets & dead route removal
  assert.ok(machineDir.includes("import { BlockedCodexDirsSheet } from './BlockedCodexDirsSheet';"));
  assert.ok(machineDir.includes("id('machines.codex_dirs')"));
  assert.ok(machineDir.includes('this.codexDirsSheetOpen = false;'));
  assert.ok(adminPage.includes("id('admin.engine.codex_dirs')"));
  assert.ok(adminPage.includes('this.codexDirsSheetOpen = false;'));
  assert.ok(devicePages.includes('settings.hub.codex_dirs'));
  assert.ok(devicePages.includes('this.codexDirsSheetOpen=false;'));
  assert.equal(devicePages.includes('phone_codex_dirs'), false);
});

// ============================================================================
// 3. start_defaults Per-Direction / Per-Project Matching (#25667)
// ============================================================================

test('StartDefaults aligns with start_defaults.go array order, expiration, candidates, and invalid matcher rejection', () => {
  const nowMs = Date.parse('2026-12-08T10:00:00Z');

  // Rules evaluate strictly in array order (first fitting rule wins, plus goal fallback from later fitting rules)
  const rawPolicy = {
    expires_at: '2026-12-08T11:00:00Z',
    by: 'owner',
    rules: [
      {
        // Specific direction+project rule placed before fallback matches first
        applies_when: { directions: ['dir-ops'], projects: ['kb-alpha'] },
        then: {
          candidates: [
            { name: 'tier-fast', priority: 1, weight: 5 },
            { name: 'tier-deep', priority: 10, weight: 1 }
          ],
          effort: 'high',
          ultracode: true,
          agy_mode: 'boost'
        }
      },
      {
        // Malformed matcher MUST NOT degrade to wildcard []
        applies_when: { directions: ['invalid slash/id'] },
        then: {
          candidates: [{ name: 'tier-bad', priority: 100 }],
          effort: 'max'
        }
      },
      {
        when: { projects: ['kb_日本語'] },
        then: {
          presets: [{ name: 'tier-unicode', priority: 5, weight: 1 }],
          effort: 'medium',
          plan_first: true,
          goal: 'done_when'
        }
      },
      {
        // Global fallback applies only when earlier rules don't fit, and supplies goal to earlier matching rules
        applies_when: { role: 'worker' },
        then: {
          candidates: [{ name: 'tier-global', priority: 0, weight: 1 }],
          effort: 'low',
          goal: 'off'
        }
      }
    ]
  };

  const policy = startDefaultsMod.parseStartDefaultsPolicy(rawPolicy);
  assert.equal(policy.rules.length, 4);

  // Direction + project matches rule[0] first, selects highest-priority tier-deep, and borrows goal='off' from fitting rule[3]
  const exact = startDefaultsMod.resolveStartDefaults(policy, {
    supervisor: 'leader',
    role: 'worker',
    readonly: false,
    direction: 'dir-ops',
    project: 'kb-alpha'
  }, nowMs);
  assert.equal(exact.scope, 'direction_project');
  assert.equal(exact.presetName, 'tier-deep');
  assert.equal(exact.effort, 'high');
  assert.equal(exact.agyMode, 'boost');
  assert.equal(exact.ultracode, true);
  assert.equal(exact.goal, 'off');
  assert.equal(startDefaultsMod.startDefaultValueForPickerKind(exact, 'preset'), 'tier-deep');
  assert.equal(startDefaultsMod.startDefaultValueForPickerKind(exact, 'effort'), 'high');
  assert.ok(startDefaultsMod.formatStartDefaultsSummary(exact).includes('tier-deep'));

  // Malformed rule[1] is skipped even for any direction; Unicode project rule[2] matches
  const unicodeProj = startDefaultsMod.resolveStartDefaults(policy, {
    supervisor: 'main',
    role: 'worker',
    readonly: false,
    direction: 'invalid slash/id',
    project: 'kb_日本語'
  }, nowMs);
  assert.equal(unicodeProj.scope, 'project');
  assert.equal(unicodeProj.presetName, 'tier-unicode');
  assert.equal(unicodeProj.planFirst, true);
  assert.equal(unicodeProj.goal, 'done_when');

  // Unmatched direction/project skips specific rules & hits global rule[3]
  const fallback = startDefaultsMod.resolveStartDefaults(policy, {
    supervisor: 'main',
    role: 'worker',
    readonly: false,
    direction: 'other',
    project: 'other'
  }, nowMs);
  assert.equal(fallback.scope, 'global');
  assert.equal(fallback.presetName, 'tier-global');
  assert.equal(fallback.effort, 'low');

  // Array-order verification: global rule FIRST beats later specific rule in array order
  const orderedPolicy = startDefaultsMod.parseStartDefaultsPolicy({
    rules: [
      { applies_when: { role: 'worker' }, then: { candidates: [{ name: 'first-global' }], effort: 'low' } },
      { applies_when: { directions: ['dir-ops'] }, then: { candidates: [{ name: 'second-dir' }], effort: 'high' } }
    ]
  });
  const arrayOrdered = startDefaultsMod.resolveStartDefaults(orderedPolicy, {
    supervisor: 'leader',
    role: 'worker',
    readonly: false,
    direction: 'dir-ops',
    project: ''
  }, nowMs);
  assert.equal(arrayOrdered.presetName, 'first-global');
  assert.equal(arrayOrdered.scope, 'global');

  // Expired policy produces 'none'
  const expired = startDefaultsMod.resolveStartDefaults(policy, {
    supervisor: 'main',
    role: 'worker',
    readonly: false,
    direction: 'dir-ops',
    project: 'kb-alpha'
  }, Date.parse('2026-12-08T11:00:00Z'));
  assert.equal(expired.scope, 'none');
  assert.equal(expired.presetName, '');

  // Conflicting applies_when & when is rejected cleanly rather than merging
  const conflictPolicy = startDefaultsMod.parseStartDefaultsPolicy({
    rules: [
      { applies_when: { directions: ['a'] }, when: { directions: ['b'] }, then: { effort: 'high' } }
    ]
  });
  assert.equal(startDefaultsMod.resolveStartDefaults(conflictPolicy, {
    supervisor: 'main', role: 'worker', readonly: false, direction: 'a', project: ''
  }, nowMs).scope, 'none');
});

test('AgentStartPicker self-loads start_defaults safely and AgentListPage clears stale state across hub switches', () => {
  const picker = readEts('components/AgentStartPicker.ets');
  const agentList = readEts('components/AgentListPage.ets');

  assert.ok(picker.includes('loadStartDefaultsIfNeeded()'));
  assert.ok(picker.includes('startDefaultsSourceChanged()'));
  assert.ok(picker.includes('!this.startDefaultsMounted || this.startDefaultsLoadSeq !== seq'));
  assert.ok(picker.includes('resolveStartDefaults('));
  assert.ok(picker.includes('start_defaults_banner'));

  assert.ok(agentList.includes('START_DEFAULTS_ENDPOINT'));
  assert.ok(agentList.includes('formatStartDefaultsSummary(resolved)'));
  assert.ok(agentList.includes('this.startDefaultsPolicy = undefined;'));
  assert.ok(agentList.includes("this.startDefaultsPendingScope !== scope"));
});

// ============================================================================
// 4. Conversation Topics Resolution Note (#21132) & 5.8 Time Rule
// ============================================================================

test('ConversationTopics enforces required 240-char resolution note and 5.8 timestamps', () => {
  assert.equal(topicsMod.validTopicResolutionNote(''), false);
  assert.equal(topicsMod.validTopicResolutionNote('   \n '), false);
  assert.equal(topicsMod.validTopicResolutionNote('Merged PR #21132'), true);
  assert.equal(topicsMod.validTopicResolutionNote('x'.repeat(240)), true);
  assert.equal(topicsMod.validTopicResolutionNote('x'.repeat(241)), false);
  assert.equal(topicsMod.normalizeTopicResolutionNote('  ' + 'a'.repeat(260)).length, 240);

  const openWithNote = {
    id: 't1',
    title: 'Topic A',
    status: 'needs_action',
    resolution: 'Fixed upstream',
    sourceItemId: '',
    sourceState: 'unknown',
    targetConversationId: '',
    todoId: '',
    todoState: 'unknown',
    todo: null,
    updatedAt: '2026-12-08T09:00:00Z'
  };
  const openBare = { ...openWithNote, id: 't2', resolution: '   ' };
  const alreadyResolved = { ...openWithNote, id: 't3', status: 'resolved' };

  assert.equal(topicsMod.canResolveTopicDirectly(openWithNote), true);
  assert.equal(topicsMod.canResolveTopicDirectly(openBare), false);
  assert.equal(topicsMod.canResolveTopicDirectly(alreadyResolved), false);

  // 5.8 Time Rule: zero dates omitted, valid dates formatted
  const nowMs = Date.parse('2026-12-08T09:05:00Z');
  assert.equal(topicsMod.formatTopicUpdatedWhen('0001-01-01T00:00:00Z', 'en', nowMs, 'UTC'), '');
  assert.equal(topicsMod.formatTopicUpdatedWhen('1970-01-01T00:00:00Z', 'en', nowMs, 'UTC'), '');
  assert.equal(topicsMod.formatTopicUpdatedWhen('2001-01-01T00:00:00Z', 'en', nowMs, 'UTC'), '');
  assert.ok(topicsMod.formatTopicUpdatedWhen('2026-12-08T09:00:00Z', 'en', nowMs, 'UTC').length > 0);
});

test('ConversationTopicsSection resets forms on unmount/conversation change and renders add error inside add modal', () => {
  const storeSrc = readEts('models/ConversationTopicsStore.ets');
  const sectionSrc = readEts('components/ConversationTopicsSection.ets');

  assert.ok(storeSrc.includes("topics_resolve_note_required"));
  assert.ok(storeSrc.includes('validTopicResolutionNote('));

  assert.ok(sectionSrc.includes('canResolveTopicDirectly(topic)'));
  assert.ok(sectionSrc.includes('.maxLength(TOPIC_RESOLUTION_MAX_CHARS)'));
  assert.ok(sectionSrc.includes("id('overview.topics.resolve.error')"));
  assert.ok(sectionSrc.includes("id('overview.topics.add.error')"));
  assert.ok(sectionSrc.includes("id('overview.topics.when.' + topic.id)"));
  assert.ok(sectionSrc.includes('aboutToDisappear(): void'));
  assert.ok(sectionSrc.includes('resetForms()'));
  // Ensures dialog only closes on ok === true rather than clearing resolvingTopic unconditionally
  const submitIdx = sectionSrc.indexOf("id('overview.topics.resolve.submit')");
  assert.ok(submitIdx > 0);
  const submitSlice = sectionSrc.slice(Math.max(0, submitIdx - 700), submitIdx);
  assert.ok(submitSlice.includes('.then((ok: boolean) =>'));
  assert.ok(submitSlice.includes('if (ok) {'));
});

// ============================================================================
// 5. InboxSourcesWire & spec/fixtures/inbox-sources Parity + PhoneInboxSources Wiring
// ============================================================================

test('InboxSources aligns with spec/fixtures/inbox-sources/options.json and presence.json and wires into PhoneInboxSources', () => {
  const src = readEts('models/InboxSources.ets');
  const phoneSources = readEts('components/PhoneInboxSources.ets');

  // Must NOT declare InboxSourceChoice or InboxStoredSources (protected by scripts/test/test_wire_schema.py)
  assert.equal(/\b(?:class|interface|type)\s+InboxSourceChoice\b/.test(src), false);
  assert.equal(/\b(?:class|interface|type)\s+InboxStoredSources\b/.test(src), false);

  // Wired cleanly into PhoneInboxSources.ets
  assert.ok(phoneSources.includes('InboxSourceChoiceEntry'));
  assert.ok(phoneSources.includes('inboxStoredSourceVisibility('));
  assert.ok(phoneSources.includes('loadSourceOptions(this.model)'));
  assert.ok(phoneSources.includes("id('graph.source_options')"));

  // Transform InboxSources.ets pure helpers for host execution using Wire shim
  const cleanSrc = stripTypeScriptTypes(src, { mode: 'transform' })
    .replace(/^import .*$/gm, '')
    .replace(/@ObservedV2\s*/g, '')
    .replace(/@Trace\s*/g, '')
    .replace(/^\s*export\s+/gm, '')
    .replace(/HARMONY_VIEW_UI_VERSION/g, '1')
    .replace(/\bWire\./g, '__Wire.');

  const fakeWire = {
    text(obj, key, fallback = '') {
      if (!obj || typeof obj !== 'object') return fallback;
      const v = obj[key];
      return typeof v === 'string' ? v : fallback;
    },
    bool(obj, key, fallback = false) {
      if (!obj || typeof obj !== 'object') return fallback;
      const v = obj[key];
      return typeof v === 'boolean' ? v : fallback;
    },
    has(obj, key) {
      return !!obj && typeof obj === 'object' && Object.prototype.hasOwnProperty.call(obj, key) && obj[key] !== undefined && obj[key] !== null;
    },
    rows(obj, key) {
      if (!obj || typeof obj !== 'object') return [];
      const arr = obj[key];
      return Array.isArray(arr) ? arr.filter((x) => x && typeof x === 'object' && !Array.isArray(x)) : [];
    },
    strings(obj, key) {
      if (!obj || typeof obj !== 'object') return [];
      const arr = obj[key];
      return Array.isArray(arr) ? arr.filter((x) => typeof x === 'string') : [];
    }
  };

  const fn = new Function('__Wire', 'segment', `${cleanSrc}\nreturn { InboxSourceChoiceEntry, InboxStoredSourcesState, parseInboxSourceChoiceEntries, parseInboxStoredSourcesState, inboxStoredSourceVisibility };`);
  const inboxMod = fn(fakeWire, (s) => encodeURIComponent(s));

  // Replay spec/fixtures/inbox-sources/options.json
  const optionsFixture = readJson(join(REPO_ROOT, 'spec/fixtures/inbox-sources/options.json'));
  assert.equal(optionsFixture.cases.length > 0, true);
  for (const tc of optionsFixture.cases) {
    const entries = inboxMod.parseInboxSourceChoiceEntries(tc.input);
    assert.equal(entries.length, tc.input.source_options.length, `fixture case ${tc.name}`);
    assert.equal(entries[0].displayLabel(), 'Assistant');
    assert.equal(entries[1].sourceLabel, '定时任务');
    assert.equal(entries[1].displayLabel(), 'Scheduled Tasks');
    assert.equal(entries[2].source, 'github');
    assert.equal(entries[2].displayLabel(), 'github');
  }

  // Replay spec/fixtures/inbox-sources/presence.json
  const presenceFixture = readJson(join(REPO_ROOT, 'spec/fixtures/inbox-sources/presence.json'));
  assert.equal(presenceFixture.cases.length, 6);
  for (const tc of presenceFixture.cases) {
    const stored = inboxMod.parseInboxStoredSourcesState(tc.input);
    const vis = inboxMod.inboxStoredSourceVisibility(tc.input.offers, stored);
    assert.deepEqual(vis, tc.expected, `presence fixture case ${tc.name}`);
  }
});

// ============================================================================
// 6. Four-Locale Resource Parity & No Collisions
// ============================================================================

test('wave43c_pi_codexdirs_topics.json has complete 4-locale parity, identical placeholders, and zero duplicates', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const fileName = 'wave43c_pi_codexdirs_topics.json';
  const baseEntries = readResJson('base', fileName).string;
  const baseMap = new Map(baseEntries.map((e) => [e.name, e.value]));
  const baseNames = [...baseMap.keys()].sort();
  assert.ok(baseNames.length >= 40);

  const placeholdersOf = (str) => [...(str.match(/\{[a-zA-Z0-9_]+\}/g) || [])].sort();

  for (const loc of locales) {
    const resPath = join(RES_ROOT, loc, 'element', fileName);
    assert.equal(existsSync(resPath), true, `missing ${loc}/element/${fileName}`);
    const entries = readResJson(loc, fileName).string;
    const locMap = new Map(entries.map((e) => [e.name, e.value]));
    assert.deepEqual([...locMap.keys()].sort(), baseNames, `key mismatch in ${loc}`);

    for (const [k, v] of locMap.entries()) {
      assert.equal(typeof v, 'string');
      assert.ok(v.trim().length > 0, `empty translation for ${loc}:${k}`);
      assert.deepEqual(placeholdersOf(v), placeholdersOf(baseMap.get(k)), `placeholder mismatch for ${loc}:${k}`);
    }

    // Zero duplicate key collisions across all element/*.json files in the locale
    const dir = join(RES_ROOT, loc, 'element');
    const seen = new Map();
    for (const file of readdirSync(dir)) {
      if (!file.endsWith('.json')) continue;
      const doc = readJson(join(dir, file));
      if (!Array.isArray(doc.string)) continue;
      for (const entry of doc.string) {
        if (seen.has(entry.name)) {
          assert.fail(`Duplicate string key ${entry.name} in ${loc}: ${seen.get(entry.name)} vs ${file}`);
        }
        seen.set(entry.name, file);
      }
    }
  }
});
