// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { createThrottledHtmlMorpher, extractStreamingHtmlParts, MORPH_DEFAULT_MS, morphChildren } from "./morphdom";
import { buildNativeSandboxDocument } from "./native-frame";

afterEach(() => {
  vi.useRealTimers();
});

describe("morphdom streaming controller and form state", () => {
  it("makes commit() idempotent so deferred scripts never execute more than once", () => {
    const container = document.createElement("div");
    document.body.append(container);
    const committed: string[][] = [];

    const morpher = createThrottledHtmlMorpher({
      targetRoot: container,
      onCommitScripts: (scripts) => committed.push([...scripts]),
    });

    const first = morpher.commit("<p>final</p><script>initOnce()</script>");
    expect(first).toEqual(["initOnce()"]);
    expect(committed).toEqual([["initOnce()"]]);
    expect(morpher.appliedCount).toBe(1);

    // Calling commit() again must be a no-op and must not re-run scripts or mutate the DOM.
    const second = morpher.commit("<p>duplicate</p><script>initOnce()</script>");
    expect(second).toEqual([]);
    expect(committed).toEqual([["initOnce()"]]);
    expect(morpher.appliedCount).toBe(1);
    expect(container.innerHTML).toBe("<p>final</p>");

    morpher.dispose();
    container.remove();
  });

  it("syncs removed checked and value attributes on unfocused inputs while preserving focused input state", () => {
    const host = document.createElement("div");
    document.body.append(host);
    host.innerHTML = '<input id="cb" type="checkbox" checked /><input id="txt" type="text" value="old" /><input id="active" type="text" value="a" />';

    const cb = host.querySelector<HTMLInputElement>("#cb")!;
    const txt = host.querySelector<HTMLInputElement>("#txt")!;
    const active = host.querySelector<HTMLInputElement>("#active")!;
    // Dirty the unfocused controls (as happens once a user interacts and moves focus away).
    cb.checked = true;
    txt.value = "old-dirty";

    active.focus();
    active.value = "typed";

    const next = document.createElement("div");
    next.innerHTML = '<input id="cb" type="checkbox" /><input id="txt" type="text" /><input id="active" type="text" value="reset" />';
    morphChildren(host, next);

    expect(cb.checked).toBe(false);
    expect(txt.value).toBe("");
    expect(active.value).toBe("typed");

    host.remove();
  });

  it("falls back to MORPH_DEFAULT_MS when intervalMs is non-finite", () => {
    vi.useFakeTimers();
    const container = document.createElement("div");
    document.body.append(container);

    const morpher = createThrottledHtmlMorpher({
      targetRoot: container,
      intervalMs: Number.NaN,
    });

    expect(morpher.intervalMs).toBe(MORPH_DEFAULT_MS);
    morpher.push("<p>step1</p>");
    expect(morpher.appliedCount).toBe(1);

    morpher.push("<p>step2</p>");
    vi.advanceTimersByTime(10);
    expect(morpher.appliedCount).toBe(1);

    vi.advanceTimersByTime(MORPH_DEFAULT_MS);
    expect(morpher.appliedCount).toBe(2);
    expect(container.innerHTML).toBe("<p>step2</p>");

    morpher.dispose();
    container.remove();
  });

  it("preserves non-JS script data blocks in bodyHtml while deferring executable scripts and trimming unclosed tails", () => {
    const html = [
      "<style>.card{color:red}</style>",
      '<div id="app">Chart</div>',
      '<script type="application/json" id="chart-data">{"title":"<title>Keep</title>","css":"<style>keep</style>","values":[1,2,3]}</script>',
      '<script type="text/template" id="tpl"><p>hi</p></script>',
      '<script type="text/javascript">renderChart()</script>',
      '<script type="application/javascript; charset=utf-8">hydrate()</script>',
      '<script type="module">boot()</script>',
      "<script>trailing()",
    ].join("");

    const parts = extractStreamingHtmlParts(html);
    expect(parts.styles).toEqual([".card{color:red}"]);
    expect(parts.scripts).toEqual(["renderChart()", "hydrate()", "boot()"]);
    expect(parts.hasOpenScript).toBe(true);
    expect(parts.bodyHtml).toContain('<div id="app">Chart</div>');
    expect(parts.bodyHtml).toContain(
      '<script type="application/json" id="chart-data">{"title":"<title>Keep</title>","css":"<style>keep</style>","values":[1,2,3]}</script>',
    );
    expect(parts.bodyHtml).toContain('<script type="text/template" id="tpl"><p>hi</p></script>');
    expect(parts.bodyHtml).not.toContain("renderChart");
    expect(parts.bodyHtml).not.toContain("trailing");

    // A complete data script followed by normal markup must never trigger unclosed-script truncation.
    const complete = extractStreamingHtmlParts(
      '<script type="application/json" id="cfg">{"ok":true}</script><p>after</p>',
    );
    expect(complete.hasOpenScript).toBe(false);
    expect(complete.scripts).toEqual([]);
    expect(complete.bodyHtml).toBe('<script type="application/json" id="cfg">{"ok":true}</script><p>after</p>');
  });

  it("preserves focused textarea children and focused select selection during streaming morphs", () => {
    const host = document.createElement("div");
    document.body.append(host);
    host.innerHTML = [
      '<textarea id="ta-focused">initial</textarea>',
      '<textarea id="ta-idle">old</textarea>',
      '<select id="sel-focused"><option value="a" selected>A</option><option value="b">B</option></select>',
      '<select id="sel-idle"><option value="a" selected>A</option><option value="b">B</option></select>',
    ].join("");

    const taFocused = host.querySelector<HTMLTextAreaElement>("#ta-focused")!;
    const taIdle = host.querySelector<HTMLTextAreaElement>("#ta-idle")!;
    const selFocused = host.querySelector<HTMLSelectElement>("#sel-focused")!;
    const selIdle = host.querySelector<HTMLSelectElement>("#sel-idle")!;

    taFocused.focus();
    taFocused.value = "user typing";
    taIdle.value = "stale";
    selIdle.value = "a";

    const next = document.createElement("div");
    next.innerHTML = [
      '<textarea id="ta-focused">server update</textarea>',
      '<textarea id="ta-idle">fresh</textarea>',
      '<select id="sel-focused"><option value="a" selected>A</option><option value="b">B</option></select>',
      '<select id="sel-idle"><option value="a">A</option><option value="b" selected>B</option></select>',
    ].join("");
    morphChildren(host, next);

    expect(taFocused.value).toBe("user typing");
    expect(taFocused.textContent).toBe("initial");
    expect(taIdle.value).toBe("fresh");
    expect(selIdle.value).toBe("b");

    // Now focus the select, change user's choice to "b", and morph with "a" still marked selected in HTML.
    selFocused.focus();
    selFocused.value = "b";
    morphChildren(host, next);
    expect(selFocused.value).toBe("b");

    host.remove();
  });

  it("keeps native-frame morphEl form syncing and commit script injection in parity with morphdom", () => {
    const nonce = "native-parity-nonce-1234";
    const srcDoc = buildNativeSandboxDocument({ html: "", nonce, tier: "lane2b", dark: false, streaming: true });
    const match = /<script>([\s\S]*?)<\/script>/.exec(srcDoc);
    expect(match).not.toBeNull();

    const fakeParent = { postMessage: vi.fn() };
    let onMessage: ((e: { source?: unknown; data: unknown }) => void) | null = null;
    const fakeWin: Record<string, unknown> = {
      parent: fakeParent,
      addEventListener: (type: string, fn: (e: { source?: unknown; data: unknown }) => void) => {
        if (type === "message") onMessage = fn;
      },
    };
    const doc = document.implementation.createHTMLDocument("");
    doc.body.innerHTML = '<style id="__persona_morph_style"></style><div id="__persona_morph_root"></div>';
    new Function("window", "document", match![1])(fakeWin, doc);
    expect(onMessage).not.toBeNull();

    const morph = (html: string, extra?: Record<string, unknown>) =>
      onMessage!({ source: fakeParent, data: { n: nonce, __personaHost: "morph", html, ...extra } });

    morph(
      '<input id="cb" type="checkbox" checked /><input id="txt" type="text" value="old" /><input id="file" type="file" /><textarea id="ta">old</textarea><select id="sel"><option value="a" selected>A</option><option value="b">B</option></select>',
    );
    const root = doc.getElementById("__persona_morph_root")!;
    const cb = root.querySelector<HTMLInputElement>("#cb")!;
    const txt = root.querySelector<HTMLInputElement>("#txt")!;
    const ta = root.querySelector<HTMLTextAreaElement>("#ta")!;
    const sel = root.querySelector<HTMLSelectElement>("#sel")!;
    cb.checked = true;
    txt.value = "dirty";
    ta.value = "dirty-ta";

    // Removing checked/value on unfocused inputs, updating textarea/select, and touching file input must not throw.
    expect(() =>
      morph(
        '<input id="cb" type="checkbox" /><input id="txt" type="text" /><input id="file" type="file" value="ignored" /><textarea id="ta">fresh</textarea><select id="sel"><option value="a">A</option><option value="b" selected>B</option></select>',
      ),
    ).not.toThrow();
    expect(cb.checked).toBe(false);
    expect(txt.value).toBe("");
    expect(ta.value).toBe("fresh");
    expect(sel.value).toBe("b");

    // Focused textarea and focused select must keep user state during morphs in native-frame too.
    let activeEl: Element | null = ta;
    Object.defineProperty(doc, "activeElement", { configurable: true, get: () => activeEl });
    ta.value = "typing-in-frame";
    morph('<textarea id="ta">server-overwrite</textarea><select id="sel"><option value="a" selected>A</option><option value="b">B</option></select>');
    expect(ta.value).toBe("typing-in-frame");
    expect(ta.textContent).toBe("fresh");
    expect(sel.value).toBe("a");

    activeEl = sel;
    sel.value = "b";
    morph('<textarea id="ta">after-blur</textarea><select id="sel"><option value="a" selected>A</option><option value="b">B</option></select>');
    expect(ta.value).toBe("after-blur");
    expect(sel.value).toBe("b");

    // Duplicate commit:true messages must inject scripts only once.
    morph("<p>done</p>", { commit: true, scripts: ["window.__ran = (window.__ran || 0) + 1;"] });
    morph("<p>done</p>", { commit: true, scripts: ["window.__ran = (window.__ran || 0) + 1;"] });
    expect(doc.body.querySelectorAll("script")).toHaveLength(1);
  });
});
