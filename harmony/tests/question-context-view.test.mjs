import assert from 'node:assert/strict';
import test from 'node:test';

import {
  decodeQuestionContext, questionContextMode, QuestionContextPresentation
} from '../entry/src/main/ets/core/QuestionContextView.ts';

const graph = {
  type: 'graph',
  nodes: [{ id: 'pilot', title: 'Pilot' }, { id: 'rollout', title: 'Rollout' }],
  edges: [{ from: 'pilot', to: 'rollout', label: 'After validation', tone: 'positive' }],
  steps: [{ title: 'Validate the pilot', nodes: ['pilot'], edges: [{ from: 'pilot', to: 'rollout' }] }]
};
const table = {
  type: 'table', sortable: true, columns: [{ title: 'Region' }], rows: [['One']],
  cell_styles: [{ row: 0, col: 0, tone: 'positive', badge: { text: 'Ready' } }]
};
const evidence = { title: 'Rollout options', fallback: '**One region**', sections: [{ items: [graph, table] }] };

test('text-only evidence decodes the fallback as literal text and skips the View', () => {
  const value = { fallback: evidence.fallback, get sections() { throw new Error('unexpected View read'); } };
  const text = decodeQuestionContext(value, 'text_only');
  assert.deepEqual(text, { fallback: '**One region**' });
  assert.equal(questionContextMode(text, 'text_only', true), 'text');
});

test('compact evidence starts collapsed and automatic evidence uses the inline static View', () => {
  const compact = decodeQuestionContext(evidence, 'compact');
  assert.equal(questionContextMode(compact, 'compact', false), 'collapsed');
  assert.equal(questionContextMode(compact, 'compact', true), 'compact');
  const auto = decodeQuestionContext(evidence, 'auto');
  assert.equal(questionContextMode(auto, 'auto', false), 'inline');
  assert.deepEqual(auto.view, { title: 'Rollout options', sections: [{ items: [graph, table] }] });
  assert.notEqual(auto.view.sections, evidence.sections);
});

test('old or malformed question evidence cannot replace the question with a failed view', () => {
  for (const value of [undefined, null, 7, [], '{}', { sections: [] }, { fallback: ' '.repeat(2001) }]) {
    const decoded = decodeQuestionContext(value, 'auto');
    assert.equal(questionContextMode(decoded, 'auto', false), 'none');
  }
  for (const sections of [null, [], [null], [{ items: true }], [{ items: [null] }], [{ visible: false, items: [table] }]]) {
    const decoded = decodeQuestionContext({ ...evidence, sections }, 'auto');
    assert.equal(questionContextMode(decoded, 'auto', false), 'text');
  }
});

test('recognized but empty or malformed display items fall back to readable text', () => {
  for (const item of [
    { type: 'text', text: 123 },
    { type: 'markdown', text: null },
    { type: 'graph', nodes: [{ id: 'pilot', title: 123 }] },
    { type: 'table', columns: [], rows: [['A']] }
  ]) {
    const malformed = { ...evidence, sections: [{ items: [item] }] };
    assert.deepEqual(decodeQuestionContext(malformed, 'auto'), { fallback: evidence.fallback });
  }
  const untitledTable = { ...table, columns: [{ title: '' }] };
  assert.ok(decodeQuestionContext({ ...evidence, sections: [{ items: [untitledTable] }] }, 'auto').view);
});

test('actions, pushes, expressions, HTML and input controls leave only the plain fallback', () => {
  for (const fields of [
    { pages: { details: evidence } },
    { model: { selected: 'pilot' } },
    { tabs: { action: { id: 'update' } } },
    { sections: [{ visible: { $expr: 'show' }, items: [table] }] },
    { sections: [{ items: [{ ...graph, nodes: [{ id: 'pilot', Action: { id: 'update', push: { page: 'details' } } }] }] }] },
    { sections: [{ items: [{ type: 'html', html: '<p>Evidence</p>' }] }] },
    { sections: [{ items: [{ type: 'row', title: 'Pick', control: { kind: 'toggle' } }] }] },
    { sections: [{ items: [{ type: 'field', kind: 'text' }] }] },
    { sections: [{ items: [{ type: 'text', text: 'Deep', data: JSON.parse('['.repeat(35) + '0' + ']'.repeat(35)) }] }] }
  ]) {
    assert.deepEqual(decodeQuestionContext({ ...evidence, ...fields }, 'compact'), { fallback: evidence.fallback });
  }
});

test('the evidence model cannot emit actions or retain field or page state', async () => {
  const presentation = new QuestionContextPresentation(decodeQuestionContext(evidence, 'auto').view);
  assert.equal(presentation.isContextEvidence, true);
  assert.equal(presentation.canInteract(), false);
  assert.equal(presentation.getSnapshot(), undefined);
  assert.equal(presentation.applyLocalSetAction, undefined);
  assert.equal(presentation.setDataModelValue, undefined);
  assert.equal(presentation.performHTMLAction, undefined);
  presentation.setFieldValue('choice', 'Updated');
  assert.equal(presentation.fieldValue('choice', 'Original'), 'Original');
  assert.equal(presentation.toggleValue('choice', 'Selected'), '');
  assert.equal(await presentation.performAction('item', 'update'), undefined);
  assert.equal((await presentation.imageBytes('asset')).byteLength, 0);
  assert.deepEqual(presentation.view.sections, evidence.sections);
});

test('automatic evidence keeps image descriptions and leaves every media source inert', () => {
  const source = { fallback: 'A deployment summary.', sections: [{ items: [
    { type: 'image', src: { url: 'https://example.com/plan.png' }, alt: 'Deployment plan', caption: 'One region' },
    { type: 'row', title: 'Canary', avatar: { text: 'C', path: 'asset' }, thumbnail: { url: 'https://example.com/thumb.png' } },
    { type: 'grid', tiles: [{ title: 'Projected load', image: { url: 'https://example.com/load.png' } }] },
    { type: 'code', text: 'describe rollout', line_url: 'https://example.com/lines' }
  ] }] };
  assert.deepEqual(decodeQuestionContext(source, 'auto').view.sections[0].items, [
    { type: 'text', text: 'Deployment plan\nOne region' },
    { type: 'row', title: 'Canary', avatar: { text: 'C' } },
    { type: 'grid', tiles: [{ title: 'Projected load' }] },
    { type: 'code', text: 'describe rollout' }
  ]);
  assert.equal(source.sections[0].items[0].src.url, 'https://example.com/plan.png');
  const imageOnly = { fallback: source.fallback, sections: [{ items: [
    { type: 'image', src: { url: 'https://example.com/unlabeled.png' } }
  ] }] };
  assert.deepEqual(decodeQuestionContext(imageOnly, 'auto'), { fallback: source.fallback });
});
