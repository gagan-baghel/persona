import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import test from 'node:test';

registerHooks({
  resolve(specifier, context, next) {
    if (specifier.startsWith('./') && !specifier.endsWith('.ts') && !specifier.endsWith('.ets') && !specifier.endsWith('.mjs') && context.parentURL?.endsWith('.ts')) {
      return { url: new URL(specifier + '.ts', context.parentURL).href, shortCircuit: true };
    }
    return next(specifier, context);
  }
});

const {
  buildMeshRouteCandidates,
  candidateTlsPin,
  parsePairingLink,
  pinAppliesToUrl,
  upgradeBaseUrlWithTlsPort
} = await import('../entry/src/main/ets/core/MeshPairing.ts');
const { agentRowPreview, plainPreview } = await import('../entry/src/main/ets/core/AgentRowPreview.ts');
const { buildQuickCommandGroups } = await import('../entry/src/main/ets/core/QuickCommandPalette.ts');

const PRIMARY_PIN = '71dmctsOeehBotB3dfA7hu5U9RqDaWkaZNB5KMCNLE8';
const NEXT_PIN = '82emdutPffiCpuC4egB8iv6V0SrEbXlbZOC6LNDOMF9';
const VIA_PIN = '93fnevuQggjDqvD5fhC9jw7W1TsFcYmcZPD7MOEPNG0';
const HUB_ID = 'b1a33139-db23-4902-b637-76dca6abd714';

test('reverse-proxied HTTPS pairing URL keeps port 443 and uses system CA trust even with tls= and fp=', () => {
  const link =
    `persona://pair?fp=${PRIMARY_PIN}&hub=${HUB_ID}&tls=18662&token=jp_testtoken123` +
    `&url=${encodeURIComponent('https://persona-access.warpgod.dev')}` +
    `&alt=${encodeURIComponent('https://192.168.1.10:18662')}`;

  const parsed = parsePairingLink(link);
  assert.equal(parsed.baseUrl, 'https://persona-access.warpgod.dev/');
  assert.equal(parsed.tlsPort, 18662);
  assert.equal(parsed.pin, PRIMARY_PIN);
  assert.deepEqual(parsed.alt, ['https://192.168.1.10:18662/']);

  // Reverse proxy hostname on :443 must NOT receive Hub self-signed SPKI pin
  assert.equal(pinAppliesToUrl('https://persona-access.warpgod.dev/', 18662, false), false);
  assert.equal(candidateTlsPin(PRIMARY_PIN, false, 'https://persona-access.warpgod.dev/', 18662), '');

  // Direct LAN IP / tlsPort MUST still receive Hub self-signed SPKI pin
  assert.equal(pinAppliesToUrl('https://192.168.1.10:18662/', 18662, false), true);
  assert.equal(candidateTlsPin(PRIMARY_PIN, false, 'https://192.168.1.10:18662/', 18662), PRIMARY_PIN);
  assert.equal(candidateTlsPin(PRIMARY_PIN, false, 'https://hub.example.com:18662/', 18662), PRIMARY_PIN);

  const candidates = buildMeshRouteCandidates(
    parsed.baseUrl,
    parsed.alt,
    parsed.via,
    parsed.pin,
    false,
    parsed.tlsPort,
    parsed.viaPins
  );
  assert.equal(candidates.length, 2);
  assert.equal(candidates[0].url, 'https://persona-access.warpgod.dev/');
  assert.equal(candidates[0].pin, '');
  assert.equal(candidates[1].url, 'https://192.168.1.10:18662/');
  assert.equal(candidates[1].pin, PRIMARY_PIN);
});

test('legacy HTTP pairing URL still upgrades to HTTPS on tlsPort and applies fp pin', () => {
  assert.equal(
    upgradeBaseUrlWithTlsPort('http://192.168.1.10:18660', '18662'),
    'https://192.168.1.10:18662/'
  );
  const link =
    `persona://pair?fp=${PRIMARY_PIN}&hub=${HUB_ID}&tls=18662&token=jp_legacy123` +
    `&url=${encodeURIComponent('http://primary.invalid:18660')}`;
  const parsed = parsePairingLink(link);
  assert.equal(parsed.baseUrl, 'https://primary.invalid:18662/');
  assert.equal(candidateTlsPin(parsed.pin, false, parsed.baseUrl, parsed.tlsPort), PRIMARY_PIN);
});

test('pairing parser accepts fp_next, via_fp, and via_fp_next and isolates member pins', () => {
  const link =
    `persona://pair?fp=${PRIMARY_PIN}&fp_next=${NEXT_PIN}&hub=${HUB_ID}&tls=18662&token=jp_mesh123` +
    `&url=${encodeURIComponent('https://persona-access.warpgod.dev')}` +
    `&via=${encodeURIComponent('https://member-proxy.example.com')}` +
    `&via=${encodeURIComponent('https://203.0.113.5:18662')}` +
    `&via_fp=` +
    `&via_fp=${VIA_PIN}` +
    `&via_fp_next=` +
    `&via_fp_next=${NEXT_PIN}`;

  const parsed = parsePairingLink(link);
  assert.equal(parsed.usesViaPairing, true);
  assert.deepEqual(parsed.via, ['https://member-proxy.example.com/', 'https://203.0.113.5:18662/']);
  assert.equal(parsed.viaPins['https://member-proxy.example.com/'], undefined);
  assert.equal(parsed.viaPins['https://203.0.113.5:18662/'], VIA_PIN);

  const candidates = buildMeshRouteCandidates(
    parsed.baseUrl,
    parsed.alt,
    parsed.via,
    parsed.pin,
    false,
    parsed.tlsPort,
    parsed.viaPins
  );
  assert.equal(candidates.length, 3);
  assert.equal(candidates[0].pin, ''); // reverse-proxied primary
  assert.equal(candidates[1].isVia, true);
  assert.equal(candidates[1].pin, ''); // reverse-proxied member (empty via_fp)
  assert.equal(candidates[2].isVia, true);
  assert.equal(candidates[2].pin, VIA_PIN); // direct-TLS member uses ONLY its own via_fp

  // Reject malformed via_fp or extra via_fp beyond via count
  assert.throws(() => parsePairingLink(
    `persona://pair?hub=${HUB_ID}&token=jp_bad&url=${encodeURIComponent('https://a.example.com')}&via=${encodeURIComponent('https://m.example.com')}&via_fp=not-43-chars`
  ), /invalid_pairing/);
  assert.throws(() => parsePairingLink(
    `persona://pair?hub=${HUB_ID}&token=jp_bad&url=${encodeURIComponent('https://a.example.com')}&via_fp=${VIA_PIN}`
  ), /invalid_pairing/);
});

test('phonePlaceAtRoot treats Overview (12) and Resources (8, 13) as root spaces', () => {
  const src = readFileSync(new URL('../entry/src/main/ets/models/PhoneNavigation.ets', import.meta.url), 'utf8');
  assert.ok(src.includes("'overview', 'resources_hub'"));
});

test('AgentRowPreview and QuickCommandPalette strip raw Markdown markers', () => {
  const words = (k) => k;
  assert.equal(
    agentRowPreview({ attention_reason: '已完成 **`internal-code-bench/test.go`** 合并' }, 'needs_you', false, 0, words),
    '已完成 internal-code-bench/test.go 合并'
  );
  assert.equal(
    agentRowPreview({ work: { phase: 'done', line: '**本轮交付已完成**，详见 `PR #123`' } }, 'idle', false, 0, words),
    '✓ 本轮交付已完成，详见 PR #123'
  );
  assert.equal(plainPreview('**Bold** and `code` with [link](https://example.com)'), 'Bold and code with link');

  const groups = buildQuickCommandGroups(
    '',
    [{ id: 's1', title: 'Implement **IRIS/1** `zero-copy` ref', subtitle: '**Done** in `core`', state: 'unread' }],
    {}
  );
  const agentItem = groups.flatMap(g => g.entries).find(i => i.id === 'agent:s1');
  assert.ok(agentItem);
  assert.equal(agentItem.title, 'Implement IRIS/1 zero-copy ref');
  assert.equal(agentItem.subtitle, 'Done in core');
});

test('Demo exit, tlsPort/viaPins persistence, scanner lifecycle, and refresh safeguards are wired cleanly', () => {
  const wireSrc = readFileSync(new URL('../entry/src/main/ets/models/Wire.ets', import.meta.url), 'utf8');
  assert.ok(wireSrc.includes('viaPins: Record<string, string> = {};'));
  assert.ok(wireSrc.includes('clone(manager?: string): HubProfile'));
  assert.ok(wireSrc.includes('static stringMap('));

  const ctrlSrc = readFileSync(new URL('../entry/src/main/ets/models/ClientConnectionController.ets', import.meta.url), 'utf8');
  assert.ok(ctrlSrc.includes("profile.viaPins = Wire.stringMap(item, 'viaPins')"));
  assert.ok(ctrlSrc.includes("'viaPins', 'hubId', 'pin', 'tlsPort'"));
  assert.ok(ctrlSrc.includes('profile.clone(managerId)'));
  assert.ok(ctrlSrc.includes('this.model.profile.clone(id)'));
  assert.ok(ctrlSrc.includes('saved.clone(manager)'));
  assert.ok(ctrlSrc.includes('this.model.profile.clone()'));
  assert.ok(ctrlSrc.includes('resetDisconnectedState(forDemo: boolean = false)'));

  const headlessSrc = readFileSync(new URL('../entry/src/main/ets/xiaoyi/HeadlessHubService.ets', import.meta.url), 'utf8');
  assert.ok(headlessSrc.includes("profile.tlsPort = Wire.number(item, 'tlsPort', 0)"));
  assert.ok(headlessSrc.includes("profile.viaPins = Wire.stringMap(item, 'viaPins')"));
  assert.ok(headlessSrc.includes('candidateTlsPin(profile.pin, false, profile.baseUrl, profile.tlsPort || 0)'));

  const modelSrc = readFileSync(new URL('../entry/src/main/ets/models/ClientModel.ets', import.meta.url), 'utf8');
  assert.ok(modelSrc.includes('private async exitDemo(): Promise<void>'));
  assert.ok(modelSrc.includes("this.demo && id === 'demo' ? this.exitDemo()"));
  assert.ok(modelSrc.includes("await this.saveProfiles(generation, '')"));
  assert.ok(modelSrc.includes('if (this.retired || generation !== this.generation) return;'));
  assert.ok(modelSrc.includes('this.demoTransition = transition;'));

  const helpersSrc = readFileSync(new URL('../entry/src/main/ets/pages/IndexRouteHelpers.ets', import.meta.url), 'utf8');
  assert.ok(helpersSrc.includes('await phonePairScanner.scanWithSystemUI(abilityCtx)'));
  assert.ok(!helpersSrc.includes('scanBarcode.startScanForResult('));

  const indexSrc = readFileSync(new URL('../entry/src/main/ets/pages/Index.ets', import.meta.url), 'utf8');
  assert.ok(indexSrc.includes("await this.model.forgetProfile('demo')"));
  assert.ok(indexSrc.includes("this.openSheet('connect', this.model.demo ? 'scan' : 'password')"));

  const storeSrc = readFileSync(new URL('../entry/src/main/ets/models/ClientSessionStore.ets', import.meta.url), 'utf8');
  assert.ok(storeSrc.includes('minIntervalMs = 800'));
  assert.ok(storeSrc.includes('shouldRefreshTodo'));
  assert.ok(storeSrc.includes('allowSnapshotWrite'));
  assert.ok(storeSrc.includes('if (shouldFetchRoster) this.rosterRefreshDirty = false;'));
  assert.ok(storeSrc.includes('lastArchiveIndexAt'));

  const feedSrc = readFileSync(new URL('../entry/src/main/ets/models/AssistantFeed.ets', import.meta.url), 'utf8');
  assert.ok(feedSrc.includes('scheduleEventRefresh('));
  assert.ok(feedSrc.includes('if (fromEvent && this.todosReady)'));

  const cardSrc = readFileSync(new URL('../entry/src/main/ets/components/AssistantApprovalCard.ets', import.meta.url), 'utf8');
  assert.ok(cardSrc.includes('reviewVerdictText('));
  assert.ok(cardSrc.includes("if (verdict === 'parked') return tr('todo_wait_kind_parked')"));
  assert.ok(cardSrc.includes('const cardsBySession=new Map<string,AgentDecisionCard[]>()'));
});
