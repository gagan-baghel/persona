import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { projectTranscriptRows } from '../entry/src/main/ets/core/Domain.ts';
import { activityHeading, inspectTool, recordedAction, runningToolTitle, workAction, workPreviewImages, workTarget } from '../entry/src/main/ets/core/WorkPresentation.ts';
import { browserResultHost, humanizeTool, mcpDisplayName, mcpLabel, mcpServerName } from '../entry/src/main/ets/core/ToolNaming.ts';

// #30953: MCP tool steps read in words, as the desktop transcript shows them, and keep the screenshots they took.
const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
const words = Object.fromEntries(locales.map(locale => [locale, new Map(JSON.parse(readFileSync(
  new URL('../entry/src/main/resources/' + locale + '/element/string.json', import.meta.url))).string.map(x => [x.name, x.value]))]));
const words$ = locale => key => { assert.ok(words[locale].has(key), locale + ': ' + key); return words[locale].get(key); };
const en = words$('en_US'), zh = words$('zh_CN');

const tab = (url) => '\n\nTab Context:\n- Executed on tabId: seed\n- Available tabs:\n  • tabId seed: "Design" ("' + url + '")';
function transcript() {
  const items = [];
  const add = (fields) => items.push({ id: 'i' + items.length, seq: items.length + 1, ts: '2026-12-13T08:00:00Z', ...fields });
  const call = (id, tool, input, result, images = 0) => {
    add({ kind: 'tool_use', role: 'assistant', tool_name: 'mcp__Claude_Browser__' + tool, tool_use_id: id, tool_input: input });
    add({ kind: 'tool_result', role: 'user', tool_use_id: id, text: result, outcome: { status: 'ok' } });
    for (let n = 0; n < images; n++) add({ kind: 'image', role: 'user', tool_use_id: id, image: { mime: 'image/jpeg', data: '', lazy: true, width: 800, height: 500 } });
  };
  add({ kind: 'text', role: 'user', text: 'Check the card' });
  add({ kind: 'text', role: 'assistant', narration: true, text: 'Measuring the card.' });
  call('js1', 'javascript_tool', { action: 'javascript_exec', text: 'document.title' }, '"Design"' + tab('http://localhost:8765/design.html'));
  call('js2', 'javascript_tool', { action: 'javascript_exec', text: '1' }, '1' + tab('http://localhost:8765/design.html'));
  call('shot', 'computer', { action: 'screenshot' }, 'Screenshot size: 800x500' + tab('http://localhost:8765/design.html'), 1);
  call('zoom', 'computer', { action: 'zoom', region: [320, 0, 800, 330] }, 'Successfully captured zoomed screenshot', 1);
  call('size', 'resize_window', { width: 390, height: 844 }, 'Resized.');
  call('js3', 'javascript_tool', { action: 'javascript_exec', text: '2' }, '2' + tab('http://localhost:8765/design.html'));
  call('js4', 'javascript_tool', { action: 'javascript_exec', text: '3' }, '3' + tab('http://localhost:8765/design.html'));
  add({ kind: 'text', role: 'assistant', text: 'The card checks out.' });
  return items;
}
const work = () => projectTranscriptRows(transcript(), false).find(row => row.kind === 'work').work;
const tools = () => work().inspectionSteps.filter(step => step.kind === 'tool');

test('Claude browser steps read as what they did, not the server and tool identifiers', () => {
  const [js, , shot, zoom, size] = tools();
  assert.equal(recordedAction(js, en), 'Ran page script on localhost');
  assert.equal(recordedAction(shot, en), 'Captured page');
  assert.equal(recordedAction(zoom, en), 'Zoomed in on 320, 0 to 800, 330');
  assert.equal(recordedAction(size, en), 'Resized browser to 390 x 844');
  assert.equal(recordedAction(size, zh), '把浏览器调整为 390 x 844');
  for (const step of tools()) {
    assert.equal(workTarget(step.use), '', 'the words already name what the call acted on');
    assert.doesNotMatch(recordedAction(step, en), /Claude_Browser|javascript_tool|resize_window|·/);
  }
  // the raw name stays in the detail sheet's header
  assert.equal(inspectTool({ step: shot, live: false }, en).name, 'mcp__Claude_Browser__computer');
  assert.equal(inspectTool({ step: shot, live: false }, en).title, 'Captured page');
});

test('a group of browser steps is summarised like the desktop transcript', () => {
  assert.equal(activityHeading(work(), en).title, 'Ran page script 4 times, captured page, zoomed in, resized browser');
  assert.equal(activityHeading(work(), zh).title, '运行了页面脚本 4 次、截取了页面、放大查看、调整了浏览器大小');
  assert.equal(activityHeading(work(), words$('ja_JP')).title, 'ページスクリプトを実行（4 回）、ページをキャプチャ、拡大表示、ブラウザのサイズを変更');
});

test('a batch reads as the actions it ran, and more than four kinds end in a count', () => {
  const items = [{ id: 'u', seq: 1, kind: 'text', role: 'user', text: 'go' },
    { id: 'b', seq: 2, kind: 'tool_use', role: 'assistant', tool_name: 'mcp__Claude_Browser__browser_batch', tool_use_id: 'b', tool_input: { actions: [
      { name: 'navigate', input: { url: 'https://example.com/a' } }, { name: 'computer', input: { action: 'left_click', coordinate: [1, 2] } },
      { name: 'computer', input: { action: 'screenshot' } }, { name: 'computer', input: { action: 'screenshot' } },
      { name: 'find', input: { query: 'Save' } }, { name: 'computer', input: { action: 'wait', duration: 2 } }] } },
    { id: 'r', seq: 3, kind: 'tool_result', role: 'user', tool_use_id: 'b', text: 'ok', outcome: { status: 'ok' } }];
  const step = projectTranscriptRows(items, false).find(row => row.kind === 'work').work.inspectionSteps.find(s => s.kind === 'tool');
  assert.equal(recordedAction(step, en), 'Opened page, clicked, captured page 2 times, searched page, 1 more');
  assert.equal(workAction({ tool_name: 'mcp__Claude_Browser__navigate', tool_input: { url: 'https://example.com/x' } }, en), 'Opened example.com');
  assert.equal(workAction({ tool_name: 'mcp__Claude_Browser__navigate', tool_input: { url: 'back' } }, en), 'Went back');
  assert.equal(workAction({ tool_name: 'mcp__Claude_Browser__resize_window', tool_input: { preset: 'desktop' } }, en), 'Reset browser size');
  assert.equal(workAction({ tool_name: 'mcp__Claude_Browser__computer', tool_input: { action: 'key', text: 'Escape' } }, en), 'Pressed Escape');
});

test('other MCP tools read as the web and iOS clients name them, never the raw identifiers', () => {
  assert.equal(workAction({ tool_name: 'mcp__github__create_issue', tool_input: {} }, en), 'GitHub · Create issue');
  assert.equal(workAction({ tool_name: 'mcp__plugin_chrome-devtools_chrome-devtools__take_snapshot', tool_input: {} }, en), 'Chrome DevTools · Take snapshot');
  assert.equal(workAction({ tool_name: 'mcp__Claude_Browser__some_new_tool', tool_input: {} }, en), 'Claude Browser · Some new tool');
  assert.equal(workAction({ tool_name: 'mcp__cchost__mcp__Claude_Browser__computer', tool_input: { action: 'screenshot' } }, en), 'Captured page');
  assert.equal(workAction({ tool_name: 'mcp__persona__mail_send', tool_input: {} }, en), 'Persona · mail send');
  assert.equal(humanizeTool('getPRComments'), 'Get PR comments');
  assert.equal(mcpServerName('claude_ai_Linear'), 'Linear');
  assert.equal(mcpDisplayName('Bash'), '');
  assert.equal(runningToolTitle(tools()[2], en), 'Captured page');
});

test('the site a script ran on comes from the tab it ran in', () => {
  assert.equal(browserResultHost('x' + tab('https://example.com/p?q=1')), 'example.com');
  assert.equal(browserResultHost('left_click at (1, 2)\n\n(captured at origin https://example.org)'), 'example.org');
  assert.equal(browserResultHost('x' + tab('file:///tmp/page.html')), '');
  assert.equal(browserResultHost('Preview not found.'), '');
});

test('a group shows the first two screenshots its steps took; each step keeps its own', () => {
  const steps = tools();
  assert.deepEqual(steps.map(step => step.images.length), [0, 0, 1, 1, 0, 0, 0]);
  assert.deepEqual(workPreviewImages(work().inspectionSteps).map(item => item.tool_use_id), ['shot', 'zoom']);
  assert.deepEqual(workPreviewImages(work().inspectionSteps, 1).map(item => item.tool_use_id), ['shot']);
});

test('every browser string ships in all four resource files', () => {
  const keys = [...words.base.keys()].filter(key => key.startsWith('browser_'));
  assert.ok(keys.length >= 30);
  for (const locale of locales) for (const key of keys) assert.ok(words[locale].get(key), locale + ': ' + key);
  for (const key of keys) for (const token of words.base.get(key).match(/\{\w+\}/g) || []) {
    for (const locale of locales) assert.ok(words[locale].get(key).includes(token), locale + ': ' + key + ' keeps ' + token);
  }
});

test('MCP names follow the shared tool-names fixture the other clients test against', () => {
  const { cases } = JSON.parse(readFileSync(new URL('../../spec/fixtures/tool-names/cases.json', import.meta.url)));
  const checks = { humanize: humanizeTool, server_name: mcpServerName, mcp_label: input => mcpLabel(input) ?? null };
  let ran = 0;
  for (const c of cases) {
    if (!checks[c.check]) continue;
    assert.equal(checks[c.check](c.input), c.expected, c.name); ran++;
  }
  assert.ok(ran >= 25);
});
