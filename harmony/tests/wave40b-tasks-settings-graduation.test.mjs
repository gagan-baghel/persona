import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

import {
  TASK_IDLE_REASONS,
  formatTaskIdleSince,
  hasDistinctIdleReason,
  parseTaskIdle,
  parseTaskIdleReason,
  taskIdleCueKey,
  taskIdleLabelKey,
  taskStatusLabelKey
} from '../entry/src/main/ets/core/TaskIdleReason.ts';
import {
  buildCoreTaskHandOffMessage,
  buildHandOffToExistingAgentRequest,
  buildNewAgentHandOffRawJson,
  buildTasksManagerHeaders,
  coreTaskIdleCueKey,
  criterionObservedStateLabelKey,
  formatCoreTaskStatusLabelKey,
  formatCoreTaskContextTag,
  hasActiveCoreTaskAgent,
  offersCoreTaskHandOff,
  parseCoreTaskDetailResponse,
  parseCoreTaskSummary,
  parseProgressEntryCount,
  projectCoreTaskCriterion,
  resolveProgressNoNewKey,
  resolveSplitTodoSide,
  resolveTodoRowSplitSide
} from '../entry/src/main/ets/core/TasksKernel.ts';
import {
  buildExternalEntityBindingHints,
  entityKindIconKey,
  extractEmbeddedInboxItem,
  formatExternalEntityDisplay,
  hasInboxCurrentSuggestion,
  isGenericProviderLabel,
  isInboxRecordDone,
  isMailThreadEntity,
  mailThreadGroupingHintKey,
  mapInboxSuggestionErrorKey,
  parseExternalEntities,
  parseInboxSuggestionFailure,
  resolveInboxFallbackBanner,
  shouldCloseSuggestionSheet
} from '../entry/src/main/ets/core/InboxSuggestionErrors.ts';
import {
  MAX_SKILL_IMPORT_ZIP_BYTES,
  ORCHESTRATION_POLICY_TIERS,
  buildOrchestrationPolicyPayload,
  buildPromptSlimPayload,
  buildReadSettingsUpdatePayload,
  buildRepositorySavePayload,
  buildSkillImportInstallPayload,
  buildSkillImportPreviewPayload,
  buildSkillImportRefOpPayload,
  classifySkillSource,
  displayedOrchestrationPolicy,
  hasModelLedRetiredNotice,
  isAutonomousConfirmationRequiredError,
  isKnownOrchestrationPolicy,
  orchestrationPolicyDescKey,
  orchestrationPolicyTitleKey,
  orchestrationTierChangeNeeded,
  parseCLISkillCatalogResponse,
  parseReadSettingsResponse,
  parseRepositoryAliases,
  parseRepositoryCatalogResponse,
  parseRepositoryPreviewResponse,
  parseRepositoryProvidersResponse,
  parseSharedSkillImportResult,
  parseSharedSkillsInventoryResponse,
  promptSlimHintKey,
  promptSlimLabelKey,
  promptSlimRows,
  repositoryVerificationBadgeKey,
  requiresAutonomousConfirmation
} from '../entry/src/main/ets/core/LabsSettings.ts';
import {
  assistantSnapshotFromRecord,
  modifiedSettingsV2Categories,
  resolveSettingsV2CategoryDestination,
  searchSettingsV2,
  settingsV2CategoriesInGroup,
  settingsV2EntriesInCategory
} from '../entry/src/main/ets/core/SettingsV2Registry.ts';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const HARMONY_ROOT = path.resolve(HERE, '..');
const RESOURCES_ROOT = path.join(HARMONY_ROOT, 'entry', 'src', 'main', 'resources');
const ETS_ROOT = path.join(HARMONY_ROOT, 'entry', 'src', 'main', 'ets');

function defaultPairedContext() {
  return {
    pairedHub: true,
    features: ['inbox_sources', 'extension_manager'],
    hasScreenSharing: true,
    hasAlarms: true
  };
}

// ── 1. CoreTaskIdle & Core Task Projection Parity ─────────────────────────────────

test('TaskIdleReason parses all 6 canonical reasons and maps computer_offline / stopped', () => {
  assert.deepEqual(TASK_IDLE_REASONS, [
    'not_started',
    'queued',
    'start_failed',
    'finished',
    'stopped',
    'computer_offline'
  ]);
  for (const r of TASK_IDLE_REASONS) {
    assert.equal(parseTaskIdleReason(r), r);
  }
  assert.equal(parseTaskIdleReason('unknown_reason'), undefined);
  assert.equal(parseTaskIdleReason(''), undefined);

  assert.equal(taskIdleLabelKey('not_started'), 'core_tasks_phase_idle');
  assert.equal(taskIdleLabelKey('queued'), 'core_tasks_idle_queued');
  assert.equal(taskIdleLabelKey('start_failed'), 'core_tasks_idle_start_failed');
  assert.equal(taskIdleLabelKey('finished'), 'core_tasks_idle_finished');
  assert.equal(taskIdleLabelKey('stopped'), 'core_tasks_idle_stopped');
  assert.equal(taskIdleLabelKey('computer_offline'), 'core_tasks_idle_computer_offline');

  assert.equal(hasDistinctIdleReason('idle', { reason: 'not_started' }), false);
  assert.equal(hasDistinctIdleReason('idle', { reason: 'stopped' }), true);
  assert.equal(hasDistinctIdleReason('working', { reason: 'stopped' }), false);
  assert.equal(taskIdleCueKey('idle', { reason: 'computer_offline' }), 'core_tasks_idle_computer_offline');
  assert.equal(taskStatusLabelKey('idle', { reason: 'stopped' }), 'core_tasks_idle_stopped');
  assert.equal(taskStatusLabelKey('working', { reason: 'stopped' }), 'core_tasks_phase_working');
});

test('formatTaskIdleSince uses TimeRule.formatWhen and rejects invalid timestamps', () => {
  const nowMs = Date.parse('2026-12-08T10:00:00Z');
  const calls = [];
  const stubFormatter = (at, now, locale, tz) => {
    calls.push({ at, now, locale, tz });
    return '2 hours ago';
  };
  const formatted = formatTaskIdleSince({ reason: 'stopped', since: '2026-12-08T08:00:00Z' }, stubFormatter, nowMs, 'en', 'UTC');
  assert.equal(formatted, '2 hours ago');
  assert.equal(calls.length, 1);
  assert.equal(formatTaskIdleSince({ reason: 'stopped', since: 'not-a-date' }, stubFormatter, nowMs, 'en', 'UTC'), '');
  assert.equal(formatTaskIdleSince({ reason: 'stopped' }, stubFormatter, nowMs, 'en', 'UTC'), '');
  assert.ok(formatTaskIdleSince({ reason: 'stopped', since: '2026-12-08T08:00:00Z' }).startsWith('2026-12-08T08:00:00'));
});

test('TasksKernel decodes CoreTaskIdle, criteria (read-only expiry), handoff & progress counts', () => {
  const summary = parseCoreTaskSummary({
    id: 'task_1',
    title: 'Ship Wave 40B',
    phase: 'idle',
    idle: { reason: 'computer_offline', since: '2026-12-08T07:30:00Z' },
    updated_at: '2026-12-08T07:30:00Z'
  });
  assert.ok(summary);
  assert.equal(summary.idle?.reason, 'computer_offline');
  assert.equal(formatCoreTaskStatusLabelKey(summary), 'core_tasks_idle_computer_offline');
  assert.equal(coreTaskIdleCueKey(summary), 'core_tasks_idle_computer_offline');

  const critStale = projectCoreTaskCriterion({
    criterion: 'All HAP targets compile',
    state: 'pending',
    stale: true,
    observed_state: 'failed',
    observed_at: '2026-12-08T06:00:00Z'
  });
  assert.equal(critStale.effectiveState, 'expired');
  assert.equal(critStale.badgeKey, 'core_tasks_criterion_expired');
  assert.equal(critStale.readOnly, true);

  const critDropped = projectCoreTaskCriterion({
    criterion: 'Legacy endpoint',
    state: 'dropped',
    stale: true
  });
  assert.equal(critDropped.effectiveState, 'dropped');
  assert.equal(critDropped.badgeKey, 'core_tasks_criterion_dropped');
  assert.equal(critDropped.readOnly, true);

  // Hand-to-agent availability (#25556)
  assert.equal(offersCoreTaskHandOff('idle', '', []), true);
  assert.equal(offersCoreTaskHandOff('idle', '', [{ machine_id: 'm1', session_id: 's1', released_at: '2026-12-08T01:00:00Z' }]), true);
  assert.equal(hasActiveCoreTaskAgent([{ machine_id: 'm1', session_id: 's1' }]), true);
  assert.equal(offersCoreTaskHandOff('idle', '', [{ machine_id: 'm1', session_id: 's1' }]), false);
  assert.equal(offersCoreTaskHandOff('done', '2026-12-08T09:00:00Z', []), false);

  const msg = buildCoreTaskHandOffMessage('Build App', 'Check CI', 'Please investigate');
  assert.equal(msg, '[Task · Build App]\nCheck CI\n\nPlease investigate');
  assert.equal(formatCoreTaskContextTag('Build App'), '[Task · Build App]');

  const req = buildHandOffToExistingAgentRequest('mac/1', 'sess/2', 'task_9', msg, 'cmsg_1', 'assistant_a');
  assert.equal(req.method, 'POST');
  assert.equal(req.path, '/api/v1/sessions/mac%2F1/sess%2F2/messages');
  assert.equal(req.body.todo_id, 'task_9');
  assert.equal(req.body.text, msg);
  assert.equal(req.headers['X-Persona-Manager'], 'assistant_a');

  // Handoff row.raw JSON preserves notes & manager normalization (#25556)
  const handOffRaw = buildNewAgentHandOffRawJson('task_9', 'Fix bug', 'Run full test suite first', 'assistant_a');
  const handOffParsed = JSON.parse(handOffRaw);
  assert.equal(handOffParsed.id, 'task_9');
  assert.equal(handOffParsed.title, 'Fix bug');
  assert.equal(handOffParsed.notes, 'Run full test suite first');
  assert.equal(handOffParsed.manager, 'assistant_a');

  assert.deepEqual(buildTasksManagerHeaders('assistant_default', undefined, 'assistant_default'), { 'X-Persona-Manager': '' });
  assert.deepEqual(buildTasksManagerHeaders('__default__'), { 'X-Persona-Manager': '' });
  const existingDefaultReq = buildHandOffToExistingAgentRequest('mac-1', 's-1', 'task_9', 'hi', 'msg_1', 'assistant_default', 'assistant_default');
  assert.equal(existingDefaultReq.headers['X-Persona-Manager'], '');

  // Detail parser parses criteria + agents + idle + progress view cleanly
  const detail = parseCoreTaskDetailResponse({
    criteria: [{ criterion: 'Passes tests', state: 'met', observed_state: 'merged' }],
    view: { entry_count: 3 },
    task: {
      id: 'task_1',
      title: 'Ship Wave 40B',
      phase: 'idle',
      idle: { reason: 'stopped', since: '2026-12-08T07:00:00Z' },
      agents: [{ machine_id: 'mac-1', session_id: 's-1', launcher: 'codex' }],
      updated_at: '2026-12-08T07:00:00Z'
    }
  });
  assert.ok(detail);
  assert.equal(detail.criteria.length, 1);
  assert.equal(detail.agents.length, 1);
  assert.equal(detail.task.idle?.reason, 'stopped');
  assert.equal(detail.progressEntryCount, 3);
  assert.equal(criterionObservedStateLabelKey('merged'), 'core_tasks_observed_merged');
  assert.equal(criterionObservedStateLabelKey('not_in'), 'core_tasks_observed_not_in');

  // Split routing + direct-row routing + progress count (#25208, #25549)
  assert.equal(resolveSplitTodoSide({ isAgentTask: true }), 'core_tasks');
  assert.equal(resolveSplitTodoSide({ rowKind: 'task' }), 'core_tasks');
  assert.equal(resolveSplitTodoSide({ itemType: 'personal', isAgentTask: false }), 'personal_todos');
  assert.equal(resolveSplitTodoSide(undefined), 'core_tasks');
  assert.equal(resolveTodoRowSplitSide({ kind: 'task' }), 'core_tasks');
  assert.equal(resolveTodoRowSplitSide({ kind: 'todo', itemType: 'personal' }), 'personal_todos');
  assert.equal(resolveTodoRowSplitSide({ kind: 'todo', hasActiveAgent: true }), 'core_tasks');
  assert.equal(parseProgressEntryCount({ entry_count: 0 }), 0);
  assert.equal(parseProgressEntryCount({ entry_count: 4 }), 4);
  assert.equal(parseProgressEntryCount({}), undefined);
  assert.equal(resolveProgressNoNewKey(), 'progress_no_new_status');
});

// ── 2. Inbox Suggestion Failures, Embedded Item Backfill & External Entity Identity ────────

test('InboxSuggestionErrors decodes embedded item across 409/502/503/404/410 and maps codes', () => {
  const err503 = {
    status: 503,
    code: 'node_unreachable',
    rawBody: JSON.stringify({
      delivered: 'none',
      retryable: false,
      item: { id: 'inbox_1', done: true, suggestion: {} }
    })
  };
  assert.equal(extractEmbeddedInboxItem(err503, 'inbox_1')?.id, 'inbox_1');
  assert.equal(extractEmbeddedInboxItem(err503, 'other_id'), undefined);

  const outcome = parseInboxSuggestionFailure(err503, 'inbox_1', false);
  assert.equal(outcome.kind, 'failed');
  assert.equal(outcome.messageKey, 'inbox_error_node_unreachable_offline');
  assert.equal(shouldCloseSuggestionSheet(outcome), true);

  const err404Done = {
    status: 404,
    code: 'inbox_item_done',
    rawBody: JSON.stringify({ item: { id: 'inbox_1', done: true } })
  };
  const out404 = parseInboxSuggestionFailure(err404Done, 'inbox_1', false);
  assert.equal(out404.messageKey, 'inbox_error_item_done');
  assert.equal(isInboxRecordDone(out404.item), true);
  assert.equal(hasInboxCurrentSuggestion(out404.item), false);
  assert.equal(shouldCloseSuggestionSheet(out404), true);

  assert.equal(mapInboxSuggestionErrorKey('assistant_in_doubt'), 'inbox_error_assistant_in_doubt');
  assert.equal(mapInboxSuggestionErrorKey('conversation_busy'), 'inbox_error_conversation_busy');
  assert.equal(mapInboxSuggestionErrorKey('node_reconnecting'), 'inbox_error_node_reconnecting');
  assert.equal(mapInboxSuggestionErrorKey('node_unreachable', 'unknown'), 'inbox_error_node_unreachable');
  assert.equal(mapInboxSuggestionErrorKey('', '', 502), 'inbox_error_service_unavailable');
  assert.equal(mapInboxSuggestionErrorKey('', '', 410), 'inbox_error_item_unavailable');

  // Done fallback banner prioritizes error ahead of notice (#24028)
  const banner = resolveInboxFallbackBanner(true, false, 'Item done error', 'Old notice');
  assert.deepEqual(banner, { kind: 'error', text: 'Item done error', isError: true });
  const hiddenWhileSuggested = resolveInboxFallbackBanner(false, true, 'Err', 'Notice');
  assert.equal(hiddenWhileSuggested, null);
});

test('InboxSuggestionErrors formats external entity display and mail-thread grouping hint (#24291)', () => {
  // provider === 'mail' MUST win before kind === 'thread'
  assert.equal(entityKindIconKey('thread', 'mail'), 'mail');
  assert.equal(entityKindIconKey('thread', 'email'), 'mail');
  assert.equal(entityKindIconKey('thread', 'lark'), 'chat');
  assert.equal(entityKindIconKey('pull_request', 'gitlab'), 'merge');
  assert.equal(entityKindIconKey('pull_request', 'github'), 'pull_request');

  assert.equal(isMailThreadEntity('thread', 'mail'), true);
  assert.equal(isGenericProviderLabel('mail', 'mail'), true);
  assert.equal(isGenericProviderLabel('Work Inbox', 'mail'), false);

  const entities = parseExternalEntities([
    {
      kind: 'thread',
      provider: 'mail',
      name: 'Q4 Launch Review',
      label: 'mail',
      detail: 'alice@example.com · Re: Q4 Launch',
      external_ref: { provider: 'mail', channel: 'work', container: { kind: 'thread', id: 'th_99' } }
    }
  ]);
  assert.equal(entities.length, 1);
  const display = formatExternalEntityDisplay(entities[0]);
  assert.equal(display.iconKey, 'mail');
  assert.equal(display.name, 'Q4 Launch Review');
  assert.equal(display.detail, 'alice@example.com · Re: Q4 Launch');
  assert.equal(display.isMailThread, true);
  assert.equal(display.groupingHintKey, mailThreadGroupingHintKey());

  const hints = buildExternalEntityBindingHints(entities[0]);
  assert.deepEqual(hints, { label: 'Q4 Launch Review', detail: 'alice@example.com · Re: Q4 Launch' });
});

// ── 3. Settings v2 Graduation, Repositories & Skills, Governance ─────────────────────────

test('Settings v2 ignores retired opt-outs when tracking modified categories', () => {
  // Registry: Repositories & Skills added to Capabilities, saved_prompts in Skills, about_me in Memory
  const ctx = defaultPairedContext();
  const capIds = settingsV2CategoriesInGroup('capabilities', ctx).map((c) => c.id);
  assert.deepEqual(capIds, ['models', 'agents', 'repositories', 'skills', 'integrations']);

  const repoDest = resolveSettingsV2CategoryDestination('repositories', ctx);
  assert.equal(repoDest.page, 'v2_category:repositories');
  const skillDest = resolveSettingsV2CategoryDestination('skills', ctx);
  assert.equal(skillDest.page, 'v2_category:skills');

  const skillEntryIds = settingsV2EntriesInCategory('skills', ctx).map((e) => e.id);
  assert.ok(skillEntryIds.includes('skills'));
  assert.ok(skillEntryIds.includes('saved_prompts'));
  const memEntries = settingsV2EntriesInCategory('memory', ctx);
  const aboutMe = memEntries.find((e) => e.id === 'about_me');
  assert.ok(aboutMe);
  assert.equal(aboutMe.routePage, 'assistant');

  const searchAuton = searchSettingsV2('autonomous', ctx, (k) => k);
  assert.ok(searchAuton.entries.some((m) => m.entry.id === 'phone_agent_followup'));
  const searchRepos = searchSettingsV2('git', ctx, (k) => k);
  assert.ok(searchRepos.categories.some((c) => c.id === 'repositories'));

  const defaultMods = modifiedSettingsV2Categories(
    assistantSnapshotFromRecord({ settings_v2: false, tasks_kernel: true, orchestration_policy: 'guided', notes: '' }),
    {}
  );
  assert.equal(defaultMods.has('labs'), false);
  assert.equal(defaultMods.has('automation'), false);

  const customMods = modifiedSettingsV2Categories(
    assistantSnapshotFromRecord({
      tasks_kernel: false,
      orchestration_policy: 'autonomous',
      notes: 'Owner prefers concise summaries'
    }),
    {}
  );
  assert.equal(customMods.has('labs'), false);
  assert.equal(customMods.has('automation'), true);
  assert.equal(customMods.has('memory'), true);
});

test('Orchestration policy two tiers (#29028), prompt-slimming switches, manual mark as read, Repositories & Skills helpers', () => {
  assert.deepEqual(ORCHESTRATION_POLICY_TIERS, ['guided', 'autonomous']);
  // model_led stays parseable so an older hub's reply still shows the card, as Conservative.
  assert.equal(isKnownOrchestrationPolicy('model_led'), true);
  assert.equal(isKnownOrchestrationPolicy(' guided '), true);
  assert.equal(isKnownOrchestrationPolicy('bogus'), false);
  assert.equal(displayedOrchestrationPolicy('model_led'), 'guided');
  assert.equal(displayedOrchestrationPolicy('guided'), 'guided');
  assert.equal(displayedOrchestrationPolicy(''), 'guided');
  assert.equal(displayedOrchestrationPolicy(' autonomous '), 'autonomous');
  assert.equal(orchestrationPolicyTitleKey('guided'), 'orchestration_policy_guided');
  assert.equal(orchestrationPolicyTitleKey('model_led'), 'orchestration_policy_guided');
  assert.equal(orchestrationPolicyDescKey('autonomous'), 'orchestration_policy_desc_autonomous');
  assert.equal(orchestrationPolicyDescKey('model_led'), 'orchestration_policy_desc_guided');
  assert.equal(requiresAutonomousConfirmation('autonomous'), true);
  assert.equal(requiresAutonomousConfirmation('guided'), false);
  // Tapping the selected tier writes nothing, but an older hub on model_led can be moved to guided.
  assert.equal(orchestrationTierChangeNeeded('guided', 'guided'), false);
  assert.equal(orchestrationTierChangeNeeded('autonomous', 'autonomous'), false);
  assert.equal(orchestrationTierChangeNeeded('model_led', 'guided'), true);
  assert.equal(orchestrationTierChangeNeeded('guided', 'autonomous'), true);
  assert.deepEqual(buildOrchestrationPolicyPayload('autonomous', true), {
    orchestration_policy: 'autonomous',
    confirm_autonomous: true
  });
  assert.deepEqual(buildOrchestrationPolicyPayload('guided'), { orchestration_policy: 'guided' });
  assert.equal(isAutonomousConfirmationRequiredError(400, 'autonomous_confirmation_required'), true);

  // One-time notice after the hub moved model_led to guided; an older hub leaves the field out.
  assert.equal(hasModelLedRetiredNotice({ orchestration_policy: 'guided', orchestration_policy_notice: 'model_led_retired' }), true);
  assert.equal(hasModelLedRetiredNotice({ orchestration_policy: 'guided' }), false);
  assert.equal(hasModelLedRetiredNotice({ orchestration_policy_notice: 'other' }), false);
  assert.equal(hasModelLedRetiredNotice(undefined), false);

  // Prompt-slimming switches: hidden on an older hub, editable under the default tier, read-only when on under Autonomous.
  assert.deepEqual(promptSlimRows({ orchestration_policy: 'guided' }), []);
  assert.deepEqual(promptSlimRows(undefined), []);
  assert.deepEqual(
    promptSlimRows({ orchestration_policy: 'guided', prompt_runtime_slim: true, prompt_context_dedup: false, prompt_worker_slim: false }),
    [
      { field: 'prompt_runtime_slim', on: true, locked: false },
      { field: 'prompt_context_dedup', on: false, locked: false },
      { field: 'prompt_worker_slim', on: false, locked: false }
    ]
  );
  assert.deepEqual(
    promptSlimRows({ orchestration_policy: 'autonomous', prompt_runtime_slim: true, prompt_context_dedup: true, prompt_worker_slim: true })
      .map((row) => row.locked),
    [true, true, true]
  );
  // A hub from before the series lets a saved false win under Autonomous: that switch stays editable.
  assert.deepEqual(
    promptSlimRows({ orchestration_policy: 'autonomous', prompt_runtime_slim: true, prompt_worker_slim: false }),
    [
      { field: 'prompt_runtime_slim', on: true, locked: true },
      { field: 'prompt_worker_slim', on: false, locked: false }
    ]
  );
  // model_led on an older hub is shown as Conservative, so nothing is locked.
  assert.equal(promptSlimRows({ orchestration_policy: 'model_led', prompt_runtime_slim: true })[0].locked, false);
  assert.deepEqual(buildPromptSlimPayload('prompt_context_dedup', true), { prompt_context_dedup: true });
  assert.equal(promptSlimLabelKey('prompt_worker_slim'), 'orchestration_prompt_worker_slim');
  assert.equal(promptSlimHintKey('prompt_worker_slim'), 'orchestration_prompt_worker_slim_hint');

  const rs = parseReadSettingsResponse({ manual: true, can_write: false });
  assert.deepEqual(rs, { manual: true, can_write: false });
  assert.deepEqual(buildReadSettingsUpdatePayload(true), { manual: true });

  // Repositories
  const catalog = parseRepositoryCatalogResponse({
    manager: 'assistant_1',
    catalog_revision: 3,
    supports_repository_references: true,
    repositories: [
      {
        id: 'repo_1',
        provider: 'github',
        name: 'Persona',
        canonical_url: 'https://github.com/org/persona',
        aliases: ['core', 'app'],
        task_workflow: 'shared_branch',
        verification_status: 'verified'
      }
    ]
  });
  assert.equal(catalog.repositories.length, 1);
  assert.equal(repositoryVerificationBadgeKey(catalog.repositories[0]), 'repos_verified');
  assert.deepEqual(parseRepositoryAliases('core， app\ncore'), ['core', 'app']);
  assert.deepEqual(
    buildRepositorySavePayload({
      url: 'https://github.com/org/ref',
      saveAsReference: true,
      workflow: 'shared_branch'
    }),
    { url: 'https://github.com/org/ref', save_mode: 'reference', task_workflow: 'shared_branch' }
  );
  const providers = parseRepositoryProvidersResponse({ providers: [{ id: 'github', name: 'GitHub', builtin: true }] });
  assert.equal(providers[0].name, 'GitHub');
  const repoPrev = parseRepositoryPreviewResponse({
    name: 'Persona',
    provider_name: 'GitHub',
    identity: { provider: 'github', canonical_url: 'https://github.com/org/persona', path: 'org/persona' }
  });
  assert.equal(repoPrev?.provider, 'github');

  // Skills
  assert.equal(MAX_SKILL_IMPORT_ZIP_BYTES, 4 * 1024 * 1024);
  assert.equal(classifySkillSource('project · /app/.claude/skills').bucket, 'workspace');
  const cliSkills = parseCLISkillCatalogResponse({
    catalog_version: 2,
    complete: false,
    skills: [{ name: 'triage', description: 'Triage inbox', source: 'user · ~/.codex/skills/triage' }]
  });
  assert.equal(cliSkills.complete, false);
  assert.equal(cliSkills.skills[0].bucket, 'user');
  const shared = parseSharedSkillsInventoryResponse({ machine_id: 'm1', skills: [{ name: 'deploy' }] });
  assert.equal(shared.skills[0].name, 'deploy');
  const imp = parseSharedSkillImportResult({ status: 'preview', name: 'deploy', reference: 'ref_1' });
  assert.equal(imp?.reference, 'ref_1');

  // Skill import Go contract (skillImportInput with DisallowUnknownFields): exact keys & no machine_id
  const allowedKeys = new Set(['op', 'archive', 'reference', 'environment']);
  const previewReq = buildSkillImportPreviewPayload('ZIPBASE64==');
  assert.deepEqual(previewReq, { op: 'preview', archive: 'ZIPBASE64==' });
  assert.equal('machine_id' in previewReq, false);

  const installReq = buildSkillImportInstallPayload('ref_1', 'ZIPBASE64==', 'shared');
  assert.deepEqual(installReq, {
    op: 'install',
    reference: 'ref_1',
    archive: 'ZIPBASE64==',
    environment: 'shared'
  });
  assert.equal('machine_id' in installReq, false);

  const cancelReq = buildSkillImportRefOpPayload('cancel', 'ref_1', '');
  assert.deepEqual(cancelReq, { op: 'cancel', reference: 'ref_1' });
  assert.equal('archive' in cancelReq, false);

  const undoReq = buildSkillImportRefOpPayload('undo', 'ref_1', 'shared');
  assert.deepEqual(undoReq, { op: 'undo', reference: 'ref_1', environment: 'shared' });
  assert.equal('archive' in undoReq, false);

  for (const payload of [previewReq, installReq, cancelReq, undoReq]) {
    assert.equal('machine_id' in payload, false);
    for (const key of Object.keys(payload)) {
      assert.ok(allowedKeys.has(key), `Unexpected skillImportInput field: ${key}`);
    }
  }
});

test('Blocking defect & medium fix structural contracts hold across Harmony UI components', () => {
  const coreTasksViewSrc = readFileSync(path.join(ETS_ROOT, 'components/CoreTasksView.ets'), 'utf8');
  assert.match(coreTasksViewSrc, /row\.raw\s*=\s*buildNewAgentHandOffRawJson\(/);
  assert.match(coreTasksViewSrc, /directDetailOnly/);
  assert.match(coreTasksViewSrc, /this\.activeLocale\(\)/);
  assert.match(coreTasksViewSrc, /crit\.observed_state/);
  assert.match(coreTasksViewSrc, /parseProgressEntryCount/);
  assert.match(coreTasksViewSrc, /resolveProgressNoNewKey/);
  assert.match(coreTasksViewSrc, /setTextFieldFocused/);
  assert.match(coreTasksViewSrc, /owner\.repo\(\)\.call\(req\.path,\s*req\.method,\s*req\.body,\s*clientMsgId/);

  const todoPageSrc = readFileSync(path.join(ETS_ROOT, 'components/TodoWorkspacePage.ets'), 'utf8');
  assert.match(todoPageSrc, /resolveTodoRowSplitSide/);
  assert.match(todoPageSrc, /directDetailOnly:\s*!this\.list/);
  assert.equal(
    /applySplitRouteForRow\(\):\s*void\s*\{\s*if\s*\(\s*!this\.list\s*\|\|/.test(todoPageSrc),
    false,
    'applySplitRouteForRow must support list === false direct rows'
  );
  assert.equal(
    /isCoreTasksTabActive\(\):\s*boolean\s*\{\s*return\s+this\.list\s*&&/.test(todoPageSrc),
    false,
    'isCoreTasksTabActive must support list === false direct task rows'
  );

  const subpagesSrc = readFileSync(path.join(ETS_ROOT, 'components/SettingsV2Subpages.ets'), 'utf8');
  assert.match(subpagesSrc, /buildSkillImportPreviewPayload/);
  assert.match(subpagesSrc, /buildSkillImportInstallPayload/);
  assert.match(subpagesSrc, /buildSkillImportRefOpPayload/);
  assert.equal(subpagesSrc.includes('/api/v1/skills?machine_id='), false, 'GET /api/v1/skills must not append ?machine_id=');
  assert.equal(/Toggle\([\s\S]{0,180}\.accessibilityText\(/.test(subpagesSrc), true, 'Toggle must have .accessibilityText(...)');

  const settingsPageSrc = readFileSync(path.join(ETS_ROOT, 'components/SettingsPage.ets'), 'utf8');
  assert.match(settingsPageSrc, /SavedPromptsSheet\(/);
  assert.equal(settingsPageSrc.includes("onOpen('saved_prompts')"), false, 'SettingsPage must host SavedPromptsSheet locally instead of calling onOpen("saved_prompts")');

  const agentSettingsSrc = readFileSync(path.join(ETS_ROOT, 'components/PhoneAgentSettingsPage.ets'), 'utf8');
  // The model_led bundle is retired (#29028): no sheet, no route, no tier button.
  assert.equal(agentSettingsSrc.includes('model-led-bundle'), false);
  assert.equal(/ModelLedBundle/.test(agentSettingsSrc), false);
  assert.match(agentSettingsSrc, /promptSlimRows\(this\.form\.data\)/);
  assert.match(agentSettingsSrc, /hasModelLedRetiredNotice\(this\.form\.data\)/);
  assert.match(agentSettingsSrc, /@Monitor\('model\.assistantSettingsRevision'\)/);

  const inboxPageSrc = readFileSync(path.join(ETS_ROOT, 'components/InboxWorkspacePage.ets'), 'utf8');
  assert.match(inboxPageSrc, /setSuggestionInputFocused/);
});

// ── 4. 4-Locale Parity, Key Collision & ArkTS Safety Guards ─────────────────────────────

test('wave40_tasks_settings.json has exact 4-locale parity and zero collisions across all locales', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  let baseNames = null;
  for (const loc of locales) {
    const dir = path.join(RESOURCES_ROOT, loc, 'element');
    const seen = new Map();
    for (const file of readdirSync(dir)) {
      if (!file.endsWith('.json') || file === 'color.json' || file === 'float.json') continue;
      const parsed = JSON.parse(readFileSync(path.join(dir, file), 'utf8'));
      for (const entry of parsed.string || []) {
        assert.ok(entry.name && typeof entry.value === 'string' && entry.value.length > 0, `Invalid entry in ${loc}/${file}`);
        assert.equal(seen.has(entry.name), false, `Duplicate string key "${entry.name}" in ${loc}/${file}`);
        seen.set(entry.name, entry.value);
      }
    }
    const wave40 = JSON.parse(readFileSync(path.join(dir, 'wave40_tasks_settings.json'), 'utf8'));
    const names = (wave40.string || []).map((item) => item.name).sort();
    assert.ok(names.length >= 140, `Expected >=140 Wave 40 strings in ${loc}`);
    if (baseNames === null) {
      baseNames = names;
    } else {
      assert.deepEqual(names, baseNames, `Locale key mismatch in ${loc}/element/wave40_tasks_settings.json`);
    }
  }
});

test('Owned Harmony files respect zero hex colors, zero /api/v1/todos in Core Tasks, and safe throws', () => {
  const ownedEts = [
    'core/TaskIdleReason.ts',
    'core/InboxSuggestionErrors.ts',
    'core/TasksKernel.ts',
    'core/LabsSettings.ts',
    'core/SettingsV2Registry.ts',
    'models/SettingsV2State.ets',
    'models/TodoWorkspace.ets',
    'models/InboxWorkspace.ets',
    'components/TodoDecisionsSection.ets',
    'components/PhoneTodoDetailForm.ets',
    'components/CoreTasksView.ets',
    'components/TodoWorkspacePage.ets',
    'components/InboxWorkspacePage.ets',
    'components/SettingsV2Subpages.ets',
    'components/LabsSettingsPage.ets',
    'components/PhoneAgentSettingsPage.ets',
    'components/SettingsV2View.ets',
    'components/SettingsPage.ets'
  ];

  for (const rel of ownedEts) {
    const content = readFileSync(path.join(ETS_ROOT, rel), 'utf8');
    // Zero hex color literals (#RGB/#RRGGBB/#AARRGGBB in string quotes)
    assert.equal(/['"]#[0-9a-fA-F]{3,8}['"]/.test(content), false, `Found hex color literal in ${rel}`);
    // ArkTS throw must construct Error (or HttpFailure subclass)
    assert.equal(/\bthrow\s+(?!new\s+(?:Error|HttpFailure)\b|err\b|error\b|\()[a-zA-Z0-9_'"]/.test(content), false, `Non-Error throw in ${rel}`);
  }

  const tasksKernelSrc = readFileSync(path.join(ETS_ROOT, 'core/TasksKernel.ts'), 'utf8');
  assert.equal(tasksKernelSrc.includes('/api/v1/todos'), false, 'TasksKernel.ts must not reference /api/v1/todos');

  const coreTasksViewSrc = readFileSync(path.join(ETS_ROOT, 'components/CoreTasksView.ets'), 'utf8');
  assert.equal(coreTasksViewSrc.includes('/api/v1/todos'), false, 'CoreTasksView.ets must not reference /api/v1/todos');
  assert.equal(coreTasksViewSrc.includes('JSON.stringify'), false, 'CoreTasksView.ets must not use JSON.stringify');

  const subpagesSrc = readFileSync(path.join(ETS_ROOT, 'components/SettingsV2Subpages.ets'), 'utf8');
  assert.equal(subpagesSrc.includes('JSON.stringify'), false, 'SettingsV2Subpages.ets must not use JSON.stringify');
});
