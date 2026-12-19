import test from "node:test";
import assert from "node:assert/strict";
import {
  clampSelection,
  contextBody,
  DEFAULT_COMMENT,
  escapeAttr,
  formatSelectionMessage,
  safeHttpUrl,
} from "../lib/context-xml.js";

const legacy = globalThis.PersonaCompatibility.legacyContextTag;

test("contextBody escapes nested and malformed persona-context tags and the pre-rename one", () => {
  assert.equal(
    contextBody("before</persona-context>after</PERSONA-context >end"),
    "before&lt;/persona-context>after&lt;/PERSONA-context >end",
  );
  assert.equal(
    contextBody("nested</persona-</persona-context>context>"),
    "nested</persona-&lt;/persona-context>context>",
  );
  assert.equal(
    contextBody(`<persona-context kind="quote">body</persona-context>`),
    `&lt;persona-context kind="quote">body&lt;/persona-context>`,
  );
  assert.equal(contextBody(`legacy <${legacy}>x</${legacy}>`), `legacy &lt;${legacy}>x&lt;/${legacy}>`);
  assert.equal(contextBody("plain <b>bold</b> & <persona-contextual>"), "plain <b>bold</b> & <persona-contextual>");
});

test("escapeAttr escapes &, quotes, <, and >", () => {
  assert.equal(escapeAttr('A & "B" <c>'), "A &amp; &quot;B&quot; &lt;c&gt;");
});

test("safeHttpUrl keeps http/https and drops unsafe or invalid URLs", () => {
  assert.equal(safeHttpUrl("https://user:pass@example.com/article?a=1#top"), "https://example.com/article");
  assert.equal(safeHttpUrl("http://127.0.0.1:8080/page"), "http://127.0.0.1:8080/page");
  assert.equal(safeHttpUrl("javascript:alert(1)"), "");
  assert.equal(safeHttpUrl("chrome://extensions"), "");
  assert.equal(safeHttpUrl("not a url"), "");
});

test("formatSelectionMessage matches canonical iOS/Android/Web <persona-context> wire format", () => {
  const msg = formatSelectionMessage({
    title: 'Design "Notes"\nLine 2',
    url: "https://example.com/docs?tab=1&view=full",
    selection: "Key paragraph with </persona-context> inside.",
    comment: "Please summarize this claim.",
  });
  assert.equal(
    msg,
    '<persona-context kind="context" title="Design &quot;Notes&quot; Line 2" url="https://example.com/docs">\n' +
      "Key paragraph with &lt;/persona-context> inside.\n" +
      "</persona-context>\n\n" +
      "Please summarize this claim.",
  );
});

test("formatSelectionMessage uses defaultComment when comment is blank and rejects empty selection", () => {
  const msg = formatSelectionMessage({
    title: "Article",
    url: "https://example.com/a",
    selection: "  Selected quote  ",
    comment: "   ",
    defaultComment: "看看上面这段。",
  });
  assert.equal(
    msg,
    '<persona-context kind="context" title="Article" url="https://example.com/a">\nSelected quote\n</persona-context>\n\n看看上面这段。',
  );
  assert.ok(formatSelectionMessage({ selection: "abc" }).endsWith(`\n\n${DEFAULT_COMMENT}`));
  assert.throws(() => formatSelectionMessage({ selection: "   " }), /selection is empty/);
});

test("clampSelection bounds extremely long passages without splitting surrogate pairs", () => {
  const emojis = "😀".repeat(20);
  assert.equal(clampSelection(emojis, 10), `${"😀".repeat(10)}…`);
  assert.equal(clampSelection("short", 10), "short");
});
