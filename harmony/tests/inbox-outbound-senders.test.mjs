import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { testFixture } from './support/test-resources.mjs';

let uuidSeq = 0;
globalThis.__senderInboxUUID = () => `cid-synth-${++uuidSeq}`;

registerHooks({
  resolve(specifier, context, next) {
    if (specifier === '@kit.ArkTS') return { url: 'sender-inbox:arkts', shortCircuit: true };
    if (specifier === '../platform/HubTransport' || specifier.endsWith('/platform/HubTransport')) {
      return { url: 'sender-inbox:transport', shortCircuit: true };
    }
    if (specifier === '../platform/LocalStore' || specifier.endsWith('/platform/LocalStore')) {
      return { url: 'sender-inbox:local', shortCircuit: true };
    }
    if (specifier === './ClientModel' && context.parentURL?.endsWith('/InboxWorkspace.ets')) {
      return { url: 'sender-inbox:client', shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ets') && specifier.startsWith('../core/')) {
      return { url: new URL(specifier + '.ts', context.parentURL).href, shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ets') && specifier.startsWith('.')) {
      return { url: new URL(specifier + '.ets', context.parentURL).href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'sender-inbox:arkts') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `
          export const util = {
            generateRandomUUID: () => globalThis.__senderInboxUUID(),
            TextDecoder: { create(_e, opts) { return { decodeToString(b) { return new TextDecoder('utf-8', opts).decode(b); } }; } }
          };
        `
      };
    }
    if (url === 'sender-inbox:transport') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `
          export class HttpFailure extends Error {
            constructor(status, code, resultUnknown = false, resultPending = false, userMessage = '', arg6 = '', _arg7 = '', _arg8 = '', _arg9 = '', rawBody = '') {
              super(code);
              this.status = status;
              this.code = code;
              this.resultUnknown = resultUnknown;
              this.resultPending = resultPending;
              this.userMessage = userMessage;
              this.rawBody = rawBody || arg6;
            }
          }
          export class EndpointConfig {
            constructor(baseUrl = 'https://hub.example.test', hubId = 'hub-1', token = '', pin = '', managerId = 'work') {
              Object.assign(this, { baseUrl, hubId, token, pin, managerId });
            }
          }
          export class HubTransport {
            constructor(config) { this.config = config; }
            async request(path, method = 'GET', body = '', op = '') {
              const out = await globalThis.__senderInboxRequest({ path, method, body: body ? JSON.parse(body) : {}, op });
              return JSON.stringify(out ?? {});
            }
            async requestBytes() { return { data: new ArrayBuffer(0), contentType: 'application/json' }; }
            close() {}
          }
        `
      };
    }
    if (url === 'sender-inbox:local') {
      return { format: 'module', shortCircuit: true, source: 'export class LocalStore {}' };
    }
    if (url === 'sender-inbox:client') {
      return { format: 'module', shortCircuit: true, source: 'export class ClientModel {}' };
    }
    if (url.endsWith('.ets')) {
      const src = readFileSync(new URL(url), 'utf8')
        .replace(/@ObservedV2\s*/g, '')
        .replace(/@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(src), shortCircuit: true };
    }
    return next(url, context);
  }
});

const {
  OutboundSendersCache,
  SENDERS_TTL_MS,
  MAX_SENDERS_CACHE_ENTRIES,
  sanitizeOutboundMentions,
  buildMessagingSendersPath,
  buildMessagingOutboundBody,
  shouldInvalidateInboxSenders,
  shouldInvalidateMessagingSenders
} = await import('../entry/src/main/ets/core/OutboundSenders.ts');

const { buildConnectorThreadReplyBody } = await import('../entry/src/main/ets/core/ConnectorThread.ts');
const { InboxWorkspace, InboxAttachmentDraft } = await import('../entry/src/main/ets/models/InboxWorkspace.ets');
const { AssistantFeedModel } = await import('../entry/src/main/ets/models/AssistantFeed.ets');
const { HubRepository } = await import('../entry/src/main/ets/models/HubRepository.ets');
const { ResourceRow } = await import('../entry/src/main/ets/models/Wire.ets');
const { EndpointConfig, HttpFailure } = await import('sender-inbox:transport');

const createWorkspace = testFixture(InboxWorkspace, (ws) => ws.close());

const BOT_OPTION = {
  key: 'bot:team',
  label: 'Team Bot',
  connector: 'larkcli',
  identity: 'bot',
  chat_scope: 'group',
  available: true,
  hint: 'Posts as the team app'
};

const USER_OPTION = {
  key: 'user:self',
  label: 'Personal Account',
  connector: 'lark',
  identity: 'user',
  chat_scope: 'group',
  available: true,
  hint: 'Uses your own name in this chat'
};

function makeHarness(handler) {
  const calls = [];
  const storeMap = new Map();
  const local = {
    async get(k) { return storeMap.get(k) || ''; },
    async put(k, v) { storeMap.set(k, v); },
    async remove(k) { storeMap.delete(k); }
  };
  globalThis.__senderInboxRequest = async (req) => {
    calls.push(req);
    return handler(req);
  };
  const repo = new HubRepository(new EndpointConfig(), local);
  const client = {
    connected: true,
    demo: false,
    features: ['messaging'],
    profile: { id: 'hub-1', manager: 'work' },
    connectionGeneration: () => 1,
    scope: () => 'hub-1:work',
    owns: (g, s) => g === 1 && s === 'hub-1:work',
    repo: () => repo,
    loadView: async (k) => storeMap.get(k) || '',
    saveView: async (k, v) => { storeMap.set(k, v); },
    mailModuleAllowed: () => true
  };
  return { calls, client, repo };
}

function larkInboxRow(id = 'inbox-lark-1', extra = {}) {
  const data = {
    id,
    source: 'lark',
    kind: 'group',
    account: 'acct-1',
    account_name: 'Synthetic Chat',
    title: 'Design sync',
    sender: 'Teammate A',
    manager: 'work',
    version: 3,
    lark: { feed_id: 'chat-synth-1', reply_to: 'msg-1' },
    ...extra
  };
  const row = ResourceRow.from(data, 'inbox');
  row.manager = 'work';
  row.group = 'hub-1';
  return { data, row };
}

function larkGenericRow(id = 'inbox-msg-1') {
  const data = {
    id,
    source: 'lark',
    kind: 'group',
    account: 'acct-1',
    account_name: 'Synthetic Chat',
    title: 'Project room',
    sender: 'Teammate B',
    manager: 'work',
    conversation: { source: 'lark', id: 'conv-synth-1', account: 'acct-1', start_position: '10', topic: false }
  };
  const row = ResourceRow.from(data, 'inbox');
  row.manager = 'work';
  row.group = 'hub-1';
  return { data, row };
}

function larkCliConnectorRow(id = 'inbox-conn-1') {
  const data = {
    id,
    source: 'larkcli',
    kind: 'group',
    account: 'acct-cli',
    account_name: 'Connector Bot',
    title: 'Release alerts',
    manager: 'work',
    connector: { thread: 'thread-synth-9', label: 'Group', reply_to: 'Release alerts', can_reply: true }
  };
  const row = ResourceRow.from(data, 'inbox');
  row.manager = 'work';
  row.group = 'hub-1';
  return { data, row };
}

test('OutboundSendersCache enforces 30s TTL, max 100 entries, in-flight dedup, 404/405 fail-open, and 5xx rejection', async () => {
  let now = 1000;
  const cache = new OutboundSendersCache(() => now);
  let fetches = 0;
  let release;
  const gate = new Promise((r) => { release = r; });

  const p1 = cache.load('k1', async () => { fetches++; return gate; }, () => false);
  const p2 = cache.load('k1', async () => { fetches++; return {}; }, () => false);
  assert.equal(fetches, 1, 'concurrent loads dedupe into one fetch');
  release({ options: [BOT_OPTION], default_sender: 'bot:team' });
  const [r1, r2] = await Promise.all([p1, p2]);
  assert.equal(r1.defaultSender, 'bot:team');
  assert.equal(r2.options.length, 1);
  assert.equal(cache.peek('k1')?.defaultSender, 'bot:team');

  // Expires after SENDERS_TTL_MS (30s).
  now += SENDERS_TTL_MS;
  assert.equal(cache.peek('k1'), null);

  // 404/405 legacy hub fails open (returns null and caches empty snapshot).
  const legacy = await cache.load(
    'k-legacy',
    async () => { throw new HttpFailure(404, 'not_found'); },
    (e) => e.status === 404 || e.status === 405
  );
  assert.equal(legacy, null);
  assert.deepEqual(cache.peek('k-legacy'), { options: [], defaultSender: '' });

  // Transient 5xx rejects without caching empty snapshot.
  await assert.rejects(() => cache.load(
    'k-err',
    async () => { throw new HttpFailure(503, 'unavailable'); },
    (e) => e.status === 404 || e.status === 405
  ));
  assert.equal(cache.peek('k-err'), null);

  // Max 100 entries LRU bound.
  for (let i = 0; i < MAX_SENDERS_CACHE_ENTRIES + 12; i++) {
    await cache.load('slot-' + i, async () => ({ options: [], default_sender: '' }), () => false);
  }
  assert.equal(cache.peek('slot-0'), null);
  assert.notEqual(cache.peek('slot-' + (MAX_SENDERS_CACHE_ENTRIES + 11)), null);
});

test('sanitizeOutboundMentions cleans and dedupes mentions, and blank replyTo omits reply_to and thread everywhere', () => {
  const cleaned = sanitizeOutboundMentions([
    { ref: '  u-1  ', name: 'Alice' },
    { ref: 'u 2', name: 'Bad Ref Space' },
    { ref: 'u-3', name: '@InvalidAt' },
    { ref: 'ALL', name: 'Everyone' },
    { ref: 'all', name: 'Duplicate All' },
    { ref: 'u-4', name: 'Alice' },
    { ref: '  ', name: 'Blank Ref' },
    { user_id: 'u-5', name: 'Bob' }
  ]);
  assert.deepEqual(cleaned, [
    { ref: 'u-1', name: 'Alice' },
    { ref: 'ALL', name: 'Everyone' },
    { ref: 'u-5', name: 'Bob' }
  ]);

  // Blank replyTo omits reply_to and thread in both /senders and /outbound and connector reply bodies.
  const sendersBlank = buildMessagingSendersPath('lark', 'c1', 'work', 'acct-1', '   ', true);
  assert.equal(sendersBlank.includes('reply_to'), false);
  assert.equal(sendersBlank.includes('thread'), false);

  const sendersWithTarget = buildMessagingSendersPath('lark', 'c1', 'work', 'acct-1', ' m-9 ', true);
  assert.match(sendersWithTarget, /reply_to=m-9&thread=1/);

  const outboundBlank = buildMessagingOutboundBody('cid-1', 'Hello', 'bot:team', '   ', true, cleaned, '  acct-2  ');
  assert.equal('reply_to' in outboundBlank, false);
  assert.equal('thread' in outboundBlank, false);
  assert.equal(outboundBlank.account, 'acct-2');
  assert.equal(outboundBlank.mentions.length, 3);
  const outboundNoAccount = buildMessagingOutboundBody('cid-1', 'Hello', 'bot:team', '', false, [], '   ');
  assert.equal('account' in outboundNoAccount, false);

  const connBlank = buildConnectorThreadReplyBody('t-1', 'reply', 'Hello', '   ');
  assert.deepEqual(connBlank, { thread: 't-1', action: 'reply', text: 'Hello' });
  const connQuoted = buildConnectorThreadReplyBody('t-1', 'reply', 'Hello', '  m-9  ');
  assert.deepEqual(connQuoted, { thread: 't-1', action: 'reply', text: 'Hello', reply_to: 'm-9' });
});

test('InboxWorkspace blocks frame-1 blind send while /senders loads, retains prior snapshot on 5xx, and preserves mentions across edits', async () => {
  const { data, row } = larkInboxRow();
  let releaseSenders;
  let sendersGate = new Promise((r) => { releaseSenders = r; });
  let sendersMode = 'hold';
  const { calls, client } = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-lark-1' && req.method === 'GET') return { item: data };
    if (path === '/api/v1/lark/conversations/chat-synth-1/messages') return { messages: [], has_older: false };
    if (path === '/api/v1/inbox/inbox-lark-1/senders') {
      if (sendersMode === 'hold') return sendersGate;
      if (sendersMode === 'fail500') throw new HttpFailure(503, 'unavailable');
      return { options: [BOT_OPTION, USER_OPTION], default_sender: 'bot:team' };
    }
    if (path === '/api/v1/inbox/inbox-lark-1/reply' && req.method === 'POST') return { item: data };
    return {};
  });

  const ws = createWorkspace();
  const opening = ws.open(client, row);
  // Wait until /senders is in flight.
  for (let i = 0; i < 15 && !calls.some((c) => c.path.includes('/senders')); i++) {
    await new Promise((r) => setImmediate(r));
  }
  assert.equal(ws.outboundSenderState().loading, true);
  assert.equal(ws.outboundSenderState().canSend, false, 'frame-1 loading blocks blind send');
  assert.equal(await ws.replyInbox('Blind send', ws.replyConfirmationSnapshot('Blind send')), false);
  assert.equal(calls.filter((c) => c.method === 'POST').length, 0);

  releaseSenders({ options: [BOT_OPTION, USER_OPTION], default_sender: 'bot:team' });
  await opening;
  assert.equal(ws.outboundSenderState().loading, false);
  assert.equal(ws.outboundSenderState().canSend, true);
  assert.equal(ws.outboundSenderState().effectiveKey, 'bot:team');

  // Transient 5xx refresh retains prior non-empty snapshot.
  sendersMode = 'fail500';
  await ws.syncOutboundSenders(true);
  assert.equal(ws.outboundSenderState().options.length, 2);
  assert.equal(ws.outboundSenderState().effectiveKey, 'bot:team');
  assert.equal(ws.outboundSenderState().canSend, true);

  // Switch to personal sender, set mentions, edit draft text -> mentions preserved & sanitized on reply.
  ws.selectOutboundSender('user:self');
  assert.equal(ws.outboundSenderState().isPersonalIdentity, true);
  assert.equal(ws.outboundSenderState().hintText, 'Uses your own name in this chat');
  ws.setReplyMentions([{ ref: 'u-9', name: 'Dana' }, { ref: 'bad ref', name: 'Drop' }]);
  ws.setReplyDraft('Draft v1');
  ws.setReplyDraft('Draft v2 edited');
  assert.deepEqual(ws.replyMentions, [{ ref: 'u-9', name: 'Dana' }]);

  const ok = await ws.replyInbox('Draft v2 edited', ws.replyConfirmationSnapshot('Draft v2 edited'));
  assert.equal(ok, true);
  const replyPost = calls.find((c) => c.method === 'POST' && c.path.includes('/reply'));
  assert.equal(replyPost.body.selected_sender, 'user:self');
  assert.deepEqual(replyPost.body.mentions, [{ ref: 'u-9', name: 'Dana' }]);
});

test('InboxWorkspace routes alternate sender via /outbound, omits blank reply_to/thread, and disables native attachments', async () => {
  const { data, row } = larkGenericRow();
  const { calls, client } = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-msg-1') return { item: data };
    if (path === '/api/v1/messaging') return { sources: [{ id: 'lark', name: 'Lark', capabilities: ['accounts', 'attachments', 'threads'] }] };
    if (path === '/api/v1/messaging/lark/accounts') return { default: 'acct-1', accounts: [{ id: 'acct-1', name: 'Main' }] };
    if (path === '/api/v1/messaging/lark/status') return { configured: true, connected: true, signed_in: true };
    if (path === '/api/v1/messaging/lark/me') return { account: 'acct-1', user_id: 'u-me' };
    if (path === '/api/v1/messaging/lark/conversations/conv-synth-1/messages' && req.method === 'GET') return { account: 'acct-1', messages: [], has_older: false };
    if (path === '/api/v1/messaging/lark/conversations/conv-synth-1/senders') {
      return { options: [USER_OPTION, BOT_OPTION], default_sender: 'user:self' };
    }
    if (path === '/api/v1/messaging/lark/conversations/conv-synth-1/outbound' && req.method === 'POST') {
      return { message_id: 'out-1' };
    }
    return {};
  });

  const ws = createWorkspace();
  await ws.open(client, row);
  ws.selectOutboundSender('bot:team');
  ws.setAttachment(new InboxAttachmentDraft('note.txt', 'text/plain', 'file', new TextEncoder().encode('hi').buffer));
  assert.equal(ws.canAttachInConversation(), false, 'alternate sender blocks native attachments');
  assert.equal(ws.canSendAttachment(), false);

  ws.setReplyMentions([{ ref: 'u-1', name: 'Alex' }]);
  const sent = await ws.sendConversation('Ping from bot', '   ', true);
  assert.equal(sent, true);
  const outboundCall = calls.find((c) => c.method === 'POST' && c.path.includes('/outbound'));
  assert.ok(outboundCall, 'alternate sender routes to /outbound');
  assert.equal(outboundCall.path.includes('account='), false, '/outbound sends account in JSON body, not query');
  assert.equal(outboundCall.body.account, 'acct-1', '/outbound JSON body includes conversation account');
  assert.equal(outboundCall.body.selected_sender, 'bot:team');
  assert.equal('reply_to' in outboundCall.body, false);
  assert.equal('thread' in outboundCall.body, false);
  assert.deepEqual(outboundCall.body.mentions, [{ ref: 'u-1', name: 'Alex' }]);
});

test('delivered == "unknown" hard redline: never invalidates senders cache, preserves client_id, locks out double-send; 503 inbox_send_unrecorded (delivered == "none") never invalidates senders', async () => {
  // Pure policy checks first.
  assert.equal(shouldInvalidateInboxSenders('outbound_sender_changed', 'unknown', 409, true), false);
  assert.equal(shouldInvalidateInboxSenders('inbox_send_unrecorded', 'none', 503, true), false);
  assert.equal(shouldInvalidateMessagingSenders('outbound_send_refused', 'unknown', 409, true), false);
  assert.equal(shouldInvalidateMessagingSenders('inbox_send_unrecorded', 'none', 503, true), false);
  assert.equal(shouldInvalidateInboxSenders('outbound_sender_changed', 'none', 409, true), true);
  assert.equal(shouldInvalidateInboxSenders('invalid_sender_selection', 'none', 400, true), true);

  // End-to-end InboxWorkspace test for 503 inbox_send_unrecorded (delivered == "none") vs delivered == "unknown".
  const { data, row } = larkInboxRow('inbox-idem-1');
  let replyMode = 'unrecorded503';
  const { calls, client } = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-idem-1' && req.method === 'GET') return { item: data };
    if (path === '/api/v1/lark/conversations/chat-synth-1/messages') return { messages: [], has_older: false };
    if (path === '/api/v1/inbox/inbox-idem-1/senders') {
      return { options: [BOT_OPTION, USER_OPTION], default_sender: 'bot:team' };
    }
    if (path === '/api/v1/inbox/inbox-idem-1/reply' && req.method === 'POST') {
      if (replyMode === 'unrecorded503') {
        throw new HttpFailure(503, 'inbox_send_unrecorded', false, false, '', JSON.stringify({ code: 'inbox_send_unrecorded', delivered: 'none' }));
      }
      if (replyMode === 'unknown') {
        throw new HttpFailure(503, 'inbox_send_unrecorded', true, false, '', JSON.stringify({ code: 'inbox_send_unrecorded', delivered: 'unknown' }));
      }
    }
    return {};
  });

  const ws = createWorkspace();
  await ws.open(client, row);
  const sendersCallsAfterOpen = calls.filter((c) => c.path.includes('/senders')).length;
  assert.equal(sendersCallsAfterOpen, 1);

  // 1) 503 inbox_send_unrecorded with delivered == "none": NOT unknown, NOT sender invalidation.
  assert.equal(await ws.replyInbox('Check 503', ws.replyConfirmationSnapshot('Check 503')), false);
  assert.equal(ws.writeState, 'failed');
  assert.equal(ws.canWrite(), true);
  assert.equal(calls.filter((c) => c.path.includes('/senders')).length, sendersCallsAfterOpen, '503 delivered:none must not invalidate senders cache');

  // 2) delivered == "unknown": locks writeState='unknown', does NOT invalidate senders cache, blocks repeat send!
  replyMode = 'unknown';
  assert.equal(await ws.replyInbox('Check unknown', ws.replyConfirmationSnapshot('Check unknown')), false);
  assert.equal(ws.writeState, 'unknown');
  assert.equal(ws.error, 'result_unknown');
  assert.equal(ws.canWrite(), false);
  assert.equal(calls.filter((c) => c.path.includes('/senders')).length, sendersCallsAfterOpen, 'delivered:unknown must NEVER clear senders cache');

  const postsBeforeRepeat = calls.filter((c) => c.method === 'POST').length;
  assert.equal(await ws.replyInbox('Check unknown', ws.replyConfirmationSnapshot('Check unknown')), false);
  assert.equal(calls.filter((c) => c.method === 'POST').length, postsBeforeRepeat, 'delivered:unknown must NEVER allow double-send');
});

test('ConnectorThreadSheet / replyConnectorThread routes eligible sender replies through /messaging/.../outbound, honors mentions & delivered == "unknown", and falls back to /thread/reply on legacy 404 hubs', async () => {
  const { data, row } = larkCliConnectorRow();
  let outboundMode = 'unknown';
  const { calls, client } = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-conn-1' && req.method === 'GET') return { item: data };
    if (path === '/api/v1/inbox/inbox-conn-1/senders') {
      return { options: [BOT_OPTION, USER_OPTION], default_sender: 'bot:team' };
    }
    if (path === '/api/v1/messaging/larkcli/conversations/thread-synth-9/senders') {
      return { options: [BOT_OPTION, USER_OPTION], default_sender: 'bot:team' };
    }
    if (path === '/api/v1/connectors/larkcli/thread') {
      return { chat: { id: 'thread-synth-9', name: 'Release alerts', kind: 'group', reply: 'reply' }, messages: [], before: '' };
    }
    if (path === '/api/v1/messaging/larkcli/conversations/thread-synth-9/outbound' && req.method === 'POST') {
      if (outboundMode === 'unknown') {
        throw new HttpFailure(502, 'result_unknown', true, false, '', JSON.stringify({ delivered: 'unknown' }));
      }
      return { message_id: 'out-conn-1', outcome: 'sent' };
    }
    return {};
  });

  const ws = createWorkspace();
  await ws.open(client, row);
  await ws.loadConnectorThread();
  assert.ok(
    calls.some((c) => c.path.includes('/api/v1/messaging/larkcli/conversations/thread-synth-9/senders') && c.path.includes('account=acct-cli')),
    'active larkcli connector thread loads /messaging/.../senders with account'
  );
  const sendersBefore = calls.filter((c) => c.path.includes('/senders')).length;
  ws.selectOutboundSender('user:self');
  ws.setReplyMentions([{ ref: 'u-7', name: 'Carol' }]);
  assert.equal(await ws.replyConnectorThread('Deploy now', { id: 'msg-q-9', sender: { name: 'A' }, text: 'Hi' }), false);
  assert.equal(ws.connectorThreadWriteState, 'unknown');
  assert.equal(ws.connectorThreadError, 'result_unknown');
  assert.equal(calls.filter((c) => c.path.includes('/senders')).length, sendersBefore);
  const firstPost = calls.find((c) => c.path.includes('/messaging/larkcli/conversations/thread-synth-9/outbound'));
  assert.ok(firstPost, 'larkcli connector reply with sender options routes to /messaging/.../outbound');
  assert.equal(calls.some((c) => c.path.includes('/thread/reply')), false, 'must not drop selected_sender/mentions onto /thread/reply');
  assert.equal(firstPost.body.selected_sender, 'user:self');
  assert.equal(firstPost.body.account, 'acct-cli');
  assert.equal(firstPost.body.reply_to, 'msg-q-9');
  assert.deepEqual(firstPost.body.mentions, [{ ref: 'u-7', name: 'Carol' }]);
  assert.equal(await ws.replyConnectorThread('Deploy now'), false);
  assert.equal(calls.filter((c) => c.path.includes('/outbound')).length, 1);

  // Closing the connector thread sheet restores the Inbox detail /senders target.
  ws.setConnectorThreadOpen(false);
  await ws.syncOutboundSenders();
  assert.equal(ws.connectorThreadOpen, false);
  assert.equal(ws.outboundSenderState().canSend, true);

  // Legacy hub (404 /senders -> no options) falls back to POST /connectors/{id}/thread/reply with strictly {thread, action, text, reply_to?}.
  const { data: legacyData, row: legacyRow } = larkCliConnectorRow('inbox-conn-legacy');
  const hLegacy = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-conn-legacy' && req.method === 'GET') return { item: legacyData };
    if (path.includes('/senders')) throw new HttpFailure(404, 'not_found');
    if (path === '/api/v1/connectors/larkcli/thread') {
      return { chat: { id: 'thread-synth-9', name: 'Release alerts', kind: 'group', reply: 'reply' }, messages: [], before: '' };
    }
    if (path === '/api/v1/connectors/larkcli/thread/reply' && req.method === 'POST') return { ok: true };
    return {};
  });
  const wsLegacy = createWorkspace();
  await wsLegacy.open(hLegacy.client, legacyRow);
  await wsLegacy.loadConnectorThread();
  assert.equal(wsLegacy.outboundSenderState().hasOptions, false);
  assert.equal(wsLegacy.outboundSenderState().canSend, true);
  assert.equal(await wsLegacy.replyConnectorThread('Legacy reply', { id: 'm-leg-1', sender: { name: 'A' }, text: 'Hi' }), true);
  const legacyPost = hLegacy.calls.find((c) => c.path.includes('/connectors/larkcli/thread/reply') && c.method === 'POST');
  assert.ok(legacyPost, 'legacy 404 hub falls back to /connectors/{id}/thread/reply');
  assert.deepEqual(legacyPost.body, { thread: 'thread-synth-9', action: 'reply', text: 'Legacy reply', reply_to: 'm-leg-1' });
});

test('AssistantFeedModel message card blocks frame-1 blind send, preserves mentions, and honors delivered == "unknown"', async () => {
  const calls = [];
  let releaseSenders;
  const sendersGate = new Promise((r) => { releaseSenders = r; });
  const msgCard = {
    id: 'card-lark-1',
    kind: 'message',
    ref: 'inbox-feed-1',
    conversation: 'conv-1',
    manager: 'work',
    at: '2026-12-01T12:00:00Z',
    body: {
      source: 'lark',
      sender: 'Teammate C',
      chat: 'Release chat',
      text: 'Status?',
      draft: 'Ready to ship',
      mentions: [{ ref: 'u-2', name: 'Eve' }]
    }
  };
  const repository = {
    owner: 'work',
    async call(path, method = 'GET', body = {}, op = '') {
      calls.push({ path, method, body, op });
      if (path.includes('/feed')) return { items: [msgCard], plans: {}, task_cards: [], views: {}, view_actions: {}, view_blocks: [], next_cursor: '' };
      if (path.startsWith('/api/v1/todos')) return { todos: [] };
      if (path.includes('/inbox/inbox-feed-1/senders')) return sendersGate;
      if (path.includes('/inbox/inbox-feed-1/reply') && method === 'POST') {
        throw Object.assign(new Error('result_unknown'), { status: 503, code: 'inbox_send_unrecorded', resultUnknown: true, rawBody: JSON.stringify({ delivered: 'unknown' }) });
      }
      return {};
    }
  };
  const convRow = new ResourceRow('conv-1', 'Main', 'conversation');
  convRow.manager = 'work';
  const model = {
    profile: { manager: 'work' },
    sessions: [],
    machines: [],
    scope: () => 'hub:work',
    connectionGeneration: () => 1,
    owns: () => true,
    target: () => 'conv-1',
    repo: () => repository,
    canApprove: () => true,
    operationBlocked: () => false,
    machineName: (id) => id,
    observeEvents: () => () => {}
  };

  const feed = new AssistantFeedModel();
  await feed.open(model, convRow);
  const item = feed.items[0];
  // Before /senders resolves, messageCanSend is strictly false.
  assert.equal(feed.messageSenderState(item).loading, true);
  assert.equal(feed.messageCanSend(item), false);

  releaseSenders({ options: [BOT_OPTION, USER_OPTION], default_sender: 'bot:team' });
  await feed.loadMessageSenders(item);
  assert.equal(feed.messageSenderState(item).loading, false);
  assert.equal(feed.messageCanSend(item), true);

  feed.selectMessageSender('card-lark-1', 'user:self');
  feed.setMessageDraft('card-lark-1', 'Ready to ship today');
  assert.deepEqual(feed.messageMentions(item), [{ ref: 'u-2', name: 'Eve' }]);

  const sendersCountBefore = calls.filter((c) => c.path.includes('/senders')).length;
  assert.equal(await feed.sendMessage('card-lark-1', 'Ready to ship today'), false);
  assert.equal(feed.error, 'result_unknown');
  assert.equal(feed.messageState(item), 'pending');
  assert.equal(feed.messageCanSend(item), false);
  assert.equal(calls.filter((c) => c.path.includes('/senders')).length, sendersCountBefore, 'delivered:unknown never invalidates feed senders');

  const sentCall = calls.find((c) => c.method === 'POST' && c.path.includes('/reply'));
  assert.equal(sentCall.body.selected_sender, 'user:self');
  assert.deepEqual(sentCall.body.mentions, [{ ref: 'u-2', name: 'Eve' }]);
  assert.ok(sentCall.body.client_id);
  feed.close();
});

test('P1-2 & P2-3: cold /senders 5xx blocks blind send without infinite spinner, supports retry, preserves 404 fail-open & 30s TTL, and blocks stale 404 overwrite', async () => {
  // P2-3: Stale 404 from superseded request must never overwrite a newer force:true snapshot.
  const cache = new OutboundSendersCache(() => 1000);
  let rejectOld;
  const oldGate = new Promise((_res, rej) => { rejectOld = rej; });
  const staleLoad = cache.load('k-race', () => oldGate, (e) => e.status === 404 || e.status === 405, false);
  const freshSnap = await cache.load(
    'k-race',
    async () => ({ options: [BOT_OPTION], default_sender: 'bot:team' }),
    (e) => e.status === 404 || e.status === 405,
    true
  );
  assert.equal(freshSnap.options.length, 1);
  rejectOld(new HttpFailure(404, 'not_found'));
  assert.equal(await staleLoad, null);
  assert.equal(cache.peek('k-race')?.options.length, 1, 'stale 404 must not overwrite newer forced snapshot');

  // P1-2 (InboxWorkspace): Cold 5xx -> loadFailed=true, loading=false, canSend=false (no blind send); retry recovers.
  const { data, row } = larkInboxRow('inbox-cold-503');
  let mode = '503';
  const { calls, client } = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-cold-503' && req.method === 'GET') return { item: data };
    if (path === '/api/v1/lark/conversations/chat-synth-1/messages') return { messages: [], has_older: false };
    if (path === '/api/v1/inbox/inbox-cold-503/senders') {
      if (mode === '503') throw new HttpFailure(503, 'unavailable');
      if (mode === '404') throw new HttpFailure(404, 'not_found');
      return { options: [BOT_OPTION], default_sender: 'bot:team' };
    }
    if (path === '/api/v1/inbox/inbox-cold-503/reply' && req.method === 'POST') return { item: data };
    return {};
  });
  const ws = createWorkspace();
  await ws.open(client, row);
  assert.equal(ws.outboundSenderState().loading, false, 'cold 5xx must not spin forever');
  assert.equal(ws.outboundSenderState().loadFailed, true, 'cold 5xx marks loadFailed');
  assert.equal(ws.outboundSenderState().canSend, false, 'cold 5xx blocks blind send');
  assert.equal(await ws.replyInbox('Should block', ws.replyConfirmationSnapshot('Should block')), false);
  assert.equal(ws.error, 'outbound_sender_load_failed');
  assert.equal(calls.filter((c) => c.method === 'POST').length, 0);

  // Retry succeeds -> unblocks send.
  mode = 'ok';
  await ws.syncOutboundSenders(true);
  assert.equal(ws.outboundSenderState().loadFailed, false);
  assert.equal(ws.outboundSenderState().canSend, true);

  // Cold 404 legacy hub -> fail-open (canSend=true, loading=false, loadFailed=false).
  const { data: data404, row: row404 } = larkInboxRow('inbox-legacy-404');
  const h404 = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-legacy-404') return { item: data404 };
    if (path === '/api/v1/lark/conversations/chat-synth-1/messages') return { messages: [], has_older: false };
    if (path === '/api/v1/inbox/inbox-legacy-404/senders') throw new HttpFailure(404, 'not_found');
    return {};
  });
  const ws404 = createWorkspace();
  await ws404.open(h404.client, row404);
  assert.equal(ws404.outboundSenderState().loading, false);
  assert.equal(ws404.outboundSenderState().loadFailed, false);
  assert.equal(ws404.outboundSenderState().canSend, true, 'legacy 404 hub fails open');

  // P1-2 (AssistantFeed): Cold 5xx exits loading with loadFailed=true, retry recovers, warm 5xx retains snapshot, 30s TTL not bypassed.
  let feedMode = '503';
  const msgCard = {
    id: 'card-503-1', kind: 'message', ref: 'inbox-feed-503', conversation: 'conv-1', manager: 'work', at: '2026-12-01T12:00:00Z',
    body: { source: 'lark', sender: 'Teammate D', chat: 'Ops', text: 'Check', draft: 'Checking now' }
  };
  const feedRepo = {
    owner: 'work',
    async call(path) {
      if (path.includes('/feed')) return { items: [msgCard], plans: {}, task_cards: [], views: {}, view_actions: {}, view_blocks: [], next_cursor: '' };
      if (path.startsWith('/api/v1/todos')) return { todos: [] };
      if (path.includes('/senders')) {
        if (feedMode === '503') throw Object.assign(new Error('unavailable'), { status: 503, code: 'unavailable' });
        return { options: [BOT_OPTION, USER_OPTION], default_sender: 'bot:team' };
      }
      return {};
    }
  };
  const convRow = new ResourceRow('conv-1', 'Main', 'conversation'); convRow.manager = 'work';
  const feedModel = {
    profile: { manager: 'work' }, sessions: [], machines: [],
    scope: () => 'hub:work', connectionGeneration: () => 1, owns: () => true, target: () => 'conv-1',
    repo: () => feedRepo, canApprove: () => true, operationBlocked: () => false, machineName: (id) => id,
    observeEvents: () => () => {}
  };
  const feed = new AssistantFeedModel();
  await feed.open(feedModel, convRow);
  const item = feed.items[0];
  await feed.loadMessageSenders(item);
  assert.equal(feed.messageSenderState(item).loading, false, 'AssistantFeed cold 5xx exits loading');
  assert.equal(feed.messageSenderState(item).loadFailed, true);
  assert.equal(feed.messageCanSend(item), false);

  feedMode = 'ok';
  await feed.loadMessageSenders(item, true);
  assert.equal(feed.messageSenderState(item).loadFailed, false);
  assert.equal(feed.messageCanSend(item), true);

  // Warm 5xx refresh retains prior non-empty snapshot.
  feedMode = '503';
  await feed.loadMessageSenders(item, true);
  assert.equal(feed.messageSenderState(item).options.length, 2);
  assert.equal(feed.messageSenderState(item).loadFailed, false);
  assert.equal(feed.messageCanSend(item), true);
  feed.close();
});

test('P1-3: delivered == "unknown" lock persists across row switches (blocks /outbound <-> /messages double-send), open() clears state, and HubRepository enforces delivered:unknown without LocalStore', async () => {
  // HubRepository without LocalStore (!this.mutations) must still throw HttpFailure(202, result_unknown, true) on delivered === 'unknown'.
  const noStoreRepo = new HubRepository(new EndpointConfig(), undefined, () => {}, 'work', {
    async request() { return JSON.stringify({ ok: false, delivered: 'unknown' }); },
    close() {}
  });
  await assert.rejects(
    () => noStoreRepo.call('/api/v1/messaging/lark/conversations/c1/outbound', 'POST', { text: 'hi' }, 'op-1'),
    (err) => err instanceof HttpFailure && err.status === 202 && err.resultUnknown === true && err.rawBody.includes('"unknown"')
  );

  // Generic conversation gets delivered:unknown via /outbound -> switch away -> return -> switch sender to /messages -> still locked!
  const { data: dataA, row: rowA } = larkGenericRow('inbox-msg-A');
  const { data: dataB, row: rowB } = larkInboxRow('inbox-other-B');
  let posts = 0;
  const { client } = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-msg-A') return { item: dataA };
    if (path === '/api/v1/inbox/inbox-other-B') return { item: dataB };
    if (path === '/api/v1/messaging') return { sources: [{ id: 'lark', name: 'Lark', capabilities: ['accounts', 'attachments', 'threads'] }] };
    if (path === '/api/v1/messaging/lark/accounts') return { default: 'acct-1', accounts: [{ id: 'acct-1', name: 'Main' }] };
    if (path === '/api/v1/messaging/lark/status') return { configured: true, connected: true, signed_in: true };
    if (path === '/api/v1/messaging/lark/me') return { account: 'acct-1', user_id: 'u-me' };
    if (path.includes('/messages') && req.method === 'GET') return { account: 'acct-1', messages: [], has_older: false };
    if (path.includes('/senders')) return { options: [USER_OPTION, BOT_OPTION], default_sender: 'user:self' };
    if (req.method === 'POST' && path.includes('/outbound')) {
      posts++;
      throw new HttpFailure(503, 'inbox_send_unrecorded', true, false, '', JSON.stringify({ delivered: 'unknown' }));
    }
    if (req.method === 'POST' && path.includes('/messages')) {
      posts++;
      return { message_id: 'dup-must-not-happen' };
    }
    return {};
  });

  const ws = createWorkspace();
  await ws.open(client, rowA);
  ws.selectOutboundSender('bot:team');
  assert.equal(await ws.sendConversation('First attempt'), false);
  assert.equal(ws.writeState, 'unknown');
  assert.equal(posts, 1);

  // Switch away to rowB (unrelated row remains writable), then switch back to rowA.
  await ws.openRow(rowB);
  assert.equal(ws.canWrite(), true);
  await ws.openRow(rowA);
  assert.equal(ws.writeState, 'unknown', 'returning to uncertain conversation restores unknown lock');
  assert.equal(ws.canWrite(), false);
  assert.equal(ws.canSendGeneric(), false);

  // Attempting to switch sender back to personal (/messages route) and send must still be blocked!
  ws.selectOutboundSender('user:self');
  assert.equal(await ws.sendConversation('Cross-route double send'), false);
  assert.equal(ws.error, 'result_unknown');
  assert.equal(posts, 1, 'cross-route double-send after switch-away must be blocked');

  // Re-opening workspace cleanly resets caches and uncertain locks.
  await ws.open(client, rowA);
  assert.equal(ws.writeState, '');
  assert.equal(ws.hasUncertainGenericSend(), false);
});

test('P1-5 & P2-6: Todo reference restoring savedReplyTo re-syncs /senders, and ConnectorThread quote reply passes reply_to to /senders', async () => {
  const savedDraftPayload = JSON.stringify({
    text: 'Saved reply text',
    target_revision: '',
    reply_to: 'msg-anchor-7',
    thread: true
  });
  const todoRefRow = new ResourceRow('chat-todo-1', 'Release Chat', 'todo_source');
  todoRefRow.manager = 'work';
  todoRefRow.session = 'msg-anchor-7';
  todoRefRow.raw = JSON.stringify({
    id: 'chat-todo-1',
    channel: 'lark',
    chat_id: 'chat-todo-1',
    message_id: 'msg-anchor-7'
  });

  const { calls, client } = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/messaging') return { sources: [{ id: 'lark', name: 'Lark', capabilities: ['accounts', 'threads'] }] };
    if (path === '/api/v1/messaging/lark/accounts') return { default: 'acct-1', accounts: [{ id: 'acct-1', name: 'Main' }] };
    if (path === '/api/v1/messaging/lark/status') return { configured: true, connected: true, signed_in: true };
    if (path === '/api/v1/messaging/lark/me') return { account: 'acct-1', user_id: 'u-me' };
    if (path === '/api/v1/messaging/lark/messages/msg-anchor-7') return { account: 'acct-1', message: { id: 'msg-anchor-7', position: '100', can_reply: true } };
    if (path === '/api/v1/messaging/lark/conversations/chat-todo-1/messages') {
      return { account: 'acct-1', messages: [{ id: 'msg-anchor-7', text: 'Root', can_reply: true }], has_older: false };
    }
    if (path === '/api/v1/messaging/lark/conversations/chat-todo-1/senders') {
      return { options: [BOT_OPTION, USER_OPTION], default_sender: 'bot:team' };
    }
    return {};
  });
  client.loadView = async () => savedDraftPayload;

  const ws = createWorkspace();
  await ws.open(client, todoRefRow);
  assert.equal(ws.threadReplyTo, 'msg-anchor-7');
  assert.equal(ws.outboundSenderState().loading, false, 'restored savedReplyTo must sync /senders and never stick loading');
  assert.equal(ws.outboundSenderState().canSend, true);
  assert.ok(
    calls.some((c) => c.path.includes('/senders') && c.path.includes('reply_to=msg-anchor-7') && c.path.includes('thread=1')),
    'must query /senders with restored reply_to and thread=1'
  );

  // P2-6: ConnectorThread quote reply propagates quoted message id into /senders query.
  const { data: connData, row: connRow } = larkCliConnectorRow('inbox-conn-quote');
  const hConn = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-conn-quote') return { item: connData };
    if (path === '/api/v1/connectors/larkcli/thread') {
      return { chat: { id: 'thread-synth-9', name: 'Release', kind: 'group', reply: 'reply' }, messages: [], before: '' };
    }
    if (path.includes('/senders')) return { options: [BOT_OPTION], default_sender: 'bot:team' };
    return {};
  });
  const wsConn = createWorkspace();
  await wsConn.open(hConn.client, connRow);
  await wsConn.loadConnectorThread();
  wsConn.setConnectorThreadReplyTo('msg-quote-42');
  await wsConn.syncOutboundSenders();
  assert.ok(
    hConn.calls.some((c) => c.path.includes('/senders') && c.path.includes('reply_to=msg-quote-42')),
    'connector quote reply passes reply_to into /senders'
  );
});

test('Pass 2 P1-1: AssistantFeed draft stays interactive past 30s TTL (options, empty 200, 404) and silently refreshes on refresh()/sendMessage()', async () => {
  let now = 10_000;
  let sendersFetches = 0;
  let sendersPayload = { options: [BOT_OPTION, USER_OPTION], default_sender: 'bot:team' };
  let posts = 0;
  const msgCard = {
    id: 'card-ttl-1', kind: 'message', ref: 'inbox-ttl-1', conversation: 'conv-1', manager: 'work', at: '2026-12-01T12:00:00Z',
    body: { source: 'lark', sender: 'Teammate E', chat: 'Release', text: 'Go?', draft: 'Ship it' }
  };
  let feedReads = 0;
  const feedRepo = {
    owner: 'work',
    async call(path, method = 'GET') {
      if (path.includes('/feed')) {
        // Initial load returns msgCard; subsequent incremental `since` refreshes return empty items.
        return { items: ++feedReads === 1 ? [msgCard] : [], plans: {}, task_cards: [], views: {}, view_actions: {}, view_blocks: [], next_cursor: '' };
      }
      if (path.startsWith('/api/v1/todos')) return { todos: [] };
      if (path.includes('/senders')) {
        sendersFetches++;
        if (sendersPayload === '404') throw Object.assign(new Error('not_found'), { status: 404, code: 'not_found' });
        return sendersPayload;
      }
      if (path.includes('/reply') && method === 'POST') {
        posts++;
        return { ok: true };
      }
      return {};
    }
  };
  const convRow = new ResourceRow('conv-1', 'Main', 'conversation'); convRow.manager = 'work';
  const feedModel = {
    profile: { manager: 'work' }, sessions: [], machines: [],
    scope: () => 'hub:work', connectionGeneration: () => 1, owns: () => true, target: () => 'conv-1',
    repo: () => feedRepo, canApprove: () => true, operationBlocked: () => false, machineName: (id) => id,
    observeEvents: () => () => {}
  };

  const feed = new AssistantFeedModel(() => now);
  await feed.open(feedModel, convRow);
  const item = feed.items[0];
  await feed.loadMessageSenders(item);
  assert.equal(sendersFetches, 1);
  assert.equal(feed.messageCanSend(item), true);

  // User thinks/edits for 31s (past 30s TTL): card must NEVER deadlock into loading:true.
  now += SENDERS_TTL_MS + 1000;
  assert.equal(feed.messageSenderState(item).loading, false, 'editing >30s must not deadlock in loading');
  assert.equal(feed.messageCanSend(item), true);

  // Incremental refresh() (even with 0 incoming items) silently refreshes expired open cards.
  await feed.refresh();
  await new Promise((r) => setImmediate(r));
  assert.equal(sendersFetches, 2, 'refresh() silently reloads expired open card senders');
  assert.equal(feed.messageCanSend(item), true);

  // Expire again; sendMessage() refreshes silently before POST and aborts if previously chosen sender became unavailable.
  now += SENDERS_TTL_MS + 1000;
  sendersPayload = { options: [{ ...BOT_OPTION, available: false, unavailable_reason: 'Removed' }, USER_OPTION], default_sender: 'bot:team' };
  assert.equal(await feed.sendMessage('card-ttl-1', 'Ship it'), false);
  assert.equal(sendersFetches, 3, 'sendMessage() refreshes expired senders before POST');
  assert.equal(posts, 0, 'aborts blind send when refreshed sender is now unavailable');

  // Explicit pick of available sender + expire again + sendMessage() succeeds seamlessly.
  feed.selectMessageSender('card-ttl-1', 'user:self');
  now += SENDERS_TTL_MS + 1000;
  assert.equal(await feed.sendMessage('card-ttl-1', 'Ship it'), true);
  assert.equal(posts, 1);
  feed.close();

  // Also verify 404 legacy hub & empty 200 past 31s never deadlock on AssistantFeed.
  for (const variant of ['404', { options: [], default_sender: '' }]) {
    now = 10_000;
    feedReads = 0;
    sendersPayload = variant;
    const f2 = new AssistantFeedModel(() => now);
    await f2.open(feedModel, convRow);
    const card2 = f2.items[0];
    await f2.loadMessageSenders(card2);
    now += SENDERS_TTL_MS + 1000;
    assert.equal(f2.messageSenderState(card2).loading, false);
    assert.equal(f2.messageCanSend(card2), true);
    f2.close();
  }
});

test('Pass 2 P1-2: InboxWorkspace survives 30s TTL on empty 200 & cached 404, and re-syncs /senders after quoted send, reply version bump, and reopen', async () => {
  // 1) Empty 200 past 31s never deadlocks into loading:true.
  let now = 20_000;
  const { data: emptyData, row: emptyRow } = larkInboxRow('inbox-empty-200');
  const hEmpty = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-empty-200') return { item: emptyData };
    if (path === '/api/v1/lark/conversations/chat-synth-1/messages') return { messages: [], has_older: false };
    if (path === '/api/v1/inbox/inbox-empty-200/senders') return { options: [], default_sender: '' };
    return {};
  });
  const wsEmpty = new InboxWorkspace(() => now);
  await wsEmpty.open(hEmpty.client, emptyRow);
  assert.equal(wsEmpty.outboundSenderState().canSend, true);
  now += SENDERS_TTL_MS + 1000;
  assert.equal(wsEmpty.outboundSenderState().loading, false, 'empty 200 past 30s TTL must not deadlock in loading');
  assert.equal(wsEmpty.outboundSenderState().canSend, true);

  // 2) Cached 404 (switch away -> switch back -> cache hit -> wait 31s) never deadlocks into loading:true.
  now = 20_000;
  const { data: d404a, row: r404a } = larkInboxRow('inbox-404-a');
  const { data: d404b, row: r404b } = larkInboxRow('inbox-404-b');
  const h404 = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-404-a') return { item: d404a };
    if (path === '/api/v1/inbox/inbox-404-b') return { item: d404b };
    if (path.includes('/messages')) return { messages: [], has_older: false };
    if (path.includes('/senders')) throw new HttpFailure(404, 'not_found');
    return {};
  });
  const ws404 = new InboxWorkspace(() => now);
  await ws404.open(h404.client, r404a);
  await ws404.openRow(r404b);
  await ws404.openRow(r404a); // cache hit on 404 EMPTY_SENDERS_SNAPSHOT
  now += SENDERS_TTL_MS + 1000;
  assert.equal(ws404.outboundSenderState().loading, false, 'cached 404 past 30s TTL must not deadlock in loading');
  assert.equal(ws404.outboundSenderState().canSend, true);

  // 3) Quoted connector reply, quoted generic sendConversation, replyInbox version bump, and reopening a done item all re-sync /senders cleanly.
  const { data: connData, row: connRow } = larkCliConnectorRow('inbox-conn-resync');
  const hConn = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-conn-resync') return { item: connData };
    if (path === '/api/v1/connectors/larkcli/thread') return { chat: { id: 'thread-synth-9', name: 'Release', kind: 'group', reply: 'reply' }, messages: [], before: '' };
    if (path === '/api/v1/messaging/larkcli/conversations/thread-synth-9/outbound' && req.method === 'POST') return { message_id: 'out-q-1', outcome: 'sent' };
    if (path.includes('/senders')) return { options: [BOT_OPTION], default_sender: 'bot:team' };
    return {};
  });
  const wsConn = createWorkspace();
  await wsConn.open(hConn.client, connRow);
  await wsConn.loadConnectorThread();
  wsConn.setConnectorThreadReplyTo('msg-q-1');
  await wsConn.syncOutboundSenders();
  assert.equal(await wsConn.replyConnectorThread('Done', { id: 'msg-q-1', sender: { name: 'A' }, text: 'Hi' }), true);
  const connOutPost = hConn.calls.find((c) => c.path.includes('/messaging/larkcli/conversations/thread-synth-9/outbound') && c.method === 'POST');
  assert.ok(connOutPost, 'quoted larkcli connector reply dispatches via /messaging/.../outbound');
  assert.equal(connOutPost.body.reply_to, 'msg-q-1');
  assert.equal(connOutPost.body.selected_sender, 'bot:team');
  assert.equal(wsConn.connectorThreadReplyTo, '');
  assert.equal(wsConn.outboundSenderState().loading, false, 'connector reply clearing quote re-syncs /senders');
  assert.equal(wsConn.outboundSenderState().canSend, true);

  // Generic conversation quoted sendConversation() clears threadReplyTo and re-syncs /senders.
  const { data: genData, row: genRow } = larkGenericRow('inbox-gen-resync');
  const hGen = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-gen-resync') return { item: genData };
    if (path === '/api/v1/messaging') return { sources: [{ id: 'lark', name: 'Lark', capabilities: ['accounts', 'threads'] }] };
    if (path === '/api/v1/messaging/lark/accounts') return { default: 'acct-1', accounts: [{ id: 'acct-1', name: 'Main' }] };
    if (path === '/api/v1/messaging/lark/status') return { configured: true, connected: true, signed_in: true };
    if (path === '/api/v1/messaging/lark/me') return { account: 'acct-1', user_id: 'u-me' };
    if (path.includes('/messages') && req.method === 'GET') return { account: 'acct-1', messages: [], has_older: false };
    if (path.includes('/senders')) return { options: [USER_OPTION, BOT_OPTION], default_sender: 'bot:team' };
    if (path.includes('/outbound') && req.method === 'POST') return { message_id: 'out-2' };
    return {};
  });
  const wsGen = createWorkspace();
  await wsGen.open(hGen.client, genRow);
  wsGen.setThreadTarget('msg-thread-9', true);
  await wsGen.syncOutboundSenders();
  assert.equal(await wsGen.sendConversation('Quoted reply'), true);
  assert.equal(wsGen.threadReplyTo, '');
  assert.equal(wsGen.outboundSenderState().loading, false, 'sendConversation clearing threadReplyTo re-syncs /senders');
  assert.equal(wsGen.outboundSenderState().canSend, true);

  // replyInbox bumping version AND processInbox reopening a done item both re-sync /senders cleanly.
  const { data: verData, row: verRow } = larkInboxRow('inbox-ver-resync');
  verData.version = 1;
  verData.done_at = '2026-12-01T11:00:00Z';
  verRow.raw = JSON.stringify(verData);
  const hVer = makeHarness(async (req) => {
    const path = req.path.split('?')[0];
    if (path === '/api/v1/inbox/inbox-ver-resync' && req.method === 'GET') return { item: verData };
    if (path.includes('/messages')) return { messages: [], has_older: false };
    if (path === '/api/v1/inbox/inbox-ver-resync/done' && req.method === 'POST') {
      return { item: { ...verData, done_at: '' } };
    }
    if (path === '/api/v1/inbox/inbox-ver-resync/reply' && req.method === 'POST') {
      return { item: { ...verData, done_at: '', version: 2 } };
    }
    if (path === '/api/v1/inbox/inbox-ver-resync/senders') {
      return { options: [BOT_OPTION], default_sender: 'bot:team' };
    }
    return {};
  });
  const wsVer = createWorkspace();
  await wsVer.open(hVer.client, verRow);
  assert.equal(wsVer.isHandled(), true);
  // Reopen done item -> must sync /senders instead of staying stuck loading.
  assert.equal(await wsVer.processInbox(), true);
  assert.equal(wsVer.isHandled(), false);
  assert.equal(wsVer.outboundSenderState().loading, false, 'reopening done item syncs /senders');
  assert.equal(wsVer.outboundSenderState().canSend, true);

  // Reply returns bumped version: 2 -> must sync /senders for version=2.
  assert.equal(await wsVer.replyInbox('Follow up', wsVer.replyConfirmationSnapshot('Follow up')), true);
  assert.equal(wsVer.outboundSenderState().loading, false, 'replyInbox version bump syncs /senders');
  assert.equal(wsVer.outboundSenderState().canSend, true);
  assert.ok(hVer.calls.some((c) => c.path.includes('/senders') && c.path.includes('version=2')));
});
