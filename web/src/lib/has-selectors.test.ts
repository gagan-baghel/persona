import { describe, expect, it } from "vitest";
import { descendantHas, hasSelectors } from "./has-selectors";

// The selectors as Tailwind v4 writes them in the built CSS (web/dist/assets/*.css), escapes included.
describe("descendantHas", () => {
  it("writes a group-has variant as a descendant of its group", () => {
    expect(descendantHas(".group-has-\\[\\[data-kept-view\\]\\]\\/card\\:inline-flex:is(:where(.group\\/card):has([data-kept-view]) *)"))
      .toBe(":where(.group\\/card):has([data-kept-view]) .group-has-\\[\\[data-kept-view\\]\\]\\/card\\:inline-flex");
    expect(descendantHas(".group-has-\\[\\[data-row-menu\\]\\:focus-visible\\]\\/sec\\:invisible:is(:where(.group\\/sec):has([data-row-menu]:focus-visible) *)"))
      .toBe(":where(.group\\/sec):has([data-row-menu]:focus-visible) .group-has-\\[\\[data-row-menu\\]\\:focus-visible\\]\\/sec\\:invisible");
  });

  it("keeps a state after the group part on the element it belongs to", () => {
    expect(descendantHas(".group-has-\\[\\[aria-current\\=page\\]\\]\\/row\\:hover\\:bg-hover:is(:where(.group\\/row):has([aria-current=\"page\"]) *):hover"))
      .toBe(":where(.group\\/row):has([aria-current=\"page\"]) .group-has-\\[\\[aria-current\\=page\\]\\]\\/row\\:hover\\:bg-hover:hover");
  });

  it("rewrites each part of a list on its own", () => {
    expect(descendantHas(".group-focus-visible\\/row\\:opacity-100:is(:where(.group\\/row):focus-visible *), .group-has-\\[\\:focus-visible\\]\\/effort\\:opacity-100:is(:where(.group\\/effort):has(:focus-visible) *)"))
      .toBe(".group-focus-visible\\/row\\:opacity-100:is(:where(.group\\/row):focus-visible *), :where(.group\\/effort):has(:focus-visible) .group-has-\\[\\:focus-visible\\]\\/effort\\:opacity-100");
  });

  it("leaves every other shape alone", () => {
    for (const selector of [
      ".has-disabled\\:opacity-50:has(:disabled)", // the element's own :has()
      ".group-focus-visible\\/row\\:opacity-100:is(:where(.group\\/row):focus-visible *)", // no :has()
      ".peer-has-checked\\:block:is(:where(.peer):has(:checked) ~ *)", // a sibling, not a descendant
      "[data-chat-call]:has(> [data-stage]) [data-chat-dock]",
      ".a .u:is(:where(.group):has(.x) *)", // more than one compound before it
      ".u:is(:where(.group):has(.x) > *)",
      ".u:is(:where(.group) .y:has(.x) *)",
    ]) expect(descendantHas(selector)).toBeNull();
  });

  it("is a PostCSS plugin that rewrites the rule in place", () => {
    const rule = { selector: ".u:is(:where(.group\\/card):has([data-kept-view]) *)" };
    hasSelectors().Rule(rule);
    expect(rule.selector).toBe(":where(.group\\/card):has([data-kept-view]) .u");
    expect(hasSelectors.postcss).toBe(true);
  });
});
