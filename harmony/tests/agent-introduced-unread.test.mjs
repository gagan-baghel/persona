import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { readFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';

const coreHelper = process.env.PERSONA_CORE_HOST_REPLAY;
globalThis.agentIntroCoreSort = (input) => {
  const payload = Buffer.from(input), frame = Buffer.alloc(5); frame.writeUInt32LE(payload.length + 1, 0); frame[4] = 10;
  const r = spawnSync(coreHelper, [], { input: Buffer.concat([frame, payload]), encoding: 'buffer', timeout: 10000, maxBuffer: 32 * 1024 * 1024 });
  if (!coreHelper || r.error || r.status !== 0 || r.stdout.readUInt32LE(0) < 1 || r.stdout[4] !== 1) throw new Error('real core helper failed');
  return r.stdout.subarray(5, 4 + r.stdout.readUInt32LE(0)).toString('utf8');
};
registerHooks({
  resolve(spec, ctx, next) {
    if (spec === 'libpersona_core_ohos.so') return { url: 'agent-intro-core:', shortCircuit: true };
    if (ctx.parentURL?.endsWith('/AgentWorkspace.ets') && spec === './Wire') return { url: new URL('./Wire.ets', ctx.parentURL).href, shortCircuit: true };
    if (ctx.parentURL?.includes('/entry/src/main/ets/')) { const u = new URL(spec, ctx.parentURL); u.pathname += ['/SessionRelations', '/Wire', '/AgentActivityGroups', '/AgentRepositoryPlace', '/MachineDashboard', '/InteractionDecision', '/AgentViews', '/AgentViewWire', '/VoiceLintWire'].some((n) => u.pathname.endsWith(n)) ? '.ets' : /\.[a-z]+$/i.test(u.pathname) ? '' : '.ts'; return { url: u.href, shortCircuit: true }; }
    return next(spec, ctx);
  },
  load(url, ctx, next) {
    if (url === 'agent-intro-core:') return { format: 'module', shortCircuit: true, source: 'export default { coreProjectSort(i) { return globalThis.agentIntroCoreSort(i); } };' };
    if (url.endsWith('.ets') || url.endsWith('/AgentListAdapter.ts') || url.endsWith('/AgentListProjection.ts')) return { format: 'module', source: stripTypeScriptTypes(readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*/g, '').replace(/@Trace\s+/g, '')), shortCircuit: true };
    return next(url, ctx);
  },
});
const { AgentViewCore } = await import('../entry/src/main/ets/models/AgentViews.ets');
const { hostAgentViews } = await import('./agent-view-core.mjs');
AgentViewCore.fallback = hostAgentViews;
const { AgentWorkspace } = await import('../entry/src/main/ets/models/AgentWorkspace.ets');
const { ResourceRow } = await import('../entry/src/main/ets/models/Wire.ets');
const row = (id, state, extra = {}) => ResourceRow.from({ session_id: id, machine_id: 'm1', manager: 'work', title: id, cwd: '/repo', repo_root: '/repo', pane_id: 'herdr:' + id, worktree: '/repo', branch: 'main', status: state === 'unread' ? 'done' : state, state, updated_at: '2026-12-01T10:00:00Z', ...extra }, 'session');

test('AgentWorkspace filters agent-introduced Unread via persona-core-ohos and supports reveal', async () => {
  const repo = { async call(p) { return p === '/api/v1/pins' ? { spaces: [], sessions: [] } : p === '/api/v1/mutes' ? { spaces: [], sessions: [], allowed: [] } : { ok: true }; } };
  const client = {
    connected: true, demo: false, sessionsReady: true, hideAgentIntroducedUnread: false, hideAgentIntroducedUnreadSupported: true,
    get broadHideAgentIntroducedUnread() { return this.hideAgentIntroducedUnread; },
    hasAnyQuietUnreadActive() { return this.hideAgentIntroducedUnread; },
    profile: { id: 'hub', manager: 'work' }, features: [],
    sessions: [row('u1', 'unread'), row('a1', 'unread', { agent_introduced: true }), row('a2', 'unread', { is_subagent: true }), row('n1', 'needs_you', { agent_introduced: true })],
    machines: [ResourceRow.from({ id: 'm1', manager: 'work', name: 'Studio', online: true, trust: 'personal' }, 'machine')],
    selected: new ResourceRow(), repo: () => repo, scope: () => 'hub:work', connectionGeneration: () => 1, owns: (g, s) => g === 1 && s === 'hub:work', target: (r) => JSON.stringify(['hub:work', r.kind, r.machine, r.id]), machineName: () => 'Studio', shortPath: (p) => p, operationBlocked: () => false, loadView: async () => '', saveView: async () => {}, directoryOwners() { return [this]; }, groupName: () => 'Hub', directoryOwnerFor() { return this; }, refreshDirectory: async () => {}, refresh: async () => {},
  };
  const ws = new AgentWorkspace(); await ws.open(client); ws.setQuickFilter('unread');
  assert.equal(ws.agentIntroducedUnreadCount, 2); assert.deepEqual(ws.visibleRows().map((r) => r.id).sort(), ['a1', 'a2', 'u1']);
  client.hideAgentIntroducedUnread = true; ws.setQuickFilter('unread');
  assert.deepEqual([ws.filterCounts.unread, ws.filterCounts.needsYou, ws.visibleRows().map((r) => r.id)], [1, 1, ['u1']]);
  ws.toggleRevealAgentIntroducedUnread(); assert.deepEqual(ws.visibleRows().map((r) => r.id).sort(), ['a1', 'a2', 'u1']);
  ws.setQuickFilter('all'); assert.equal(ws.revealAgentIntroducedUnread, false);
});

test('Harmony string catalogs and components wire quiet agent-introduced Unread', () => {
  const keys = ['agents_hide_agent_introduced_unread', 'agents_hide_agent_introduced_unread_hint', 'agents_agent_introduced_unread_hidden', 'agents_agent_introduced_unread_shown', 'agents_agent_introduced_unread_show', 'agents_agent_introduced_unread_hide', 'agents_agent_introduced_unread_hint', 'agents_agent_introduced_unread_hint_one', 'agents_agent_introduced_unread_enable', 'agents_agent_introduced_unread_dismiss'];
  for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) { const names = new Set(JSON.parse(readFileSync(new URL(`../entry/src/main/resources/${loc}/element/string.json`, import.meta.url), 'utf8')).string.map((e) => e.name)); for (const k of keys) assert.ok(names.has(k), `${loc} missing ${k}`); }
  assert.match(readFileSync(new URL('../entry/src/main/ets/models/ClientModel.ets', import.meta.url), 'utf8'), /hide_agent_introduced_unread/);
  assert.match(readFileSync(new URL('../entry/src/main/ets/components/AgentListPage.ets', import.meta.url), 'utf8'), /agents\.unread\.agent_introduced_filter/);
});
