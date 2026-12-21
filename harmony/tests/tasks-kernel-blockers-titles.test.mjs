import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

import {
  activeCoreTaskGates,
  blockerTargetStatusLabelKey,
  buildCoreTaskAddGateRequest,
  buildCoreTaskRemoveGateRequest,
  buildCoreTaskSatisfyGateRequest,
  canSubmitBlockerInput,
  CAPABILITY_MODULE_PERSONAL_TODOS,
  CAPABILITY_MODULES,
  filterBlockerTaskCandidates,
  formatCoreTaskWaitSummary,
  formatPullRequestBlockerName,
  hasPersonalTodosModule,
  parseCoreTaskDetailResponse,
  parseCoreTaskSummary,
  resolveSplitTodoSide,
  resolveTodoRowSplitSide,
  safePullRequestBlockerUrl,
  TASKS_KERNEL_GATE_KINDS
} from '../entry/src/main/ets/core/TasksKernel.ts';

const TESTS_DIR = path.dirname(fileURLToPath(import.meta.url));
const ETS_ROOT = path.resolve(TESTS_DIR, '../entry/src/main/ets');
const RES_ROOT = path.resolve(TESTS_DIR, '../entry/src/main/resources');

function readLocaleMap(locale) {
  const file = path.join(RES_ROOT, locale, 'element/todo_scope_tasks_kernel.json');
  const parsed = JSON.parse(readFileSync(file, 'utf8'));
  const map = new Map();
  for (const entry of parsed.string || []) {
    map.set(entry.name, entry.value);
  }
  return map;
}

// ── 1. Detail parsing, Blocked by / Blocks & Gate write builders (#26775 Req 1) ──────────

test('TasksKernel parses blocker target_title/target_status, blocks dependents, and builds gate mutation requests', () => {
  const detail = parseCoreTaskDetailResponse({
    task: {
      id: 'todo_report',
      manager: 'assistant',
      title: 'Generate weekly report',
      notes: 'Wait for data prep',
      phase: 'waiting',
      updated_at: '2026-12-09T10:00:00Z',
      created_at: '2026-12-09T09:00:00Z',
      quiet: false,
      wait: {
        kind: 'dependency',
        blocked_by: [
          { id: 'todo_prep', title: 'Organize the test data' },
          { id: 'todo_prep', title: 'Duplicate ignored' }
        ]
      }
    },
    gates: [
      { id: 'g_task', kind: 'todo_done', target: 'todo_prep', state: 'active', target_title: 'Organize the test data', target_status: 'open' },
      { id: 'g_deleted', kind: 'todo_done', target: 'todo_gone', state: 'active' },
      { id: 'g_pr', kind: 'pr_merged', target: 'https://example.com/org/repo/pull/42', state: 'active' },
      { id: 'g_manual', kind: 'manual_wait', target: 'Legal sign-off', state: 'active' },
      { id: 'g_old', kind: 'todo_done', target: 'todo_old', state: 'satisfied', target_title: 'Already done', target_status: 'done' }
    ],
    blocks: [
      { id: 'todo_publish', title: 'Publish summary' },
      { id: 'todo_publish', title: 'Duplicate' },
      { id: 'todo_empty', title: '   ' },
      { id: 'todo_notify', title: 'Notify team' }
    ]
  });

  assert.ok(detail);
  assert.deepEqual(detail.task.wait?.blocked_by, [{ id: 'todo_prep', title: 'Organize the test data' }]);
  assert.equal(detail.gates.length, 5);
  assert.equal(detail.gates[0].target_title, 'Organize the test data');
  assert.equal(detail.gates[0].target_status, 'open');
  assert.equal(detail.gates[1].target_title, undefined);
  assert.equal(detail.gates[1].target_status, undefined);
  assert.deepEqual(detail.blocks, [
    { id: 'todo_publish', title: 'Publish summary' },
    { id: 'todo_notify', title: 'Notify team' }
  ]);

  const active = activeCoreTaskGates(detail.gates);
  assert.deepEqual(active.map((g) => g.id), ['g_task', 'g_deleted', 'g_pr', 'g_manual']);

  assert.equal(blockerTargetStatusLabelKey('open'), 'core_tasks_blocker_status_open');
  assert.equal(blockerTargetStatusLabelKey('done'), 'core_tasks_phase_done');
  assert.equal(blockerTargetStatusLabelKey('cancelled'), 'core_tasks_phase_cancelled');
  assert.equal(blockerTargetStatusLabelKey(undefined), 'core_tasks_blocker_status_open');

  assert.equal(formatPullRequestBlockerName('https://example.com/org/repo/pull/42'), 'org/repo#42');
  assert.equal(formatPullRequestBlockerName('https://example.com/org/repo/-/merge_requests/18'), 'org/repo#18');
  assert.equal(formatPullRequestBlockerName('https://example.com/custom/review'), 'https://example.com/custom/review');
  assert.equal(safePullRequestBlockerUrl('https://example.com/org/repo/pull/42'), 'https://example.com/org/repo/pull/42');
  assert.equal(safePullRequestBlockerUrl('http://example.com/org/repo/pull/42'), '');
  assert.equal(canSubmitBlockerInput('pr_merged', 'http://example.com/org/repo/pull/42'), false);
  assert.equal(safePullRequestBlockerUrl('javascript:alert(1)'), '');
  assert.equal(safePullRequestBlockerUrl('not-a-url'), '');

  const addReq = buildCoreTaskAddGateRequest('task/1', { kind: 'todo_done', target: ' todo_prep ' }, 'work');
  assert.equal(addReq.method, 'POST');
  assert.equal(addReq.path, '/api/v1/tasks/task%2F1/gates');
  assert.equal(addReq.headers['X-Persona-Manager'], 'work');
  assert.deepEqual(addReq.body, { kind: 'todo_done', target: 'todo_prep' });

  const satReq = buildCoreTaskSatisfyGateRequest('task/1', 'g/1', 'work');
  assert.equal(satReq.method, 'POST');
  assert.equal(satReq.path, '/api/v1/tasks/task%2F1/gates/g%2F1/satisfy');
  assert.equal(satReq.headers['X-Persona-Manager'], 'work');

  const rmReq = buildCoreTaskRemoveGateRequest('task/1', 'g/1', 'work');
  assert.equal(rmReq.method, 'DELETE');
  assert.equal(rmReq.path, '/api/v1/tasks/task%2F1/gates/g%2F1');
  assert.equal(rmReq.headers['X-Persona-Manager'], 'work');
});

// ── 2. List row wait summary formatting (#26775 Req 2) ───────────────────────────────────

test('List wait line renders Blocked by <title> (+N more), falls back to reason, then Waiting on prerequisite', () => {
  const en = readLocaleMap('en_US');
  const zh = readLocaleMap('zh_CN');
  const ja = readLocaleMap('ja_JP');
  const trEn = (k) => en.get(k) || k;
  const trZh = (k) => zh.get(k) || k;
  const trJa = (k) => ja.get(k) || k;

  const singleRow = parseCoreTaskSummary({
    id: 't1',
    manager: 'assistant',
    title: 'Generate report',
    phase: 'waiting',
    updated_at: '2026-12-09T10:00:00Z',
    wait: {
      kind: 'dependency',
      reason: 'Fallback reason',
      blocked_by: [{ id: 'todo_prep', title: 'Organize the test data' }]
    }
  });
  assert.ok(singleRow?.wait);
  assert.equal(formatCoreTaskWaitSummary(singleRow.wait, trEn), 'Blocked by Organize the test data');
  assert.equal(formatCoreTaskWaitSummary(singleRow.wait, trZh), '被「Organize the test data」阻塞');
  assert.equal(formatCoreTaskWaitSummary(singleRow.wait, trJa), '「Organize the test data」にブロックされています');

  const multiRow = parseCoreTaskSummary({
    id: 't2',
    manager: 'assistant',
    title: 'Ship release',
    phase: 'waiting',
    updated_at: '2026-12-09T10:00:00Z',
    wait: {
      kind: 'dependency',
      blocked_by: [
        { id: 'a', title: 'Prep data' },
        { id: 'b', title: 'Run audit' },
        { id: 'c', title: 'Sign off' }
      ]
    }
  });
  assert.equal(formatCoreTaskWaitSummary(multiRow?.wait, trEn), 'Blocked by Prep data (+2 more)');
  assert.equal(formatCoreTaskWaitSummary(multiRow?.wait, trZh), '被「Prep data」阻塞（另有 2 项）');
  assert.equal(formatCoreTaskWaitSummary(multiRow?.wait, trJa), '「Prep data」ほか 2 件にブロックされています');

  const reasonFallback = parseCoreTaskSummary({
    id: 't3',
    manager: 'assistant',
    title: 'Deploy',
    phase: 'waiting',
    updated_at: '2026-12-09T10:00:00Z',
    wait: {
      kind: 'dependency',
      reason: 'Waiting for staging window',
      blocked_by: [{ id: 'x', title: '   ' }]
    }
  });
  assert.equal(formatCoreTaskWaitSummary(reasonFallback?.wait, trEn), 'Waiting for staging window');

  const kindFallback = parseCoreTaskSummary({
    id: 't4',
    manager: 'assistant',
    title: 'Verify',
    phase: 'waiting',
    updated_at: '2026-12-09T10:00:00Z',
    wait: { kind: 'dependency' }
  });
  const depTextEn = formatCoreTaskWaitSummary(kindFallback?.wait, trEn);
  assert.equal(depTextEn, 'Waiting on prerequisite');
  assert.equal(/gate/i.test(depTextEn), false);
  assert.equal(formatCoreTaskWaitSummary(kindFallback?.wait, trZh), '等待前置任务');
  assert.equal(formatCoreTaskWaitSummary(kindFallback?.wait, trJa), '前提タスク待ち');
});

// ── 3. Add blocker candidate picker & input validation (#26775 Req 3) ────────────────────

test('Add blocker filters open tasks by title, excludes self/existing/terminal, and validates PR/manual inputs', () => {
  assert.deepEqual([...TASKS_KERNEL_GATE_KINDS], ['todo_done', 'pr_merged', 'manual_wait']);

  const loaded = [
    { id: 'self', manager: 'a', title: 'Generate report', phase: 'waiting', rawPhase: 'waiting', updated_at: '' },
    { id: 'already', manager: 'a', title: 'Organize the test data', phase: 'idle', rawPhase: 'idle', updated_at: '' },
    { id: 'done_task', manager: 'a', title: 'Closed task', phase: 'done', rawPhase: 'done', updated_at: '' },
    { id: 'cancelled_task', manager: 'a', title: 'Cancelled task', phase: 'cancelled', rawPhase: 'cancelled', updated_at: '' },
    { id: 'blank_title', manager: 'a', title: '   ', phase: 'idle', rawPhase: 'idle', updated_at: '' },
    { id: 'open_1', manager: 'a', title: 'Release check', phase: 'idle', rawPhase: 'idle', updated_at: '' },
    { id: 'open_2', manager: 'a', title: 'Prepare release notes', phase: 'working', rawPhase: 'working', updated_at: '' }
  ];
  const found = [
    { id: 'open_2', manager: 'a', title: 'Prepare release notes', phase: 'working', rawPhase: 'working', updated_at: '' },
    { id: 'remote_1', manager: 'a', title: 'Remote release signoff', phase: 'idle', rawPhase: 'idle', updated_at: '' }
  ];
  const activeGates = [
    { id: 'g1', kind: 'todo_done', target: 'already', state: 'active', target_title: 'Organize the test data' }
  ];

  const allMatches = filterBlockerTaskCandidates({
    loaded,
    query: '',
    currentTaskId: 'self',
    activeGates
  });
  assert.deepEqual(allMatches.map((t) => t.id), ['open_1', 'open_2']);

  const searched = filterBlockerTaskCandidates({
    loaded,
    found,
    query: 'release',
    currentTaskId: 'self',
    activeGates
  });
  assert.deepEqual(searched.map((t) => t.id), ['open_1', 'open_2', 'remote_1']);

  assert.equal(canSubmitBlockerInput('pr_merged', 'https://example.com/org/repo/pull/9'), true);
  assert.equal(canSubmitBlockerInput('pr_merged', 'not-a-link'), false);
  assert.equal(canSubmitBlockerInput('pr_merged', '   '), false);
  assert.equal(canSubmitBlockerInput('manual_wait', 'Design sign-off'), true);
  assert.equal(canSubmitBlockerInput('manual_wait', '  '), false);
  assert.equal(canSubmitBlockerInput('todo_done', 'raw_task_id'), false);
});

// ── 4. Single-home routing when module.personal-todos is off (#26775 Req 4) ──────────────

test('Single-home routing keeps every to-do in Core Tasks while module.personal-todos is off', () => {
  // Roster authoritative module_features without module.personal-todos overrides hub features
  assert.equal(hasPersonalTodosModule({
    features: [CAPABILITY_MODULES, CAPABILITY_MODULE_PERSONAL_TODOS],
    roster: [
      { id: 'assistant', online: true, tasks_contracts_v1: true, module_features: [CAPABILITY_MODULES] }
    ],
    defaultManager: 'assistant',
    targetManager: 'assistant'
  }), false);

  // Roster advertises module.personal-todos -> enabled
  assert.equal(hasPersonalTodosModule({
    features: [],
    roster: [
      { id: 'assistant', online: true, tasks_contracts_v1: true, module_features: [CAPABILITY_MODULES, CAPABILITY_MODULE_PERSONAL_TODOS] }
    ],
    defaultManager: 'assistant',
    targetManager: 'assistant'
  }), true);

  // Default manager falls back to hub features when roster omits module_features
  assert.equal(hasPersonalTodosModule({
    features: [CAPABILITY_MODULE_PERSONAL_TODOS],
    roster: [{ id: 'assistant', online: true, tasks_contracts_v1: true }],
    defaultManager: 'assistant',
    targetManager: 'assistant'
  }), true);

  // Non-default manager without module_features does not inherit default hub features
  assert.equal(hasPersonalTodosModule({
    features: [CAPABILITY_MODULE_PERSONAL_TODOS],
    roster: [{ id: 'work', online: true, tasks_contracts_v1: true }],
    defaultManager: 'assistant',
    targetManager: 'work'
  }), false);

  // When Personal To-dos is OFF, even personal items and loadedSide='personal_todos' route to core_tasks
  assert.equal(resolveSplitTodoSide({ itemType: 'personal', isAgentTask: false }, false), 'core_tasks');
  assert.equal(resolveTodoRowSplitSide({ kind: 'todo', itemType: 'personal', isAgentTask: false }, 'personal_todos', false), 'core_tasks');

  // When Personal To-dos is ON, split routing still sends personal items to personal_todos and tasks to core_tasks
  assert.equal(resolveSplitTodoSide({ itemType: 'personal', isAgentTask: false }, true), 'personal_todos');
  assert.equal(resolveSplitTodoSide({ itemType: 'task', isAgentTask: true }, true), 'core_tasks');
  assert.equal(resolveTodoRowSplitSide({ kind: 'todo', itemType: 'personal' }, 'personal_todos', true), 'personal_todos');
});

// ── 5. Tri-locale copy cleanup, 4-locale parity & Harmony UI structural contracts ────────

test('Tri-locale strings drop retired Labs copy, use blocker wording, and keep strict 4-locale parity with zero collisions', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const placeholdersOf = (text) => Array.from(new Set([...text.matchAll(/\{[^}]+\}/g)].map((m) => m[0]))).sort();

  const maps = new Map();
  let baseKeys = null;
  for (const loc of locales) {
    const file = path.join(RES_ROOT, loc, 'element/todo_scope_tasks_kernel.json');
    const json = JSON.parse(readFileSync(file, 'utf8'));
    assert.ok(Array.isArray(json.string));
    const names = json.string.map((e) => e.name);
    assert.equal(new Set(names).size, names.length, `${loc}: duplicate keys inside todo_scope_tasks_kernel.json`);
    const map = new Map();
    for (const e of json.string) {
      assert.ok(typeof e.value === 'string' && e.value.trim().length > 0, `${loc}: empty value for ${e.name}`);
      map.set(e.name, e.value);
    }
    maps.set(loc, map);
    const sorted = [...names].sort();
    if (baseKeys === null) baseKeys = sorted;
    else assert.deepEqual(sorted, baseKeys, `${loc}: key mismatch vs base`);

    // Zero collisions with sibling resource files
    const dir = path.join(RES_ROOT, loc, 'element');
    for (const sibling of readdirSync(dir)) {
      if (sibling === 'todo_scope_tasks_kernel.json' || !sibling.endsWith('.json') || sibling === 'color.json' || sibling === 'float.json') continue;
      const other = JSON.parse(readFileSync(path.join(dir, sibling), 'utf8')).string || [];
      const dupes = other.filter((e) => map.has(e.name)).map((e) => e.name);
      assert.deepEqual(dupes, [], `${loc}: key collision with ${sibling}: ${dupes.join(', ')}`);
    }
  }

  const baseMap = maps.get('base');
  for (const loc of locales) {
    const m = maps.get(loc);
    for (const key of baseKeys) {
      assert.deepEqual(placeholdersOf(m.get(key)), placeholdersOf(baseMap.get(key)), `${loc}: placeholder mismatch for ${key}`);
    }
  }

  // Requirement 5: no "gates" / "门禁" / "ゲート" in core_tasks_empty_select_body
  assert.match(maps.get('base').get('core_tasks_empty_select_body'), /\bblockers\b/i);
  assert.equal(/\bgates?\b/i.test(maps.get('base').get('core_tasks_empty_select_body')), false);
  assert.equal(/\bgates?\b/i.test(maps.get('en_US').get('core_tasks_empty_select_body')), false);
  assert.ok(maps.get('zh_CN').get('core_tasks_empty_select_body').includes('阻塞项'));
  assert.equal(maps.get('zh_CN').get('core_tasks_empty_select_body').includes('门禁'), false);
  assert.ok(maps.get('ja_JP').get('core_tasks_empty_select_body').includes('ブロック元'));
  assert.equal(maps.get('ja_JP').get('core_tasks_empty_select_body').includes('ゲート'), false);

  for (const loc of locales) {
    const settings = JSON.parse(readFileSync(path.join(RES_ROOT, loc, 'element/wave40_tasks_settings.json'), 'utf8'));
    const keys = [...maps.get(loc).keys(), ...settings.string.map(entry => entry.name)];
    assert.deepEqual(keys.filter(key => key.startsWith('labs_tasks_kernel_')), [], loc);
  }
});

test('CoreTasksView.ets and TodoWorkspacePage.ets satisfy #26775 UI, routing, and design-system contracts', () => {
  const coreTasksSrc = readFileSync(path.join(ETS_ROOT, 'components/CoreTasksView.ets'), 'utf8');
  const todoPageSrc = readFileSync(path.join(ETS_ROOT, 'components/TodoWorkspacePage.ets'), 'utf8');
  const workspaceSrc = readFileSync(path.join(ETS_ROOT, 'models/TodoWorkspace.ets'), 'utf8');
  const tasksKernelSrc = readFileSync(path.join(ETS_ROOT, 'core/TasksKernel.ts'), 'utf8');

  // Raw gate rendering completely removed
  assert.equal(coreTasksSrc.includes("gate.kind + ': ' + gate.target"), false, 'Raw gate kind:target rendering must be removed');

  // Blocked by & Blocks sections and Add Blocker sheet wired
  assert.match(coreTasksSrc, /@Builder blockedBySection\(/);
  assert.match(coreTasksSrc, /@Builder blocksSection\(/);
  assert.match(coreTasksSrc, /@Builder addBlockerSheet\(/);
  assert.match(coreTasksSrc, /formatCoreTaskWaitSummary\(/);
  assert.match(coreTasksSrc, /core_tasks_blocker_task_missing/);
  assert.match(coreTasksSrc, /formatPullRequestBlockerName\(/);
  assert.match(coreTasksSrc, /safePullRequestBlockerUrl\(/);
  assert.match(coreTasksSrc, /if\s*\(gate\.kind\s*===\s*'manual_wait'\)\s*\{[\s\S]*?core_tasks_blocker_mark_done/);
  assert.match(coreTasksSrc, /core_tasks_blocker_remove/);
  assert.match(coreTasksSrc, /this\.openTaskById\(gate\.target,\s*d\.task\.manager\)/);
  assert.match(coreTasksSrc, /this\.openTaskById\(dep\.id,\s*d\.task\.manager\)/);
  assert.match(coreTasksSrc, /filterBlockerTaskCandidates\(/);

  // Single-home routing wired in TodoWorkspacePage.ets
  assert.match(todoPageSrc, /todoWorkspaceSource\(this\.model, this\.row\?\.manager\) === 'personal_todos'/);
  assert.match(todoPageSrc, /personalTodosEnabled\(\)/);
  assert.match(workspaceSrc, /module_features:\s*Wire\.has\(data,\s*'module_features'\)/);
  assert.match(todoPageSrc, /if\s*\(this\.list\s*&&\s*this\.coreTasksSwitcherEnabled\(\)\s*&&\s*this\.personalTodosEnabled\(\)\)/);
  assert.match(todoPageSrc, /if\s*\(this\.personalTodosEnabled\(\)\s*&&\s*!this\.list/);

  // Design system & isolation invariants
  assert.equal(/#[0-9a-fA-F]{3,8}\b/.test(coreTasksSrc), false, 'CoreTasksView.ets must have zero hex literals');
  assert.equal(/JSON\.stringify/.test(coreTasksSrc), false, 'CoreTasksView.ets must have zero JSON.stringify');
  assert.equal(/\/api\/v1\/todos/.test(coreTasksSrc), false, 'CoreTasksView.ets must never call /api/v1/todos');
  assert.equal(/\/api\/v1\/todos/.test(tasksKernelSrc), false, 'TasksKernel.ts must never call /api/v1/todos');
});
