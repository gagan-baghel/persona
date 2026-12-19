// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import ReactMarkdown from "react-markdown";
import remarkMath from "remark-math";
import remarkGfm from "remark-gfm";
import remarkCjkFriendly from "remark-cjk-friendly";
import remarkCjkFriendlyParse from "remark-cjk-friendly/parseOnly";
import type { PluggableList } from "unified";
import remarkGfmParse from "./remark-gfm-parse";

interface StrikethroughFixture {
  version: number;
  cases: {
    name: string;
    description: string;
    source: string;
    input: { markdown: string };
    expected: { struck: string[]; text: string };
  }[];
}

const strikethroughFixture = JSON.parse(
  readFileSync(resolve(import.meta.dirname, "../../../spec/fixtures/markdown/strikethrough.json"), "utf8"),
) as StrikethroughFixture;

// The parse-only plugins must render exactly what the full remark-gfm (with singleTilde: false) / remark-cjk-friendly do (#2687, #23667).
const SAMPLES: Record<string, string> = {
  table: "| 名称 | 数量 |\n| :-- | --: |\n| 苹果 | 3 |\n| `a|b` | 4 |",
  strikethrough: "这个 ~~删掉~~ 了，~单个~ 不算，~14~16 ms 也不算",
  tasks: "- [ ] 待办\n- [x] 完成\n  - [ ] 子项",
  autolink: "看 https://example.com/a?b=1 和 www.example.com，邮件 me@example.com",
  footnote: "正文[^1]，再一个[^note]。\n\n[^1]: 第一个脚注\n[^note]: 第二个 **脚注**",
  cjk: "这是**「强调」**的文字，*（斜体）*也是，__下划线__（括号）",
  mixed: "# 标题\n\n> 引用 ~~删~~ ~14~16 ms https://example.com\n\n| a |\n| - |\n| 是**「粗体」**吗 |\n\n$x^2$ 和 [链接](https://example.com)",
};

function html(source: string, plugins: PluggableList): string {
  return renderToStaticMarkup(<ReactMarkdown remarkPlugins={plugins}>{source}</ReactMarkdown>);
}

describe("remark-gfm-parse", () => {
  for (const [name, source] of Object.entries(SAMPLES)) {
    it(`renders ${name} like remark-gfm (singleTilde: false)`, () => {
      expect(html(source, [remarkGfmParse])).toBe(html(source, [[remarkGfm, { singleTilde: false }]]));
    });

    it(`renders ${name} like remark-gfm (singleTilde: false) + remark-cjk-friendly with math`, () => {
      const parsed = html(source, [remarkGfmParse, remarkMath, remarkCjkFriendlyParse]);
      expect(parsed).toBe(html(source, [[remarkGfm, { singleTilde: false }], remarkMath, remarkCjkFriendly]));
    });
  }

  it("actually parses GFM and CJK emphasis with double-tilde strikethrough only", () => {
    expect(html(SAMPLES.table, [remarkGfmParse])).toContain("<table>");
    const struckHtml = html(SAMPLES.strikethrough, [remarkGfmParse]);
    expect(struckHtml).toContain("<del>删掉</del>");
    expect(struckHtml).not.toContain("<del>单个</del>");
    expect(struckHtml).not.toContain("<del>14</del>");
    expect(html(SAMPLES.tasks, [remarkGfmParse])).toContain('type="checkbox"');
    expect(html(SAMPLES.autolink, [remarkGfmParse])).toContain('href="https://example.com/a?b=1"');
    expect(html(SAMPLES.footnote, [remarkGfmParse])).toContain('data-footnotes="true"');
    expect(html(SAMPLES.cjk, [remarkGfmParse, remarkCjkFriendlyParse])).toContain("<strong>「强调」</strong>");
    // Control: without the CJK plugin CommonMark's flanking rules leave it as literal asterisks.
    expect(html(SAMPLES.cjk, [remarkGfmParse])).not.toContain("<strong>「强调」</strong>");
  });

  describe("shared spec/fixtures/markdown/strikethrough.json", () => {
    for (const tc of strikethroughFixture.cases) {
      it(tc.name, () => {
        const rendered = html(tc.input.markdown, [remarkGfmParse, remarkMath, remarkCjkFriendlyParse]);
        const doc = new DOMParser().parseFromString(rendered, "text/html");
        const struck = Array.from(doc.body.querySelectorAll("del"), (el) => el.textContent ?? "");
        const text = (doc.body.textContent ?? "").trim();
        expect(struck).toEqual(tc.expected.struck);
        expect(text).toBe(tc.expected.text);
        if (tc.name === "tilde_in_link_label_and_url") {
          expect(doc.body.querySelector("a")?.getAttribute("href")).toBe("https://example.com/~user/a~b");
        }
      });
    }
  });
});
