import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdtempSync, readFileSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import { describe, it } from 'node:test';
import { fileURLToPath } from 'node:url';

// Folded upstream (#23568) and legacy byte-budget + persona_call dispatch.

const PROXY = fileURLToPath(new URL('../mcp-proxy.mjs', import.meta.url));
const FAKE = fileURLToPath(new URL('./fake-mcp-server.mjs', import.meta.url));

/** Spawn the proxy in front of the fake MCP server serving `tools`; returns a JSON-RPC call helper. */
function proxied(t, tools, { proxyArgs = [], env = {} } = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'persona-mcp-proxy-fold-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const toolsPath = join(dir, 'tools.json');
  writeFileSync(toolsPath, JSON.stringify(tools));
  const proc = spawn(process.execPath, [PROXY, ...proxyArgs, process.execPath, FAKE, toolsPath], {
    stdio: ['pipe', 'pipe', 'inherit'],
    env: { ...process.env, PERSONA_AGY_VERSION: '', ...env },
  });
  t.after(() => proc.kill());
  const waiting = new Map();
  createInterface({ input: proc.stdout }).on('line', (line) => {
    const msg = JSON.parse(line);
    const resolve = waiting.get(msg.id);
    waiting.delete(msg.id);
    resolve?.(msg);
  });
  let id = 0;
  const call = (method, params, requestID = ++id) =>
    new Promise((resolve) => {
      waiting.set(requestID, resolve);
      proc.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: requestID, method, params }) + '\n');
    });
  return { proc, call };
}

const bigTool = (name, extra = {}) => ({
  name,
  description: `A large tool definition. ${'description body. '.repeat(40)}`,
  inputSchema: {
    type: 'object',
    properties: {
      query: { type: 'string', description: 'A query parameter. '.repeat(10) },
      filter: { type: 'object', properties: { kind: { type: 'string' } } },
    },
  },
  ...extra,
});

describe('MCP proxy folded-upstream passthrough (#23568)', { timeout: 15_000 }, () => {
  it('passes the folded tool list through in order with only schema cleaning, no persona_call append or budget trim', async (t) => {
    const upstream = [
      bigTool('ask_user', { _meta: { 'anthropic/alwaysLoad': true } }),
      bigTool('kb_search'),
      {
        name: 'persona_tools_search',
        description: 'Find tools and get schemas.',
        inputSchema: { type: 'object', properties: { query: { type: 'string' }, names: { type: 'array', items: { type: 'string' } }, limit: { type: 'integer', minimum: 1, maximum: 10 } } },
      },
      {
        name: 'persona_tool_call',
        description: 'Call a folded tool by name.',
        inputSchema: { type: 'object', required: ['name'], properties: { name: { type: 'string' }, arguments: { type: 'object' } } },
      },
      // A schema the Agy cleaner must sanitize (empty-string enum entry).
      { name: 'enum_tool', description: 'Has a bad enum.', inputSchema: { type: 'object', properties: { e: { type: 'string', enum: ['', 'ok'] } } } },
      bigTool('mail_send'),
    ];
    const { call } = proxied(t, upstream);
    const res = await call('tools/list', {});
    assert.ok(res.result?.tools, `list failed: ${JSON.stringify(res.error)}`);
    const names = res.result.tools.map((x) => x.name);
    assert.deepEqual(names, upstream.map((x) => x.name), 'folded list must be forwarded verbatim in upstream order');
    assert.ok(!names.includes('persona_call'), 'the legacy dispatcher must not be appended in folded mode');
    assert.ok(names.includes('persona_tool_call') && names.includes('persona_tools_search'));
    const enumTool = res.result.tools.find((x) => x.name === 'enum_tool');
    // The proxy's agyInputSchema drops an enum that contains an empty-string entry wholesale (Gemini 400 guard).
    assert.equal(enumTool.inputSchema.properties.e.enum, undefined);
    assert.equal(enumTool.inputSchema.properties.e.type, 'string');
    // The large tools survive the byte budget untouched.
    assert.ok(names.includes('mail_send') && names.includes('kb_search'));
  });

  it('forwards persona_tool_call and direct calls unchanged so the server performs the unpacking', async (t) => {
    const upstream = [
      bigTool('kb_search'),
      { name: 'persona_tools_search', description: 'search', inputSchema: { type: 'object', properties: {} } },
      { name: 'persona_tool_call', description: 'call', inputSchema: { type: 'object', properties: { name: { type: 'string' }, arguments: { type: 'object' } } } },
    ];
    const { call } = proxied(t, upstream);
    await call('tools/list', {});

    const folded = await call('tools/call', {
      name: 'persona_tool_call',
      arguments: { name: 'todo_create', arguments: { title: 'from-agy' } },
    });
    assert.ok(folded.result, `folded call failed: ${JSON.stringify(folded.error)}`);
    // The fake upstream echoes the call name/args it actually received: the proxy must NOT rewrite persona_tool_call.
    const echoed = JSON.parse(folded.result.content[0].text);
    assert.equal(echoed.name, 'persona_tool_call', 'proxy must pass the meta call through to the folded server');
    assert.equal(echoed.args.name, 'todo_create');
    assert.deepEqual(echoed.args.arguments, { title: 'from-agy' });

    const direct = await call('tools/call', { name: 'kb_search', arguments: { query: 'x' } });
    const directEcho = JSON.parse(direct.result.content[0].text);
    assert.equal(directEcho.name, 'kb_search', 'ordinary direct calls remain untouched');
  });

  it('does not enter folded mode when only persona_tools_search is present (detection keys on persona_tool_call)', async (t) => {
    const upstream = [
      bigTool('kb_search'),
      { name: 'persona_tools_search', description: 'search only', inputSchema: { type: 'object', properties: {} } },
    ];
    const { call } = proxied(t, upstream);
    const res = await call('tools/list', {});
    const names = res.result.tools.map((x) => x.name);
    // Legacy path appends its own persona_call dispatcher and applies the budget.
    assert.ok(names.includes('persona_call'), `legacy fallback expected persona_call, got ${names}`);
    assert.ok(!names.includes('persona_tool_call'));
  });

  it('keeps the legacy budget trimming and persona_call rewrite for an unfolder upstream', async (t) => {
    const upstream = [
      bigTool('kb_search'),
      { name: 'agents_list', description: 'List agents', inputSchema: { type: 'object', properties: {} } },
    ];
    const { call } = proxied(t, upstream);
    const list = await call('tools/list', {});
    const names = list.result.tools.map((x) => x.name);
    assert.ok(names.includes('kb_search'), 'the large always-useful tool stays advertised');
    assert.ok(names.includes('persona_call'), 'legacy dispatcher is appended when upstream is not folded');
    assert.ok(!names.includes('persona_tool_call'));

    // The legacy dispatcher rewrites persona_call into the named original tool before it reaches the fake server.
    const viaDispatch = await call('tools/call', { name: 'persona_call', arguments: { name: 'kb_search', arguments: { query: 'legacy' } } });
    assert.ok(viaDispatch.result, `legacy dispatch failed: ${JSON.stringify(viaDispatch.error)}`);
    const echoed = JSON.parse(viaDispatch.result.content[0].text);
    assert.equal(echoed.name, 'kb_search', 'legacy persona_call must be rewritten to the original tool name');
    assert.deepEqual(echoed.args, { query: 'legacy' });
  });

  it('works in --agent mode with a folded upstream (passthrough wins over agent budgeting)', async (t) => {
    const upstream = [
      { name: 'report_to_supervisor', description: 'report', inputSchema: { type: 'object', properties: {} } },
      { name: 'task_plan', description: 'plan', inputSchema: { type: 'object', properties: {} } },
      { name: 'persona_tools_search', description: 'search', inputSchema: { type: 'object', properties: {} } },
      { name: 'persona_tool_call', description: 'call', inputSchema: { type: 'object', properties: {} } },
      bigTool('mail_send'),
    ];
    const { call } = proxied(t, upstream, { proxyArgs: ['--agent'] });
    const res = await call('tools/list', {});
    assert.deepEqual(
      res.result.tools.map((x) => x.name),
      upstream.map((x) => x.name),
      'folded --agent list must also pass through without the agent budget trim',
    );
  });
});

describe('MCP proxy folded-upstream budget enforcement and proxy-hidden routing (#25770)', { timeout: 15_000 }, () => {
  const GOLDEN_DIR = fileURLToPath(new URL('../../../server/internal/hub/testdata/prompts/mcp_tools/assistant', import.meta.url));
  const LEADER_CORE = [
    'ask_user', 'notify_user', 'agents_list', 'agent_read', 'agent_send', 'agent_start',
    'todo_list', 'todo_get', 'todo_update', 'kb_search', 'kb_get', 'conversations_list',
    'conversation_read', 'interaction_answer', 'schedule_followup', 'list_followups', 'supervision_finish',
    'task_plan', 'task_review', 'leader_progress', 'todo_create',
  ].sort();
  const toolBytes = (tool) => Buffer.byteLength(JSON.stringify({ name: tool.name, description: tool.description, inputSchema: tool.inputSchema }));

  const META_SEARCH = {
    name: 'persona_tools_search',
    description: 'Search deferred Persona tools by keyword or exact names and return their input schemas. '.repeat(8).trim(),
    inputSchema: {
      type: 'object',
      properties: {
        query: { type: 'string', description: 'Keyword or tool name prefix to search across deferred Persona tools.' },
        names: { type: 'array', items: { type: 'string' }, description: 'Exact deferred tool names whose schemas you need.' },
        limit: { type: 'integer', minimum: 1, maximum: 10, description: 'Maximum tools to return (default 5, max 10).' },
      },
    },
    _meta: { 'anthropic/alwaysLoad': true },
  };
  const META_CALL = {
    name: 'persona_tool_call',
    description: 'Invoke a deferred Persona tool discovered through persona_tools_search by its exact name and JSON arguments. '.repeat(5).trim(),
    inputSchema: {
      type: 'object',
      required: ['name'],
      properties: {
        name: { type: 'string', description: 'Exact deferred Persona tool name.' },
        arguments: { type: 'object', description: 'Arguments object for the named tool.', additionalProperties: true },
      },
    },
    _meta: { 'anthropic/alwaysLoad': true },
  };

  function realAssistantTool(name) {
    const parsed = JSON.parse(readFileSync(join(GOLDEN_DIR, `${name}.golden`), 'utf8'));
    return {
      name: parsed.name,
      description: parsed.description,
      inputSchema: parsed.input_schema,
      _meta: { 'anthropic/alwaysLoad': true },
    };
  }

  function realLeaderCatalog() {
    return [...LEADER_CORE.map(realAssistantTool), META_SEARCH, META_CALL];
  }

  /**
   * Spawn the proxy in front of a realistic folded upstream server that enforces fold.go's core-tool refusal
   * and answers persona_tools_search / work_tools_search / persona_call from a separate server-folded set.
   */
  function proxiedFoldedServer(t, lists, foldedTools, { proxyArgs = [], env = {} } = {}) {
    const dir = mkdtempSync(join(tmpdir(), 'persona-mcp-proxy-25770-'));
    t.after(() => rmSync(dir, { recursive: true, force: true }));
    const cfgPath = join(dir, 'cfg.json');
    const serverPath = join(dir, 'server.mjs');
    writeFileSync(cfgPath, JSON.stringify({ lists, foldedTools }));
    writeFileSync(serverPath, `
      import { readFileSync } from 'node:fs';
      import { createInterface } from 'node:readline';
      const { lists, foldedTools } = JSON.parse(readFileSync(process.argv[2], 'utf8'));
      let listIdx = 0;
      let coreNames = new Set();
      const send = (m) => process.stdout.write(JSON.stringify(m) + '\\n');
      const rank = (tool, q, words) => {
        const n = tool.name.toLowerCase();
        if (n === q) return 0;
        if (n.startsWith(q)) return 1;
        if (words.length && words.every((w) => n.includes(w))) return 2;
        if (words.some((w) => (tool.description || '').toLowerCase().includes(w))) return 3;
        return -1;
      };
      const searchReply = (args = {}) => {
        if (args.fail) return { result: { isError: true, content: [{ type: 'text', text: 'search failed upstream' }] } };
        const names = Array.isArray(args.names) ? args.names : [];
        const q = typeof args.query === 'string' ? args.query.trim().toLowerCase() : '';
        const lim = Number.isInteger(args.limit) && args.limit > 0 ? Math.min(args.limit, 10) : 5;
        if (!names.length && !q) {
          const idx = {};
          for (const ft of foldedTools) {
            const g = ft.group || 'other';
            (idx[g] ||= []).push(ft.name);
          }
          for (const g of Object.keys(idx)) idx[g].sort();
          return { result: { content: [{ type: 'text', text: JSON.stringify(idx) }] } };
        }
        if (names.length) {
          const byName = new Map(foldedTools.map((ft) => [ft.name, ft]));
          const tools = [];
          for (const n of names) {
            if (tools.length >= lim) break;
            const ft = byName.get(n);
            if (ft) tools.push({ name: ft.name, description: ft.description, inputSchema: ft.inputSchema });
          }
          return { result: { content: [{ type: 'text', text: JSON.stringify({ tools, more: 0 }) }] } };
        }
        const words = q.split(/\\s+/).filter(Boolean);
        const hits = foldedTools.map((ft) => ({ r: rank(ft, q, words), ft })).filter((x) => x.r >= 0)
          .sort((a, b) => a.r - b.r || (a.ft.name < b.ft.name ? -1 : 1));
        const tools = hits.slice(0, lim).map((x) => ({ name: x.ft.name, description: x.ft.description, inputSchema: x.ft.inputSchema }));
        return { result: { content: [{ type: 'text', text: JSON.stringify({ tools, more: Math.max(0, hits.length - tools.length) }) }] } };
      };
      createInterface({ input: process.stdin }).on('line', (line) => {
        const msg = JSON.parse(line);
        if (msg.method === 'tools/list') {
          const tools = lists[Math.min(listIdx++, lists.length - 1)];
          coreNames = new Set(tools.map((x) => x.name).filter((n) => n !== 'persona_tool_call' && n !== 'persona_tools_search'));
          send({ jsonrpc: '2.0', id: msg.id, result: { tools } });
        } else if (msg.method === 'tools/call') {
          const { name, arguments: args } = msg.params;
          if (name === 'persona_tools_search' || name === 'work_tools_search') {
            send({ jsonrpc: '2.0', id: msg.id, ...searchReply(args) });
          } else if (name === 'persona_tool_call' || name === 'persona_call') {
            const inner = typeof args?.name === 'string' ? args.name.trim() : '';
            if (!inner && name === 'persona_call') {
              send({ jsonrpc: '2.0', id: msg.id, ...searchReply({ query: args?.query }) });
            } else if (!inner) {
              send({ jsonrpc: '2.0', id: msg.id, error: { code: -32602, message: 'persona_tool_call: name is required; expected {"name": "<tool_name>", "arguments": {...}}. Call persona_tools_search first if unsure of the exact tool name.' } });
            } else if (coreNames.has(inner)) {
              send({ jsonrpc: '2.0', id: msg.id, result: { isError: true, content: [{ type: 'text', text: inner + ' is a core tool advertised directly in tools/list; call ' + inner + ' directly instead of through persona_tool_call.' }] } });
            } else {
              send({ jsonrpc: '2.0', id: msg.id, result: { content: [{ type: 'text', text: JSON.stringify({ via: name, inner, args: args?.arguments ?? {} }) }] } });
            }
          } else if (Array.isArray(args)) {
            send({ jsonrpc: '2.0', id: msg.id, error: { code: -32602, message: 'tools/call: arguments must be a JSON object' } });
          } else if (name === 'ask_user' && !args?.question) {
            send({ jsonrpc: '2.0', id: msg.id, result: { isError: true, content: [{ type: 'text', text: 'question is required' }] } });
          } else if (name === 'task_review' && !args?.todo_id) {
            send({ jsonrpc: '2.0', id: msg.id, result: { isError: true, content: [{ type: 'text', text: 'todo_id is required' }] } });
          } else {
            const delayMs = Number.isInteger(args?.delay_ms) ? args.delay_ms : 0;
            const reply = () => send({ jsonrpc: '2.0', id: msg.id, result: { content: [{ type: 'text', text: JSON.stringify({ direct: true, name, args }) }] } });
            if (delayMs > 0) setTimeout(reply, delayMs);
            else reply();
          }
        }
      });
    `);
    const proc = spawn(process.execPath, [PROXY, ...proxyArgs, process.execPath, serverPath, cfgPath], {
      stdio: ['pipe', 'pipe', 'inherit'],
      env: { ...process.env, PERSONA_AGY_VERSION: '', ...env },
    });
    t.after(() => proc.kill());
    const waiting = new Map();
    createInterface({ input: proc.stdout }).on('line', (line) => {
      const msg = JSON.parse(line);
      const resolve = waiting.get(msg.id);
      waiting.delete(msg.id);
      resolve?.(msg);
    });
    let id = 0;
    const call = (method, params, requestID = ++id) => new Promise((resolve) => {
      waiting.set(requestID, resolve);
      proc.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: requestID, method, params }) + '\n');
    });
    return { proc, call };
  }

  const UPSTREAM_FOLDED = [
    { name: 'mail_search', group: 'mail', description: 'Search mailbox messages.', inputSchema: { type: 'object', properties: { query: { type: 'string' } } } },
    { name: 'task_retry', group: 'tasks', description: 'Retry a failed supervised task.', inputSchema: { type: 'object', properties: { todo_id: { type: 'string' } } } },
    { name: 'phone_call', group: 'phone', description: 'Check recent phone calls.', inputSchema: { type: 'object', properties: {} } },
  ];

  it('keeps an explicit pin ahead of default eager tools within the declaration budget', async (t) => {
    const defaultEager = bigTool('kb_search', { description: 'Default schema '.repeat(1200), _meta: { 'anthropic/alwaysLoad': true } });
    const pinned = bigTool('example_lookup', { description: 'Pinned schema '.repeat(1000), _meta: { 'persona/pinned': true, 'anthropic/alwaysLoad': true } });
    const smallPin = { name: 'small_pin', inputSchema: { type: 'object' }, _meta: { 'persona/pinned': true } };
    const upstream = [defaultEager, pinned, smallPin, META_SEARCH, META_CALL];
    const { call } = proxied(t, upstream);
    const { result: { tools } } = await call('tools/list', {});
    assert.deepEqual(tools.map(({ name }) => name), [pinned.name, META_SEARCH.name, META_CALL.name]);
    assert.ok(tools.reduce((sum, tool) => sum + toolBytes(tool) + 256, 0) <= 26_000);
    assert.ok(toolBytes(pinned) > Math.max(toolBytes(META_SEARCH), toolBytes(META_CALL)));
  });

  it('keeps task_plan declared in an oversized main conversation without leader tools (#28225)', async (t) => {
    // A large send definition competes with the real planning schema for the declaration budget.
    const agentSend = realAssistantTool('agent_send');
    agentSend.description = agentSend.description.repeat(13);
    const catalog = [
      agentSend, realAssistantTool('ask_user'), realAssistantTool('task_plan'), META_SEARCH, META_CALL,
    ];
    const { call } = proxiedFoldedServer(t, [catalog], UPSTREAM_FOLDED);

    const { result: { tools } } = await call('tools/list', {});
    assert.deepEqual(tools.map((tool) => tool.name), ['ask_user', 'task_plan', META_SEARCH.name, META_CALL.name]);
    const weighted = tools.reduce((sum, tool) => sum + toolBytes(tool) + 256, 0);
    assert.ok(weighted <= 26_000, `main declarations (${weighted} B) must stay within 26 KB weighted budget`);
    const [ask, plan, search, dispatch] = tools;
    const metaMax = Math.max(toolBytes(search), toolBytes(dispatch));
    assert.ok(toolBytes(plan) > metaMax && toolBytes(ask) > metaMax, 'meta-tools remain strictly smallest (#10756)');
  });

  it('protects planning and review in oversized non-leader assistant catalogs (#28419)', async (t) => {
    // If task_review alone triggers Leader priority, agent_send crowds out the task tools in Main.
    const agentSend = realAssistantTool('agent_send');
    agentSend.description = agentSend.description.repeat(13);
    // A hot tool in all three scenes can crowd out task_review unless review gets priority too.
    const kbSearch = realAssistantTool('kb_search');
    kbSearch.description = kbSearch.description.repeat(12);
    const sceneTools = {
      main: [agentSend, realAssistantTool('agents_list')],
      ordinary: [realAssistantTool('todo_list')],
      space: [realAssistantTool('todo_list'), bigTool('space_state_update')],
    };
    const weight = (tools) => tools.reduce((sum, tool) => sum + toolBytes(tool) + 256, 0);
    for (const [scene, extras] of Object.entries(sceneTools)) {
      await t.test(scene, async (t) => {
        const catalog = [
          ...extras, realAssistantTool('ask_user'), kbSearch,
          realAssistantTool('task_plan'), realAssistantTool('task_review'), META_SEARCH, META_CALL,
        ];
        assert.ok(weight(catalog) > 26_000, 'fixture must require budget trimming');
        const { call } = proxied(t, catalog);
        const { result: { tools } } = await call('tools/list', {});
        const declared = new Map(tools.map((tool) => [tool.name, tool]));
        for (const name of ['task_plan', 'task_review', META_SEARCH.name, META_CALL.name]) {
          assert.ok(declared.has(name), `${name} must stay declared, got ${[...declared.keys()]}`);
        }
        assert.ok(!declared.has('agent_send') && !declared.has('kb_search'), 'oversized competitors must be withheld');
        assert.ok(weight(tools) <= 26_000, 'declarations must fit the weighted budget');
        const metaMax = Math.max(toolBytes(declared.get(META_SEARCH.name)), toolBytes(declared.get(META_CALL.name)));
        for (const tool of tools) {
          if (tool.name === META_SEARCH.name || tool.name === META_CALL.name) continue;
          assert.ok(toolBytes(tool) > metaMax, `${tool.name} must be larger than both meta-tools (#10756)`);
        }
      });
    }
  });

  it('caps oversized SceneLeader (23 tools, >43 KB) to safe budget, protects core supervision tools and meta-tools (#10756, #26405), and routes hidden core tools directly', async (t) => {
    const catalog = realLeaderCatalog();
    const rawTotal = catalog.reduce((s, x) => s + toolBytes(x), 0);
    assert.ok(rawTotal > 43_000, `fixture must reproduce >43 KB SceneLeader catalog (got ${rawTotal} B)`);
    assert.ok(toolBytes(catalog.find((x) => x.name === 'task_review')) > 6_500);

    const { call } = proxiedFoldedServer(t, [catalog], UPSTREAM_FOLDED);
    const listed = await call('tools/list', {});
    const declared = listed.result.tools;
    const names = declared.map((x) => x.name);

    const weighted = declared.reduce((s, x) => s + toolBytes(x) + 256, 0);
    assert.ok(weighted <= 26_000, `folded leader declarations (${weighted} B) must stay within 26 KB weighted budget`);
    assert.ok(names.includes('persona_tool_call') && names.includes('persona_tools_search'), 'both meta-tools stay declared');
    assert.ok(!names.includes('persona_call'), 'legacy persona_call must not be appended in folded mode');

    // #10756 invariant: every declared non-meta tool is strictly larger than both fold meta-tools.
    const metaMax = Math.max(
      toolBytes(declared.find((x) => x.name === 'persona_tool_call')),
      toolBytes(declared.find((x) => x.name === 'persona_tools_search')),
    );
    for (const tool of declared) {
      if (tool.name === 'persona_tool_call' || tool.name === 'persona_tools_search') continue;
      assert.ok(toolBytes(tool) > metaMax, `${tool.name} (${toolBytes(tool)} B) must exceed metaMax (${metaMax} B)`);
    }

    // Preserves upstream ordering among surviving tools.
    const upstreamOrder = catalog.map((x) => x.name);
    const filteredOrder = upstreamOrder.filter((n) => names.includes(n));
    assert.deepEqual(names, filteredOrder);

    // Core leader supervision tools larger than metaMax stay directly declared (#26405).
    for (const keptLeader of ['task_plan', 'task_review', 'todo_create', 'agent_send', 'leader_progress']) {
      assert.ok(names.includes(keptLeader), `core leader tool ${keptLeader} must stay directly declared, got ${names}`);
    }
    // Lower-frequency overflow tools are withheld into proxyHidden rather than overflowing AGY's eager budget.
    assert.ok(!names.includes('schedule_followup'), 'lower-frequency schedule_followup is withheld into proxyHidden');
    assert.ok(!names.includes('ask_user'), 'overflow ask_user is withheld into proxyHidden when leader tools take priority');

    // Calling a proxy-hidden core tool via persona_tool_call rewrites to direct upstream tools/call (bypassing fold.go's core refusal).
    const askArgs = { question: 'Ready to ship?' };
    const askRes = await call('tools/call', {
      name: 'persona_tool_call',
      arguments: { name: 'ask_user', arguments: askArgs },
    });
    assert.equal(askRes.result?.isError, undefined, `expected direct dispatch, got: ${JSON.stringify(askRes)}`);
    assert.deepEqual(JSON.parse(askRes.result.content[0].text), { direct: true, name: 'ask_user', args: askArgs });

    // Legacy persona_call alias also rewrites proxy-hidden core tools to direct upstream tools/call.
    const schedRes = await call('tools/call', {
      name: 'persona_call',
      arguments: { name: 'schedule_followup', arguments: { delay_minutes: 5 } },
    });
    assert.deepEqual(JSON.parse(schedRes.result.content[0].text), { direct: true, name: 'schedule_followup', args: { delay_minutes: 5 } });

    // Argument validation errors on proxy-hidden tools receive schema parameter hints.
    const missingArg = await call('tools/call', {
      name: 'persona_tool_call',
      arguments: { name: 'ask_user', arguments: {} },
    });
    assert.equal(missingArg.result.isError, true);
    assert.match(missingArg.result.content[0].text, /question is required\nparams: .*questions\*/);

    const wrongType = await call('tools/call', {
      name: 'persona_tool_call',
      arguments: { name: 'ask_user', arguments: [] },
    });
    assert.equal(wrongType.error.code, -32602);
    assert.match(wrongType.error.message, /arguments must be a JSON object\nparams: .*questions\*/);

    // Wrongly nested envelope (top-level inner params) on a proxy-hidden tool returns structured -32602 instead of dropping args.
    const smuggled = await call('tools/call', {
      name: 'persona_tool_call',
      arguments: { name: 'ask_user', question: 'leaked-top-level' },
    });
    assert.equal(smuggled.error.code, -32602);
    assert.match(smuggled.error.message, /unexpected top-level keys \["question"\].*nest tool parameters inside "arguments"/);
    assert.match(smuggled.error.message, /params: .*questions\*/);

    // Server-folded tools (not in proxyHidden) still pass through as persona_tool_call for upstream unpacking.
    const mailRes = await call('tools/call', {
      name: 'persona_tool_call',
      arguments: { name: 'mail_search', arguments: { query: 'hello' } },
    });
    assert.deepEqual(JSON.parse(mailRes.result.content[0].text), { via: 'persona_tool_call', inner: 'mail_search', args: { query: 'hello' } });

    // Directly advertised core tools (such as task_review) are NOT rewritten, so fold.go's per-name guard still applies.
    assert.ok(names.includes('task_review'));
    const directCoreViaMeta = await call('tools/call', {
      name: 'persona_tool_call',
      arguments: { name: 'task_review', arguments: { todo_id: 'todo_1', verdict: 'accepted' } },
    });
    assert.equal(directCoreViaMeta.result.isError, true);
    assert.match(directCoreViaMeta.result.content[0].text, /call task_review directly/);
  });

  it('merges proxy-hidden core tools into persona_tools_search (index, names, compact query, aliases) without corrupting errors', async (t) => {
    const { call } = proxiedFoldedServer(t, [realLeaderCatalog()], UPSTREAM_FOLDED);
    await call('tools/list', {});

    // 1. Empty-arg group index merges proxy-hidden tools into matching groups (directly advertised task_plan/task_review stay out of hidden).
    const idxRes = await call('tools/call', { name: 'persona_tools_search', arguments: {} });
    const idx = JSON.parse(idxRes.result.content[0].text);
    assert.ok(Buffer.byteLength(idxRes.result.content[0].text) <= 6 * 1024);
    assert.deepEqual(idx.mail, ['mail_search']);
    assert.deepEqual(idx.tasks, ['task_retry']);
    assert.ok(idx.assistant.includes('ask_user') && idx.assistant.includes('notify_user') && idx.assistant.includes('supervision_finish'));
    assert.ok(idx.agents.includes('agent_read') && idx.agents.includes('agent_start'));

    // persona_call({}) empty-name alias also gets merged proxy-hidden groups.
    const aliasIdxRes = await call('tools/call', { name: 'persona_call', arguments: {} });
    const aliasIdx = JSON.parse(aliasIdxRes.result.content[0].text);
    assert.ok(aliasIdx.assistant.includes('ask_user') && aliasIdx.assistant.includes('supervision_finish'));

    // persona_call({query: ...}) forwards query instead of dropping it to empty group index (#26405).
    const aliasQueryRes = await call('tools/call', { name: 'persona_call', arguments: { query: 'schedule_followup' } });
    const aliasQuery = JSON.parse(aliasQueryRes.result.content[0].text);
    assert.equal(aliasQuery.compact, true);
    assert.equal(aliasQuery.tools[0].name, 'schedule_followup');

    // 2. Exact names lookup merges proxy-hidden and upstream-folded tools in requested order with full cleaned schemas.
    const byNamesRes = await call('tools/call', {
      name: 'persona_tools_search',
      arguments: { names: ['schedule_followup', 'mail_search', 'ask_user', 'schedule_followup'], limit: 5 },
    });
    const byNames = JSON.parse(byNamesRes.result.content[0].text);
    assert.deepEqual(byNames.tools.map((x) => x.name), ['schedule_followup', 'mail_search', 'ask_user']);
    assert.equal(byNames.more, 0);
    assert.equal(byNames.compact, undefined, 'exact names lookup defaults to full schemas');

    // Exact names respects limit.
    const limitedNames = JSON.parse((await call('tools/call', {
      name: 'persona_tools_search',
      arguments: { names: ['schedule_followup', 'ask_user', 'mail_search'], limit: 2 },
    })).result.content[0].text);
    assert.deepEqual(limitedNames.tools.map((x) => x.name), ['schedule_followup', 'ask_user']);

    // 3. Keyword query lookup defaults to compact summaries <= 8 KiB, ranks proxy-hidden exact match first, and updates more accurately.
    const exactQueryRaw = (await call('tools/call', {
      name: 'persona_tools_search',
      arguments: { query: 'schedule_followup' },
    })).result.content[0].text;
    assert.ok(Buffer.byteLength(exactQueryRaw) <= 8 * 1024, `compact query reply (${Buffer.byteLength(exactQueryRaw)} B) must fit <= 8 KiB`);
    const exactQuery = JSON.parse(exactQueryRaw);
    assert.equal(exactQuery.compact, true);
    assert.equal(exactQuery.tools[0].name, 'schedule_followup');
    assert.equal(exactQuery.more, 0);

    const prefixQuery = JSON.parse((await call('tools/call', {
      name: 'persona_tools_search',
      arguments: { query: 'agent', limit: 2 },
    })).result.content[0].text);
    const fullPrefixQuery = JSON.parse((await call('tools/call', {
      name: 'persona_tools_search',
      arguments: { query: 'agent', limit: 10 },
    })).result.content[0].text);
    assert.equal(prefixQuery.compact, true);
    assert.ok(prefixQuery.tools.length === 2);
    assert.ok(fullPrefixQuery.tools.some((x) => x.name === 'agent_start'));
    assert.equal(prefixQuery.more, fullPrefixQuery.tools.length - prefixQuery.tools.length);
    assert.equal(fullPrefixQuery.more, 0);

    // Explicit full: true opts back into full schemas for query hits.
    const fullModeQuery = JSON.parse((await call('tools/call', {
      name: 'persona_tools_search',
      arguments: { query: 'agent_start', full: true },
    })).result.content[0].text);
    assert.equal(fullModeQuery.compact, undefined);
    assert.equal(fullModeQuery.tools[0].name, 'agent_start');

    // Query with no proxy-hidden matches passes upstream results through untouched.
    const mailQuery = JSON.parse((await call('tools/call', {
      name: 'persona_tools_search',
      arguments: { query: 'mail' },
    })).result.content[0].text);
    assert.deepEqual(mailQuery.tools.map((x) => x.name), ['mail_search']);
    assert.equal(mailQuery.more, 0);

    // 4. work_tools_search alias also surfaces proxy-hidden core tools.
    const workSearch = JSON.parse((await call('tools/call', {
      name: 'work_tools_search',
      arguments: { names: ['schedule_followup'] },
    })).result.content[0].text);
    assert.deepEqual(workSearch.tools.map((x) => x.name), ['schedule_followup']);

    // 5. Upstream search errors pass through untouched.
    const errSearch = await call('tools/call', {
      name: 'persona_tools_search',
      arguments: { fail: true },
    });
    assert.equal(errSearch.result.isError, true);
    assert.equal(errSearch.result.content[0].text, 'search failed upstream');
  });

  it('prioritizes supervision_finish and agent_read alongside task/todo leader tools when they exceed metaMax (#26405)', async (t) => {
    const sized = (name, repeats = 140) => ({
      name,
      description: `Leader tool ${name}. ` + 'detail body. '.repeat(repeats),
      inputSchema: { type: 'object', properties: { id: { type: 'string' }, note: { type: 'string' } } },
    });
    const catalog = [
      sized('agent_read', 160),
      sized('agent_send', 220),
      sized('agent_start', 260),
      sized('conversation_read', 260),
      sized('conversations_list', 260),
      sized('kb_get', 260),
      sized('kb_search', 260),
      sized('leader_progress', 160),
      sized('schedule_followup', 260),
      sized('supervision_finish', 160),
      sized('task_plan', 360),
      sized('task_review', 360),
      sized('todo_create', 220),
      META_SEARCH,
      META_CALL,
    ];
    const { call } = proxiedFoldedServer(t, [catalog], UPSTREAM_FOLDED);
    const listed = await call('tools/list', {});
    const declared = listed.result.tools;
    const names = declared.map((x) => x.name);
    const weighted = declared.reduce((s, x) => s + toolBytes(x) + 256, 0);
    assert.ok(weighted <= 26_000, `leader weighted bytes (${weighted}) must stay <= 26 KB`);
    for (const coreSupervision of ['supervision_finish', 'agent_read', 'todo_create', 'agent_send', 'task_plan', 'task_review']) {
      assert.ok(names.includes(coreSupervision), `expected ${coreSupervision} protected in leader catalog, got ${names}`);
    }
    for (const lowFreq of ['conversations_list', 'conversation_read', 'kb_get']) {
      assert.ok(!names.includes(lowFreq), `lower-frequency ${lowFreq} should be evicted before core supervision tools`);
    }
  });

  it('handles 5 parallel persona_tool_call requests cleanly across proxy-hidden, folded, and invalid envelopes (#26405)', async (t) => {
    const { call } = proxiedFoldedServer(t, [realLeaderCatalog()], UPSTREAM_FOLDED);
    await call('tools/list', {});

    const [r1, r2, r3, r4, r5] = await Promise.all([
      call('tools/call', { name: 'persona_tool_call', arguments: { name: 'ask_user', arguments: { question: 'q1', delay_ms: 40 } } }),
      call('tools/call', { name: 'persona_tool_call', arguments: { name: 'schedule_followup', arguments: { delay_minutes: 10, delay_ms: 10 } } }),
      call('tools/call', { name: 'persona_tool_call', arguments: { name: 'mail_search', arguments: { query: 'batch-3' } } }),
      call('tools/call', { name: 'persona_tool_call', arguments: { name: 'ask_user', question: 'smuggled-4' } }),
      call('tools/call', { name: 'persona_tool_call', arguments: { todo_id: 'missing-name-5' } }),
    ]);

    assert.deepEqual(JSON.parse(r1.result.content[0].text), { direct: true, name: 'ask_user', args: { question: 'q1', delay_ms: 40 } });
    assert.deepEqual(JSON.parse(r2.result.content[0].text), { direct: true, name: 'schedule_followup', args: { delay_minutes: 10, delay_ms: 10 } });
    assert.deepEqual(JSON.parse(r3.result.content[0].text), { via: 'persona_tool_call', inner: 'mail_search', args: { query: 'batch-3' } });
    assert.equal(r4.error.code, -32602);
    assert.match(r4.error.message, /unexpected top-level keys \["question"\]/);
    assert.equal(r5.error.code, -32602);
    assert.match(r5.error.message, /name is required.*expected \{"name": "<tool_name>", "arguments": \{\.\.\.\}\}/);
  });

  it('trims oversized --agent folded catalogs while prioritizing agent core tools and protecting meta-tools', async (t) => {
    const oversizedTool = (name) => ({
      name,
      description: `A realistic large tool definition for ${name}. `.repeat(35),
      inputSchema: { type: 'object', properties: { query: { type: 'string' }, id: { type: 'string' } } },
    });
    const tinyCore = { name: 'todo_get', description: 'Read one to-do.', inputSchema: { type: 'object', properties: {} } };
    const bulkSecondary = Array.from({ length: 20 }, (_, i) => oversizedTool(`mail_extra_${i}`));
    const agentCatalog = [
      ...bulkSecondary,
      tinyCore,
      oversizedTool('report_to_supervisor'),
      oversizedTool('task_review'),
      META_SEARCH,
      META_CALL,
    ];
    const { call } = proxiedFoldedServer(t, [agentCatalog], UPSTREAM_FOLDED, { proxyArgs: ['--agent'] });
    const listed = await call('tools/list', {});
    const declared = listed.result.tools;
    const names = declared.map((x) => x.name);

    const weighted = declared.reduce((s, x) => s + toolBytes(x) + 256, 0);
    assert.ok(weighted <= 26_000, `folded --agent declarations (${weighted} B) must stay <= 26 KB weighted`);
    assert.ok(names.includes('report_to_supervisor') && names.includes('task_review'), 'agent core tools get priority');
    assert.ok(!names.includes('todo_get'), 'core tool smaller than meta-tools stays hidden (#10756)');
    assert.ok(names.includes('persona_tool_call') && names.includes('persona_tools_search'));

    // Withheld tiny core and secondary tools remain searchable and directly dispatched via persona_tool_call.
    const hiddenName = bulkSecondary.map((x) => x.name).find((n) => !names.includes(n));
    assert.ok(hiddenName, 'at least one secondary tool must be withheld');
    const found = JSON.parse((await call('tools/call', {
      name: 'persona_tools_search',
      arguments: { names: ['todo_get', hiddenName] },
    })).result.content[0].text);
    assert.deepEqual(found.tools.map((x) => x.name), ['todo_get', hiddenName]);
    const called = JSON.parse((await call('tools/call', {
      name: 'persona_tool_call',
      arguments: { name: hiddenName, arguments: { query: 'x' } },
    })).result.content[0].text);
    assert.deepEqual(called, { direct: true, name: hiddenName, args: { query: 'x' } });
  });

  it('clears proxyHidden when a subsequent tools/list shrinks back inside budget', async (t) => {
    const compact = [
      bigTool('ask_user'),
      META_SEARCH,
      META_CALL,
    ];
    const { call } = proxiedFoldedServer(t, [realLeaderCatalog(), compact], UPSTREAM_FOLDED);

    // First list is oversized -> overflow ask_user is proxy-hidden and rewritten to direct call.
    const first = await call('tools/list', {});
    assert.ok(!first.result.tools.some((x) => x.name === 'ask_user'));
    const viaFirst = await call('tools/call', {
      name: 'persona_tool_call',
      arguments: { name: 'ask_user', arguments: { question: 'q1' } },
    });
    assert.deepEqual(JSON.parse(viaFirst.result.content[0].text), {
      direct: true, name: 'ask_user', args: { question: 'q1' },
    });

    // Second list fits in budget -> proxyHidden clears, ask_user is advertised directly, and persona_tool_call passes through.
    const second = await call('tools/list', {});
    assert.deepEqual(second.result.tools.map((x) => x.name), ['ask_user', 'persona_tools_search', 'persona_tool_call']);
    const viaSecond = await call('tools/call', {
      name: 'persona_tool_call',
      arguments: { name: 'ask_user', arguments: { question: 'q1' } },
    });
    assert.equal(viaSecond.result.isError, true);
    assert.match(viaSecond.result.content[0].text, /call ask_user directly/);
  });

  // agy 1.5.26 and later load an ACP server's tools lazily through call_mcp_tool and refuse a name missing from
  // tools/list ("tool kb_search is not enabled for server persona_<hex>"), so trimming there only hides tools.
  it('passes an oversized folded list through whole for agy 1.5.26 and later', async (t) => {
    const weight = (tools) => tools.reduce((sum, tool) => sum + toolBytes(tool) + 256, 0);
    for (const version of ['1.5.26', '1.5.29', '1.6.0', '2.0.0']) {
      await t.test(version, async (t) => {
        const catalog = realLeaderCatalog();
        assert.ok(weight(catalog) > 26_000, 'fixture must exceed the old declaration budget');
        const { call } = proxiedFoldedServer(t, [catalog], UPSTREAM_FOLDED, { env: { PERSONA_AGY_VERSION: version } });
        const { result: { tools } } = await call('tools/list', {});
        assert.deepEqual(tools.map((tool) => tool.name), catalog.map((tool) => tool.name));
        assert.ok(tools.every((tool) => tool._meta?.['antigravity/alwaysLoad'] === undefined), 'agy still chooses what to load eagerly');

        // agy can wrap a lazy core tool even though the upstream requires a direct call.
        const viaMeta = await call('tools/call', { name: 'persona_tool_call', arguments: { name: 'ask_user', arguments: { question: 'q' } } });
        assert.deepEqual(JSON.parse(viaMeta.result.content[0].text), { direct: true, name: 'ask_user', args: { question: 'q' } });
        const direct = await call('tools/call', { name: 'kb_search', arguments: { query: 'x' } });
        assert.deepEqual(JSON.parse(direct.result.content[0].text), { direct: true, name: 'kb_search', args: { query: 'x' } });
        const index = JSON.parse((await call('tools/call', { name: 'persona_tools_search', arguments: {} })).result.content[0].text);
        assert.deepEqual(Object.keys(index).sort(), ['mail', 'phone', 'tasks']);
      });
    }
    await t.test('--agent', async (t) => {
      const catalog = [...Array.from({ length: 20 }, (_, i) => bigTool(`mail_extra_${i}`)), bigTool('task_review'), META_SEARCH, META_CALL];
      assert.ok(weight(catalog) > 26_000);
      const { call } = proxiedFoldedServer(t, [catalog], UPSTREAM_FOLDED, { proxyArgs: ['--agent'], env: { PERSONA_AGY_VERSION: '1.5.29' } });
      const { result: { tools } } = await call('tools/list', {});
      assert.deepEqual(tools.map((tool) => tool.name), catalog.map((tool) => tool.name));
    });
  });

  it('unwraps only current lazy core tools and validates both dispatch envelopes', async (t) => {
    const meta = ['persona_tool_call', 'persona_tools_search', 'persona_call', 'work_tools_search'];
    const tools = [...meta, 'task_get'].map((name) => bigTool(name));
    const { call } = proxied(t, tools, { env: { PERSONA_AGY_VERSION: '1.5.26' } });
    await call('tools/list', {});
    for (const name of ['persona_tool_call', 'persona_call']) {
      const invoke = (args) => call('tools/call', { name, arguments: args });
      const direct = await invoke({ name: ' task_get ' });
      assert.deepEqual(JSON.parse(direct.result.content[0].text), { name: 'task_get', args: {} });
      const bad = await invoke({ name: 'task_get', task_id: 'misplaced' });
      assert.equal(bad.error.code, -32602);
      assert.match(bad.error.message, /unexpected top-level keys .*task_id/);
      for (const inner of [...meta, 'mail_search']) {
        const args = { name: inner, arguments: { query: 'x' } };
        const reply = await invoke(args);
        assert.deepEqual(JSON.parse(reply.result.content[0].text), { name, args });
      }
    }
    await call('tools/list', { fixtureList: { tools: tools.slice(0, -1), _meta: { 'persona/toolBudgetApplied': true } } });
    const args = { name: 'task_get' };
    const reply = await call('tools/call', { name: 'persona_tool_call', arguments: args });
    assert.deepEqual(JSON.parse(reply.result.content[0].text), { name: 'persona_tool_call', args });
  });

  it('keeps trimming a folded list for agy before 1.5.26 or an unknown version', async (t) => {
    for (const version of ['1.5.25', '1.5.9', '1.5', '', 'unknown']) {
      await t.test(version || '(unset)', async (t) => {
        const catalog = realLeaderCatalog();
        const { call } = proxiedFoldedServer(t, [catalog], UPSTREAM_FOLDED, { env: { PERSONA_AGY_VERSION: version } });
        const { result: { tools } } = await call('tools/list', {});
        const names = tools.map((tool) => tool.name);
        assert.ok(tools.reduce((sum, tool) => sum + toolBytes(tool) + 256, 0) <= 26_000);
        assert.ok(names.length < catalog.length && names.includes(META_CALL.name) && names.includes(META_SEARCH.name));
        const viaMeta = await call('tools/call', { name: 'persona_tool_call', arguments: { name: 'ask_user', arguments: { question: 'q' } } });
        assert.deepEqual(JSON.parse(viaMeta.result.content[0].text), { direct: true, name: 'ask_user', args: { question: 'q' } });
      });
    }
  });
});
