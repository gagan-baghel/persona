// @vitest-environment jsdom
/// <reference types="node" />
// Fenced ```mermaid blocks in extension ViewMarkdown render through the shared lazy offline MermaidBlock chunk while
// leaving other code fences, GFM tables, and MD_ALLOWED sanitization untouched.
import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { UIView } from "../../lib/extension-ui";

const mermaidMocks = vi.hoisted(() => ({
  cachedMermaid: vi.fn<(code: string, dark: boolean) => string | undefined>(),
  renderMermaid: vi.fn<(code: string, dark: boolean) => Promise<string>>(),
  mermaidProblem: vi.fn((e: unknown) => ({
    summary: "Syntax error",
    detail: e instanceof Error ? e.message : String(e),
  })),
}));

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

vi.mock("../../lib/mermaid", () => mermaidMocks);

import { INERT, ViewMarkdown, ViewMarkdownRenderer, ViewSections } from "./ViewBody";
import { ViewMarkdown as RichViewMarkdown } from "./ViewMarkdown";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  mermaidMocks.cachedMermaid.mockReset();
  mermaidMocks.renderMermaid.mockReset();
  mermaidMocks.cachedMermaid.mockImplementation((code) =>
    code.includes("INVALID") ? undefined : `<svg data-drawn="1"><title>${code}</title></svg>`,
  );
  mermaidMocks.renderMermaid.mockImplementation((code) =>
    code.includes("INVALID")
      ? Promise.reject(new Error("Parse error on line 2: unexpected token"))
      : Promise.resolve(`<svg data-drawn="1"><title>${code}</title></svg>`),
  );
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

async function flushUntil(check: () => void, tries = 100) {
  for (let i = 0; i < tries; i++) {
    await act(async () => {
      await new Promise((ok) => setTimeout(ok, 20));
    });
    try {
      check();
      return;
    } catch {
      // keep waiting until async lazy import / Mermaid settle finishes
    }
  }
  check();
}

describe("ViewMarkdown fenced mermaid blocks", () => {
  it("reuses MermaidPre without statically importing Mermaid.tsx into ViewBody", () => {
    const source = read("./ViewBody.tsx");
    expect(source).not.toMatch(/^import\s+(?!type\b)[^;]*from\s+["']\.\.\/\.\.\/ui\/Mermaid["']/m);
    expect(source).not.toMatch(/^import\s+(?!type\b)[^;]*from\s+["'](?:react-markdown|\.\.\/\.\.\/ui\/(?:Markdown|remark-gfm-parse))["']/m);
    expect(read("./ViewMarkdown.tsx")).toMatch(/import\s*\{[^}]*\bMermaidPre\b[^}]*\}\s*from\s+["']\.\.\/\.\.\/ui\/Markdown["']/);
  });

  it("can render card Markdown synchronously for image export", () => {
    const html = renderToStaticMarkup(
      <ViewMarkdownRenderer.Provider value={RichViewMarkdown}>
        <ViewMarkdown text={"## Exported heading\n\n**Ready**"} />
      </ViewMarkdownRenderer.Provider>,
    );
    expect(html).toContain("<h4>Exported heading</h4>");
    expect(html).toContain("<strong>Ready</strong>");
  });

  it("renders fenced mermaid blocks through MermaidBlock while keeping ts/json/plain fences as code", async () => {
    const md = [
      "```mermaid",
      "graph TD",
      "  A[Start] --> B[Done]",
      "```",
      "",
      "```ts",
      "const count: number = 1;",
      "```",
      "",
      "```json",
      '{"ok": true}',
      "```",
      "",
      "```",
      "plain fence",
      "```",
    ].join("\n");

    await act(async () => {
      root.render(<ViewMarkdown text={md} />);
    });

    await flushUntil(() => {
      expect(host.querySelectorAll("[data-mermaid-diagram] svg[data-drawn]")).toHaveLength(1);
    });

    expect(host.querySelectorAll("[data-mermaid]")).toHaveLength(1);
    const plainPres = [...host.querySelectorAll("pre")].filter((el) => !el.closest("[data-mermaid]"));
    expect(plainPres).toHaveLength(3);
    expect(plainPres[0].querySelector("code")?.className).toContain("language-ts");
    expect(plainPres[0].textContent).toContain("const count: number = 1;");
    expect(plainPres[1].querySelector("code")?.className).toContain("language-json");
    expect(plainPres[1].textContent).toContain('{"ok": true}');
    expect(plainPres[2].textContent).toContain("plain fence");
  });

  it("handles uppercase language tag and compact mode via ViewSections", async () => {
    const view: UIView = {
      sections: [
        {
          items: [
            {
              type: "markdown",
              text: "```MERMAID\nsequenceDiagram\n  A->>B: ping\n```",
            },
          ],
        },
      ],
    };

    await act(async () => {
      root.render(<ViewSections view={view} {...INERT} compact />);
    });

    await flushUntil(() => {
      expect(host.querySelector(".prose-compact [data-mermaid-diagram] svg[data-drawn]")).not.toBeNull();
    });
  });

  it("falls back to the source code block with error details when mermaid syntax is invalid", async () => {
    const md = "```mermaid\nINVALID diagram -->\n```";
    await act(async () => {
      root.render(<ViewMarkdown text={md} />);
    });

    // the plain summary shows; the parser's words are the Original fold, mounted when it opens
    await flushUntil(() => {
      expect(host.querySelector("[data-mermaid]")?.textContent).toContain("Syntax error");
    });
    const original = host.querySelector<HTMLButtonElement>("[data-mermaid] button[aria-expanded]")!;
    expect(original.getAttribute("aria-expanded")).toBe("false");
    act(() => original.click());
    expect(host.querySelector("[data-mermaid]")?.textContent).toContain("Parse error on line 2");

    expect(host.querySelector("[data-mermaid-diagram]")).toBeNull();
    expect(host.querySelector("[data-mermaid] pre code")?.textContent).toBe("INVALID diagram -->");
  });

  it("keeps MD_ALLOWED sanitization, https-only links, and GFM tables intact", async () => {
    const md = [
      "| Name | Status |",
      "| --- | --- |",
      "| Flow | Ready |",
      "",
      "[Safe](https://example.com/docs) and [Blocked](javascript:alert(1))",
      "",
      '<script>window.__xss = true;</script><img src="https://example.com/x.png" alt="no" />',
      "",
      "```mermaidjs",
      "not mermaid",
      "```",
    ].join("\n");

    await act(async () => {
      root.render(<ViewMarkdown text={md} />);
    });

    await flushUntil(() => expect(host.querySelector("table")).not.toBeNull());
    expect(host.querySelectorAll("tbody tr")).toHaveLength(1);
    expect(host.querySelector('a[href="https://example.com/docs"]')).not.toBeNull();
    expect(host.querySelector('a[href^="javascript:"]')).toBeNull();
    expect(host.querySelector("script")).toBeNull();
    expect(host.querySelector("img")).toBeNull();
    expect(host.querySelector("[data-mermaid]")).toBeNull();
    expect(host.querySelector("pre code.language-mermaidjs")?.textContent).toContain("not mermaid");
  });
});
