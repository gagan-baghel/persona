// Replays HarmonyOS Markdown contracts through the real Rust `comrak` core (`host_replay` -> `Markdown.ts`).
// Host evidence only: exercises the exact JSON serialization/hydration contract, CJK rules, strikethrough fixtures,
// GFM extensions, safety guards, bilingual slots, and incremental streaming cache without OHOS device NAPI.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import { startCore } from './host.mjs';

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.endsWith('/StreamMarkdown.ts') && specifier === './Markdown') {
      return { url: new URL('./Markdown.ts', context.parentURL).href, shortCircuit: true };
    }
    return next(specifier, context);
  }
});

const {
  attachCoreProjectionTarget,
  hasCoreProjection,
  registerCoreProjections,
  resetCoreProjections
} = await import('../../entry/src/main/ets/core/CoreProjections.ts');
const {
  bindMarkdownCoreHooks,
  chatImagePath,
  hasHanProse,
  hasMarkdownCoreHooks,
  liftedMessageWords,
  markdownCodeSelection,
  markdownImagePaths,
  markdownInlineText,
  markdownMediaRuns,
  markdownVisibleText,
  parseInlines,
  parseMarkdown
} = await import('../../entry/src/main/ets/core/Markdown.ts');
const { rewriteMathMarkdown } = await import('../../entry/src/main/ets/core/MathMarkdown.ts');
const {
  IncrementalMarkdownCache,
  bindStreamMarkdownCoreHooks
} = await import('../../entry/src/main/ets/core/StreamMarkdown.ts');

attachCoreProjectionTarget((hooks) => {
  bindMarkdownCoreHooks({ projectMarkdown: hooks.coreProjectMarkdown });
  bindStreamMarkdownCoreHooks({
    projectStreamChunks: hooks.coreProjectStreamChunks,
    projectStreamRepair: hooks.coreProjectStreamRepair,
    projectPlainOpenFence: hooks.coreProjectPlainOpenFence
  });
});

function collectKinds(nodes, kind, out = []) {
  for (const node of nodes) {
    if (node.kind === kind) out.push(markdownInlineText(node.children) || node.text);
    if (node.children?.length) collectKinds(node.children, kind, out);
  }
  return out;
}

function collectBlockStruck(blocks, out = []) {
  for (const block of blocks) {
    collectKinds(block.inlines, 'strikethrough', out);
    collectBlockStruck(block.children, out);
    for (const item of block.items) collectBlockStruck(item.children, out);
    for (const row of block.rows) {
      for (const cell of row.cells) collectKinds(cell, 'strikethrough', out);
    }
  }
  return out;
}

function collectLinkUrls(blocks, out = []) {
  const walkInlines = (nodes) => {
    for (const node of nodes) {
      if (node.kind === 'link') out.push(node.url);
      if (node.children?.length) walkInlines(node.children);
    }
  };
  for (const block of blocks) {
    walkInlines(block.inlines);
    collectLinkUrls(block.children, out);
    for (const item of block.items) collectLinkUrls(item.children, out);
    for (const row of block.rows) {
      for (const cell of row.cells) walkInlines(cell);
    }
  }
  return out;
}

async function withHost(context, run) {
  const host = startCore();
  context.after(() => host.kill(), { timeout: 1_000 });
  try {
    await run(host);
  } finally {
    resetCoreProjections();
    try {
      await host.end();
    } finally {
      host.kill();
    }
  }
}

test('Rust comrak core satisfies all 14 strikethrough fixture cases (zero skips) via CoreProjections', async (context) => {
  await withHost(context, async (host) => {
    const fixture = JSON.parse(
      readFileSync(new URL('../../../spec/fixtures/markdown/strikethrough.json', import.meta.url), 'utf8')
    );
    assert.equal(fixture.cases.length, 14);

    const responses = new Map();
    for (const c of fixture.cases) {
      const payload = { text: c.input.markdown, extract_slots: false };
      responses.set(JSON.stringify(payload), JSON.stringify(await host.projection('markdown', payload)));
    }

    registerCoreProjections({
      coreProjectMarkdown: (raw) => responses.get(raw) ?? ''
    });
    assert.equal(hasCoreProjection('coreProjectMarkdown'), true);
    assert.equal(hasMarkdownCoreHooks(), true);

    for (const c of fixture.cases) {
      const blocks = parseMarkdown(c.input.markdown);
      assert.equal(markdownVisibleText(blocks), c.expected.text, `${c.name}: visible text`);
      assert.deepEqual(collectBlockStruck(blocks), c.expected.struck, `${c.name}: struck spans`);
    }

    // Malformed projection output degrades gracefully to pure-TS parser rather than throwing.
    bindMarkdownCoreHooks({ projectMarkdown: () => '{broken json' });
    const degraded = parseMarkdown('Fallback **ok**');
    assert.equal(markdownVisibleText(degraded), 'Fallback ok');
    assert.equal(degraded[0].inlines[1].kind, 'bold');
  });
});

test('Rust comrak core preserves all HarmonyOS Markdown, CJK, safety, GFM, slot, and inline contracts', async (context) => {
  await withHost(context, async (host) => {
    const inputs = new Map();
    const prepareMarkdown = async (text, extractSlots = false) => {
      const req = { text, extract_slots: extractSlots };
      inputs.set(JSON.stringify(req), JSON.stringify(await host.projection('markdown', req)));
    };
    const prepareInline = async (text) => {
      const req = { text, inline_only: true };
      inputs.set(JSON.stringify(req), JSON.stringify(await host.projection('markdown', req)));
    };

    const gfmDoc = [
      '# 结果 Results',
      '',
      '这是 **粗体**、_斜体_、~~删除~~ 和 `片段`。',
      '',
      '- [x] 完成检查',
      '- [ ] 待办事项',
      '',
      '3. 开始',
      '   - 子項目',
      '4. 完了',
      '',
      '> 引用的 **中文** 内容',
      '>',
      '> - 引内列表',
      '',
      '---',
      '',
      '| 名称 | 状态 | 说明 |',
      '| :--- | :---: | ---: |',
      '| `a\\|b` | 完成 | 较长<br/>说明 |',
      '| 短行 | 等待 |',
      '| 多项 | 失败 | `<br>` | 忽略 |',
      '',
      '参考 [开发文档][docs] 与实体 Tom &amp; Jerry &lt;ok&gt; &#39;hi&#39;。',
      '',
      '[docs]: https://example.com/docs'
    ].join('\n');

    const cjkList = '- **单 IP 授权查询限制（项 32）：** 在统计期间。\n- **银行账户查询（项 36，`/account/e/info`）：** 约 95 天。\n- **中文（括号）**紧接说明，还有 ~~旧的`代码`方案~~ 新方案。';
    const safetyDoc = '[safe](https://example.test/a?q=1) [run](javascript:alert(1)) [data](data:text/html,x) ![image](https://cdn.example.test/p.png) <script>https://evil.test</script>';
    const bareUrls = '查看 https://example.test/path_(x). 然后结束。访问 https://example.test/x。结束';
    const fileDoc = '在 [service.go:637](.claude/worktrees/review/internal/personalim/service.go:637) 中。';
    const mediaDoc = rewriteMathMarkdown('前 **加粗 ![图](fig/a%20b.PNG) 结尾** 后 `![例](ignore.png)` 和 $E = mc^2$\n\n![图](<fig/a b.PNG>)\n\n```md\n![例](ignore2.png)\n```');
    const unfinishedFence = '```js\nconst value = "still visible";';
    const gapDoc = '在`internal/workflow`中；**更新**`x`和_说明_；~~旧`y`值~~；「`x`」・`y`ー；한국어`x`かな`y`；值`a\u2009b`。';
    const slottedDoc = '# 标题 \uE010h0\uE011\n\n正文段落 \uE010p0\uE011\n\n| 列 |\n| --- |\n| 单元 \uE010c0\uE011 |';
    const inlineMultiLine = '- **leading** item\n# second line';
    const hanProseDoc = '~~只有汉字~~';
    const selDoc = '值是`a\u2009b`。';

    for (const s of [gfmDoc, cjkList, safetyDoc, bareUrls, fileDoc, mediaDoc, unfinishedFence, gapDoc, hanProseDoc, selDoc]) {
      await prepareMarkdown(s, false);
    }
    await prepareMarkdown(slottedDoc, true);
    await prepareInline(inlineMultiLine);
    await prepareInline('在`code`中');

    registerCoreProjections({
      coreProjectMarkdown: (raw) => inputs.get(raw) ?? ''
    });

    // 1. Complete GFM semantics + quote children un-prefixed source + liftedMessageWords
    const blocks = parseMarkdown(gfmDoc);
    assert.deepEqual(
      blocks.map((b) => b.kind),
      ['heading', 'paragraph', 'list', 'list', 'quote', 'rule', 'table', 'paragraph']
    );
    assert.deepEqual(
      blocks[1].inlines.map((n) => n.kind),
      ['text', 'bold', 'text', 'italic', 'text', 'strikethrough', 'text', 'code', 'text']
    );
    assert.deepEqual(blocks[2].items.map((i) => i.marker), ['☑', '☐']);
    assert.equal(blocks[3].ordered, true);
    assert.deepEqual(blocks[3].items.map((i) => i.marker), ['3.', '4.']);
    assert.equal(blocks[3].items[0].children[1].kind, 'list');
    assert.equal(blocks[4].children[0].source, '引用的 **中文** 内容');
    assert.equal(blocks[4].children[1].source, '- 引内列表');
    assert.deepEqual(blocks[6].alignments, ['start', 'center', 'end']);
    assert.deepEqual(
      blocks[6].rows.map((r) => r.cells.map(markdownInlineText)),
      [['名称', '状态', '说明'], ['a|b', '完成', '较长\n说明'], ['短行', '等待', ''], ['多项', '失败', '<br>']]
    );
    assert.equal(blocks[6].rows[1].cells[0][0].kind, 'code');
    assert.ok(liftedMessageWords(gfmDoc, false).includes('| `a\\|b` | 完成 | 较长<br/>说明 |'));
    assert.deepEqual(collectLinkUrls(blocks), ['https://example.com/docs']);
    assert.ok(markdownVisibleText([blocks[7]]).includes("Tom & Jerry <ok> 'hi'"));

    // 2. CJK-friendly emphasis & strikethrough + inline code gaps
    const cjkBlocks = parseMarkdown(cjkList);
    assert.deepEqual(cjkBlocks[0].items[0].children[0].inlines.map((n) => n.kind), ['bold', 'text']);
    assert.deepEqual(
      cjkBlocks[0].items[1].children[0].inlines[0].children.map((n) => n.kind),
      ['text', 'code', 'text']
    );
    const struckItem = cjkBlocks[0].items[2].children[0].inlines;
    const strikeNode = struckItem.find((n) => n.kind === 'strikethrough');
    assert.ok(strikeNode);
    assert.deepEqual(strikeNode.children.map((n) => n.kind), ['text', 'code', 'text']);
    assert.equal(hasHanProse(parseMarkdown(hanProseDoc)[0].inlines), true);

    // 3. Safety & bare URLs & unfinished fences
    const safeBlocks = parseMarkdown(safetyDoc);
    assert.deepEqual(collectLinkUrls(safeBlocks), ['https://example.test/a?q=1']);
    const safeVis = markdownVisibleText(safeBlocks);
    assert.ok(safeVis.includes('[run](javascript:alert(1))'));
    assert.ok(safeVis.includes('[data](data:text/html,x)'));
    assert.ok(safeVis.includes('![image](https://cdn.example.test/p.png)'));
    assert.ok(safeVis.includes('<script>https://evil.test</script>'));

    const bareBlocks = parseMarkdown(bareUrls);
    assert.deepEqual(collectLinkUrls(bareBlocks), ['https://example.test/path_(x)', 'https://example.test/x']);
    assert.ok(markdownVisibleText(bareBlocks).includes('https://example.test/path_(x).'));
    assert.ok(markdownVisibleText(bareBlocks).includes('https://example.test/x。结束'));

    const rawBlocks = parseMarkdown(unfinishedFence);
    assert.equal(rawBlocks[0].kind, 'raw');
    assert.equal(rawBlocks[0].text, unfinishedFence);

    // 4. Files, images & inline math
    const fileBlocks = parseMarkdown(fileDoc);
    assert.equal(fileBlocks[0].inlines.find((n) => n.kind === 'file')?.url, '.claude/worktrees/review/internal/personalim/service.go:637');

    const mediaBlocks = parseMarkdown(mediaDoc);
    const runs = markdownMediaRuns(mediaBlocks[0].inlines, '/repo');
    assert.equal(runs[1].path, '/repo/fig/a b.PNG');
    assert.equal(mediaBlocks[0].inlines.find((n) => n.kind === 'math')?.text, 'E = mc^2');
    assert.deepEqual(markdownImagePaths(mediaBlocks, '/repo'), ['/repo/fig/a b.PNG']);
    assert.equal(chatImagePath('fig/a%20b.PNG', '/repo'), '/repo/fig/a b.PNG');

    // 5. CJK gaps & selection copy
    const gapInlines = parseMarkdown(gapDoc)[0].inlines;
    const codeGaps = [];
    const walkCodes = (nodes) => {
      for (const n of nodes) {
        if (n.kind === 'code') codeGaps.push([n.text, n.gapBefore, n.gapAfter]);
        if (n.children?.length) walkCodes(n.children);
      }
    };
    walkCodes(gapInlines);
    assert.deepEqual(codeGaps, [
      ['internal/workflow', true, true],
      ['x', true, true],
      ['y', true, true],
      ['x', false, false],
      ['y', false, false],
      ['x', true, true],
      ['y', true, false],
      ['a\u2009b', true, false]
    ]);
    const tailGap = parseMarkdown(selDoc)[0];
    assert.equal(markdownCodeSelection(tailGap.inlines, 0, 7), '值是a\u2009b。');
    assert.equal(markdownCodeSelection(tailGap.inlines, 3, 6), undefined);
    const selNodes = parseInlines('在`code`中');
    assert.equal(selNodes[1].gapBefore, true);
    assert.equal(selNodes[1].gapAfter, true);
    assert.equal(markdownCodeSelection(selNodes, 0, 8), '在code中');

    // 6. Bilingual slots & inline_only
    const slotted = parseMarkdown(slottedDoc, true);
    assert.equal(slotted[0].slotId, 'h0');
    assert.equal(slotted[1].slotId, 'p0');
    assert.equal(slotted[2].rows[1].cellSlotIds[0], 'c0');
    assert.equal(markdownVisibleText(slotted).includes('\uE010'), false);

    const inlineNodes = parseInlines(inlineMultiLine);
    assert.deepEqual(inlineNodes.map((n) => n.kind), ['text', 'bold', 'text']);
    assert.equal(inlineNodes[0].text, '- ');
    assert.equal(inlineNodes[1].children[0].text, 'leading');
    assert.equal(inlineNodes[2].text, ' item\n# second line');
  });
});

test('IncrementalMarkdownCache streams cleanly using Rust chunks, repair, and comrak parsing', async (context) => {
  await withHost(context, async (host) => {
    const deltas = [
      '# 流式报告\n\n第一段包含 ~14~16 ms 与 ~~旧方案~~。\n\n正在输出 **关键',
      '# 流式报告\n\n第一段包含 ~14~16 ms 与 ~~旧方案~~。\n\n正在输出 **关键结论** 完毕。\n\n```ts\nconst x = 1;',
      '# 流式报告\n\n第一段包含 ~14~16 ms 与 ~~旧方案~~。\n\n正在输出 **关键结论** 完毕。\n\n```ts\nconst x = 1;\n```'
    ];

    const chunkMap = new Map();
    const repairMap = new Map();
    const fenceMap = new Map();
    const mdMap = new Map();

    const recordMarkdown = async (text) => {
      if (!text) return;
      const req = { text, extract_slots: false };
      const key = JSON.stringify(req);
      if (!mdMap.has(key)) mdMap.set(key, JSON.stringify(await host.projection('markdown', req)));
    };

    for (const full of deltas) {
      const normalized = full.replace(/\r\n?/g, '\n');
      const splitReq = { text: normalized };
      const splitRes = await host.projection('stream_chunks', splitReq);
      chunkMap.set(JSON.stringify(splitReq), JSON.stringify(splitRes));
      for (const doneChunk of splitRes.done) await recordMarkdown(doneChunk);
      if (splitRes.tail) {
        const plainReq = { text: splitRes.tail, drawn: ['mermaid', 'math'] };
        const plainRes = await host.projection('plain_open_fence', plainReq);
        fenceMap.set(JSON.stringify(plainReq), JSON.stringify(plainRes));
        const repReq = { text: plainRes.text };
        const repRes = await host.projection('stream_repair', repReq);
        repairMap.set(JSON.stringify(repReq), JSON.stringify(repRes));
        await recordMarkdown(splitRes.tail);
        await recordMarkdown(repRes.repaired);
      }
    }

    registerCoreProjections({
      coreProjectStreamChunks: (raw) => chunkMap.get(raw) ?? '',
      coreProjectStreamRepair: (raw) => repairMap.get(raw) ?? '',
      coreProjectPlainOpenFence: (raw) => fenceMap.get(raw) ?? '',
      coreProjectMarkdown: (raw) => mdMap.get(raw) ?? ''
    });

    const cache = new IncrementalMarkdownCache();
    const e1 = cache.update(deltas[0], true);
    assert.equal(e1[0].block.kind, 'heading');
    assert.equal(markdownVisibleText([e1[1].block]), '第一段包含 ~14~16 ms 与 旧方案。');
    assert.deepEqual(collectBlockStruck([e1[1].block]), ['旧方案']);
    assert.equal(markdownVisibleText([e1[2].block]), '正在输出 关键');

    const parsesBeforeStep2 = cache.parseCount;
    const e2 = cache.update(deltas[1], true);
    // Done chunks 0 and 1 reuse cached blocks without re-parsing; newly finished chunk 2 + tail parse (+2).
    assert.equal(e2[0].block, e1[0].block);
    assert.equal(e2[1].block, e1[1].block);
    assert.equal(cache.parseCount, parsesBeforeStep2 + 2);
    assert.equal(e2.at(-1).block.kind, 'code');
    assert.equal(e2.at(-1).block.language, 'ts');

    const e3 = cache.update(deltas[2], true);
    assert.equal(e3.at(-1).block.kind, 'code');
    assert.equal(e3.at(-1).block.text, 'const x = 1;\n');
  });
});
