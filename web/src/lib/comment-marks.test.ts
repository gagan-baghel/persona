// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";
import { anchorOf, nearest, offsetIn, rangeFor, textOf } from "./comment-marks";

function scope(html: string): HTMLElement {
  document.body.innerHTML = `<div id="s">${html}</div>`;
  return document.getElementById("s")!;
}

function select(node: Node, from: number, to: number): Range {
  const r = document.createRange();
  r.setStart(node, from);
  r.setEnd(node, to);
  return r;
}

beforeEach(() => {
  document.body.innerHTML = "";
});

describe("where picked words sit in the transcript", () => {
  it("counts UTF-16 offsets across nested code tokens without cloning the prefix", () => {
    const s = scope('<div data-items="m"><p>Example 🚀</p><pre><code><span>let <b>name</b></span> = <i>value</i>;</code></pre></div>');
    const root = s.firstElementChild!;
    const name = s.querySelector("b")!.firstChild!;
    const range = document.createRange();
    range.setStart(name, 1);
    range.setEnd(s.querySelector("i")!.firstChild!, 3);
    const clone = vi.spyOn(Range.prototype, "cloneContents");
    const walk = vi.spyOn(document, "createTreeWalker");
    try {
      expect(offsetIn(root, name, 1)).toBe(15);
      walk.mockClear();
      const anchor = anchorOf(range)!;
      expect(walk).toHaveBeenCalledTimes(1);
      expect(anchor).toMatchObject({ start: 15, end: 24, before: "Example 🚀let n", exact: "ame = val" });
      expect(rangeFor(s, anchor)?.toString()).toBe(range.toString());
      expect(clone).not.toHaveBeenCalled();
    } finally {
      walk.mockRestore();
      clone.mockRestore();
    }
  });

  it("counts child indexes including comments and empty elements but only joins text", () => {
    const s = scope('<div data-items="m">ab<!--ignored--><br><span>cd<b>ef</b></span>gh</div>');
    const root = s.firstElementChild!;
    const span = s.querySelector("span")!;
    expect([0, 1, 2, 3, 4, 5].map((i) => offsetIn(root, root, i))).toEqual([0, 2, 2, 2, 6, 8]);
    expect(offsetIn(root, root.childNodes[1], 3)).toBe(2);
    expect(offsetIn(root, span, 2)).toBe(6);
    expect(anchorOf(select(root, 1, 3))).toBeNull();
    expect(anchorOf(select(root, 1, 4))).toMatchObject({ start: 2, end: 6, exact: "cdef" });
    expect(anchorOf(select(span, 1, 2))).toMatchObject({ start: 4, end: 6, exact: "ef" });
    expect(anchorOf(select(root, 4, 5))).toMatchObject({ start: 6, end: 8, exact: "gh" });
  });

  it("handles adjacent text nodes and rejects invalid or external points", () => {
    const s = scope('<div data-items="m">abc</div>outside');
    const root = s.firstElementChild!;
    const tail = (root.firstChild as Text).splitText(1);
    expect(offsetIn(root, tail, 2)).toBe(3);
    expect(anchorOf(select(tail, 0, 2))).toMatchObject({ start: 1, end: 3, exact: "bc" });
    expect(offsetIn(root, tail, -1)).toBe(-1);
    expect(offsetIn(root, tail, 3)).toBe(-1);
    expect(offsetIn(root, root, 3)).toBe(-1);
    expect(offsetIn(root, s.lastChild!, 0)).toBe(-1);
  });

  it("rejects wrapper selections that include extra words", () => {
    const s = scope('<section>extra<div data-items="m">reply</div></section>');
    expect(anchorOf(select(s, 0, 1))).toBeNull();
  });

  it("anchors a selection to its message and finds it again after a re-render", () => {
    const s = scope('<div data-items="m1 m2"><p>Use <b>the</b> cache first.</p><p>Then retry.</p></div>');
    const p2 = s.querySelectorAll("p")[1].firstChild!;
    const a = anchorOf(select(p2, 0, 4))!;
    expect(a).toMatchObject({ item: "m1", exact: "Then" });
    expect(textOf(s.firstElementChild!)).toBe("Use the cache first.Then retry.");
    // the same words in new nodes
    scope('<div data-items="m1"><p>Use the cache first.</p><p>Then retry.</p></div>');
    const r = rangeFor(document.body, a)!;
    expect(r.toString()).toBe("Then");
  });

  it("looks for the words near where they were when the text moved, and gives up when they are gone", () => {
    const s = scope('<div data-items="m1"><p>one two one two</p></div>');
    const a = anchorOf(select(s.querySelector("p")!.firstChild!, 12, 15))!;
    expect(a.exact).toBe("two");
    scope('<div data-items="m1"><p>intro: one two one two</p></div>');
    const moved = rangeFor(document.body, a)!;
    expect(moved.toString()).toBe("two");
    expect(moved.startOffset).toBe(19); // the second "two": the words before it match, though the first is nearer to the old offset
    scope('<div data-items="m1"><p>nothing alike</p></div>');
    expect(rangeFor(document.body, a)).toBeNull();
    scope('<div data-items="other"><p>one two</p></div>');
    expect(rangeFor(document.body, a)).toBeNull();
  });

  it("matches a literal shared by both versions only when it names one passage", () => {
    const source = scope('<div data-items="m1"><p>Read ABC.</p></div>');
    const anchor = anchorOf(select(source.querySelector("p")!.firstChild!, 5, 8))!;
    const translated = scope('<div data-items="m1" data-reply-translation="zh-Hans"><p>请阅读 ABC。</p></div>');
    expect(rangeFor(translated, anchor)?.toString()).toBe("ABC");
    const repeated = scope('<div data-items="m1" data-reply-translation="zh-Hans"><p>查看 ABC 或重新加载 ABC。</p></div>');
    expect(rangeFor(repeated, anchor)).toBeNull();
  });

  it("anchors nothing for words outside a message or across two", () => {
    const s = scope('<div data-items="a"><p>first</p></div><div data-items="b"><p>second</p></div><p id="x">free</p>');
    const across = document.createRange();
    across.setStart(s.querySelector("p")!.firstChild!, 0);
    across.setEnd(s.querySelectorAll("p")[1].firstChild!, 3);
    expect(anchorOf(across)).toBeNull();
    expect(anchorOf(select(s.querySelector("#x")!.firstChild!, 0, 4))).toBeNull();
  });

  it("anchors a Markdown reply selected from its outer wrapper boundaries", () => {
    const s = scope('<div class="action-wrapper"><div data-items="reply"><p>从<strong>这里</strong>开始。</p></div></div>');
    const range = document.createRange();
    range.selectNodeContents(s.querySelector('.action-wrapper')!);
    expect(anchorOf(range)).toMatchObject({ item: "reply", exact: "从这里开始。", start: 0, end: 6 });
  });

  it("anchors a streaming reply to the user message and matches its persisted rendering", () => {
    const s = scope('<section data-comment-turn="prompt#0"><div data-latest-text><div data-answer="streaming"><p>保留这段文字。</p></div></div></section>');
    const text = s.querySelector('p')!.firstChild!;
    const anchor = anchorOf(select(text, 2, 6))!;
    expect(anchor).toMatchObject({ item: "prompt#0", turn: true, exact: "这段文字" });
    const saved = scope('<section data-comment-turn="prompt#0"><div data-latest-text><div data-answer="true" data-items="reply#0">最终内容：保留这段文字。</div></div></section>');
    expect(rangeFor(saved, anchor)?.toString()).toBe("这段文字");
  });

  it("finds the nearest of several matches", () => {
    expect(nearest("ab ab ab", "ab", 4)).toBe(3);
    expect(nearest("ab ab ab", "ab", 100)).toBe(6);
    expect(nearest("abc", "x", 0)).toBe(-1);
    expect(nearest("abc", "", 0)).toBe(-1);
  });
});
