// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest";
import { applyHighlight, loadHighlighter } from "./highlight";
import { createTranslator } from "./i18n";
import { renderMarkdown, safeHttpUrl } from "./markdown";

const t = createTranslator("en");

function renderHtmlHost(md: string, highlight = false): HTMLDivElement {
  const host = document.createElement("div");
  host.append(renderMarkdown(md, t, { highlight }));
  return host;
}

describe("public-share Markdown renderer", () => {
  it("renders GFM headings, inline formatting, CJK emphasis, lists, task lists, blockquotes, hr, tables, code, and links", () => {
    const md = [
      "# Heading One",
      "## 标题二",
      "### Subheading",
      "",
      "普通段落包含**加粗中文**、*斜体*、~~删除线~~、~14~16 ms 近似值、`inline_code` 与 [官方文档](https://example.test/docs)。",
      "",
      "紧邻中文标点（**单主机令牌桶**）和“**限流器**”也能正确加粗。",
      "",
      "> Quoted **insight** with `code`.",
      "",
      "---",
      "",
      "1. First item",
      "2. Second item",
      "   - Nested bullet A",
      "   - Nested bullet B",
      "",
      "- [x] Completed task",
      "- [ ] Open task",
      "",
      "| Strategy | Burst | Cost |",
      "| :--- | :---: | ---: |",
      "| Token bucket | High | `O(1)` |",
      "| Sliding log | Smooth | `O(N)` |",
      "",
      "```go",
      "package main",
      'func main() { println("hi") }',
      "```",
    ].join("\n");

    const host = renderHtmlHost(md);

    expect(host.querySelector("h1")?.textContent).toBe("Heading One");
    expect(host.querySelector("h2")?.textContent).toBe("标题二");
    expect(host.querySelector("h3")?.textContent).toBe("Subheading");

    const strongs = [...host.querySelectorAll("strong")].map((el) => el.textContent);
    expect(strongs).toContain("加粗中文");
    expect(strongs).toContain("单主机令牌桶");
    expect(strongs).toContain("限流器");
    expect(strongs).toContain("insight");

    expect(host.querySelector("em")?.textContent).toBe("斜体");
    expect(host.querySelectorAll("del").length).toBe(1);
    expect(host.querySelector("del")?.textContent).toBe("删除线");
    expect(host.textContent).toContain("~14~16 ms");

    expect(host.querySelector("blockquote")?.textContent).toContain("Quoted insight with code.");
    expect(host.querySelector("hr")).not.toBeNull();

    const ordered = host.querySelector("ol");
    expect(ordered).not.toBeNull();
    expect(ordered?.querySelector("ul li")?.textContent).toBe("Nested bullet A");

    const checkboxes = host.querySelectorAll<HTMLInputElement>("input[type='checkbox']");
    expect(checkboxes).toHaveLength(2);
    expect(checkboxes[0].checked).toBe(true);
    expect(checkboxes[0].disabled).toBe(true);
    expect(checkboxes[1].checked).toBe(false);
    expect(checkboxes[1].disabled).toBe(true);

    const tableWrap = host.querySelector(".md-table-wrap");
    expect(tableWrap).not.toBeNull();
    const headers = tableWrap!.querySelectorAll("thead th");
    expect([...headers].map((th) => th.textContent)).toEqual(["Strategy", "Burst", "Cost"]);
    expect(headers[0].className).toBe("md-align-left");
    expect(headers[1].className).toBe("md-align-center");
    expect(headers[2].className).toBe("md-align-right");
    expect(tableWrap!.querySelectorAll("tbody tr")).toHaveLength(2);

    const link = host.querySelector<HTMLAnchorElement>("a");
    expect(link?.href).toBe("https://example.test/docs");
    expect(link?.target).toBe("_blank");
    expect(link?.rel).toBe("noopener noreferrer nofollow ugc");

    const codeBlock = host.querySelector(".md-code-block");
    expect(codeBlock?.querySelector(".md-code-lang")?.textContent).toBe("go");
    expect(codeBlock?.querySelector(".md-code")?.textContent).toContain("package main");
    expect(codeBlock?.querySelector(".md-code-copy")?.textContent).toContain("Copy");

    // Zero inline style attributes anywhere (CSP style-src 'self' safe).
    expect(host.querySelector("[style]")).toBeNull();
  });

  it("copies fenced code block text via the copy button", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });

    const host = renderHtmlHost("```ts\nconst answer = 42;\n```");
    const btn = host.querySelector<HTMLButtonElement>(".md-code-copy")!;
    btn.click();
    await Promise.resolve();
    await Promise.resolve();

    expect(writeText).toHaveBeenCalledWith("const answer = 42;");
    expect(btn.classList.contains("is-copied")).toBe(true);
    expect(btn.textContent).toContain("Copied");
  });

  it("applies lowlight syntax highlighting into safe DOM spans", async () => {
    const host = renderHtmlHost("```go\npackage worker\nfunc Wait() error { return nil }\n```");
    const codeEl = host.querySelector<HTMLElement>(".md-code")!;
    const lowlight = await loadHighlighter();
    expect(applyHighlight(codeEl, lowlight, "go", codeEl.textContent ?? "")).toBe(true);
    expect(codeEl.classList.contains("hljs")).toBe(true);
    expect(codeEl.querySelector(".hljs-keyword")?.textContent).toBe("package");
    expect(codeEl.querySelector("[style]")).toBeNull();
  });

  it("keeps raw HTML inert and never executes scripts or loads images", () => {
    const hostile = [
      '<img src="https://evil.example/track.png" onerror="window.hit=1">',
      '<script>window.hit=2</script>',
      '<iframe src="https://evil.example"></iframe>',
      '<svg onload="window.hit=3"></svg>',
      '<a href="https://evil.example">raw html link</a>',
      "<b>raw bold</b>",
    ].join("\n\n");

    const host = renderHtmlHost(hostile);
    document.body.replaceChildren(host);

    expect(host.querySelector("img,script,iframe,svg,a,b")).toBeNull();
    expect(host.textContent).toContain("<script>window.hit=2</script>");
    expect((window as unknown as { hit?: number }).hit).toBeUndefined();
  });

  it("refuses javascript:, data:, vbscript:, file:, mailto:, and relative links", () => {
    expect(safeHttpUrl("https://example.test/path?q=1")).toBe("https://example.test/path?q=1");
    expect(safeHttpUrl("http://example.test")).toBe("http://example.test/");
    for (const bad of [
      "javascript:alert(1)",
      "JAVASCRIPT:alert(1)",
      "data:text/html,<script>alert(1)</script>",
      "vbscript:msgbox(1)",
      "file:///etc/passwd",
      "mailto:user@example.test",
      "/internal/admin",
      "//evil.example/path",
      "https://example.test/\u0000bad",
    ]) {
      expect(safeHttpUrl(bad)).toBeNull();
    }

    const md = [
      "[js](javascript:alert(1))",
      "[data](data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==)",
      "[vb](vbscript:msgbox(1))",
      "[mail](mailto:user@example.test)",
      "[rel](/admin)",
      "[ok](https://example.test/safe)",
    ].join(" ");

    const host = renderHtmlHost(md);
    const links = host.querySelectorAll<HTMLAnchorElement>("a");
    expect(links).toHaveLength(1);
    expect(links[0].href).toBe("https://example.test/safe");
    expect(links[0].rel).toBe("noopener noreferrer nofollow ugc");
    expect(links[0].target).toBe("_blank");
    expect(host.textContent).toContain("js");
    expect(host.textContent).toContain("data");
    expect(host.textContent).toContain("rel");
  });

  it("never renders remote or data images as <img>, showing http/https images as safe links", () => {
    const md = [
      "![Architecture diagram](https://example.test/diagram.png)",
      "![Inline payload](data:image/svg+xml;base64,PHN2Zy8+)",
      "![Script image](javascript:alert(1))",
      "![Ref img][pic]",
      "",
      "[pic]: https://example.test/ref.png",
    ].join("\n\n");

    const host = renderHtmlHost(md);
    expect(host.querySelector("img")).toBeNull();
    const links = [...host.querySelectorAll<HTMLAnchorElement>("a.md-image-link")];
    expect(links).toHaveLength(2);
    expect(links[0].href).toBe("https://example.test/diagram.png");
    expect(links[0].textContent).toContain("Architecture diagram");
    expect(links[0].target).toBe("_blank");
    expect(links[0].rel).toBe("noopener noreferrer nofollow ugc");
    expect(links[1].href).toBe("https://example.test/ref.png");
    expect(host.textContent).toContain("Inline payload");
    expect(host.textContent).toContain("Script image");
  });

  it("marks long text table columns with md-col-text while keeping short columns compact", () => {
    const md = [
      "| Date | Item | Qty | Amount | Notes |",
      "| --- | --- | ---: | ---: | --- |",
      "| 2026-11-12 | Layout | 1 | $4,200 | On mobile screens, long note text needs a minimum column width so the table scrolls horizontally instead of squeezing vertically. |",
    ].join("\n");
    const host = renderHtmlHost(md);
    const headers = [...host.querySelectorAll("thead th")];
    const cells = [...host.querySelectorAll("tbody td")];
    expect(headers[0].classList.contains("md-col-text")).toBe(false);
    expect(headers[4].classList.contains("md-col-text")).toBe(true);
    expect(cells[4].classList.contains("md-col-text")).toBe(true);
    expect(host.querySelector("[style]")).toBeNull();
  });

  it("adds md-ol-wide when ordered lists reach three-digit markers", () => {
    const shortList = renderHtmlHost("1. One\n2. Two\n3. Three");
    expect(shortList.querySelector("ol")?.classList.contains("md-ol-wide")).toBe(false);

    const wideList = renderHtmlHost("99. Ninety-nine\n100. One hundred");
    expect(wideList.querySelector("ol")?.classList.contains("md-ol-wide")).toBe(true);
  });
});
