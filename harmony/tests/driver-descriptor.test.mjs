import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

registerHooks({
  resolve(specifier, context, next) {
    if (specifier === '@kit.ArkTS') return { url: 'dd-stub:arkts', shortCircuit: true };
    if (specifier === '@kit.BasicServicesKit') return { url: 'dd-stub:basic', shortCircuit: true };
    if (specifier.startsWith('@kit.') || specifier.startsWith('@ohos.') || specifier.endsWith('.so')) {
      return { url: 'dd-stub:empty:' + specifier, shortCircuit: true };
    }
    if (specifier === './Colors') return { url: 'dd-stub:colors', shortCircuit: true };
    if (specifier === '../platform/HubTransport') return { url: 'dd-stub:transport', shortCircuit: true };
    if (specifier === './SessionHeaderPermissions') return { url: 'dd-stub:header-perms', shortCircuit: true };
    if (specifier === './ClientModel' || specifier === './HubRepository' || specifier === './MutationStore') {
      return { url: 'dd-stub:empty:' + specifier, shortCircuit: true };
    }
    if (context.parentURL?.includes('/entry/src/main/ets/') && specifier.startsWith('.')) {
      const base = new URL(specifier, context.parentURL);
      if (existsSync(new URL(base.href + '.ts'))) return { url: base.href + '.ts', shortCircuit: true };
      if (existsSync(new URL(base.href + '.ets'))) return { url: base.href + '.ets', shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'dd-stub:arkts') {
      return {
        format: 'module',
        shortCircuit: true,
        source: 'export const url = { URL: { parseURL: (v) => new URL(v) } }; export const util = { generateRandomUUID: () => "uuid-1" };'
      };
    }
    if (url === 'dd-stub:basic') {
      return { format: 'module', shortCircuit: true, source: 'export const pasteboard = {};' };
    }
    if (url === 'dd-stub:colors') {
      return {
        format: 'module',
        shortCircuit: true,
        source: 'export const Colors = { ai: "color:ai", teal: "color:teal", chartBlue: "color:chartBlue", positive: "color:positive", ink: "color:ink" };'
      };
    }
    if (url === 'dd-stub:transport') {
      return { format: 'module', shortCircuit: true, source: 'export class HttpFailure extends Error {}' };
    }
    if (url === 'dd-stub:header-perms') {
      return { format: 'module', shortCircuit: true, source: 'export class SessionHeaderPermissions { permits() { return true; } }' };
    }
    if (url.startsWith('dd-stub:empty:')) {
      return { format: 'module', shortCircuit: true, source: 'export class ClientModel {} export class HubRepository {} export class MutationRecord {} export const segment = (v) => encodeURIComponent(v); export default {};' };
    }
    if (!url.endsWith('.ets')) return next(url, context);
    const code = readFileSync(new URL(url), 'utf8')
      .replace(/@ObservedV2\s*/g, '')
      .replace(/@Trace\s+/g, '')
      .replace(/@Concurrent\s*/g, '')
      .replace(/\$r\(([^)]+)\)/g, '({ res: $1 })');
    return { format: 'module', source: stripTypeScriptTypes(code), shortCircuit: true };
  }
});

const dd = await import('../entry/src/main/ets/core/DriverDescriptor.ts');
const engineSwitch = await import('../entry/src/main/ets/core/EngineSwitch.ts');
const modelSwitch = await import('../entry/src/main/ets/core/AssistantModelSwitchLogic.ts');
const takeover = await import('../entry/src/main/ets/core/ClaudeTakeover.ts');
const newAgentStart = await import('../entry/src/main/ets/core/NewAgentStart.ts');
const codexWaiting = await import('../entry/src/main/ets/core/CodexWaiting.ts');
const rewindEdit = await import('../entry/src/main/ets/core/RewindEdit.ts');
const composerIdentity = await import('../entry/src/main/ets/core/ComposerIdentity.ts');
const brandMod = await import('../entry/src/main/ets/design/AgentBrand.ets');
const { SessionLauncher, ResourceRow } = await import('../entry/src/main/ets/models/Wire.ets');
const { AgentLaunchChoices, builtinLauncherTitle } = await import('../entry/src/main/ets/models/AgentLaunchChoices.ets');
const { SessionComposerModes } = await import('../entry/src/main/ets/models/SessionComposerModes.ets');
const { assistantBoardRows } = await import('../entry/src/main/ets/models/AssistantTrays.ets');
const { AgentDecisionCard } = await import('../entry/src/main/ets/models/AgentDecisionQueue.ets');
const { interactionQuestionHeading } = await import('../entry/src/main/ets/models/InteractionDecision.ets');

test('four built-in descriptors match server/internal/agentexec/builtin/descriptors.go contract', () => {
  const builtins = dd.allBuiltinDriverDescriptors();
  assert.deepEqual(builtins.map((d) => d.family), ['claude', 'codex', 'agy', 'traex']);

  const claude = dd.builtinDriverDescriptor('claude');
  assert.equal(claude.version, 1);
  assert.equal(claude.protocol, 'cli');
  assert.equal(claude.display_name, 'Claude Code');
  assert.deepEqual(claude.aliases, ['claude-code', 'claudecode']);
  assert.deepEqual(claude.permission_modes, ['default', 'acceptEdits', 'plan', 'auto', 'bypassPermissions']);
  assert.deepEqual(claude.inbox_permission_modes, ['default', 'acceptEdits', 'auto', 'bypassPermissions']);
  assert.deepEqual(claude.effort_levels, ['low', 'medium', 'high', 'xhigh', 'max']);
  assert.equal(claude.allow_auto_effort, true);
  assert.equal(claude.uses.model_invocation, true);
  assert.equal(claude.behaviors.model_run, true);
  assert.deepEqual(claude.takeover, { supported: true, kind: 'claude' });

  const codex = dd.builtinDriverDescriptor('codex');
  assert.equal(codex.protocol, 'app-server');
  assert.equal(codex.display_name, 'Codex');
  assert.deepEqual(codex.aliases, ['codex-cli', 'codexcli']);
  assert.deepEqual(codex.effort_levels, ['minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra']);
  assert.equal(codex.allow_auto_effort, true);
  assert.equal(codex.behaviors.first_message_direct_start, true);
  assert.deepEqual(codex.takeover, { supported: true, kind: 'codex' });

  const agy = dd.builtinDriverDescriptor('agy');
  assert.equal(agy.protocol, 'acp');
  assert.equal(agy.display_name, 'Antigravity');
  assert.deepEqual(agy.aliases, ['antigravity']);
  assert.deepEqual(agy.inbox_permission_modes, ['default', 'acceptEdits', 'bypassPermissions']);
  assert.equal(agy.allow_auto_effort, false);
  assert.equal(agy.dispatch.companion, true);
  assert.equal(agy.dispatch.needs_assistant_backend, true);
  assert.equal(agy.uses.model_invocation, true);
  assert.equal(agy.behaviors.model_run, true);
  assert.deepEqual(agy.takeover, { supported: false });

  const traex = dd.builtinDriverDescriptor('traex');
  assert.equal(traex.protocol, 'cli');
  assert.equal(traex.display_name, 'TRAE CLI');
  assert.deepEqual(traex.aliases, ['traecli', 'trae-cli', 'trae_cli']);
  assert.equal(traex.refuses_start_permission_modes, true);
  assert.deepEqual(traex.permission_modes, []);
  assert.deepEqual(traex.chat_permission_modes, ['default', 'acceptEdits', 'plan', 'auto', 'bypassPermissions']);
  assert.deepEqual(traex.inbox_permission_modes, ['default', 'acceptEdits', 'auto', 'bypassPermissions']);
  assert.deepEqual(traex.effort_levels, ['minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra']);
  assert.equal(traex.allow_auto_effort, false);
  // PR #34616 hardening: TRAE does not advertise model.run support.
  assert.equal(traex.uses.model_invocation, false);
  assert.equal(traex.behaviors.model_run, false);
  assert.deepEqual(traex.takeover, { supported: false });

  // Deep-copy isolation: mutating a returned builtin cannot poison subsequent reads.
  claude.permission_modes.push('bypassPermissions');
  assert.equal(dd.builtinDriverDescriptor('claude').permission_modes.length, 5);
});

test('parseDriverDescriptor collapses unknown closed enums while preserving known presentation fields', () => {
  const parsed = dd.parseDriverDescriptor({
    version: 1,
    family: 'ext-acme/superbot',
    protocol: 'future-rpc',
    ext_id: 'ext-acme',
    runtime_id: 'rt-1',
    display_name: 'SuperBot',
    aliases: ['super-bot'],
    icon: { kind: 'extension', path: 'assets/superbot.svg' },
    brand: { accent: '#3366FF', glyph: 'SB' },
    permission_modes: ['default', 'futureSuperMode', 'plan'],
    chat_permission_modes: ['acceptEdits', 'mysteryMode'],
    inbox_permission_modes: ['default', 'unknownInboxMode'],
    effort_levels: ['low', 'galaxyBrain', 'high'],
    default_effort: 'galaxyBrain',
    mode_mapping: {
      permission: { plan: 'read-only', futureMode: 'x' },
      effort: { high: 'HIGH', turbo: 'TURBO' }
    },
    runtime: {
      wire_protocols: ['openai_responses', 'quantum_rpc'],
      effort_via: 'telepathy'
    },
    takeover: { supported: true, kind: 'driver' },
    origin_attestation: { inbox_policy: true, attestation: 'future-attest' },
    package: { kind: 'extension', name: 'acme-superbot', version: '2.0.0' }
  });

  assert.ok(parsed);
  assert.equal(parsed.family, '');
  assert.equal(parsed.protocol, '');
  assert.equal(parsed.ext_id, 'ext-acme');
  assert.equal(parsed.display_name, 'SuperBot');
  assert.deepEqual(parsed.permission_modes, ['default', '', 'plan']);
  assert.deepEqual(parsed.chat_permission_modes, ['acceptEdits', '']);
  assert.deepEqual(parsed.inbox_permission_modes, ['default', '']);
  assert.deepEqual(parsed.effort_levels, ['low', '', 'high']);
  assert.equal(parsed.default_effort, '');
  assert.equal(parsed.mode_mapping.permission['plan'], 'read-only');
  assert.equal(parsed.mode_mapping.permission[''], 'x');
  assert.equal(parsed.mode_mapping.effort['high'], 'HIGH');
  assert.equal(parsed.mode_mapping.effort[''], 'TURBO');
  assert.deepEqual(parsed.runtime.wire_protocols, ['openai_responses', '']);
  assert.equal(parsed.runtime.effort_via, '');
  assert.deepEqual(parsed.takeover, { supported: true, kind: 'driver' });
  assert.equal(parsed.origin_attestation.attestation, '');

  const resolved = dd.resolveDriver({ agent: 'ext-acme/superbot', driver: parsed });
  assert.equal(resolved.source, 'descriptor');
  assert.equal(resolved.knownCore, false);
  assert.equal(resolved.family, '');
  assert.equal(resolved.displayName, 'SuperBot');
  assert.equal(resolved.iconKey, '');
  assert.equal(resolved.brandGlyph, 'SB');
  assert.deepEqual(resolved.permissionModes, ['default', 'plan']);
  assert.deepEqual(resolved.effortLevels, ['low', 'high']);
  assert.deepEqual(resolved.takeover, { supported: true, kind: 'driver' });
});

test('resolveDriver handles descriptor, no-descriptor fallback, alias folding, and unknown degradation', () => {
  // Descriptor wins over legacy agent string
  const withDesc = dd.resolveDriver({
    agent: 'custom-wrapper',
    driver: { family: 'agy', display_name: 'Antigravity Pro', icon: { kind: 'builtin', key: 'agy' } }
  });
  assert.equal(withDesc.source, 'descriptor');
  assert.equal(withDesc.family, 'agy');
  assert.equal(withDesc.displayName, 'Antigravity Pro');
  assert.equal(withDesc.iconKey, 'agy');

  // Alias folding without descriptor (old hub)
  assert.equal(dd.resolveDriver('claude-code').family, 'claude');
  assert.equal(dd.resolveDriver('Codex_CLI').family, 'codex');
  assert.equal(dd.resolveDriver('Antigravity CLI').family, 'agy');
  assert.equal(dd.resolveDriver('trae_cli').family, 'traex');
  assert.equal(dd.resolveDriver('TRAE-CLI').family, 'traex');

  // Source-kind precedence over agent field
  assert.equal(dd.resolveDriver({ agent: 'claude', sourceKind: 'codex_app_server' }).family, 'codex');

  // No substring guessing false positives
  const nonClaude = dd.resolveDriver({ agent: 'my-claude-notes' });
  assert.equal(nonClaude.source, 'unknown');
  assert.equal(nonClaude.family, '');
  assert.equal(nonClaude.iconKey, '');
  assert.equal(nonClaude.brandGlyph, 'M');

  // Web agentLetter alignment
  assert.equal(dd.driverLetterMark('  superbot '), 'S');
  assert.equal(dd.driverLetterMark('---9bot'), '9');
  assert.equal(dd.driverLetterMark('!!!'), '?');
  assert.equal(dd.driverLetterMark(''), '?');
});

test('AgentBrand resolves claude, codex, agy, traex, gemini, opencode and degrades unknown drivers to letter badges', () => {
  assert.equal(brandMod.agentBrand('claude')?.res, 'app.media.agent_brand_claude');
  assert.equal(brandMod.agentBrand('codex')?.res, 'app.media.agent_brand_codex');
  assert.equal(brandMod.agentBrand('agy')?.res, 'app.media.agent_brand_agy');
  assert.equal(brandMod.agentBrand('antigravity')?.res, 'app.media.agent_brand_agy');
  assert.equal(brandMod.agentBrand('traex')?.res, 'app.media.agent_brand_trae');
  assert.equal(brandMod.agentBrand('trae-cli')?.res, 'app.media.agent_brand_trae');
  assert.equal(brandMod.agentBrand('gemini')?.res, 'app.media.agent_brand_gemini');
  assert.equal(brandMod.agentBrand('opencode')?.res, 'app.media.agent_brand_opencode');

  // Verify the newly added brand SVG files exist on disk.
  assert.equal(existsSync(new URL('../entry/src/main/resources/base/media/agent_brand_agy.svg', import.meta.url)), true);
  assert.equal(existsSync(new URL('../entry/src/main/resources/base/media/agent_brand_trae.svg', import.meta.url)), true);

  assert.equal(brandMod.agentBrandColor('agy'), 'color:chartBlue');
  assert.equal(brandMod.agentBrandColor('traex'), 'color:positive');

  // Unknown driver degrades to letter block
  const unknownBadge = brandMod.agentBrandBadge('future-bot', { family: 'future-bot', display_name: 'Nova Bot', brand: { glyph: 'N' } });
  assert.equal(unknownBadge.icon, undefined);
  assert.equal(unknownBadge.glyph, 'N');
  assert.equal(unknownBadge.brandKey, '');
  assert.equal(unknownBadge.displayName, 'Nova Bot');
});

test('converged title tables and resume command cover descriptor, legacy fallback, and unknown drivers', () => {
  // 1. AssistantTrays boardAgentName
  const sessionAgy = ResourceRow.from({ id: 's-agy', machine_id: 'm1', agent: 'agy', cwd: '/repo', last_text: 'Ready' }, 'session');
  sessionAgy.manager = 'mgr'; sessionAgy.machine = 'm1'; sessionAgy.session = 's-agy';
  const sessionExt = ResourceRow.from({
    id: 's-ext', machine_id: 'm1', agent: 'acme/bot', cwd: '/repo', last_text: 'Working',
    driver: { family: 'acme/bot', display_name: 'Acme Bot' }
  }, 'session');
  sessionExt.manager = 'mgr'; sessionExt.machine = 'm1'; sessionExt.session = 's-ext';
  const board = assistantBoardRows([
    { id: 't1', manager: 'mgr', origin: 'conv', title: 'AGY task', agents: [{ machine_id: 'm1', session_id: 's-agy', cwd: '/repo' }] },
    { id: 't2', manager: 'mgr', origin: 'conv', title: 'Ext task', agents: [{ machine_id: 'm1', session_id: 's-ext', cwd: '/repo' }] }
  ], [sessionAgy, sessionExt], 'mgr', '', 'conv', 'main', {
    requests: [], plans: {}, machineName: () => 'Mac', orphanedLine: (r) => r
  });
  assert.match(board.find((r) => r.id === 't1').note, /Antigravity/);
  assert.match(board.find((r) => r.id === 't2').note, /Acme Bot/);

  // 2. AgentDecisionQueue previewAgent
  const fakeOwner = { scope: () => 's', profile: { manager: 'mgr' } };
  const agyCard = new AgentDecisionCard(fakeOwner, 'mgr', 'm1', 's1', { id: 'q1', kind: 'question', agent: 'agy' });
  assert.equal(agyCard.questionAgent(ResourceRow.from({ id: 's1' }, 'session')), 'Antigravity');
  const descCard = new AgentDecisionCard(fakeOwner, 'mgr', 'm1', 's2', {
    id: 'q2', kind: 'question', agent: 'acme/bot', driver: { family: 'acme/bot', display_name: 'Acme Bot' }
  });
  assert.equal(descCard.questionAgent(ResourceRow.from({ id: 's2' }, 'session')), 'Acme Bot');

  // 3. InteractionDecision interactionQuestionHeading
  const traexDecision = { kind: 'question', raw: JSON.stringify({ id: 'q3', kind: 'question', agent: 'traex' }) };
  assert.equal(interactionQuestionHeading(traexDecision, {}).agentDisplay, 'TRAE CLI');
  const agyDecision = { kind: 'question', raw: JSON.stringify({ id: 'q4', kind: 'question', agent: 'agy' }) };
  assert.equal(interactionQuestionHeading(agyDecision, {}).agentDisplay, 'Antigravity');
  const extDecision = {
    kind: 'question',
    raw: JSON.stringify({ id: 'q5', kind: 'question', agent: 'acme/bot', driver: { family: 'acme/bot', display_name: 'Acme Bot' } })
  };
  assert.equal(interactionQuestionHeading(extDecision, {}).agentDisplay, 'Acme Bot');

  // 4. ConversationDeveloper resume command
  assert.equal(dd.resolveDriverResumeCommand({ agent: 'claude' }, 'thr_1', '~/work/app'), "cd -- ~/'work/app' && claude --resume thr_1");
  assert.equal(dd.resolveDriverResumeCommand({ agent: 'codex' }, 'thr_2', '/tmp/proj'), "cd -- '/tmp/proj' && codex resume thr_2");
  assert.equal(dd.resolveDriverResumeCommand({ agent: 'trae-cli' }, 'thr_3'), 'traex resume thr_3');
  assert.equal(dd.resolveDriverResumeCommand({ agent: 'claude', driver: { family: 'claude', uses: { resume_session: false } } }, 'thr_4'), '');
  assert.equal(dd.resolveDriverResumeCommand({ agent: 'future-bot' }, 'thr_5'), '');

  // 5. AgentListPage row brand without substring guessing
  assert.equal(dd.resolveAgentRowBrand({ agent: 'agy' }).brand, 'agy');
  assert.equal(dd.resolveAgentRowBrand({ agent: 'traex' }).brand, 'traex');
  assert.equal(dd.resolveAgentRowBrand({ agent: 'my-codex-helper' }).brand, '');
  assert.equal(dd.resolveAgentRowBrand({ driver: { family: 'ext/x', display_name: 'Xenon', brand: { glyph: 'X' } } }).glyph, 'X');

  // 6. ComposerIdentity
  assert.equal(composerIdentity.sessionComposerIdentity({ agent: 'agy', model: 'gemini-3-pro' }).agent, 'Antigravity');
  assert.equal(composerIdentity.sessionComposerIdentity({ agent: 'acme/bot', driver: { family: 'acme/bot', display_name: 'Acme Bot' } }).agent, 'Acme Bot');
});

test('EngineSwitch opens closed allowlist to catalog-driven and unknown driver switches', () => {
  // Known switch (including traex, previously blocked by SUPPORTED_ENGINES)
  const swTraex = engineSwitch.parseEngineSwitchText(
    '<persona-context kind="engine-switch" from="claude" to="trae-cli">Handoff</persona-context>\nNext'
  );
  assert.equal(swTraex.engineSwitch.from, 'claude');
  assert.equal(swTraex.engineSwitch.to, 'traex');

  // Catalog-driven extension switch
  const catalog = [{ family: 'ext/nova', ext_id: 'ext/nova', display_name: 'Nova', aliases: ['nova-cli'] }];
  const swCatalog = engineSwitch.parseEngineSwitchText(
    '<persona-context kind="engine-switch" from="codex" to="nova-cli">Carry on</persona-context>',
    false,
    catalog
  );
  assert.equal(swCatalog.engineSwitch.from, 'codex');
  assert.equal(swCatalog.engineSwitch.to, 'ext/nova');

  // Unknown future engine degrades safely instead of dropping the handoff
  const swUnknown = engineSwitch.parseEngineSwitchText(
    '<persona-context kind="engine-switch" from="claude" to="future-agent">Move</persona-context>'
  );
  assert.equal(swUnknown.engineSwitch.from, 'claude');
  assert.equal(swUnknown.engineSwitch.to, 'future-agent');

  // Same-engine switch still rejected when collaborationRoles is false
  const swSame = engineSwitch.parseEngineSwitchText(
    '<persona-context kind="engine-switch" from="future-agent" to="future-agent">No-op</persona-context>'
  );
  assert.equal(swSame.engineSwitch, undefined);
});

test('unified TakeoverCapability covers claude, codex, driver, and descriptor-refused states (w7-f5)', () => {
  // Builtin claude (no descriptor)
  const claudeCap = takeover.extractSessionTakeoverCapability({
    agent: 'claude',
    capabilities: { claude_takeover: { running: true, can_resume: true } }
  });
  assert.deepEqual(claudeCap, { kind: 'claude', running: true, can_resume: true, reason: '', driverSupported: true });

  // Builtin codex (no descriptor)
  const codexCap = takeover.extractSessionTakeoverCapability({
    agent: 'codex',
    capabilities: { takeover: { running: true, can_resume: true } }
  });
  assert.deepEqual(codexCap, { kind: 'codex', running: true, can_resume: true, reason: '', driverSupported: true });

  // Extension driver takeover via descriptor
  const extCap = takeover.extractSessionTakeoverCapability({
    agent: 'acme/bot',
    driver: { family: 'acme/bot', takeover: { supported: true, kind: 'driver' } },
    capabilities: { takeover: { running: true, can_resume: false, reason: 'writer_busy' } }
  });
  assert.deepEqual(extCap, { kind: 'driver', running: true, can_resume: false, reason: 'writer_busy', driverSupported: true });
  assert.equal(takeover.sessionTakeoverPath('driver', 'm1', 's1'), '/api/v1/machines/m1/sessions/s1/takeover');
  assert.equal(takeover.sessionTakeoverPath('codex', 'm1', 's1'), '/api/v1/machines/m1/codex/s1/takeover');
  assert.equal(takeover.sessionTakeoverPath('claude', 'm1', 's1'), '/api/v1/machines/m1/claude/s1/takeover');

  // Descriptor explicitly refusing takeover disables offer even if stale session block exists
  const refused = takeover.extractSessionTakeoverCapability({
    agent: 'claude',
    driver: { family: 'claude', takeover: { supported: false } },
    capabilities: { claude_takeover: { running: true, can_resume: true } }
  });
  assert.equal(refused, null);
  assert.equal(takeover.extractClaudeTakeoverCapability({
    agent: 'claude',
    driver: { family: 'claude', takeover: { supported: false } },
    capabilities: { claude_takeover: { running: true, can_resume: true } }
  }), null);
});

test('NewAgentStart, AgentLaunchChoices, AssistantModelSwitchLogic, SessionComposerModes, CodexWaiting, and RewindEdit honor descriptors and fallbacks', () => {
  // NewAgentStart permission modes: descriptor first (filters unknown enum), refusal flag, legacy fallback
  const descModes = newAgentStart.resolveNewAgentPermissionModes({
    name: 'custom-bot',
    driver: { family: 'ext/x', permission_modes: ['default', 'unknownFutureMode', 'bypassPermissions'] }
  });
  assert.deepEqual(descModes.map((m) => m.id), ['default', 'bypassPermissions']);

  const refusedModes = newAgentStart.resolveNewAgentPermissionModes({
    name: 'traex',
    driver: dd.builtinDriverDescriptor('traex')
  });
  assert.deepEqual(refusedModes, []);

  // prompt_optional is omitempty on the wire: an absent key is false, so a Codex
  // launcher must opt in explicitly. The family descriptor's
  // first_message_direct_start is a family default and never grants the start.
  const codexDesc = dd.builtinDriverDescriptor('codex');
  assert.equal(codexDesc.behaviors.first_message_direct_start, true);
  assert.equal(newAgentStart.supportsFirstMessageDirectStart({
    name: 'codex',
    agent: 'codex',
    driver: codexDesc
  }), false);
  assert.equal(newAgentStart.supportsFirstMessageDirectStart({ name: 'codex', agent: 'codex' }), false);
  // codex-app omits prompt_optional while its Codex descriptor advertises direct start:
  // the empty first message must still be blocked (server rejects with codex_needs_prompt).
  assert.equal(newAgentStart.supportsFirstMessageDirectStart({
    name: 'codex-app', agent: 'codex', driver: codexDesc
  }), false);
  // An explicit false is the same wire truth as absent for a Codex launcher.
  assert.equal(newAgentStart.supportsFirstMessageDirectStart({
    name: 'codex-app', agent: 'codex', promptOptional: false, driver: codexDesc
  }), false);
  // Only an explicit prompt_optional=true lets Codex skip the first message.
  assert.equal(newAgentStart.supportsFirstMessageDirectStart({
    name: 'codex', agent: 'codex', promptOptional: true, driver: codexDesc
  }), true);
  assert.equal(newAgentStart.supportsFirstMessageDirectStart({
    name: 'codex-app', agent: 'codex', promptOptional: true, driver: codexDesc
  }), true);
  assert.equal(newAgentStart.supportsFirstMessageDirectStart({
    name: 'custom-codex-wrap', agent: 'custom-codex-wrap',
    driver: { family: 'codex', behaviors: { first_message_direct_start: false } }
  }), false);
  // Non-Codex launchers keep their default: an ordinary Claude launcher is unaffected.
  assert.equal(newAgentStart.supportsFirstMessageDirectStart({
    name: 'claude', agent: 'claude'
  }), true);
  assert.equal(newAgentStart.supportsFirstMessageDirectStart({
    name: 'claude-desktop', agent: 'claude',
    driver: { family: 'claude', behaviors: { first_message_direct_start: false } }
  }), true);
  assert.equal(newAgentStart.supportsFirstMessageDirectStart({
    name: 'custom-direct', agent: 'acme/bot',
    driver: { family: 'acme/bot', behaviors: { first_message_direct_start: true } }
  }), true);

  // AgentLaunchChoices title & efforts
  assert.equal(builtinLauncherTitle('agy', '', dd.builtinDriverDescriptor('agy')), 'Antigravity');
  assert.equal(builtinLauncherTitle('agy'), 'Antigravity CLI');
  assert.equal(builtinLauncherTitle('ext-bot', '', { family: 'ext-bot', display_name: 'Ext Bot' }), 'Ext Bot');
  const choices = new AgentLaunchChoices();
  assert.deepEqual(
    choices.startEfforts({ name: 'agy', agent: 'agy', driver: dd.builtinDriverDescriptor('agy') }),
    ['low', 'medium', 'high', 'xhigh', 'max']
  );

  // Wire SessionLauncher carries optional driver and uses descriptor promptOptional
  const launchers = SessionLauncher.choices([
    { name: 'codex', agent: 'codex', driver: dd.builtinDriverDescriptor('codex') },
    { name: 'codex-legacy', agent: 'codex' },
    { name: 'acme', agent: 'acme/bot', driver: { family: 'acme/bot', display_name: 'Acme Bot' } }
  ]);
  assert.equal(launchers[0].promptOptional, true);
  assert.equal(launchers[0].driver.family, 'codex');
  assert.equal(launchers[1].promptOptional, false);
  assert.equal(launchers[2].label, 'Acme Bot · acme');

  // AssistantModelSwitchLogic
  assert.equal(modelSwitch.otherEngineName('agy', dd.builtinDriverDescriptor('agy')), 'Antigravity');
  assert.equal(modelSwitch.otherEngineName('antigravity'), 'Antigravity CLI');
  assert.equal(modelSwitch.otherEngineName('acme/bot', { family: 'acme/bot', display_name: 'Acme Bot' }), 'Acme Bot');
  assert.equal(modelSwitch.isOtherEngine('claude', 'acme/bot', undefined, { family: 'acme/bot', ext_id: 'acme' }), true);

  // SessionComposerModes engineDisplayName
  const modes = new SessionComposerModes();
  assert.equal(modes.engineDisplayName('traex', dd.builtinDriverDescriptor('traex')), 'TRAE CLI');
  assert.equal(modes.engineDisplayName('acme/bot', { family: 'acme/bot', display_name: 'Acme Bot' }), 'Acme Bot');

  // CodexWaiting with descriptor and unknown driver
  assert.equal(codexWaiting.isCodexWaitingSession({
    awaiting_first_message: true,
    launcher: 'custom-codex-wrapper',
    driver: dd.builtinDriverDescriptor('codex'),
    status: 'idle'
  }), true);
  assert.equal(codexWaiting.isCodexWaitingSession({
    awaiting_first_message: true,
    agent: 'agy',
    driver: dd.builtinDriverDescriptor('agy'),
    status: 'idle'
  }), false);

  // RewindEdit with descriptor behaviors.rewind
  const baseItem = {
    id: 'u1', role: 'user', kind: 'text', text: 'hello',
    hasImages: false, imageOnly: false, queued: false, wake: false,
    from: '', injected: false, sourceKind: '', beforeCompact: false, retiredSegment: false
  };
  const baseSession = {
    sessionId: 's1', assistant: false, agent: 'acme/bot', sourceKind: '',
    isSubagent: false, guest: false, archived: false, readOnly: false,
    state: 'idle', starting: false, pendingInteractions: 0,
    hasQueuedMessages: false, hasPendingInput: false, switching: false, localSending: false
  };
  assert.equal(rewindEdit.evaluateRewindEligibility('full', {
    ...baseSession,
    driver: { family: 'acme/bot', behaviors: { rewind: true } }
  }, baseItem).canRewind, true);
  assert.equal(rewindEdit.evaluateRewindEligibility('full', {
    ...baseSession,
    driver: { family: 'acme/bot', behaviors: { rewind: false } }
  }, baseItem).canRewind, false);
});
