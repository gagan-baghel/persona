// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { captureMarkdownAnchor, findMarkdownRange } from "./markdown-anchor";

function preview(html: string) {
  const root = document.createElement("div");
  root.innerHTML = html;
  return root;
}

const file = { mid: "test-machine", path: "/work/notes.md" };
const original = () => preview("<div><p>Before <em>repeat</em> after one.</p><p>Other <strong>repeat</strong> after two.</p></div>");

function select(el: Element, start = 0, end = el.firstChild!.textContent!.length) {
  const range = document.createRange();
  range.setStart(el.firstChild!, start);
  range.setEnd(el.firstChild!, end);
  return range;
}

describe("rendered Markdown comment anchors", () => {
  it("reopens the same occurrence at its block path in the unchanged revision", () => {
    const root = preview("<div><p>repeat repeat</p><p>repeat repeat</p></div>");
    const second = root.querySelectorAll("p")[1];
    const anchor = captureMarkdownAnchor(root, select(second, 7, 13), file, "r1")!;
    expect(anchor).toMatchObject({ v: 1, ...file, revision: "r1", block: [0, 1], offset: 7, exact: "repeat" });
    const reopened = preview(root.innerHTML);
    const found = findMarkdownRange(reopened, anchor, "r1", true)!;
    expect(found.startContainer).toBe(reopened.querySelectorAll("p")[1].firstChild);
    expect(found.startOffset).toBe(7);
  });

  it("re-anchors a unique passage when intact context moves across blocks", () => {
    const root = original();
    const anchor = captureMarkdownAnchor(root, select(root.querySelector("em")!), file, "r1")!;
    const updated = preview(`<h1>New heading</h1>${root.innerHTML}`);
    const found = findMarkdownRange(updated, anchor, "r2", true)!;
    expect(found.toString()).toBe("repeat");
    expect(found.startContainer.parentElement).toBe(updated.querySelector("em"));
  });

  it("uses prefix and suffix, never the block path, to disambiguate an edited document", () => {
    const root = preview("<p>Same lead <em>repeat</em> one ending.</p>");
    const anchor = captureMarkdownAnchor(root, select(root.querySelector("em")!), file, "r1")!;
    const updated = preview("<p>Same lead <em>repeat</em> wrong ending.</p><p>Wrong lead <em>repeat</em> one ending.</p><p>Same lead <b>repeat</b> one ending.</p>");
    const found = findMarkdownRange(updated, anchor, "r2", true)!;
    expect(found.startContainer.parentElement).toBe(updated.querySelector("b"));
  });

  it("never guesses, even if the only surviving copy is the other occurrence", () => {
    const root = original();
    const anchor = captureMarkdownAnchor(root, select(root.querySelector("em")!), file, "r1")!;
    expect(findMarkdownRange(preview("<p>Other repeat after two.</p>"), anchor, "r2", true)).toBeNull();
    expect(findMarkdownRange(preview("<p>Nothing left.</p>"), anchor, "r2", true)).toBeNull();
    const paragraph = root.querySelector("p")!.outerHTML;
    expect(findMarkdownRange(preview(paragraph.repeat(2)), anchor, "r2", true)).toBeNull();
    expect(findMarkdownRange(root, anchor, "r2", false)).toBeNull();
  });

  it("recovers a range across inline nodes and separate blocks", () => {
    const root = preview("<p>start <em>one</em></p><p><strong>two</strong> end</p>");
    const range = select(root.querySelector("em")!);
    range.setEnd(root.querySelector("strong")!.firstChild!, 3);
    const anchor = captureMarkdownAnchor(root, range, file, "r1")!;
    expect(findMarkdownRange(root, anchor, "r1", true)?.toString()).toBe(range.toString());
    expect(findMarkdownRange(root, anchor, "r1", true)?.endContainer.parentElement?.tagName).toBe("STRONG");
  });
});
