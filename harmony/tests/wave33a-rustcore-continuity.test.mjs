import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { startCore, requestObject } from './core-host/host.mjs';
import { createHostReplayContinuityFactory, createHostReplayTracker } from './core-host/continuity-client.mjs';

registerHooks({
  resolve(specifier, context, next) {
    if (specifier.startsWith('@kit.') || specifier === 'libpersona_screen_video.so') return { url: 'w33a-kit:' + specifier, shortCircuit: true };
    if (context.parentURL?.includes('/entry/src/main/ets/') && specifier.startsWith('.')) {
      const base = new URL(specifier, context.parentURL);
      if (existsSync(base)) return { url: base.href, shortCircuit: true };
      const tsUrl = new URL(specifier + '.ts', context.parentURL);
      if (existsSync(tsUrl)) return { url: tsUrl.href, shortCircuit: true };
      const etsUrl = new URL(specifier + '.ets', context.parentURL);
      if (existsSync(etsUrl)) return { url: etsUrl.href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url.startsWith('w33a-kit:')) {
      return {
        format: 'module',
        shortCircuit: true,
        source: `
          export const common = {};
          export const bundleManager = { getBundleInfoForSelf() { return { name: 'com.example.persona' }; } };
          export const cert = {};
          export const cryptoFramework = {};
          export const deviceInfo = {};
          export const hilog = { debug(){}, info(){}, warn(){}, error(){} };
          export const i18n = { getSystemLanguage() { return 'en-US'; } };
          export const rcp = {};
          export const socket = {};
          export const connection = {};
          export const relationalStore = {};
          export const util = { generateRandomUUID: () => 'w33a-uuid' };
          export const url = { URL: { parseURL: (value) => new URL(value) } };
          export default {};
        `
      };
    }
    if (url.endsWith('.ets') || url.endsWith('.ts')) {
      const raw = readFileSync(new URL(url), 'utf8')
        .replace(/^@ObservedV2\s*$/gm, '')
        .replace(/^(\s*)@Trace\s+/gm, '$1')
        .replace(/^@Concurrent\s*$/gm, '');
      return { format: 'module', shortCircuit: true, source: stripTypeScriptTypes(raw, { mode: 'transform' }) };
    }
    return next(url, context);
  }
});

const {
  CoreContinuityDriver,
  ackAction,
  afterAction,
  applyChatPatchOps,
  chatEventAction,
  closeChatAction,
  continueFillAction,
  effectToTranscriptAction,
  fillFailedAction,
  hubChangedAction,
  latestAction,
  loadOlderAction,
  olderAction,
  olderFailedAction,
  openChatAction,
  openFoldAction,
  payloadActionFromKind,
  pushedAction,
  rangeAction,
  rangeFailedAction,
  reconnectedAction,
  reloadedAction,
  toWireBatch,
  toWireSnapshot,
  wirePayloadAction
} = await import('../entry/src/main/ets/core/CoreContinuityDriver.ts');
const { TranscriptModel } = await import('../entry/src/main/ets/models/TranscriptModel.ets');
const { FALLBACK_ITEMS_FAILURE } = await import('../entry/src/main/ets/core/ItemsLoadRecovery.ts');

async function withHostReplay(context, fn) {
  const core = startCore();
  const tracker = createHostReplayTracker();
  context.after(() => core.kill(), { timeout: 1_000 });
  try {
    await fn(core, tracker);
  } finally {
    try {
      await tracker.whenSettled();
      await core.end();
    } finally {
      core.kill();
    }
  }
}

test('TranscriptModel drives full production lifecycle via CoreContinuityDriver + real Rust host_replay with zero leaked handles', { timeout: 60_000 }, async (context) => {
  await withHostReplay(context, async (core, tracker) => {
    const baseFactory = createHostReplayContinuityFactory(core, tracker);
    let coreFlushCalls = 0;
    const spyingFactory = () => {
      const inner = baseFactory();
      return {
        open: (host) => inner.open(host),
        dispatch: (action) => inner.dispatch(action),
        drain: (chat) => inner.drain(chat),
        flush: (timeoutMillis) => {
          coreFlushCalls++;
          return inner.flush(timeoutMillis);
        },
        close: () => inner.close()
      };
    };

    const cachedSnapshot = {
      items: [{ id: '2#0', seq: 2, role: 'user', kind: 'text', text: 'cached prompt' }],
      covered: 2,
      history: 'hist-prod',
      hasMore: true,
      loadedOnce: true
    };
    const sent = [];
    const writes = [];
    const published = [];
    const previews = [];
    const toolChanges = [];
    const calls = [];

    const foldItem = {
      id: 'fold:3#0',
      seq: 3,
      kind: 'fold',
      fold: { through_seq: 4, through_id: '4#0', tools: 1, thoughts: 0 }
    };
    const latestItems = [
      { id: '2#0', seq: 2, role: 'user', kind: 'text', text: 'cached prompt' },
      foldItem,
      { id: '5#0', seq: 5, role: 'assistant', kind: 'text', text: 'initial reply' }
    ];

    let olderCallCount = 0;
    const repository = {
      async call(path) {
        calls.push(path);
        if (path.includes('after_seq=5')) {
          return {
            items: [{ id: '6#0', seq: 6, role: 'assistant', kind: 'text', text: 'filled gap 6' }],
            history: 'hist-prod',
            from_seq: 5,
            to_seq: 6
          };
        }
        if (path.includes('before_seq=2')) {
          olderCallCount++;
          return {
            items: [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'oldest 1' }],
            history: 'hist-prod',
            has_more: false
          };
        }
        if (path.includes('from_seq=3&through_seq=4')) {
          return {
            items: [{ id: '3#0', seq: 3, kind: 'tool_use', tool_name: 'Read', tool_use_id: 'tu-3' }],
            more: true
          };
        }
        if (path.includes('from_seq=4&through_seq=4')) {
          return {
            items: [{ id: '4#0', seq: 4, kind: 'tool_result', tool_use_id: 'tu-3', text: 'ok' }],
            more: false
          };
        }
        return {
          items: latestItems,
          history: 'hist-prod',
          to_seq: 5,
          has_more: true,
          tail_branches: [
            { branch_id: 'br-1', group_id: 'bg-1', anchor_item_id: '5#0', kind: 'rewind', item_count: 1 }
          ]
        };
      },
      transport: { send(text) { sent.push(JSON.parse(text)); } }
    };

    const model = new TranscriptModel(
      { machine: 'mac-prod', session: 'sess-prod', id: 'sess-prod' },
      repository,
      {
        async get() { return JSON.stringify(cachedSnapshot); },
        async put(k, v) { writes.push({ key: k, snapshot: JSON.parse(v) }); }
      },
      'prod-key',
      (items, hasMore, ready) => published.push({ items, hasMore, ready }),
      (err) => { throw err; },
      (text) => previews.push(text),
      () => toolChanges.push(model.liveTools.map((t) => t.name)),
      true,
      { continuityCoreFactory: spyingFactory }
    );

    // 1. Cold cached open -> subscribe (without since_seq!) -> latest
    await model.open();
    assert.equal(model.continuityMode, 'rustcore');
    assert.equal(tracker.openedCount, 1);
    assert.equal(tracker.activeCount, 1);
    assert.equal(sent.length, 1);
    assert.equal(sent[0].type, 'subscribe');
    assert.equal('since_seq' in sent[0], false, 'unanchored cold subscribe must omit since_seq');
    assert.equal(model.anchored, true);
    assert.equal(model.history(), 'hist-prod');
    assert.equal(model.tailBranches().length, 1);
    assert.deepEqual(published.at(-1).items.map((i) => i.seq), [2, 3, 5]);
    assert.equal(published.at(-1).hasMore, true);
    assert.equal(published.at(-1).ready, true);

    // 2. Delta + live_tools + contiguous WS frame + turn_duration clearing live tools
    model.receive({ type: 'live_tools', machine_id: 'mac-prod', session_id: 'sess-prod', tools: [{ id: 't1', name: 'Bash' }], active: true });
    model.receive({ type: 'delta', machine_id: 'mac-prod', session_id: 'sess-prod', text: 'Streaming reply' });
    assert.deepEqual(toolChanges.at(-1), ['Bash']);
    assert.deepEqual(previews.at(-1), 'Streaming reply');

    // Gapped WS push (seq 7 with from_seq=6 > covered=5) triggers fetch_after (after_seq=5)!
    model.receive({
      type: 'items',
      machine_id: 'mac-prod',
      session_id: 'sess-prod',
      items: [
        { id: '7#0', seq: 7, role: 'assistant', kind: 'text', text: 'gap tip 7' },
        { id: '8#0', seq: 8, kind: 'turn_duration', turn_duration: { duration_ms: 120 } }
      ],
      history: 'hist-prod',
      from_seq: 6,
      to_seq: 8
    });
    await model.continuityDriver.ack();
    // Wait for async fetch_after HTTP + Rust after() ack to settle
    for (let i = 0; i < 20 && !published.at(-1).items.some((item) => item.seq === 6); i++) {
      await new Promise((r) => setTimeout(r, 15));
    }
    assert.ok(calls.some((p) => p.includes('after_seq=5')), 'gap push triggered fetch_after=5');
    assert.deepEqual(published.at(-1).items.map((i) => i.seq), [2, 3, 5, 6, 7, 8]);
    assert.deepEqual(model.liveTools, [], 'turn_duration cleared live tools');

    // 3. older() via Rust FetchOlder
    await model.older();
    assert.equal(olderCallCount, 1);
    assert.deepEqual(published.at(-1).items.map((i) => i.seq), [1, 2, 3, 5, 6, 7, 8]);
    assert.equal(published.at(-1).hasMore, false);

    // 4. unfold() multi-page via Rust FetchRange
    await model.unfold('fold:3#0');
    assert.ok(calls.some((p) => p.includes('from_seq=3&through_seq=4')));
    assert.ok(calls.some((p) => p.includes('from_seq=4&through_seq=4')));
    assert.deepEqual(published.at(-1).items.map((i) => i.id), ['1#0', '2#0', '3#0', '4#0', '5#0', '6#0', '7#0', '8#0']);

    // 5. Reconnect while anchored -> subscribe WITH since_seq matching Rust covered!
    await model.onSocketReconnected();
    assert.equal(sent.at(-1).type, 'subscribe');
    assert.equal(sent.at(-1).since_seq, model.continuityDriver.covered);
    assert.equal(sent.at(-1).since_seq, 6);

    // 6. WS items_replace -> Session::reload -> new history & tail_branches cleared
    model.receive({
      type: 'items_replace',
      machine_id: 'mac-prod',
      session_id: 'sess-prod',
      items: [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'replaced root' }],
      history: 'hist-replaced',
      to_seq: 1,
      has_more: false
    });
    await model.continuityDriver.ack();
    assert.equal(model.history(), 'hist-replaced');
    assert.deepEqual(model.tailBranches(), []);
    assert.deepEqual(published.at(-1).items.map((i) => i.text), ['replaced root']);

    // 7. flush() only awaits snapshot persist, NEVER calls coreFlush(), and close() synchronously tears down handle!
    await model.flush();
    assert.equal(coreFlushCalls, 0, 'CoreContinuityDriver must never call coreFlush() on UI thread');
    assert.ok(writes.length >= 1);
    assert.equal(writes.at(-1).snapshot.history, 'hist-replaced');

    const closePromise = model.close();
    assert.equal(tracker.activeCount, 0, 'close() must synchronously close PersonaCore handle');
    assert.equal(tracker.closedCount, 1);
    assert.equal(model.continuityDriver.closed, true);
    await closePromise;
    await tracker.whenSettled();
    assert.equal(tracker.liveHandles.size, 0, 'zero leaked host_replay handles');
    assert.equal(sent.at(-1).type, 'unsubscribe');
  });
});

test('CoreContinuityDriver typed helpers, wire_payload path, rejection reporting, and late-callback fencing work against host_replay', { timeout: 60_000 }, async (context) => {
  await withHostReplay(context, async (core, tracker) => {
    const factory = createHostReplayContinuityFactory(core, tracker);
    const states = [];
    const effects = [];
    const rejections = [];

    const driver = new CoreContinuityDriver('m1/s1', {
      clientFactory: factory,
      callbacks: {
        onStateChanged: (state) => states.push(state),
        onEffect: (request, foldId) => effects.push({ request: requestObject(request), foldId }),
        onRejected: (reason) => rejections.push(reason)
      }
    });

    // Verify typed helper conversions
    assert.deepEqual(toWireSnapshot(null), { items_json: '[]', history: null, covered: 0, has_more: null, loaded_once: false });
    assert.equal(openChatAction('c', null).kind, 'open_chat');
    assert.equal(closeChatAction('c').kind, 'close_chat');
    assert.equal(continueFillAction('c').kind, 'continue_fill');
    assert.equal(hubChangedAction('c').kind, 'hub_changed');
    assert.equal(ackAction('c', 7).seq, 7);
    assert.equal(loadOlderAction('c').event.kind, 'load_older');
    assert.equal(openFoldAction('c', 'f1').event.fold_id, 'f1');
    assert.equal(fillFailedAction('c').event.kind, 'fill_failed');
    assert.equal(olderFailedAction('c').event.kind, 'older_failed');
    assert.equal(rangeFailedAction('c', 'f1').event.fold_id, 'f1');
    assert.equal(reconnectedAction('c').event.kind, 'reconnected');
    assert.equal(wirePayloadAction('c', { kind: 'latest', body: '{}' }).kind, 'wire_payload');
    assert.equal(payloadActionFromKind('c', 'newer', '{}').payload.kind, 'newer');
    assert.equal(chatEventAction('c', { kind: 'reconnected' }).kind, 'chat');
    assert.equal(latestAction('c', { items: [] }).event.kind, 'latest');
    assert.equal(pushedAction('c', { items: [] }).event.kind, 'pushed');
    assert.equal(afterAction('c', { items: [] }).event.kind, 'after');
    assert.equal(reloadedAction('c', [], 'h', 1, false).event.kind, 'reloaded');
    assert.equal(olderAction('c', [], true).event.kind, 'older');
    assert.equal(rangeAction('c', 'f1', [], false).event.kind, 'range');
    assert.deepEqual(toWireBatch({ items: [], history: 'h', fromSeq: 1, toSeq: 2, backlog: true, hasMore: false, moreAfter: true }),
      { items_json: '[]', history: 'h', from_seq: 1, to_seq: 2, committed_to_seq: null, backlog: true, has_more: false, more_after: true });
    assert.deepEqual(effectToTranscriptAction({ kind: 'fetch_after', after_seq: 9 }), { kind: 'fetch_after', afterSeq: 9 });

    const opsApplied = applyChatPatchOps(
      [{ id: '1#0', seq: 1, kind: 'text', text: 'a' }],
      [
        { kind: 'update', index: 0, id: '1#0', json: '{"id":"1#0","seq":1,"kind":"text","text":"b"}' },
        { kind: 'insert', index: 1, id: '2#0', json: '{"id":"2#0","seq":2,"kind":"text","text":"c"}' },
        { kind: 'remove', index: 0 }
      ]
    );
    assert.deepEqual(opsApplied, [{ id: '2#0', seq: 2, kind: 'text', text: 'c' }]);

    // Drive wire_payload('latest') + wire_payload('frame') + hubChanged + wire_payload('newer') + wire_payload('older')
    await driver.openChat(null);
    await driver.wirePayload('latest', JSON.stringify({
      items: [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'hello' }],
      history: 'h-wire',
      to_seq: 1,
      has_more: true
    }));
    assert.equal(driver.covered, 1);
    assert.equal(driver.verified, true);
    assert.deepEqual(driver.items.map((i) => i.text), ['hello']);

    // WS frame targeting this chat (matches `<epoch>|m1/s1` suffix rule in Rust runtime!)
    await driver.wirePayload('frame', JSON.stringify({
      type: 'items',
      machine_id: 'm1',
      session_id: 's1',
      items: [{ id: '2#0', seq: 2, role: 'assistant', kind: 'text', text: 'ws ok' }],
      history: 'h-wire',
      from_seq: 1,
      to_seq: 2
    }));
    assert.deepEqual(driver.items.map((i) => i.text), ['hello', 'ws ok']);
    assert.equal(driver.covered, 2);

    // hubChanged -> emits fetch_after(after_seq=2), answered by wirePayload('newer')
    await driver.hubChanged();
    assert.deepEqual(effects.at(-1).request, { kind: 'fetch_after', after_seq: 2 });
    await driver.wirePayload('newer', JSON.stringify({
      items: [{ id: '3#0', seq: 3, role: 'assistant', kind: 'text', text: 'after 2' }],
      history: 'h-wire',
      from_seq: 2,
      to_seq: 3
    }));
    assert.deepEqual(driver.items.map((i) => i.text), ['hello', 'ws ok', 'after 2']);

    // Malformed wire_payload triggers Effect::Rejected cleanly
    await driver.wirePayload('latest', '{"items":[]}');
    assert.equal(rejections.length, 1);
    assert.match(rejections[0], /missing_key: has_more/);

    // resetScope closes old handle and opens fresh generation
    const prevGen = driver.generation;
    driver.resetScope();
    assert.equal(driver.generation, prevGen + 1);
    assert.equal(tracker.activeCount, 0);

    // Reopen + close + verify late callbacks after close are ignored
    await driver.openChat(null);
    const statesBeforeClose = states.length;
    const effectsBeforeClose = effects.length;
    driver.close();
    assert.equal(driver.closed, true);
    assert.equal(tracker.activeCount, 0);
    await driver.latest({ items: [{ id: '9#0', seq: 9, kind: 'text', text: 'late' }], history: 'h', toSeq: 9, hasMore: false });
    assert.equal(states.length, statesBeforeClose);
    assert.equal(effects.length, effectsBeforeClose);

    await tracker.whenSettled();
    assert.equal(tracker.liveHandles.size, 0);
  });
});

test('CoreContinuityDriver falls back cleanly to TranscriptSync ONLY when NAPI handle fails to open', async () => {
  const states = [];
  const effects = [];
  const driver = new CoreContinuityDriver('m1/s1', {
    clientFactory: () => ({
      open() { throw new Error('napi_open_failed'); },
      dispatch() { return false; },
      drain() { return null; },
      flush() { return false; },
      close() {}
    }),
    callbacks: {
      onStateChanged: (state) => states.push(state),
      onEffect: (req) => effects.push(req)
    }
  });

  await driver.openChat(null);
  assert.equal(driver.mode, 'fallback');
  assert.equal(driver.usesRustCore, false);
  await driver.latest({
    items: [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'fallback ok' }],
    history: 'h-fb',
    toSeq: 1,
    hasMore: true
  });
  assert.equal(driver.covered, 1);
  assert.equal(driver.items[0].text, 'fallback ok');
  await driver.loadOlder();
  assert.equal(effects.at(-1).kind, 'fetch_older');
  assert.equal(effects.at(-1).before_seq, 1);
  driver.close();
  assert.equal(driver.closed, true);
});

test('TranscriptModel layers fallback:true, snapshotPacker, and readPlanDetails cleanly over PersonaCore host_replay', { timeout: 60_000 }, async (context) => {
  await withHostReplay(context, async (core, tracker) => {
    const factory = createHostReplayContinuityFactory(core, tracker);
    let mode = 'fallback';
    let packedCalls = 0;
    const writes = [];
    const prevPacker = TranscriptModel.snapshotPacker;
    TranscriptModel.snapshotPacker = async (snap) => {
      packedCalls++;
      return JSON.stringify(snap);
    };

    const planCall = {
      id: '1#0',
      seq: 1,
      kind: 'tool_use',
      tool_name: 'TodoWrite',
      tool_use_id: 'p1',
      tool_input: { todos: [{ content: 'Step 1', status: 'completed' }, { content: 'Step 2', activeForm: 'Working', status: 'in_progress' }] }
    };
    const planReceipt = { id: '2#0', seq: 2, kind: 'tool_result', tool_use_id: 'p1', text: 'ok' };

    try {
      const model = new TranscriptModel(
        { machine: 'm-layer', session: 's-layer', id: 's-layer' },
        {
          async call(path) {
            if (path.includes('after_seq=0')) {
              return { history: 'h-layer', items: [planCall, planReceipt], from_seq: 0, to_seq: 5 };
            }
            if (path.includes('before_seq=5')) {
              return { items: [{ id: '3#0', seq: 3, kind: 'text', text: 'older fallback' }], history: 'h-layer', has_more: false };
            }
            if (mode === 'fallback') {
              return { items: [{ id: '5#0', seq: 5, kind: 'text', text: 'degraded' }], history: 'h-layer', to_seq: 5, has_more: true, fallback: true };
            }
            return { items: [{ id: '5#0', seq: 5, kind: 'text', text: 'authoritative' }], history: 'h-layer', to_seq: 5, has_more: false };
          },
          transport: { send() {} }
        },
        { async get() { return ''; }, async put(_k, v) { writes.push(JSON.parse(v)); } },
        'layer-key',
        () => {},
        (err) => { throw err; },
        undefined,
        undefined,
        true,
        { continuityCoreFactory: factory, autoRetry: false }
      );

      await model.open();
      assert.equal(model.partial, true);
      assert.equal(model.anchored, false);
      assert.deepEqual(model.pageError, FALLBACK_ITEMS_FAILURE);
      assert.equal(writes.length, 0, 'fallback:true must never persist');
      await model.older();
      assert.equal(writes.length, 0, 'older under fallback:true must not persist');

      mode = 'ok';
      await model.retryNow();
      assert.equal(model.anchored, true);
      assert.equal(model.partial, false);
      assert.equal(model.pageError, null);
      assert.ok(packedCalls >= 1, 'snapshotPacker invoked on authoritative persist');
      assert.equal(writes.at(-1).items[0].text, 'authoritative');

      const plan = await model.readPlanDetails(
        { done: 1, total: 2, current: 'Working', sourceId: '', complete: false, steps: [] },
        () => true
      );
      assert.equal(plan?.complete, true);
      assert.equal(plan?.current, 'Working');

      await model.close();
      await tracker.whenSettled();
      assert.equal(tracker.liveHandles.size, 0);
    } finally {
      TranscriptModel.snapshotPacker = prevPacker;
    }
  });
});

test('All 39 shared continuity fixtures (95 steps) pass through CoreContinuityDriver + real Rust host_replay with zero leaked handles', { timeout: 120_000 }, async (context) => {
  await withHostReplay(context, async (core, tracker) => {
    const factory = createHostReplayContinuityFactory(core, tracker);
    const dir = new URL('../../spec/fixtures/continuity/', import.meta.url);
    const files = readdirSync(dir).filter((f) => f.endsWith('.json')).sort();
    let cases = 0;
    let steps = 0;

    for (const file of files) {
      const doc = JSON.parse(readFileSync(new URL(file, dir), 'utf8'));
      for (const fixture of doc.cases) {
        cases++;
        const emitted = [];
        const driver = new CoreContinuityDriver('fixture/continuity', {
          clientFactory: factory,
          callbacks: {
            onEffect: (request) => emitted.push(requestObject(request)),
            onRejected: (reason) => { throw new Error(fixture.name + ' rejected: ' + reason); }
          }
        });
        const initial = fixture.input.initial;
        await driver.openChat({
          items: initial.items ?? [],
          history: initial.history ?? null,
          covered: initial.covered ?? 0,
          hasMore: initial.has_more ?? null,
          loadedOnce: initial.loaded_once === true
        });
        assert.equal(emitted.length, 0);

        const foldIds = new Set(fixture.input.events.filter((e) => e.kind === 'open_fold').map((e) => e.fold_id));
        const foldId = foldIds.values().next().value ?? null;

        for (let i = 0; i < fixture.input.events.length; i++) {
          const ev = fixture.input.events[i];
          const expected = fixture.expected[i];
          emitted.length = 0;
          const batch = {
            items: ev.items ?? [],
            history: ev.history ?? null,
            fromSeq: ev.from_seq ?? null,
            toSeq: ev.to_seq ?? null,
            backlog: ev.backlog === true,
            hasMore: ev.has_more ?? null,
            moreAfter: ev.more_after === true
          };
          switch (ev.kind) {
            case 'continue_fill': await driver.continueFill(); break;
            case 'http_latest': await driver.latest(batch); break;
            case 'ws_items': await driver.pushed(batch); break;
            case 'http_after': await driver.after(batch); break;
            case 'http_reload': await driver.reloaded(ev.items ?? [], ev.history ?? null, ev.to_seq ?? null, ev.has_more === true); break;
            case 'http_older': await driver.older(ev.items ?? [], ev.has_more === true); break;
            case 'http_range': await driver.range(null, ev.items ?? [], ev.more === true); break;
            case 'reconnect': await driver.reconnect(true); break;
            case 'load_older': await driver.loadOlder(); break;
            case 'open_fold': await driver.openFold(ev.fold_id ?? ''); break;
            default: throw new Error('unknown fixture event: ' + ev.kind);
          }

          const label = `${fixture.name} step ${i}`;
          const expectedActions = expected.actions.map((a) => (a.kind === 'fetch_range' && foldId ? { ...a, fold_id: foldId } : a));
          assert.deepStrictEqual(driver.items, expected.items, label + ' items');
          assert.equal(driver.covered, expected.covered, label + ' covered');
          assert.equal(driver.history, expected.history, label + ' history');
          assert.equal(driver.hasMore, expected.has_more, label + ' has_more');
          assert.equal(driver.loadedOnce, expected.loaded_once, label + ' loaded_once');
          assert.deepStrictEqual(emitted, expectedActions, label + ' actions');
          steps++;
        }

        driver.close();
        assert.equal(tracker.activeCount, 0, fixture.name + ' active handle count must drop to 0');
      }
    }

    await tracker.whenSettled();
    assert.equal(tracker.liveHandles.size, 0);
    assert.equal(cases, 39);
    assert.equal(steps, 95);
  });
});

test('Regression 1: fetch_after HTTP failure in rustcore mode releases fillRunning gate for subsequent gap recovery', { timeout: 60_000 }, async (context) => {
  await withHostReplay(context, async (core, tracker) => {
    const factory = createHostReplayContinuityFactory(core, tracker);
    let failNextAfter = true;
    const afterCalls = [];
    const errors = [];
    const published = [];

    const model = new TranscriptModel(
      { machine: 'm-fill', session: 's-fill', id: 's-fill' },
      {
        async call(path) {
          if (path.includes('after_seq=')) {
            afterCalls.push(path);
            if (failNextAfter) {
              failNextAfter = false;
              throw new Error('fill_network_down');
            }
            return {
              items: [
                { id: '2#0', seq: 2, role: 'assistant', kind: 'text', text: 'filled 2' },
                { id: '3#0', seq: 3, role: 'assistant', kind: 'text', text: 'filled 3' }
              ],
              history: 'h-fill',
              from_seq: 1,
              to_seq: 3
            };
          }
          return {
            items: [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'root 1' }],
            history: 'h-fill',
            to_seq: 1,
            has_more: false
          };
        },
        transport: { send() {} }
      },
      { async get() { return ''; }, async put() {} },
      'fill-err-key',
      (items) => published.push(items),
      (err) => errors.push(err.message),
      undefined,
      undefined,
      true,
      { continuityCoreFactory: factory }
    );

    try {
      await model.open();
      assert.equal(model.continuityMode, 'rustcore');

      // Gap push #1 -> fetch_after fails
      model.receive({
        type: 'items',
        machine_id: 'm-fill',
        session_id: 's-fill',
        items: [{ id: '3#0', seq: 3, role: 'assistant', kind: 'text', text: 'gap 3' }],
        history: 'h-fill',
        from_seq: 2,
        to_seq: 3
      });
      for (let i = 0; i < 30 && errors.length === 0; i++) {
        await new Promise((r) => setTimeout(r, 15));
      }
      assert.deepEqual(errors, ['fill_network_down']);
      assert.equal(afterCalls.length, 1);

      // Gap push #2 -> fetch_after MUST NOT be deadlocked by fillRunning
      model.receive({
        type: 'items',
        machine_id: 'm-fill',
        session_id: 's-fill',
        items: [{ id: '4#0', seq: 4, role: 'assistant', kind: 'text', text: 'gap 4' }],
        history: 'h-fill',
        from_seq: 3,
        to_seq: 4
      });
      for (let i = 0; i < 30 && !published.at(-1).some((item) => item.seq === 2); i++) {
        await new Promise((r) => setTimeout(r, 15));
      }
      assert.equal(afterCalls.length, 2);
      assert.deepEqual(published.at(-1).map((i) => i.seq), [1, 2, 3, 4]);
    } finally {
      await model.close();
      await tracker.whenSettled();
    }
  });
});

test('Regression 2: WS items push arriving during async latest() ack window does not leave stale unanchoredReducer freezing future patches', { timeout: 60_000 }, async (context) => {
  await withHostReplay(context, async (core, tracker) => {
    const baseFactory = createHostReplayContinuityFactory(core, tracker);
    let delayNextAck = false;
    let releaseAck = null;

    const delayingFactory = () => {
      const inner = baseFactory();
      let wrappedHost = null;
      return {
        open(host) {
          wrappedHost = {
            changed: (version) => {
              if (delayNextAck) {
                delayNextAck = false;
                new Promise((resolve) => { releaseAck = resolve; }).then(() => host.changed(version));
                return;
              }
              host.changed(version);
            },
            changedChat: host.changedChat,
            run: (effect) => host.run(effect)
          };
          inner.open(wrappedHost);
        },
        dispatch: (action) => inner.dispatch(action),
        drain: (chat) => inner.drain(chat),
        flush: (ms) => inner.flush(ms),
        close: () => inner.close()
      };
    };

    const published = [];
    const calls = [];
    let latestResolved = false;

    const model = new TranscriptModel(
      { machine: 'm-win', session: 's-win', id: 's-win' },
      {
        async call(path) {
          calls.push(path);
          if (path.includes('after_seq=1')) {
            return {
              items: [{ id: '2#0', seq: 2, role: 'assistant', kind: 'text', text: 'filled 2' }],
              history: 'h-win',
              from_seq: 1,
              to_seq: 2
            };
          }
          delayNextAck = true;
          latestResolved = true;
          return {
            items: [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'root 1' }],
            history: 'h-win',
            to_seq: 1,
            has_more: false
          };
        },
        transport: { send() {} }
      },
      { async get() { return ''; }, async put() {} },
      'win-key',
      (items) => published.push(items),
      (err) => { throw err; },
      undefined,
      undefined,
      true,
      { continuityCoreFactory: delayingFactory }
    );

    try {
      const openPromise = model.open();
      for (let i = 0; i < 40 && !releaseAck; i++) {
        await new Promise((r) => setTimeout(r, 10));
      }
      assert.equal(latestResolved, true);
      assert.equal(model.anchored, false, 'still awaiting latest() ack');

      // WS push arrives right during the async latest() ack window (creates unanchoredReducer)
      model.receive({
        type: 'items',
        machine_id: 'm-win',
        session_id: 's-win',
        items: [{ id: '3#0', seq: 3, role: 'assistant', kind: 'text', text: 'during ack' }],
        history: 'h-win',
        from_seq: 2,
        to_seq: 3
      });

      // Release latest() ack
      releaseAck();
      await openPromise;
      for (let i = 0; i < 40 && !calls.some((p) => p.includes('after_seq=1')); i++) {
        await new Promise((r) => setTimeout(r, 10));
      }
      assert.equal(model.anchored, true);
      assert.ok(calls.some((p) => p.includes('after_seq=1')), 'push during ack window triggers catch-up fill');

      // Subsequent Rust ChatPatch (seq 4) MUST NOT be frozen by stale unanchoredReducer
      model.receive({
        type: 'items',
        machine_id: 'm-win',
        session_id: 's-win',
        items: [{ id: '4#0', seq: 4, role: 'assistant', kind: 'text', text: 'live after 4' }],
        history: 'h-win',
        from_seq: 3,
        to_seq: 4
      });
      await model.continuityDriver.ack();
      assert.ok(published.at(-1).some((i) => i.seq === 4 && i.text === 'live after 4'), 'future patches publish cleanly');
    } finally {
      await model.close();
      await tracker.whenSettled();
    }
  });
});

test('Regression 3: back-to-back WS frames on a new history before async drain keep FIFO order and never double-reset historyEpoch', { timeout: 60_000 }, async (context) => {
  await withHostReplay(context, async (core, tracker) => {
    const factory = createHostReplayContinuityFactory(core, tracker);
    let latestCalls = 0;
    const published = [];

    const model = new TranscriptModel(
      { machine: 'm-fifo', session: 's-fifo', id: 's-fifo' },
      {
        async call() {
          latestCalls++;
          return {
            items: [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'h1 item' }],
            history: 'h1',
            to_seq: 1,
            has_more: false
          };
        },
        transport: { send() {} }
      },
      { async get() { return ''; }, async put() {} },
      'fifo-key',
      (items) => published.push(items),
      (err) => { throw err; },
      undefined,
      undefined,
      true,
      { continuityCoreFactory: factory }
    );

    try {
      await model.open();
      assert.equal(model.history(), 'h1');

      // Send two back-to-back WS frames for new history h2 synchronously before host_replay drains frame 1
      model.receive({
        type: 'items',
        machine_id: 'm-fifo',
        session_id: 's-fifo',
        items: [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'h2 first' }],
        history: 'h2',
        from_seq: 0,
        to_seq: 1
      });
      model.receive({
        type: 'items',
        machine_id: 'm-fifo',
        session_id: 's-fifo',
        items: [{ id: '2#0', seq: 2, role: 'assistant', kind: 'text', text: 'h2 second' }],
        history: 'h2',
        from_seq: 1,
        to_seq: 2
      });

      for (let i = 0; i < 40 && published.at(-1).length < 2; i++) {
        await new Promise((r) => setTimeout(r, 15));
      }
      await model.continuityDriver.ack();
      assert.equal(model.history(), 'h2');
      assert.deepEqual(published.at(-1).map((i) => i.text), ['h2 first', 'h2 second']);
      assert.equal(latestCalls, 1, 'back-to-back h2 frames did not trigger spurious latest()');
    } finally {
      await model.close();
      await tracker.whenSettled();
    }
  });
});

test('Regression 4: older() and unfold() wait cleanly when changed(ack) arrives before effects TSFN, and propagate HTTP rejections without unhandled rejections', { timeout: 60_000 }, async (context) => {
  await withHostReplay(context, async (core, tracker) => {
    const baseFactory = createHostReplayContinuityFactory(core, tracker);
    let reorderNextStep = false;

    const reorderedFactory = () => {
      const inner = baseFactory();
      let wrappedHost = null;
      let deferredEffects = [];
      return {
        open(host) {
          wrappedHost = {
            changed: (version) => {
              host.changed(version);
              if (deferredEffects.length > 0) {
                const toDeliver = deferredEffects.splice(0, deferredEffects.length);
                setTimeout(() => {
                  for (const eff of toDeliver) host.run(eff);
                }, 15);
              }
            },
            changedChat: host.changedChat,
            run: (effect) => {
              if (reorderNextStep) {
                deferredEffects.push(effect);
                return;
              }
              host.run(effect);
            }
          };
          inner.open(wrappedHost);
        },
        dispatch: (action) => inner.dispatch(action),
        drain: (chat) => inner.drain(chat),
        flush: (ms) => inner.flush(ms),
        close: () => inner.close()
      };
    };

    let failOlder = false;
    let failRange = false;
    const published = [];
    const model = new TranscriptModel(
      { machine: 'm-ooo', session: 's-ooo', id: 's-ooo' },
      {
        async call(path) {
          if (path.includes('before_seq=')) {
            if (failOlder) throw new Error('older_boom');
            return { items: [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'older 1' }], history: 'h-ooo', has_more: false };
          }
          if (path.includes('from_seq=')) {
            if (failRange) throw new Error('range_boom');
            return { items: [{ id: '2#0', seq: 2, kind: 'tool_use', tool_name: 'Read', tool_use_id: 'tu-2' }], more: false };
          }
          return {
            items: [
              { id: 'fold:2#0', seq: 2, kind: 'fold', fold: { through_seq: 2, through_id: '2#0', tools: 1, thoughts: 0 } },
              { id: '3#0', seq: 3, role: 'assistant', kind: 'text', text: 'latest 3' }
            ],
            history: 'h-ooo',
            to_seq: 3,
            has_more: true
          };
        },
        transport: { send() {} }
      },
      { async get() { return ''; }, async put() {} },
      'ooo-key',
      (items) => published.push(items),
      (err) => { throw err; },
      undefined,
      undefined,
      true,
      { continuityCoreFactory: reorderedFactory }
    );

    try {
      await model.open();

      // 1. Reordered ack-before-effect older() failure -> MUST reject directly to caller (not return early!)
      reorderNextStep = true;
      failOlder = true;
      await assert.rejects(model.older(), /older_boom/);
      reorderNextStep = false;

      // 2. Reordered ack-before-effect older() success -> MUST wait for late effect + HTTP before resolving
      reorderNextStep = true;
      failOlder = false;
      await model.older();
      reorderNextStep = false;
      assert.deepEqual(published.at(-1).map((i) => i.seq), [1, 2, 3]);

      // 3. Reordered ack-before-effect unfold() failure -> MUST reject directly to caller
      reorderNextStep = true;
      failRange = true;
      await assert.rejects(model.unfold('fold:2#0'), /range_boom/);
      reorderNextStep = false;

      // 4. Reordered ack-before-effect unfold() success -> MUST wait for late effect + HTTP before resolving
      reorderNextStep = true;
      failRange = false;
      await model.unfold('fold:2#0');
      reorderNextStep = false;
      assert.deepEqual(published.at(-1).map((i) => i.id), ['1#0', '2#0', '3#0']);
    } finally {
      await model.close();
      await tracker.whenSettled();
    }
  });
});

test('Regression 5: CoreContinuityDriver ignores uninitialized patch.version===0 after chat switch and resolves/cleans ackWaiters on switch or dispatch throw', async () => {
  let hostRef = null;
  let drainCount = 0;
  let throwOnSecondDispatch = false;
  let dispatchCalls = 0;
  let lastAckSeq = 0;
  const stateChanges = [];

  const driver = new CoreContinuityDriver('m-stale/s-stale', {
    clientFactory: () => ({
      open(host) { hostRef = host; },
      dispatch(action) {
        dispatchCalls++;
        if (throwOnSecondDispatch && dispatchCalls === 2) {
          throw new Error('synthetic_codec_error');
        }
        if (action.kind === 'ack') {
          lastAckSeq = action.seq;
          setTimeout(() => {
            hostRef.changedChat(action.chat, lastAckSeq);
          }, 5);
        }
        return true;
      },
      drain(_chat) {
        drainCount++;
        if (drainCount === 1) {
          // Simulate stale global wake draining newly-switched activeChatId before OpenChat lands
          return { version: 0, covered: 0, history: null, has_more: null, loaded_once: false, verified: false, acked: null, ops: [] };
        }
        return {
          version: lastAckSeq || 1,
          covered: 5,
          history: 'h-real',
          has_more: false,
          loaded_once: true,
          verified: false,
          acked: lastAckSeq || 1,
          ops: drainCount === 2 ? [{ kind: 'insert', index: 0, id: '5#0', json: '{"id":"5#0","seq":5,"kind":"text","text":"real"}' }] : []
        };
      },
      flush() { return true; },
      close() {}
    }),
    callbacks: {
      onStateChanged: (state) => stateChanges.push(state)
    }
  });

  const open1 = driver.openChat({ items: [], history: 'h-real', covered: 5, hasMore: false, loadedOnce: true });
  // Fire stale global changed() BEFORE OpenChat drains (drain #1 returns patch.version === 0)
  hostRef.changed(99);
  assert.equal(stateChanges.length, 0, 'patch.version === 0 must be ignored');
  assert.equal(driver.history, 'h-real', 'stale version===0 drain must not overwrite snapshot history');

  // Switch activeChatId via a second openChat while open1 is pending -> open1 resolves false cleanly
  const open2 = driver.openChat({ items: [], history: 'h-real', covered: 5, hasMore: false, loadedOnce: true });
  await open1;
  await open2;
  assert.equal(stateChanges.length, 1);
  assert.equal(driver.items[0].text, 'real');

  // Synchronous dispatch throw must clean up ackWaiter without hanging
  throwOnSecondDispatch = true;
  dispatchCalls = 0;
  await driver.latest({ items: [], history: 'h-real', toSeq: 5, hasMore: false });
  driver.close();
});

test('Production wiring invariants: EntryAbility registers NativeCore continuity, CoreContinuityDriver stays NAPI-import-free and never calls flush()', () => {
  const readEts = (rel) => readFileSync(new URL('../entry/src/main/ets/' + rel, import.meta.url), 'utf8');

  const driverSrc = readEts('core/CoreContinuityDriver.ts');
  assert.equal(/import\s+[^;]*libpersona_core_ohos\.so/.test(driverSrc), false, 'CoreContinuityDriver.ts must not statically import libpersona_core_ohos.so');
  assert.equal(/import\s+[^;]*@kit\./.test(driverSrc), false, 'CoreContinuityDriver.ts must stay Kit-free for host testing');
  assert.equal(/\b(?:core|this\.core)\.flush\s*\(/.test(driverSrc), false, 'CoreContinuityDriver.ts must never call core.flush() on the UI thread');

  const nativeCoreSrc = readEts('platform/NativeCore.ets');
  assert.ok(nativeCoreSrc.includes('registerNativeCoreContinuity'));
  assert.ok(nativeCoreSrc.includes('registerContinuityCoreFactory'));
  assert.ok(nativeCoreSrc.includes('new PersonaCore()'));

  const entrySrc = readEts('entryability/EntryAbility.ets');
  assert.ok(entrySrc.includes('registerNativeCoreContinuity()'));

  const tmSrc = readEts('models/TranscriptModel.ets');
  assert.ok(tmSrc.includes('new CoreContinuityDriver('));
  assert.ok(tmSrc.includes('this.driver.close()'));
});
