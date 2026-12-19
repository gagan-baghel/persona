import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { decodeGraphComponent, graphEdgeKey, graphStepSelection, layoutGraph } from '../entry/src/main/ets/core/ViewGraphRender.ts';

const { cases } = JSON.parse(await readFile(new URL('../../spec/fixtures/graph-layout/cases.json', import.meta.url), 'utf8'));
for (const { name, graph, expected } of cases) {
  test('native graph shared layout: ' + name, () => {
    const result = layoutGraph(graph);
    assert.deepEqual(Object.fromEntries([...result.at].map(([id, point]) => [id, [point.x, point.y]])), expected.at);
    assert.deepEqual([result.width, result.height], expected.size);
    assert.deepEqual(result.edges.map(({ from, to }) => [from, to]), expected.edges);
    assert.deepEqual(result.order, expected.order);
    assert.deepEqual(Object.fromEntries(result.depth), expected.depth);
    assert.deepEqual(Object.fromEntries(result.folds), expected.folds);
    assert.deepEqual(result.frames, expected.frames);
  });
}

test('native graph preserves edge annotations and highlights only current directed references', () => {
  const graph = decodeGraphComponent({
    type: 'graph', direction: 'down',
    nodes: [{ id: 'queue', title: 'Queue' }, { id: 'review', title: 'Review' }],
    edges: [{ from: 'queue', to: 'review', label: 'Ready', tone: 'positive' }],
    steps: [{
      title: 'Review the result', detail: 'Read the checks first.', nodes: ['review', 'missing'],
      edges: [{ from: 'queue', to: 'review' }, { from: 'review', to: 'queue' }]
    }, null]
  });
  const layout = layoutGraph(graph);
  assert.deepEqual(layout.edges, [{ from: 'queue', to: 'review', label: 'Ready', tone: 'positive' }]);
  assert.deepEqual(graphStepSelection(graph, layout, 0), {
    title: 'Review the result', detail: 'Read the checks first.', nodes: new Set(['review']),
    edges: new Set([graphEdgeKey(layout.edges[0])])
  });
  assert.equal(graphStepSelection(graph, layout, -1), undefined);
  assert.equal(graphStepSelection(graph, layout, 1), undefined);
  const folded = graphStepSelection(graph, layoutGraph(graph, ['queue']), 0);
  assert.equal(folded.nodes.size, 0);
  assert.equal(folded.edges.size, 0);
});

test('native graph keeps nodes available with cycles, missing endpoints and unusual IDs', () => {
  const graph = decodeGraphComponent({
    type: 'graph', layout: 'layered',
    nodes: [{ id: '__proto__', title: 'First' }, { id: 'next', title: 'Second' }, { id: 'alone', title: 'Other' },
      { id: 'next', title: 'Duplicate' }, false],
    edges: [{ from: '__proto__', to: 'next' }, { from: '__proto__', to: 'next' }, { from: 'next', to: '__proto__' },
      { from: '__proto__', to: 'missing' }, { from: 'missing', to: 'alone' }, { from: 'alone', to: 'alone' }]
  });
  const result = layoutGraph(graph);
  assert.deepEqual(result.order, ['__proto__', 'next', 'alone']);
  assert.deepEqual(result.edges.map(({ from, to }) => [from, to]), [['__proto__', 'next']]);
  assert.equal(result.at.get('next').x, 1);
});
