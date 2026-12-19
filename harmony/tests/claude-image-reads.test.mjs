import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { projectTranscriptRows } from '../entry/src/main/ets/core/Domain.ts';
import { activityHeading, recordedAction, workPreviewImages, workTarget } from '../entry/src/main/ets/core/WorkPresentation.ts';

// In a Claude session an image the model reads is a step of its tool group, as the desktop transcript shows it:
// "Ran a command, read pc3.jpeg", the picture's tile on the group line and on the Read row.
const words = locale => {
  const map = new Map(JSON.parse(readFileSync(new URL('../entry/src/main/resources/' + locale + '/element/string.json', import.meta.url))).string.map(x => [x.name, x.value]));
  return key => { assert.ok(map.has(key), locale + ': ' + key); return map.get(key); };
};
const en = words('en_US'), zh = words('zh_CN'), ja = words('ja_JP');

function transcript(model, readTool = 'Read') {
  const items = [];
  const add = fields => items.push({ id: 'i' + items.length, seq: items.length + 1, ts: '2026-12-13T09:00:00Z', ...fields });
  add({ kind: 'text', role: 'user', text: 'Take a screenshot of the phone' });
  add({ kind: 'text', role: 'assistant', model, narration: true, text: 'Connecting to the phone and taking a screenshot.' });
  add({ kind: 'tool_use', role: 'assistant', model, tool_name: 'Bash', tool_use_id: 'sh', tool_input: { command: 'hdc shell snapshot_display -f /data/local/tmp/pc3.jpeg' } });
  add({ kind: 'tool_result', role: 'user', tool_use_id: 'sh', text: 'ok', outcome: { status: 'ok' } });
  add({ kind: 'tool_use', role: 'assistant', model, tool_name: readTool, tool_use_id: 'rd', tool_input: { file_path: '/tmp/shots/pc3.jpeg' } });
  add({ kind: 'tool_result', role: 'user', tool_use_id: 'rd', text: '', outcome: { status: 'ok' } });
  add({ kind: 'image', role: 'user', tool_use_id: 'rd', image: { mime: 'image/jpeg', data: '', lazy: true, width: 1320, height: 2848 } });
  add({ kind: 'text', role: 'assistant', model, text: 'The screen shows the list.' });
  return items;
}
const works = items => projectTranscriptRows(items, false).filter(row => row.kind === 'work').map(row => row.work);

test('a Claude session keeps an image it read in the same tool group', () => {
  const groups = works(transcript('claude-opus-5-5'));
  assert.equal(groups.length, 1);
  const tools = groups[0].inspectionSteps.filter(step => step.kind === 'tool');
  assert.deepEqual(tools.map(step => step.use.tool_use_id), ['sh', 'rd']);
  assert.deepEqual(workPreviewImages(groups[0].inspectionSteps).map(item => item.tool_use_id), ['rd']);
});

test('the image row and the group line name the file read, like the desktop transcript', () => {
  const [work] = works(transcript('claude-opus-5-5'));
  const read = work.inspectionSteps.find(step => step.kind === 'tool' && step.use.tool_use_id === 'rd');
  assert.equal(recordedAction(read, en), 'Read');
  assert.equal(workTarget(read.use), 'pc3.jpeg');
  assert.equal(activityHeading(work, en).title, 'Ran 1 command, read pc3.jpeg');
  assert.equal(activityHeading(work, zh).title, '运行了 1 条命令、读取了 pc3.jpeg');
  assert.equal(activityHeading(work, ja).title, 'コマンドを1件実行、pc3.jpeg を読み取り');
});

test('other agents keep a viewed image as its own line', () => {
  const groups = works(transcript('gpt-5.5', 'view_image'));
  assert.equal(groups.length, 2);
  assert.equal(activityHeading(groups[1], zh).title, '查看了 1 张图像');
});
