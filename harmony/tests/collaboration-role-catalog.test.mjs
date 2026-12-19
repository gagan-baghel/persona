import { readFileSync } from 'node:fs';
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  canAddCollaborationRole,
  canDeleteCollaborationRole,
  collaborationRoleDraft,
  collaborationRoleLabel,
  collaborationRoleProblem,
  collaborationRoleDispatchSupported,
  deleteCollaborationRole,
  fallbackDiversityIssue,
  isDispatchRole,
  modelRoleSummary,
  parseCollaborationRoleCatalog,
  readCollaborationRoles,
  roleDelegationMode,
  roleFallbackPolicy,
  roleHandle,
  saveCollaborationRole
} from '../entry/src/main/ets/core/CollaborationRoles.ts';
import {
  groupRoleSources,
  launcherId,
  modelProviderInfos,
  modelProviderOptionLabels,
  roleLauncherSources,
  roleSourceLabels
} from '../entry/src/main/ets/core/ModelProviderLabels.ts';

function rawCatalog(customCount = 1) {
  const roles = {
    supervise: {
      display_name: 'Supervision',
      inherited: true,
      launcher: 'shared',
      effective_resolved: { provider_name: 'Shared runner', model_name: 'Daily model' }
    }
  };
  for (let i = 0; i < customCount; i++) {
    roles['review-' + i] = { launcher: 'shared', description: 'Review drafts' };
  }
  return { revision: 42, roles };
}

test('the catalog reserves @supervise separately from 12 custom roles', () => {
  const belowLimit = parseCollaborationRoleCatalog(rawCatalog(11));
  const atLimit = parseCollaborationRoleCatalog(rawCatalog(12));
  assert.equal(atLimit.roles.length, 13);
  assert.equal(atLimit.roles[0].id, 'supervise');
  assert.equal(atLimit.roles[0].inherited, true);
  assert.equal(canDeleteCollaborationRole(atLimit.roles[0]), false);
  assert.equal(canDeleteCollaborationRole(atLimit.roles[1]), true);
  assert.equal(canAddCollaborationRole(belowLimit), true);
  assert.equal(canAddCollaborationRole(atLimit), false);
  const draft = { ...collaborationRoleDraft(), handle: '@new-role', candidates: [{ launcher: 'shared' }] };
  assert.equal(roleHandle(' @new-role '), 'new-role');
  assert.equal(collaborationRoleProblem(draft, belowLimit, ''), '');
  assert.equal(collaborationRoleProblem(draft, atLimit, ''), 'collaboration_role_limit');
  assert.equal(collaborationRoleProblem(draft, atLimit, 'review-0'), '');
  assert.equal(collaborationRoleProblem(draft, belowLimit, 'supervise'), 'collaboration_role_handle_taken');
  assert.equal(collaborationRoleProblem({ ...draft, handle: 'supervise' }, belowLimit, ''), 'collaboration_role_handle_taken');
});

test('catalog decode preserves execution fields, candidate order, and useful fallback copy', () => {
  const raw = rawCatalog();
  raw.roles['review-0'] = {
    launcher: 'shared',
    model: 'portable',
    prompt: 'Check each claim.',
    candidates: [
      { launcher: 'shared', model: 'portable', effort: 'high', runtime: 'local', channel: 'general' },
      { launcher: 'other', model: 'general', speed: 'fast' }
    ]
  };
  const catalog = parseCollaborationRoleCatalog(raw);
  assert.equal(catalog.revision, 42);
  assert.equal(modelRoleSummary(catalog.roles[0]), 'Shared runner · Daily model');
  assert.equal(modelRoleSummary(catalog.roles[1]), 'shared · portable');
  const draft = collaborationRoleDraft(catalog.roles[1]);
  assert.equal(draft.prompt, 'Check each claim.');
  assert.deepEqual(draft.candidates.map(item => item.launcher), ['shared', 'other']);
  assert.equal(draft.candidates[0].runtime, 'local');
  assert.equal(draft.candidates[0].channel, 'general');
  assert.equal(draft.candidates[1].speed, 'fast');
  assert.equal(parseCollaborationRoleCatalog({ roles: raw.roles }), null);
  assert.equal(parseCollaborationRoleCatalog({ revision: 1, roles: [] }), null);
});

test('role API uses the selected assistant and revision for create, rename, inheritance and delete', async () => {
  const requests = [];
  const transport = async (...request) => { requests.push(request); return rawCatalog(); };
  const manager = 'assistant-two';
  const input = {
    revision: 42,
    previousId: '',
    displayName: ' Review ',
    description: ' Review drafts ',
    prompt: ' Check each claim. ',
    inherit: false,
    candidates: [
      { launcher: 'shared', model: ' portable ', effort: 'high', speed: 'standard', permission_mode: 'plan' },
      { launcher: 'backup', runtime: 'local', channel: 'general', speed: 'fast' }
    ]
  };
  const catalog = await readCollaborationRoles(transport, manager);
  assert.equal(catalog.revision, 42);
  await saveCollaborationRole(transport, manager, 'review-new', input);
  await saveCollaborationRole(transport, manager, 'review-next', { ...input, previousId: 'review-new' });
  await saveCollaborationRole(transport, manager, 'supervise', { ...input, previousId: 'supervise', inherit: true });
  await deleteCollaborationRole(transport, manager, 'review-next', 42);
  await assert.rejects(deleteCollaborationRole(transport, manager, 'supervise', 42), /collaboration_role_builtin/);
  assert.deepEqual(requests, [
    ['/api/v1/model-roles', 'GET', undefined, manager],
    ['/api/v1/model-roles/review-new', 'PUT', {
      launcher: 'shared', model: 'portable', effort: 'high', permission_mode: 'plan', revision: 42,
      display_name: 'Review', description: 'Review drafts', prompt: 'Check each claim.',
      delegation_mode: '', readonly: false, candidate_policy: 'pace', candidates: [
        { launcher: 'shared', model: 'portable', effort: 'high', permission_mode: 'plan' },
        { launcher: 'backup', speed: 'fast', runtime: 'local', channel: 'general' }
      ]
    }, manager],
    ['/api/v1/model-roles/review-next', 'PUT', {
      launcher: 'shared', model: 'portable', effort: 'high', permission_mode: 'plan', revision: 42,
      display_name: 'Review', description: 'Review drafts', prompt: 'Check each claim.', previous_id: 'review-new',
      delegation_mode: '', readonly: false, candidate_policy: 'pace', candidates: [
        { launcher: 'shared', model: 'portable', effort: 'high', permission_mode: 'plan' },
        { launcher: 'backup', speed: 'fast', runtime: 'local', channel: 'general' }
      ]
    }, manager],
    ['/api/v1/model-roles/supervise', 'PUT', {
      launcher: '', inherit: true, revision: 42, display_name: 'Review',
      description: 'Review drafts', prompt: 'Check each claim.'
    }, manager],
    ['/api/v1/model-roles/review-next?revision=42', 'DELETE', undefined, manager]
  ]);
});

test('Labs use the hub default capability without inferring a role for older catalogs', () => {
  const legacy = parseCollaborationRoleCatalog(rawCatalog());
  const empty = parseCollaborationRoleCatalog({ ...rawCatalog(0), effective_default_role: '' });
  const raw = rawCatalog(2);
  raw.roles['review-1'].effective_resolved = {
    provider: 'launcher.backup', provider_name: 'Remote connection', model: 'fixture-model', model_name: 'Readable model'
  };
  const modern = parseCollaborationRoleCatalog({ ...raw, default_role: 'review-0', effective_default_role: 'review-1' });
  assert.equal(collaborationRoleDispatchSupported(true, null), false);
  assert.equal(collaborationRoleDispatchSupported(true, legacy), false);
  assert.equal(collaborationRoleDispatchSupported(false, modern), false);
  assert.equal(collaborationRoleDispatchSupported(true, empty), true);
  assert.equal(collaborationRoleDispatchSupported(true, modern), true);
  assert.equal(modern.defaultRole, 'review-0');
  assert.equal(modern.effectiveDefaultRole, 'review-1');
  assert.equal(modern.roles[2].resolvedProviderId, 'launcher.backup');
  assert.equal(modern.roles[2].resolvedModel, 'Readable model');
  assert.equal(collaborationRoleDispatchSupported(true, parseCollaborationRoleCatalog({
    ...raw, effective_default_role: null
  })), false);
});

test('setting and clearing the default are revisioned role edits and leave the launcher ID intact', async () => {
  const requests = [];
  const transport = async (path, method, body, owner) => {
    requests.push({ path, method, body, owner });
    return { ...rawCatalog(), default_role: body.default ? 'review-0' : undefined, effective_default_role: 'review-0' };
  };
  const input = {
    revision: 42, previousId: 'review-0', displayName: '', description: '', prompt: '', inherit: false,
    candidates: [{ launcher: 'team-codex' }]
  };
  const set = await saveCollaborationRole(transport, 'assistant', 'review-0', { ...input, makeDefault: true });
  const cleared = await saveCollaborationRole(transport, 'assistant', 'review-0', { ...input, revision: 43, makeDefault: false });
  await saveCollaborationRole(transport, 'assistant', 'supervise', {
    ...input, previousId: 'supervise', inherit: true, makeDefault: true
  });
  assert.equal(set.defaultRole, 'review-0');
  assert.equal(cleared.defaultRole, undefined);
  assert.equal(cleared.effectiveDefaultRole, 'review-0');
  assert.deepEqual(requests.slice(0, 2).map(({ body }) => [body.revision, body.launcher, body.default]), [
    [42, 'team-codex', true], [43, 'team-codex', false]
  ]);
  assert.equal(Object.hasOwn(requests[2].body, 'default'), false);
});

test('sources distinguish built-ins, same-Agent duplicates and different Agents without changing launcher IDs', () => {
  const provider = (id, name, agent, source, hidden = false) => ({ id, name, agent, source, hidden, kind: 'launcher' });
  const providers = modelProviderInfos([
    provider('launcher.codex', 'Codex', 'codex', 'builtin'),
    provider('launcher.team-a', 'Office', 'Codex CLI', 'persona'),
    provider('launcher.team-b', 'Office', 'codex', 'persona'),
    provider('launcher.team-claude', 'Office', 'Claude Code', 'persona'),
    provider('launcher.archived', 'Archived', 'codex', 'persona', true),
    provider('launcher.support', 'Support', 'codex', 'persona', true),
    { id: 'api.office', name: 'Office', kind: 'api' }
  ]);
  const sources = groupRoleSources(roleLauncherSources(providers, 'launcher.archived'));
  assert.deepEqual([...sources.keys()], ['codex', 'claude']);
  const labels = roleSourceLabels(sources.get('codex'), 'Built-in');
  assert.deepEqual([...labels.entries()], [
    ['launcher.codex', 'Built-in'],
    ['launcher.team-a', 'Office (team-a)'],
    ['launcher.team-b', 'Office (team-b)'],
    ['launcher.archived', 'Archived']
  ]);
  assert.equal(launcherId('launcher.team-a'), 'team-a');
  assert.equal(roleLauncherSources(providers, 'launcher.old', 'Previously saved').at(-1).name, 'Previously saved');
  const flat = modelProviderOptionLabels(providers, '{name} (hidden)');
  assert.equal(flat.get('launcher.team-a'), 'Office · Codex (team-a)');
  assert.equal(flat.get('launcher.team-b'), 'Office · Codex (team-b)');
  assert.equal(flat.get('launcher.team-claude'), 'Office · Claude Code');
  assert.equal(flat.get('launcher.archived'), 'Archived (hidden)');
  assert.equal(flat.get('api.office'), 'Office');
});

test('the enabled card stays within the Models destination between daily models and profiles', () => {
  const settings = readFileSync(new URL('../entry/src/main/ets/components/SettingsPage.ets', import.meta.url), 'utf8');
  const catalogPage = settings.slice(settings.indexOf('@Builder modelCatalogPage()'), settings.indexOf('@Builder modelsPage()'));
  const daily = catalogPage.indexOf('collaboration_daily_models');
  const card = catalogPage.indexOf('CollaborationRolesSection({');
  const profiles = catalogPage.indexOf('ModelProfilesSection({');
  assert.ok(daily >= 0 && card > daily && profiles > card);
  assert.match(catalogPage, /if \(this\.model\.collaborationRolesEnabledFor\(''\)\)\s*\{\s*ListItem\(\)\s*\{\s*CollaborationRolesSection/);
  const editor = readFileSync(new URL('../entry/src/main/ets/components/CollaborationRolesSection.ets', import.meta.url), 'utf8');
  assert.match(editor, /if \(this\.role && canDeleteCollaborationRole\(this\.role\)\)/);
  for (const id of ['collaboration-role-fallback-strategy', 'collaboration-role-delegation',
    'collaboration-role-permission', 'collaboration-role-readonly']) {
    assert.ok(editor.includes(id), 'Missing role policy control ' + id);
  }
  assert.match(editor, /collaboration_role_fallback_diversity_source/);
  const subagentCards = readFileSync(new URL('../entry/src/main/ets/components/WorkflowSubagentCards.ets', import.meta.url), 'utf8');
  assert.match(subagentCards, /collaborationRoleLabel\(/);
  const domain = readFileSync(new URL('../entry/src/main/ets/core/Domain.ts', import.meta.url), 'utf8');
  assert.match(domain, /standaloneCollaborationStep\(/);
  const resources = ['base', 'en_US', 'zh_CN', 'ja_JP'].map(locale => {
    const url = new URL('../entry/src/main/resources/' + locale + '/element/collaboration_roles.json', import.meta.url);
    return JSON.parse(readFileSync(url, 'utf8')).string;
  });
  const keys = resources[0].map(entry => entry.name);
  for (const required of ['collaboration_role_policy', 'collaboration_role_delegation_always',
    'collaboration_role_readonly', 'collaboration_role_permission', 'collaboration_role_readonly_badge',
    'collaboration_role_always_badge', 'collaboration_role_ordered_badge']) {
    assert.ok(keys.includes(required), 'Missing role policy key ' + required);
  }
  for (const locale of resources) {
    assert.deepEqual(locale.map(entry => entry.name), keys);
    assert.ok(locale.every(entry => entry.value.trim()));
  }
});

test('additive role kinds group settings without losing older Hub catalogs or exposing system roles for dispatch', () => {
  const legacy = parseCollaborationRoleCatalog({ revision: 1, roles: {
    supervise: {}, dev: { launcher: 'codex' }, automatic: { built_in: true }
  } });
  assert.deepEqual(legacy.roles.filter(isDispatchRole).map(role => role.id), ['dev']);
  assert.equal(legacy.roles.find(role => role.id === 'supervise').kind, 'system');
  assert.equal(legacy.roles.find(role => role.id === 'automatic').kind, 'system');

  const current = parseCollaborationRoleCatalog({ revision: 2, effective_default_role: 'dev', roles: {
    supervise: { role_kind: 'system', inherited: true },
    dev: { role_kind: 'worker', launcher: 'codex', candidates: [
      { launcher: 'codex' }, { launcher: 'other' }, { launcher: 'third' }
    ] },
    system: { role_kind: 'system', launcher: 'codex' },
    future: { role_kind: 'future', launcher: 'codex' }
  } });
  assert.deepEqual(current.roles.filter(isDispatchRole).map(role => role.id), ['dev']);
  const automatic = current.roles.find(role => role.id === 'system');
  assert.equal(automatic.kind, 'system');
  assert.equal(canDeleteCollaborationRole(automatic), false);
  assert.equal(collaborationRoleProblem({ ...collaborationRoleDraft(automatic), handle: 'renamed' },
    current, 'system'), 'collaboration_role_handle_taken');
  assert.equal(current.roles.find(role => role.id === 'future').kind, 'unknown');
  assert.deepEqual(collaborationRoleDraft(current.roles.find(role => role.id === 'dev')).candidates
    .map(candidate => candidate.launcher), ['codex', 'other', 'third']);
});

test('the role contract defaults, canonicalizes, and enforces a read-only boundary', async () => {
  const raw = rawCatalog(1);
  raw.roles['review-0'] = {
    launcher: 'shared', candidate_policy: 'ordered', delegation_mode: 'always', readonly: true,
    candidates: [{ launcher: 'shared', permission_mode: 'plan' }, { launcher: 'backup', permission_mode: 'readonly' }]
  };
  const catalog = parseCollaborationRoleCatalog(raw);
  const role = catalog.roles.find(item => item.id === 'review-0');
  assert.equal(roleFallbackPolicy(role), 'ordered');
  assert.equal(roleDelegationMode(role), 'always');
  assert.equal(role.readonly, true);
  const legacy = catalog.roles.find(item => item.id === 'supervise');
  assert.equal(roleFallbackPolicy(legacy), 'pace');
  assert.equal(roleDelegationMode(legacy), 'prefer');
  assert.equal(legacy.readonly, undefined);
  const draft = collaborationRoleDraft(role);
  assert.equal(draft.candidatePolicy, 'ordered');
  assert.equal(draft.delegationMode, 'always');
  assert.equal(draft.readonly, true);
  assert.equal(collaborationRoleProblem({ ...draft, candidates: [
    { launcher: 'shared', permission_mode: 'acceptEdits' }
  ] }, catalog, 'review-0'), 'collaboration_role_readonly_permission');
  assert.equal(collaborationRoleProblem({ ...draft, candidates: [
    { launcher: 'shared', permission_mode: 'plan' }
  ] }, catalog, 'review-0'), '');

  const writes = [];
  const transport = async (...request) => { writes.push(request); return rawCatalog(); };
  const base = {
    revision: 42, previousId: 'review-0', displayName: '', description: '', prompt: '', inherit: false,
    candidates: [{ launcher: 'shared', permission_mode: 'acceptEdits' }, { launcher: 'backup', permission_mode: 'acceptEdits' }],
    candidatePolicy: 'ordered', delegationMode: 'always', readonly: true, system: false
  };
  await saveCollaborationRole(transport, 'assistant', 'review-0', base);
  assert.deepEqual(writes[0][2], {
    launcher: 'shared', permission_mode: 'plan', revision: 42, display_name: '', description: '', prompt: '',
    delegation_mode: 'always', readonly: true, candidate_policy: 'ordered',
    candidates: [{ launcher: 'shared', permission_mode: 'plan' }, { launcher: 'backup' }]
  });
  writes.length = 0;
  await saveCollaborationRole(transport, 'assistant', 'review-0', {
    ...base, readonly: false, delegationMode: 'prefer', candidatePolicy: 'pace'
  });
  assert.equal(writes[0][2].delegation_mode, '');
  assert.equal(writes[0][2].readonly, false);
  assert.equal(writes[0][2].candidate_policy, 'pace');
  writes.length = 0;
  await saveCollaborationRole(transport, 'assistant', 'supervise', { ...base, inherit: false, system: true });
  assert.equal(Object.hasOwn(writes[0][2], 'delegation_mode'), false);
  assert.equal(Object.hasOwn(writes[0][2], 'readonly'), false);
  assert.equal(Object.hasOwn(writes[0][2], 'candidate_policy'), false);
});

test('fallback diversity is advisory and role labels fall back name, catalog, handle, generic', () => {
  assert.equal(fallbackDiversityIssue([]), undefined);
  assert.equal(fallbackDiversityIssue([{ launcher: 'claude', model: 'm1' }]), undefined);
  assert.equal(fallbackDiversityIssue([{ launcher: 'claude', model: 'm1' }, { launcher: 'claude', model: 'm2' }]), 'source');
  assert.equal(fallbackDiversityIssue([{ launcher: 'claude', model: 'm1' }, { launcher: 'codex', model: 'm1' }]), 'model');
  assert.equal(fallbackDiversityIssue([{ launcher: 'claude', model: 'm1' }, { launcher: 'codex' }, { launcher: 'codex', model: 'm2' }]), undefined);

  const catalog = parseCollaborationRoleCatalog({
    revision: 1,
    roles: { review: { display_name: 'Reviewer', launcher: 'shared', aliases: ['checker'] } }
  });
  assert.equal(collaborationRoleLabel('review', 'Recorded', catalog), 'Recorded');
  assert.equal(collaborationRoleLabel('checker', '', catalog), 'Reviewer');
  assert.equal(collaborationRoleLabel('review', '', null), '@review');
  assert.equal(collaborationRoleLabel('', '', null), '');
  assert.equal(collaborationRoleLabel('supervise', '', null, 'Supervision'), 'Supervision');
});
