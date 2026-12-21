import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import test from 'node:test';
import { resolveArkTSImport } from './support/arkts-import.mjs';

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.includes('/entry/src/main/ets/') && specifier.startsWith('.')) {
      return resolveArkTSImport(specifier, context.parentURL);
    }
    return next(specifier, context);
  },
});

const {
  secondaryAction, secondaryActionKey, secondaryActions, secondaryPlacementLayout, secondaryPlacementPatch,
  secondaryPlacementReset, secondaryPlacementRows, secondaryPlacementSections, secondarySectionLabel, showDirectionBadges,
} = await import('../entry/src/main/ets/core/SecondaryPlacements.ts');
const { placementMovePatch } = await import('../entry/src/main/ets/core/UIPlacementProjection.ts');

const owner = { kind: 'hub_public', hub_scope: 'example-hub', manager_id: 'example-manager' };
const groups = ['sidebar', 'inbox', 'tasks', 'agents', 'terminal', 'files'];
const windows = ['compact', 'regular'];
const sections = groups.flatMap(secondaryPlacementSections);
const nativeDefaults = [
  ['sidebarConversations', 'core/navigation.sidebar-conversations', '', ''],
  ['inboxList', 'core/inbox.list-toolbar', 'filters search folders source-scopes history history-refresh selection-actions', ''],
  ['inboxDetail', 'core/inbox.detail-toolbar', 'create-todo hand-off detail-status reply-quote', ''],
  ['taskBoard', 'core/tasks.board-toolbar', 'board-find open-detail', ''],
  ['taskDetail', 'core/tasks.detail-toolbar', 'done-check quiet delete open-deliverables handoff', ''],
  ['agentDirectory', 'core/agents.directory-actions', 'directory-filters directory-grouping directory-new-agent',
    'directory-search directory-style directory-new-in-group directory-group-actions'],
  ['agentRow', 'core/agents.row-menu', '', 'row-seen row-pin row-rename row-mute row-close row-delete'],
  ['worktree', 'core/agents.worktree-actions', '', 'worktree-open worktree-new-agent worktree-new-child worktree-rename worktree-copy-name worktree-copy-path worktree-parent worktree-delete worktree-close-space'],
  ['agentHistory', 'core/agents.history-actions', 'history-filter history-restore', ''],
  ['terminal', 'core/terminal.history-and-pane-actions', 'new history rename-tab close-tab shortcuts', ''],
  ['filePreview', 'core/files.preview-toolbar', 'view-mode edit preview-port archive-entry-download archive-filter', ''],
  ['fileBrowser', 'core/files.browser-toolbar', '', 'hidden-files new-folder new-text upload open download rename move copy-to copy-path delete'],
  ['workspaceTabs', 'core/files.workspace-tabs', 'git-history', 'workspace-browser workspace-git git-refresh'],
];

function defaults(region, pinned, more) {
  const actionIDs = value => value.split(' ').filter(Boolean).map(action => region.split('.')[0] + '.' + action);
  return [...actionIDs(pinned).map(id => [id, 'pinned']), ...actionIDs(more).map(id => [id, 'more'])];
}

function windowDefaults(region, pinned, more, form) {
  if (region === 'core/navigation.sidebar-conversations') {
    return [['core/navigation.conversation-row-direction-badge', 'hidden']];
  }
  if (form === 'regular' && region === 'core/agents.directory-actions') {
    return defaults(region, 'directory-filters directory-search directory-new-agent',
      'directory-grouping directory-new-in-group directory-group-actions');
  }
  if (form === 'regular' && region === 'core/files.workspace-tabs') {
    return defaults(region, 'workspace-browser workspace-git git-history', 'git-refresh');
  }
  return defaults(region, pinned, more);
}

const recommendation = {
  digest: 'recommendation',
  baseline: nativeDefaults.flatMap(([, region_id, pinned, more]) => windows.map(form => ({
    scope: 'harmony:' + form, region_id,
    entries: windowDefaults(region_id, pinned, more, form).map(([id, visibility]) => ({ id, visibility, binding: { hosts: ['harmony'] } })),
  }))),
};

function read(overrides = [], baseline = recommendation.baseline) {
  return { layout: { owner, revision: 'session-revision', baseline, overrides }, recommendation };
}

test('every native secondary region has the shipped default positions in both window classes', () => {
  assert.deepEqual(sections, nativeDefaults.map(([section]) => section));
  const legacyWeb = recommendation.baseline.filter(bucket => bucket.scope === 'harmony:compact').map(bucket => ({
    ...bucket, scope: 'global', entries: bucket.entries.map(entry => ({ ...entry, binding: { hosts: ['web'] } })),
  }));
  for (const [section, region, pinned, more] of nativeDefaults) {
    for (const form of windows) {
      const expected = new Map(windowDefaults(region, pinned, more, form));
      for (const snapshot of [undefined, read(), read([], legacyWeb)]) {
        const layout = secondaryPlacementLayout(snapshot, form, section);
        assert.deepEqual(layout.visibility, expected, section + ' ' + form);
        const native = [...expected].reverse().map(([id]) => secondaryAction(id, 'Native action'));
        assert.deepEqual(secondaryActions(layout, 'pinned', native), native.filter(item => expected.get(item.id) === 'pinned'));
        assert.deepEqual(secondaryActions(layout, 'more', native), native.filter(item => expected.get(item.id) === 'more'));
        const rows = secondaryPlacementRows(snapshot, form, snapshot ? 'ready' : 'legacy', section);
        assert.deepEqual(new Map(rows.map(row => [row.id, row.visibility])), expected);
        assert.equal(rows.every(row => row.canEdit === Boolean(snapshot)), true);
        assert.equal(rows.every(row => !row.canRestore), true);
      }
    }
  }
});

test('direction icons require an accepted inline choice in the active window', () => {
  const section = 'sidebarConversations';
  const region_id = 'core/navigation.sidebar-conversations';
  const id = 'core/navigation.conversation-row-direction-badge';
  const webOnly = [{ scope: 'global', region_id, entries: [{ id, binding: { hosts: ['web'] }, visibility: 'pinned' }] }];
  const upgraded = read([], webOnly);
  for (const form of windows) {
    const target = { scope: 'harmony:' + form, region_id, id };
    const pin = { scope: target.scope, region_id, entries: [{ id, visibility: 'pinned' }] };
    const enabled = read([pin]);
    const oldHub = { ...enabled, recommendation: { digest: 'old', baseline: [] } };
    for (const snapshot of [undefined, read(), upgraded, oldHub]) {
      assert.equal(secondaryPlacementLayout(snapshot, form, section).visibility.get(id), 'hidden');
      assert.equal(showDirectionBadges(snapshot, form, true), false);
    }
    assert.equal(secondaryPlacementRows(oldHub, form, 'ready', section)[0].canEdit, false);
    const patch = secondaryPlacementPatch(upgraded, form, section, id, 'pinned');
    assert.equal(patch.operations[0].op, 'adopt_recommendation');
    assert.deepEqual(patch.operations.at(-1), { op: 'set_visibility', target, visibility: 'pinned' });
    assert.equal(showDirectionBadges(enabled, form, false), false);
    assert.equal(showDirectionBadges(read([{ ...pin, entries: [{ id, visibility: 'more' }] }]), form, true), false);
    for (const current of windows) {
      assert.equal(showDirectionBadges(enabled, current, true), current === form);
    }
  }
});

test('every migrated region uses accepted order and drops hidden, unavailable and unregistered actions', () => {
  for (const [section, region, pinned, more] of nativeDefaults) {
    const ids = [...windowDefaults(region, pinned, more, 'compact')].map(([id]) => id);
    const visible = ids.slice(0, 2);
    const local = ids.map(id => secondaryAction(id, 'Local label'));
    const scope = 'harmony:compact';
    const overrides = [{
      scope, region_id: region, order: visible.slice().reverse(),
      entries: ids.map(id => ({ id, visibility: visible.includes(id) ? 'pinned' : 'hidden' })),
    }];
    const compact = secondaryPlacementLayout(read(overrides), 'compact', section);
    assert.deepEqual(secondaryActions(compact, 'pinned', local).map(item => item.id), visible.slice().reverse(), section);
    const rows = secondaryPlacementRows(read(overrides), 'compact', 'ready', section);
    const shown = rows.filter(row => row.visibility === 'pinned');
    assert.deepEqual(shown.map(row => row.id), visible.slice().reverse());
    assert.ok(rows.filter(row => row.visibility === 'hidden').every(row => !row.moveUp && !row.moveDown));
    if (shown.length === 2) {
      assert.deepEqual(placementMovePatch(read(overrides), 'compact', shown[0], 1).operations, [
        { op: 'move_before', target: { scope, region_id: region, id: shown[1].id }, before_id: shown[0].id }
      ]);
    }
    assert.deepEqual(secondaryActions(compact, 'more', local), [], section);
    const regular = secondaryPlacementLayout(read(overrides), 'regular', section);
    assert.deepEqual(regular.visibility, new Map(windowDefaults(region, pinned, more, 'regular')), section);

    overrides[0].entries.forEach(entry => { entry.visibility = 'hidden'; });
    const hidden = secondaryPlacementLayout(read(overrides), 'compact', section);
    assert.deepEqual(secondaryActions(hidden, 'pinned', local), [], section);
    assert.deepEqual(secondaryActions(hidden, 'more', local), [], section);
    assert.equal(secondaryPlacementPatch(read(), 'compact', section, 'core/unregistered.action', 'pinned'), undefined);
  }
});

test('first edit adopts the binding and scoped default before setting visibility', () => {
  const target = { scope: 'harmony:compact', region_id: 'core/files.workspace-tabs', id: 'core/files.workspace-git' };
  const global = { scope: 'global', region_id: target.region_id,
    entries: [{ id: target.id, visibility: 'pinned', binding: { hosts: ['web'] } }] };
  const initial = read([], [global]);
  const patch = secondaryPlacementPatch(initial, 'compact', 'workspaceTabs', target.id, 'hidden');
  assert.deepEqual(patch, { owner, revision: initial.layout.revision, operations: [
    { op: 'adopt_recommendation', revision: initial.layout.revision, recommendation_digest: recommendation.digest,
      confirmed: [{ target, leaf: 'binding' }, { target, leaf: 'visibility' }] },
    { op: 'set_visibility', target, visibility: 'hidden' },
  ] });
  assert.equal(secondaryPlacementPatch(initial, 'regular', 'agentDirectory', 'core/agents.directory-style', 'pinned'), undefined);
  assert.equal(secondaryPlacementPatch(read(), 'compact', 'workspaceTabs', target.id, 'hidden').operations.length, 1);
});

test('group reset clears only known leaves of the active window in one transaction', () => {
  const scope = 'harmony:compact', outside = 'core/inbox.filters';
  const future = 'core/agents.future-action';
  const directory = 'core/agents.directory-actions', row = 'core/agents.row-menu';
  const search = 'core/agents.directory-search', seen = 'core/agents.row-seen';
  const overrides = [
    { scope, region_id: directory, order: [future, search], limit: 4, entries: [
      { id: future, visibility: 'hidden' }, { id: search, visibility: 'hidden' },
    ] },
    { scope, region_id: row, entries: [{ id: seen, visibility: 'pinned' }] },
    { scope, region_id: 'core/inbox.list-toolbar', entries: [{ id: outside, visibility: 'more' }] },
    { scope: 'harmony:regular', region_id: row, entries: [{ id: seen, visibility: 'hidden' }] },
  ];
  const snapshot = read(overrides);
  const patch = secondaryPlacementReset(snapshot, 'compact', 'agents');
  assert.equal(patch.operations.length, 4);
  assert.deepEqual(patch.operations.map(({ op, target, leaf }) => [op, target.scope, target.region_id, target.id, leaf]), [
    ['clear_override', scope, directory, search, 'visibility'],
    ['clear_override', scope, directory, search, 'order'],
    ['clear_override', scope, directory, undefined, 'limit'],
    ['clear_override', scope, row, seen, 'visibility'],
  ]);
  assert.equal(secondaryPlacementReset(snapshot, 'regular', 'inbox'), undefined);
  for (const status of ['legacy', 'offline', 'loading', 'unavailable', 'saving']) {
    assert.ok(sections.every(section => secondaryPlacementRows(snapshot, 'compact', status, section)
      .every(item => !item.canEdit && !item.canRestore)));
  }
});

function component(name) {
  return readFileSync(new URL('../entry/src/main/ets/components/' + name + '.ets', import.meta.url), 'utf8');
}

function method(source, name) {
  const start = source.indexOf('  private ' + name + '(');
  assert.ok(start >= 0, name);
  return source.slice(start, source.indexOf('\n  }', start) + 4);
}

test('retained native lists reuse only actions with the same content and availability', () => {
  const changes = {
    label: 'Reopen', enabled: false, identity: 'other item', selected: true, danger: true,
  };
  const items = [
    secondaryAction('core/inbox.detail-status', 'Process', true, 'current item', false),
    secondaryAction('core/inbox.hand-off', 'Ask Persona', true, 'current item'),
  ];
  const layout = secondaryPlacementLayout(undefined, 'compact', 'inboxDetail');
  const keys = values => secondaryActions(layout, 'pinned', values).map(secondaryActionKey);
  const before = keys(items);
  for (const [key, value] of Object.entries(changes)) {
    const after = keys([{ ...items[0], [key]: value }, items[1]]);
    assert.notEqual(after[0], before[0], key);
    assert.equal(after[1], before[1], key);
  }
  const shared = component('SecondaryPlacementActions');
  assert.equal((shared.match(/=> secondaryActionKey\(item\)\)/g) || []).length, 2);
  assert.match(shared, /if \(this.items.length > 0\)/);
  const tools = component('WorkspacePlacementTabs');
  assert.match(tools, /=> secondaryActionKey\(item\) \+ ':' \+ this.style/);
  assert.match(component('InboxWorkspacePage'), /ForEach\(this\.leadingInboxDetailActions\(\),/);
  assert.match(component('CoreTasksView'), /secondaryActionKey\(item\).*String\(this\.taskButtonIsPrimary\(item\)\)/);
});

test('task actions always enter the native confirmation path and a late menu cannot change its target', () => {
  const source = component('CoreTasksView');
  const View = new Function('secondaryActionKey',
    stripTypeScriptTypes('class Tasks {' + method(source, 'runTaskAction') + '\n}') + '\nreturn Tasks;')(secondaryActionKey);
  const calls = [];
  const current = secondaryAction('core/tasks.delete', 'Delete', true, 'task-a');
  const task = { task: { id: 'task-a', manager: 'example-manager' } };
  const view = Object.assign(new View(), {
    visible: true, detail: task, taskActions: () => [current], taskActionTarget: id => id,
    detailCapability: () => ({ known: true, canWrite: true }),
    confirmDeleteTask: value => calls.push(value),
  });
  view.runTaskAction(current, 'more');
  assert.deepEqual(calls, [task]);
  view.detail = { task: { ...task.task, id: 'task-b' } };
  view.runTaskAction(current, 'more');
  view.detail = task;
  view.taskActions = () => [];
  view.runTaskAction(current, 'pinned');
  assert.deepEqual(calls, [task]);
  assert.match(source, /identity: 'core_tasks.detail.error'[\s\S]*?this.loadTaskDetail\(/);
  assert.match(source, /closeIdentity: 'core_tasks.detail.close'/);
  assert.match(component('SessionTools'), /if \(\(this.showGitHistory \|\| !!this.workspace.gitHistoryError\) && this.workspace.gitMoreCommits\)/);
  assert.doesNotMatch(component('LinkReader'), /secondaryPlacementLayout/);
});

test('a stale Agent row cannot toggle the current state or skip destructive confirmation', () => {
  const View = new Function('secondaryActionKey', stripTypeScriptTypes('class Agents {' +
    method(component('AgentListPage'), 'runAgentRowAction') + '\n}') + '\nreturn Agents;')(secondaryActionKey);
  const row = { id: 'agent-a' };
  const calls = [];
  const pin = secondaryAction('core/agents.row-pin', 'Pin', true, row.id);
  const close = secondaryAction('core/agents.row-close', 'Close', true, row.id);
  let allowed = true;
  const view = Object.assign(new View(), {
    active: true, agentRowActions: () => [{ ...pin, label: 'Unpin' }, close],
    workspace: { actionTicket: () => () => allowed },
    confirmClose: row => calls.push(row.id),
  });
  view.runAgentRowAction(row, pin, 'more');
  view.runAgentRowAction(row, close, 'pinned');
  allowed = false;
  view.runAgentRowAction(row, close, 'pinned');
  assert.deepEqual(calls, ['agent-a']);
});

test('project rows place Open and Create Worktree independently of Project Actions in both window classes', () => {
  const Projects = new Function('secondaryAction', 'tr', stripTypeScriptTypes('class Projects {' +
    method(component('ProjectsPage'), 'projectActions') + '\n}') + '\nreturn Projects;')(secondaryAction, key => key);
  const group = 'core/agents.directory-group-actions';
  const open = 'core/agents.worktree-open';
  const start = 'core/agents.directory-new-in-group';
  const create = 'core/agents.worktree-new-child';

  for (const form of windows) {
    const scope = 'harmony:' + form;
    let canCreate = true;
    const tree = { key: 'worktree-a', canStart: true, permits: action => action === 'create' && canCreate };
    const view = Object.assign(new Projects(), { projectMenuRoots: () => [tree] });
    const project = (directory = [], worktree = []) => {
      const snapshot = read([
        { scope, region_id: 'core/agents.directory-actions', entries: directory },
        { scope, region_id: 'core/agents.worktree-actions', entries: worktree },
      ]);
      view.directoryPlacement = secondaryPlacementLayout(snapshot, form, 'agentDirectory');
      view.worktreePlacement = secondaryPlacementLayout(snapshot, form, 'worktree');
      return ['pinned', 'more'].map(position => view.projectActions('project-a', position).map(item => item.id));
    };

    assert.deepEqual(project(), [[], [group, open, start, create]], form);
    assert.deepEqual(project([], [{ id: open, visibility: 'pinned' }]), [[open], [group, start, create]], form);
    assert.deepEqual(project([{ id: group, visibility: 'pinned' }]), [[group], [open, start, create]], form);
    const hiddenGroup = [{ id: group, visibility: 'hidden' }];
    assert.deepEqual(project(hiddenGroup), [[], [open, start, create]], form);
    const worktree = [{ id: open, visibility: 'hidden' }, { id: create, visibility: 'pinned' }];
    assert.deepEqual(project(hiddenGroup, worktree), [[create], [start]], form);
    canCreate = false;
    assert.deepEqual(project(hiddenGroup, worktree), [[], [start]], form);
  }
});

test('promoted terminal and worktree removal controls use the existing native confirmation flow', () => {
  const Terminal = new Function(stripTypeScriptTypes('class Terminal {' +
    method(component('HomeTerminalPage'), 'runShellAction') + '\n}') + '\nreturn Terminal;')();
  const Worktrees = new Function(stripTypeScriptTypes('class Worktrees {' +
    method(component('ProjectsPage'), 'runWorktreeAction') + '\n}') + '\nreturn Worktrees;')();
  const shell = { id: 'terminal-a' };
  const tree = { key: 'worktree-a' };
  const close = secondaryAction('core/terminal.close-tab', 'Close', true, shell.id);
  const remove = secondaryAction('core/agents.worktree-delete', 'Remove', true, tree.key);
  const calls = [];
  const terminal = Object.assign(new Terminal(), {
    busy: false, resolution: { space: { shells: [shell] } },
    shellPlacementTarget: shell => shell.id, shellActions: () => [close],
    confirmCloseShell: shell => calls.push(['confirm terminal', shell.id]),
  });
  const projects = Object.assign(new Worktrees(), {
    menuTarget: () => tree, headerIdentity: tree => tree.key, worktreeActions: () => [remove],
    openEditor: (tree, action) => calls.push([action, tree.key]),
  });
  terminal.runShellAction(close, 'pinned');
  projects.runWorktreeAction(tree.key, remove, 'more');
  terminal.resolution.space.shells = [{ id: 'terminal-b' }];
  terminal.runShellAction(close, 'pinned');
  projects.menuTarget = () => ({ key: 'worktree-b' });
  projects.runWorktreeAction(tree.key, remove, 'more');
  assert.deepEqual(calls, [['confirm terminal', 'terminal-a'], ['clean', 'worktree-a']]);
});

test('every setting resolves localized copy and resource placeholders match in all four catalogs', () => {
  const allLabels = new Set(sections.flatMap(section =>
    [secondarySectionLabel(section), ...secondaryPlacementRows(undefined, 'compact', 'legacy', section).map(row => row.label)]));
  const keys = new Set();
  let english;
  for (const locale of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
    const root = new URL('../entry/src/main/resources/' + locale + '/element/', import.meta.url);
    const strings = new Map();
    for (const name of readdirSync(root).filter(name => name.endsWith('.json'))) {
      for (const item of JSON.parse(readFileSync(new URL(name, root), 'utf8')).string ?? []) {
        strings.set(item.name, item.value);
      }
    }
    const newResources = JSON.parse(readFileSync(new URL('secondary_placements.json', root), 'utf8')).string;
    if (locale === 'base') english = newResources;
    assert.deepEqual(newResources.map(item => item.name), english.map(item => item.name));
    for (const [index, item] of newResources.entries()) {
      assert.deepEqual(item.value.match(/\{[^{}]+\}|%\d*\$?[ds]/g), english[index].value.match(/\{[^{}]+\}|%\d*\$?[ds]/g));
      keys.add(item.name);
    }
    for (const label of allLabels) assert.ok(strings.get(label)?.length, locale + ' ' + label);
    for (const key of keys) assert.ok(strings.get(key).length, locale + ' ' + key);
  }
});
