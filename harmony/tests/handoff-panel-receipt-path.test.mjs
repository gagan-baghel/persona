import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { readFileSync } from 'node:fs';

registerHooks({
  resolve(specifier, context, next) {
    if (specifier.startsWith('@kit.')) return { url: 'panel:kit', shortCircuit: true };
    if (specifier === '../platform/HubTransport') return { url: 'panel:transport', shortCircuit: true };
    if (context.parentURL?.endsWith('.ets') && specifier.startsWith('.')) {
      return { url: new URL(specifier + '.ets', context.parentURL).href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'panel:kit') return { format: 'module', source: 'export const util={generateRandomUUID:()=>"op-1"};', shortCircuit: true };
    if (url === 'panel:transport') return { format: 'module', source: 'export class HttpFailure extends Error {}', shortCircuit: true };
    if (url.endsWith('.ets')) {
      const source = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*/g, '').replace(/@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(source), shortCircuit: true };
    }
    if (url.endsWith('.ts')) {
      return { format: 'module', source: stripTypeScriptTypes(readFileSync(new URL(url), 'utf8')), shortCircuit: true };
    }
    return next(url, context);
  }
});

const source = readFileSync(new URL('../entry/src/main/ets/components/CompactHandoffPanel.ets', import.meta.url), 'utf8');
const start = source.indexOf('  private async submit(): Promise<void> {');
const end = source.indexOf('  private pickerLoading():', start);
assert.ok(start >= 0 && end > start, 'submit method located');
const methodBody = source.slice(start, end);
const method = stripTypeScriptTypes('class Panel { ' + methodBody + ' }')
  .replace(/^class Panel\s*\{/, '')
  .trim()
  .replace(/\}\s*$/, '');

// Execute the real submit() body with the module helpers injected, as the existing component
// method-extraction tests do. The model records every repository path.
function runSubmit(receiptStatus) {
  const calls = [];
  const records = { handoffs: [{ id: 'h1', delivery_status: 'sent' }] };
  const repo = {
    async call(path, method) {
      calls.push({ path, method });
      if (method === 'GET') return records;
      return { handoff: { id: 'h1', delivery_status: 'pending' } };
    }
  };
  const model = { repo: () => repo };
  const instance = {
    todo: 'todo/one',
    machine: 'mac',
    action: 'role',
    picked: { id: '@dev' },
    asking: false,
    preview: false,
    operation: '',
    receipt: { id: 'h1', deliveryStatus: receiptStatus },
    mounted: true,
    model,
    admit: () => () => true
  };
  const factory = new Function(
    'util', 'tr', 'trError', 'HttpFailure', 'Wire', 'handoffActionBody', 'todoHandoffPath', 'findTodoHandoff', 'decodeTodoHandoff',
    'return {' + method + '};'
  )(
    { generateRandomUUID: () => 'op-1' },
    (k) => k,
    (k) => k,
    class HttpFailure extends Error {},
    { parse: (s) => JSON.parse(s) },
    (action, target, machine, operation, preview) => ({ action, target, machine, operation, preview }),
    (todo) => '/api/v1/tasks/' + encodeURIComponent(todo) + '/handoffs',
    (data, id) => (data.handoffs || []).find((h) => h.id === id),
    (raw) => raw
  );
  return factory.submit.call(instance).then(() => ({ calls, instance }));
}

test('pending receipt refresh GETs the plural /handoffs path, never /handoffss', async () => {
  const { calls } = await runSubmit('pending');
  const gets = calls.filter((c) => c.method === 'GET');
  assert.equal(gets.length, 1);
  assert.equal(gets[0].path, '/api/v1/tasks/todo%2Fone/handoffs');
  assert.ok(!gets[0].path.includes('handoffss'));
});

test('unknown receipt refresh uses the same plural path', async () => {
  const { calls } = await runSubmit('unknown');
  const gets = calls.filter((c) => c.method === 'GET');
  assert.equal(gets[0].path, '/api/v1/tasks/todo%2Fone/handoffs');
  assert.ok(!gets[0].path.includes('handoffss'));
});

test('no todoHandoffPath(...)+s concatenation remains in source', () => {
  assert.equal(/todoHandoffPath\([^)]*\)\s*\+\s*'s'/.test(source), false);
  assert.equal(/path\s*\+\s*'s'/.test(source), false);
});
