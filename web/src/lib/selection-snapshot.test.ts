// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { captureSelectionSnapshot } from "./selection-snapshot";

function makeBox(html: string): HTMLDivElement {
  const box = document.createElement("div");
  box.className = "prose-j";
  box.innerHTML = html;
  return box;
}

function parseHtml(html: string): HTMLDivElement {
  const div = document.createElement("div");
  div.innerHTML = html;
  return div;
}

function rangeBetween(startNode: Node, startOffset: number, endNode: Node, endOffset: number): Range {
  const r = document.createRange();
  r.setStart(startNode, startOffset);
  r.setEnd(endNode, endOffset);
  return r;
}

describe("captureSelectionSnapshot (#26108)", () => {
  it("strips outer <ol>/<ul>/<li> shell when selecting inside a single list item, preserving inline formatting", () => {
    const box = makeBox(`
      <ol>
        <li>First item</li>
        <li>Second item</li>
        <li>Use <strong>exponential backoff</strong> with <code>jitter</code> and <a href="https://example.com">docs</a>.</li>
      </ol>
    `);
    const li = box.querySelectorAll("li")[2]!;
    const range = document.createRange();
    range.selectNodeContents(li);

    const snap = captureSelectionSnapshot(range, { boundary: box });
    expect(snap).not.toBeNull();
    expect(snap!.hasPartialEdges).toBe(false);
    expect(snap!.expandedHtml).toBeUndefined();

    const dom = parseHtml(snap!.html);
    expect(dom.querySelector("ol, ul, li")).toBeNull();
    expect(dom.querySelector("p")).not.toBeNull();
    expect(dom.querySelector("strong")?.textContent).toBe("exponential backoff");
    expect(dom.querySelector("code")?.textContent).toBe("jitter");
    expect(dom.querySelector("a")?.getAttribute("href")).toBe("https://example.com");
    expect(snap!.plainText).toBe("Use exponential backoff with jitter and docs.");
  });

  it("strips single-block shells for <p>, <blockquote>, and headings while supporting partial-edge expansion", () => {
    const box = makeBox(`
      <blockquote data-reply-quote="">
        <div><p>Always verify invariants before writing to disk.</p></div>
        <button type="button" data-quote-copy="">Copy</button>
      </blockquote>
    `);
    const p = box.querySelector("p")!;
    const text = p.firstChild as Text;
    const start = text.data.indexOf("verify invariants");
    const end = start + "verify invariants".length;

    const snap = captureSelectionSnapshot(rangeBetween(text, start, text, end), { boundary: box });
    expect(snap).not.toBeNull();
    expect(snap!.hasPartialEdges).toBe(true);

    const exact = parseHtml(snap!.html);
    expect(exact.querySelector("blockquote, button")).toBeNull();
    expect(exact.querySelectorAll(".share-ellipsis")).toHaveLength(2);
    expect(exact.textContent).toBe("…verify invariants…");
    expect(snap!.plainText).toBe("verify invariants");

    const expanded = parseHtml(snap!.expandedHtml!);
    expect(expanded.querySelector("blockquote, button, .share-ellipsis")).toBeNull();
    expect(expanded.textContent).toBe("Always verify invariants before writing to disk.");
  });

  it("preserves <ol start={origIndex}> across multiple <li> items, adds muted ellipses on partial edges, and builds expandedHtml", () => {
    const box = makeBox(`
      <ol>
        <li>First step</li>
        <li>Second step</li>
        <li>Third step starts here with <em>important</em> context.</li>
        <li>Fourth step finishes cleanly after the check.</li>
        <li>Fifth step</li>
      </ol>
    `);
    const lis = box.querySelectorAll("li");
    const startText = lis[2]!.firstChild as Text; // "Third step starts here with "
    const startOff = startText.data.indexOf("starts here");
    const endText = lis[3]!.firstChild as Text; // "Fourth step finishes cleanly after the check."
    const endOff = endText.data.indexOf(" after the check.");

    const snap = captureSelectionSnapshot(rangeBetween(startText, startOff, endText, endOff), { boundary: box });
    expect(snap).not.toBeNull();
    expect(snap!.hasPartialEdges).toBe(true);

    const exact = parseHtml(snap!.html);
    const ol = exact.querySelector("ol")!;
    expect(ol).not.toBeNull();
    expect(ol.getAttribute("start")).toBe("3");
    const items = ol.querySelectorAll("li");
    expect(items).toHaveLength(2);
    expect(items[0]!.firstElementChild?.classList.contains("share-ellipsis")).toBe(true);
    expect(items[0]!.textContent).toBe("…starts here with important context.");
    expect(items[1]!.lastElementChild?.classList.contains("share-ellipsis")).toBe(true);
    expect(items[1]!.textContent).toBe("Fourth step finishes cleanly…");

    const expanded = parseHtml(snap!.expandedHtml!);
    const expOl = expanded.querySelector("ol")!;
    expect(expOl.getAttribute("start")).toBe("3");
    expect(expanded.querySelectorAll(".share-ellipsis")).toHaveLength(0);
    expect(expOl.querySelectorAll("li")[0]!.textContent).toBe("Third step starts here with important context.");
    expect(expOl.querySelectorAll("li")[1]!.textContent).toBe("Fourth step finishes cleanly after the check.");
  });

  it("preserves <ol start> when original list already starts at a custom offset and selection continues into a following paragraph", () => {
    const box = makeBox(`
      <ol start="5">
        <li>Step five</li>
        <li>Step six details</li>
      </ol>
      <p>Closing summary note.</p>
    `);
    const li6 = box.querySelectorAll("li")[1]!;
    const p = box.querySelector("p")!;
    const snap = captureSelectionSnapshot(
      rangeBetween(li6.firstChild!, 0, p.firstChild!, "Closing summary".length),
      { boundary: box },
    );
    expect(snap).not.toBeNull();
    const dom = parseHtml(snap!.html);
    expect(dom.querySelector("ol")?.getAttribute("start")).toBe("6");
    expect(dom.querySelector("p")?.textContent).toBe("Closing summary…");
    expect(snap!.hasPartialEdges).toBe(true);
    expect(parseHtml(snap!.expandedHtml!).querySelector("p")?.textContent).toBe("Closing summary note.");
  });

  it("promotes a nested item with a table to a top-level list in exact and expanded selections", () => {
    const box = makeBox(`
      <ul>
        <li><p>Parent notes</p><ul><li>
          <p>Field checklist</p>
          <table><thead><tr><th>Stage</th></tr></thead><tbody><tr><td>Packing</td></tr></tbody></table>
        </li></ul></li>
        <li>Other notes</li>
      </ul>
    `);
    const start = box.querySelector("ul ul p")!.firstChild!;
    const end = box.querySelector("td")!.firstChild!;
    const snap = captureSelectionSnapshot(rangeBetween(start, "Field ".length, end, 3), { boundary: box })!;

    expect(snap.hasPartialEdges).toBe(true);
    const exact = parseHtml(snap.html);
    const expanded = parseHtml(snap.expandedHtml!);
    for (const dom of [exact, expanded]) {
      expect(dom.querySelectorAll("ul, ol, li")).toHaveLength(2);
      expect(dom.querySelector(":scope > ul > li > table th")?.textContent).toBe("Stage");
      expect(dom.querySelector(":scope > ul > li > table td")?.textContent).toBe("Packing");
      expect(dom.textContent).not.toMatch(/Parent notes|Other notes/);
    }
    expect(exact.querySelector("li > p")?.textContent).toBe("…checklist");
    expect(expanded.querySelector("li > p")?.textContent).toBe("Field checklist");
  });

  it("drops multiple ancestor list levels while keeping an enclosing blockquote", () => {
    const box = makeBox(`
      <ol><li>Outline<blockquote>
        <ul><li>Supplies<ul><li>Notebook</li><li>Pencil</li></ul></li></ul>
      </blockquote></li></ol>
    `);
    const [first, last] = box.querySelectorAll("ul ul > li");
    const snap = captureSelectionSnapshot(
      rangeBetween(first.firstChild!, 0, last.firstChild!, "Pencil".length),
      { boundary: box },
    )!;

    const dom = parseHtml(snap.html);
    expect(dom.querySelectorAll("ul, ol")).toHaveLength(1);
    expect([...dom.querySelectorAll(":scope > blockquote > ul > li")].map((li) => li.textContent)).toEqual(["Notebook", "Pencil"]);
  });

  it("preserves the selected ordinal when promoting a nested ordered list", () => {
    const box = makeBox(`
      <ul><li>Route<ul><li>Stops
        <ol start="7"><li>Hill</li><li>Lake</li><li>Forest</li></ol>
      </li></ul></li></ul>
    `);
    const [, first, last] = box.querySelectorAll("ol > li");
    const snap = captureSelectionSnapshot(
      rangeBetween(first.firstChild!, 0, last.firstChild!, "Forest".length),
      { boundary: box },
    )!;

    const dom = parseHtml(snap.html);
    expect(dom.querySelectorAll("ul, ol")).toHaveLength(1);
    const list = dom.querySelector(":scope > ol[start='8']");
    expect([...list!.children].map((li) => li.textContent)).toEqual(["Lake", "Forest"]);
  });

  it("keeps a selected sublist at the top level when the range starts before a leading image", () => {
    const box = makeBox(`
      <ul><li><ol start="3"><li><img src="/map.png" alt="Map"></li><li>Hiking route</li></ol></li></ul>
    `);
    const range = document.createRange();
    range.selectNode(box.querySelector("ol")!);

    const snap = captureSelectionSnapshot(range, { boundary: box })!;
    const dom = parseHtml(snap.html);
    expect(dom.querySelectorAll("ul, ol")).toHaveLength(1);
    expect(dom.querySelector(":scope > ol[start='3'] > li > img")?.getAttribute("alt")).toBe("Map");
    expect(dom.querySelector(":scope > ol > li:last-child")?.textContent).toBe("Hiking route");
  });

  it.each(["ul", "ol"])("keeps cross-level %s indentation and hides only the empty parent marker", (tag) => {
    const box = makeBox(`
      <${tag}>
        <li><p>Parent notes</p><ol start="4"><li>Earlier stop</li><li>Second stop</li></ol></li>
        <li>Next leg<ul><li>Final stop details</li></ul></li>
      </${tag}>
    `);
    const start = box.querySelector("ol[start] > li:last-child")!.firstChild!;
    const end = box.querySelector("li > ul > li")!.firstChild!;
    const snap = captureSelectionSnapshot(
      rangeBetween(start, "Second ".length, end, "Final stop".length),
      { boundary: box },
    )!;

    expect(snap.hasPartialEdges).toBe(true);
    const exact = parseHtml(snap.html);
    const expanded = parseHtml(snap.expandedHtml!);
    for (const dom of [exact, expanded]) {
      const [shell, sibling] = dom.querySelectorAll(`:scope > ${tag} > li`);
      expect([...dom.querySelectorAll(".share-list-shell")]).toEqual([shell]);
      expect(shell.querySelectorAll(":scope > ol[start='5'] > li")).toHaveLength(1);
      expect(sibling.textContent).toContain("Next leg");
      expect(sibling.querySelector(":scope > ul > li")).not.toBeNull();
      expect(dom.textContent).not.toMatch(/Parent notes|Earlier stop/);
    }
    expect(exact.querySelector(".share-list-shell > ol > li")?.textContent).toBe("…stop");
    expect(expanded.querySelector(".share-list-shell > ol > li")?.textContent).toBe("Second stop");
    expect(expanded.querySelector(`:scope > ${tag} > li:last-child > ul > li`)?.textContent).toBe("Final stop details");
  });

  it("snaps atomic inline nodes (.katex and inline <code>) so partial drags never slice formulas or code tokens", () => {
    const box = makeBox(`
      <p>Compute <span class="katex"><span class="katex-mathml"><math>E=mc^2</math></span><span class="katex-html" aria-hidden="true"><span class="base" style="height: 0.8em; top: -0.1em;">E=mc^2</span></span></span> using <code data-copy-code="" role="button" tabindex="0">backoffMs</code> right away.</p>
    `);
    const katexInner = box.querySelector(".katex-html .base")!.firstChild as Text;
    const codeInner = box.querySelector("code")!.firstChild as Text;

    // Start inside KaTeX ("mc^2") and end inside inline <code> ("backoff")
    const snap = captureSelectionSnapshot(rangeBetween(katexInner, 2, codeInner, 7), { boundary: box });
    expect(snap).not.toBeNull();

    const dom = parseHtml(snap!.html);
    const katex = dom.querySelector(".katex")!;
    expect(katex).not.toBeNull();
    expect(katex.querySelector(".katex-html .base")?.textContent).toBe("E=mc^2");
    expect(katex.querySelector(".katex-html .base")?.getAttribute("style")).toContain("height: 0.8em");
    const code = dom.querySelector("code")!;
    expect(code.textContent).toBe("backoffMs");
    // Interactive inline-code attributes are stripped for static image export
    expect(code.hasAttribute("data-copy-code")).toBe(false);
    expect(code.hasAttribute("role")).toBe(false);
    expect(code.hasAttribute("tabindex")).toBe(false);
  });

  it("preserves code block wrapper and language label while stripping Copy/Wrap buttons and supporting full-block expansion", () => {
    const box = makeBox(`
      <div class="code-block group/code" data-code-block="">
        <div data-code-head="">
          <div data-code-bar="">
            <span class="font-mono">typescript</span>
            <div>
              <button type="button" data-code-copy="">Copy</button>
              <button type="button" data-code-wrap="">Wrap</button>
            </div>
          </div>
        </div>
        <pre><code class="language-typescript">const retries = 3;\nconst delay = 250;\nconst maxDelay = 5000;</code></pre>
      </div>
    `);
    const codeText = box.querySelector("pre code")!.firstChild as Text;
    const start = codeText.data.indexOf("const delay");
    const end = start + "const delay = 250;".length;

    const snap = captureSelectionSnapshot(rangeBetween(codeText, start, codeText, end), { boundary: box });
    expect(snap).not.toBeNull();
    expect(snap!.hasPartialEdges).toBe(true);

    const exact = parseHtml(snap!.html);
    expect(exact.querySelector("[data-code-block]")).not.toBeNull();
    expect(exact.querySelector("[data-code-bar]")?.textContent?.trim()).toBe("typescript");
    expect(exact.querySelector("button, [data-code-copy], [data-code-wrap]")).toBeNull();
    // Ellipsis is never injected inside <pre> code syntax
    expect(exact.querySelector(".share-ellipsis")).toBeNull();
    expect(exact.querySelector("pre code")?.textContent).toBe("const delay = 250;");

    const expanded = parseHtml(snap!.expandedHtml!);
    expect(expanded.querySelector("[data-code-bar]")?.textContent?.trim()).toBe("typescript");
    expect(expanded.querySelector("pre code")?.textContent).toContain("const retries = 3;");
    expect(expanded.querySelector("pre code")?.textContent).toContain("const maxDelay = 5000;");
  });

  it("preserves <thead> and complete <tr> rows for multi-row table selections while stripping table copy controls", () => {
    const box = makeBox(`
      <div class="md-table">
        <table>
          <thead>
            <tr><th style="text-align: left">Stage</th><th style="text-align: right">Budget</th></tr>
          </thead>
          <tbody>
            <tr><td>Row 1</td><td>10 ms</td></tr>
            <tr><td>Row 2</td><td>20 ms</td></tr>
            <tr><td>Row 3</td><td>30 ms</td></tr>
          </tbody>
        </table>
        <span data-table-copy=""><button type="button">Copy table</button></span>
      </div>
    `);
    const rows = box.querySelectorAll("tbody tr");
    // Start inside col 2 of Row 2 and end inside col 1 of Row 3
    const startNode = rows[1]!.querySelectorAll("td")[1]!.firstChild as Text;
    const endNode = rows[2]!.querySelectorAll("td")[0]!.firstChild as Text;

    const snap = captureSelectionSnapshot(rangeBetween(startNode, 1, endNode, 3), { boundary: box });
    expect(snap).not.toBeNull();

    const dom = parseHtml(snap!.html);
    expect(dom.querySelector("[data-table-copy], button")).toBeNull();
    const theadCells = [...dom.querySelectorAll("table > thead th")].map((th) => th.textContent);
    expect(theadCells).toEqual(["Stage", "Budget"]);
    expect(dom.querySelectorAll("table > thead th")[1]?.getAttribute("style")).toBe("text-align: right");
    const bodyRows = [...dom.querySelectorAll("table > tbody tr")].map((tr) =>
      [...tr.querySelectorAll("td")].map((td) => td.textContent),
    );
    expect(bodyRows).toEqual([
      ["Row 2", "20 ms"],
      ["Row 3", "30 ms"],
    ]);
  });

  it("sanitizes comment pins, <mark> highlights, scripts, inline event handlers, and javascript: URLs", () => {
    const box = makeBox(`
      <p>
        Safe <mark data-comment-highlight="1">highlighted</mark>
        <a href="javascript:alert(1)" onclick="evil()">bad link</a>
        <a href="https://github.com/nwverse/persona" onmouseover="evil()">good link</a>
        <img src="javascript:alert(2)" onerror="evil()" alt="bad">
        <span data-comment-pin="1">1</span>
        <script>alert("xss")</script>
      </p>
    `);
    const p = box.querySelector("p")!;
    const range = document.createRange();
    range.selectNodeContents(p);

    const snap = captureSelectionSnapshot(range, { boundary: box });
    expect(snap).not.toBeNull();

    const dom = parseHtml(snap!.html);
    expect(dom.querySelector("script, mark, [data-comment-pin]")).toBeNull();
    expect(dom.textContent).toContain("Safe highlighted");
    const links = dom.querySelectorAll("a");
    expect(links[0]!.hasAttribute("href")).toBe(false);
    expect(links[0]!.hasAttribute("onclick")).toBe(false);
    expect(links[1]!.getAttribute("href")).toBe("https://github.com/nwverse/persona");
    expect(links[1]!.hasAttribute("onmouseover")).toBe(false);
    const img = dom.querySelector("img");
    expect(img?.hasAttribute("src")).toBe(false);
    expect(img?.hasAttribute("onerror")).toBe(false);
    expect(snap!.html).not.toMatch(/javascript:|onclick|onerror|onmouseover|<script/i);
  });

  it("returns null for collapsed or whitespace-only selections", () => {
    const box = makeBox("<p>   hello   </p>");
    const text = box.querySelector("p")!.firstChild as Text;
    expect(captureSelectionSnapshot(rangeBetween(text, 2, text, 2), { boundary: box })).toBeNull();
    expect(captureSelectionSnapshot(rangeBetween(text, 0, text, 3), { boundary: box })).toBeNull();
  });

  it("handles loose list items (<li><p>) for both single-item shell stripping and cross-item <ol start>", () => {
    const box = makeBox(`
      <ol>
        <li><p>One</p></li>
        <li><p>Two alpha beta</p></li>
        <li><p>Three gamma delta</p></li>
      </ol>
    `);
    const ps = box.querySelectorAll("li > p");

    // Single loose item -> stripped to <p>
    const single = captureSelectionSnapshot(rangeBetween(ps[1]!.firstChild!, 4, ps[1]!.firstChild!, 9), { boundary: box })!;
    expect(parseHtml(single.html).querySelector("ol, li")).toBeNull();
    expect(parseHtml(single.html).textContent).toBe("…alpha…");
    expect(parseHtml(single.expandedHtml!).textContent).toBe("Two alpha beta");

    // Cross loose items -> preserves <ol start="2">
    const multi = captureSelectionSnapshot(rangeBetween(ps[1]!.firstChild!, 4, ps[2]!.firstChild!, 11), { boundary: box })!;
    const dom = parseHtml(multi.html);
    expect(dom.querySelector("ol")?.getAttribute("start")).toBe("2");
    expect(dom.querySelectorAll("li")).toHaveLength(2);
    expect(dom.querySelectorAll("li")[0]!.textContent).toBe("…alpha beta");
    expect(dom.querySelectorAll("li")[1]!.textContent).toBe("Three gamma…");
    expect(parseHtml(multi.expandedHtml!).querySelector("ol")?.getAttribute("start")).toBe("2");
    expect(parseHtml(multi.expandedHtml!).querySelectorAll("li")[0]!.textContent).toBe("Two alpha beta");
    expect(parseHtml(multi.expandedHtml!).querySelectorAll("li")[1]!.textContent).toBe("Three gamma delta");
  });

  it("trims trailing offset-0 boundary artifacts and clamps selections to message boundary", () => {
    const outer = document.createElement("div");
    outer.innerHTML = `
      <div class="before">Outside before</div>
      <div class="msg"><p>First paragraph.</p><p>Second paragraph.</p></div>
      <div class="after">Outside after</div>
    `;
    const msg = outer.querySelector(".msg")!;
    const p1 = msg.querySelectorAll("p")[0]!;
    const p2 = msg.querySelectorAll("p")[1]!;

    // Drag ending at offset 0 of p2 should capture only p1 with no empty trailing <p> or ellipsis.
    const trimmed = captureSelectionSnapshot(rangeBetween(p1.firstChild!, 0, p2.firstChild!, 0), { boundary: msg })!;
    expect(parseHtml(trimmed.html).querySelectorAll("p")).toHaveLength(1);
    expect(trimmed.hasPartialEdges).toBe(false);
    expect(trimmed.plainText).toBe("First paragraph.");

    // Drag starting outside message boundary is clamped inside msg.
    const clamped = captureSelectionSnapshot(
      rangeBetween(outer.querySelector(".before")!.firstChild!, 0, p1.firstChild!, 5),
      { boundary: msg },
    )!;
    expect(clamped.plainText).toBe("First");
    expect(clamped.html).not.toContain("Outside before");
  });

  it("strips single-cell table selection into <p> and supports plain-text user bubbles", () => {
    const tableBox = makeBox("<table><thead><tr><th>Col</th></tr></thead><tbody><tr><td>Cell alpha value</td></tr></tbody></table>");
    const cellText = tableBox.querySelector("td")!.firstChild as Text;
    const cellSnap = captureSelectionSnapshot(rangeBetween(cellText, 5, cellText, 10), { boundary: tableBox })!;
    expect(parseHtml(cellSnap.html).querySelector("table, tr, td")).toBeNull();
    expect(parseHtml(cellSnap.html).textContent).toBe("…alpha…");
    expect(parseHtml(cellSnap.expandedHtml!).textContent).toBe("Cell alpha value");

    const bubble = document.createElement("div");
    bubble.setAttribute("data-bubble-text", "");
    bubble.textContent = "Please summarize this section for the team.";
    const bubbleSnap = captureSelectionSnapshot(rangeBetween(bubble.firstChild!, 7, bubble.firstChild!, 29), { boundary: bubble })!;
    expect(bubbleSnap.hasPartialEdges).toBe(true);
    expect(parseHtml(bubbleSnap.html).textContent).toBe("…summarize this section…");
    expect(parseHtml(bubbleSnap.expandedHtml!).textContent).toBe("Please summarize this section for the team.");
  });

  it("preserves Mermaid SVG <style> and local url(#id) markers while excluding CSS from plainText (#27076)", () => {
    const box = makeBox(`
      <style>.outside { color: red; }</style>
      <div data-mermaid="" class="group/code relative my-3">
        <div data-mermaid-actions="">
          <button type="button" data-mermaid-share="">Share as image</button>
          <button type="button">Copy</button>
        </div>
        <div data-mermaid-diagram="" class="rounded-[10px] border">
          <svg id="persona-mermaid-1" viewBox="0 0 300 120">
            <style>#persona-mermaid-1 .messageLine0{stroke-width:1.5;stroke:#333;} #persona-mermaid-1 .sequenceNumber{fill:white;}</style>
            <defs>
              <marker id="arrowhead"><path d="M 0 0 L 10 5 L 0 10 z"></path></marker>
              <marker id="sequencenumber"><circle r="6" cx="6" cy="6"></circle></marker>
            </defs>
            <line x1="20" y1="60" x2="260" y2="60" class="messageLine0" style="marker-start: url(#sequencenumber); marker-end: url('#arrowhead'); stroke-width: 2;"></line>
            <text x="120" y="50">POST /api/share</text>
          </svg>
        </div>
      </div>
    `);
    const mermaid = box.querySelector("[data-mermaid]")!;
    const range = document.createRange();
    range.selectNode(mermaid);

    const snap = captureSelectionSnapshot(range, { boundary: box })!;
    expect(snap).not.toBeNull();
    expect(snap.hasPartialEdges).toBe(false);
    expect(snap.expandedHtml).toBeUndefined();

    const dom = parseHtml(snap.html);
    expect(dom.querySelector("p")).toBeNull();
    expect(dom.querySelector("[data-mermaid-diagram] svg#persona-mermaid-1")).not.toBeNull();
    expect(dom.querySelector("[data-mermaid-actions], button")).toBeNull();
    const svgStyle = dom.querySelector("svg > style");
    expect(svgStyle?.textContent).toContain(".messageLine0");
    expect(svgStyle?.textContent).toContain(".sequenceNumber");
    const lineStyle = dom.querySelector("svg line")?.getAttribute("style") ?? "";
    expect(lineStyle).toContain("url(#sequencenumber)");
    expect(lineStyle).toContain("url('#arrowhead')");
    expect(snap.plainText).toBe("POST /api/share");
    expect(snap.plainText).not.toContain(".messageLine0");
  });

  it("blocks @import and external url(...) inside SVG <style> and inline SVG styles (#27076)", () => {
    const box = makeBox(`
      <div data-mermaid="">
        <div data-mermaid-diagram="">
          <svg id="persona-mermaid-2" viewBox="0 0 100 100">
            <style>@import url("https://evil.example/a.css"); .x { fill: red; }</style>
            <style>.leak { background: url(https://evil.example/track.png); }</style>
            <style>.safe { stroke: #333; marker-end: url("#arrow-1"); }</style>
            <line style="marker-end: url(https://evil.example/m.svg#a); stroke: red;"></line>
            <path style="marker-start: url(#ok-1); fill: none;"></path>
            <text>Safe label</text>
          </svg>
        </div>
      </div>
    `);
    const range = document.createRange();
    range.selectNode(box.querySelector("[data-mermaid]")!);
    const snap = captureSelectionSnapshot(range, { boundary: box })!;
    const dom = parseHtml(snap.html);
    const styles = [...dom.querySelectorAll("svg style")].map((s) => s.textContent ?? "");
    expect(styles).toHaveLength(1);
    expect(styles[0]).toContain(".safe");
    expect(styles[0]).not.toContain("@import");
    expect(styles[0]).not.toContain("evil.example");
    expect(dom.querySelector("svg line")?.hasAttribute("style")).toBe(false);
    expect(dom.querySelector("svg path")?.getAttribute("style")).toContain("url(#ok-1)");
  });

  it("captures whole Mermaid source, code block, and table via selectNode without chrome or duplicate headers (#27075)", () => {
    const box = makeBox(`
      <ul>
        <li>
          Preceding bullet text
          <div data-mermaid="" class="group/code relative my-3">
            <div data-mermaid-source-head="" class="code-sticky-head h-0">
              <div data-mermaid-actions=""><button type="button" data-mermaid-share="">Share</button></div>
            </div>
            <pre><code>sequenceDiagram\n  autonumber\n  A-&gt;&gt;B: Ping</code></pre>
          </div>
          <div class="code-block group/code" data-code-block="">
            <div data-code-head="">
              <div data-code-bar="">
                <span class="font-mono">ts</span>
                <div>
                  <button type="button" data-code-copy="">Copy</button>
                  <button type="button" data-code-wrap="">Wrap</button>
                  <button type="button" data-code-share="">Share</button>
                </div>
              </div>
            </div>
            <pre><code class="hljs language-ts">  const ok = true;\n  return ok;</code></pre>
          </div>
          <div class="code-block group/code" data-code-block="" data-no-lang="">
            <div data-code-head="">
              <div data-code-bar="">
                <div><button type="button" data-code-share="">Share</button></div>
              </div>
            </div>
            <pre><code>plain snippet</code></pre>
          </div>
          <div class="md-table group/table relative">
            <table>
              <thead><tr><th>Name</th><th>Status</th></tr></thead>
              <tbody><tr><td>Sync</td><td>Ready</td></tr></tbody>
            </table>
            <span data-table-copy="">
              <button type="button" data-table-share="">Share</button>
              <button type="button">Copy table</button>
            </span>
          </div>
        </li>
      </ul>
    `);

    const captureNode = (el: Element) => {
      const range = document.createRange();
      range.selectNode(el);
      return captureSelectionSnapshot(range, { boundary: box })!;
    };

    const mermaidSnap = captureNode(box.querySelector("[data-mermaid]")!);
    expect(mermaidSnap.hasPartialEdges).toBe(false);
    const mermaidDom = parseHtml(mermaidSnap.html);
    expect(mermaidDom.querySelector("ul, li, button, [data-mermaid-source-head], [data-mermaid-actions]")).toBeNull();
    expect(mermaidDom.querySelector("pre code")?.textContent).toContain("sequenceDiagram");

    const codeSnap = captureNode(box.querySelector("[data-code-block]:not([data-no-lang])")!);
    expect(codeSnap.hasPartialEdges).toBe(false);
    const codeDom = parseHtml(codeSnap.html);
    expect(codeDom.querySelectorAll("[data-code-head]")).toHaveLength(1);
    expect(codeDom.querySelector("[data-code-bar]")?.textContent?.trim()).toBe("ts");
    expect(codeDom.querySelector("button, [data-code-share], [data-code-copy], [data-code-wrap]")).toBeNull();
    expect(codeDom.querySelector("pre code")?.textContent).toBe("  const ok = true;\n  return ok;");

    const noLangSnap = captureNode(box.querySelector("[data-no-lang]")!);
    expect(noLangSnap.hasPartialEdges).toBe(false);
    const noLangDom = parseHtml(noLangSnap.html);
    expect(noLangDom.querySelector("[data-code-head], [data-code-bar], button")).toBeNull();
    expect(noLangDom.querySelector("pre code")?.textContent).toBe("plain snippet");

    const tableSnap = captureNode(box.querySelector(".md-table")!);
    expect(tableSnap.hasPartialEdges).toBe(false);
    const tableDom = parseHtml(tableSnap.html);
    expect(tableDom.querySelector("ul, li, [data-table-copy], [data-table-share], button")).toBeNull();
    expect([...tableDom.querySelectorAll("table thead th")].map((th) => th.textContent)).toEqual(["Name", "Status"]);
    expect([...tableDom.querySelectorAll("table tbody td")].map((td) => td.textContent)).toEqual(["Sync", "Ready"]);
  });

  it("blocks SVG <style> HTML breakout, CSS escape/comment/image-set bypasses, <template> payloads, and data:image/svg+xml URLs (#28261)", () => {
    const box = makeBox(`
      <div data-mermaid="">
        <div data-mermaid-diagram="">
          <svg id="persona-mermaid-xss" viewBox="0 0 100 100">
            <style>.safe { stroke: #333; }</style>
            <line style="background: \\75 rl(https://evil.example/a.png);"></line>
            <rect style="background: u/*x*/rl(https://evil.example/b.png);"></rect>
            <circle style="background-image: image-set('https://evil.example/c.png' 1x);"></circle>
            <animate attributeName="href" to="javascript:alert(1)"></animate>
            <text>Diagram text</text>
          </svg>
        </div>
        <template><script>alert("tpl")</script><img src="x" onerror="alert(1)"></template>
        <p>
          <a href="data:image/svg+xml,<svg onload=alert(1)>">svg link</a>
          <a href="file:///etc/passwd">file link</a>
          <img src="data:image/svg+xml;base64,PHN2Zy8+" srcset="javascript:alert(1) 1x, data:image/svg+xml;base64,PHN2Zy8+ 2x" alt="svg img">
          <img src="data:image/png;base64,iVBORw0KGgo=" alt="png img">
        </p>
      </div>
    `);
    const svg = box.querySelector("svg")!;
    const fo = document.createElementNS("http://www.w3.org/2000/svg", "foreignObject");
    const htmlBreakoutStyle = document.createElement("style");
    htmlBreakoutStyle.textContent = ".a{}</style><img src=x onerror=alert(1)>";
    fo.appendChild(htmlBreakoutStyle);
    svg.appendChild(fo);
    const svgBreakoutStyle = document.createElementNS("http://www.w3.org/2000/svg", "style");
    svgBreakoutStyle.textContent = ".b{}</style><img src=y onerror=alert(2)>";
    svg.appendChild(svgBreakoutStyle);
    const escapedImportStyle = document.createElementNS("http://www.w3.org/2000/svg", "style");
    escapedImportStyle.textContent = "@\\69 mport 'https://evil.example/x.css';";
    svg.appendChild(escapedImportStyle);

    const range = document.createRange();
    range.selectNode(box.querySelector("[data-mermaid]")!);
    const snap = captureSelectionSnapshot(range, { boundary: box })!;
    expect(snap).not.toBeNull();

    const dom = parseHtml(snap.html);
    // Breakout <img> must never materialize when re-parsed into HTML (ExportImage dangerouslySetInnerHTML).
    expect(dom.querySelector("img[onerror]")).toBeNull();
    expect(dom.querySelector("template, script, animate")).toBeNull();
    const styles = [...dom.querySelectorAll("svg style")].map((s) => s.textContent ?? "");
    expect(styles).toHaveLength(1);
    expect(styles[0]).toContain(".safe");
    expect(dom.querySelector("svg line")?.hasAttribute("style")).toBe(false);
    expect(dom.querySelector("svg rect")?.hasAttribute("style")).toBe(false);
    expect(dom.querySelector("svg circle")?.hasAttribute("style")).toBe(false);

    const links = dom.querySelectorAll("a");
    expect(links[0]?.hasAttribute("href")).toBe(false);
    expect(links[1]?.hasAttribute("href")).toBe(false);
    const imgs = dom.querySelectorAll("img");
    expect(imgs[0]?.hasAttribute("src")).toBe(false);
    expect(imgs[0]?.hasAttribute("srcset")).toBe(false);
    expect(imgs[1]?.getAttribute("src")).toBe("data:image/png;base64,iVBORw0KGgo=");
    expect(snap.html).not.toMatch(/onerror|evil\.example|<template|<script|data:image\/svg\+xml/i);
  });
});
