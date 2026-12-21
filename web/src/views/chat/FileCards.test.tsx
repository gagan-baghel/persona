// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "../../lib/api";
import type { PathStat } from "../../lib/path-presence";
import { resetSignedURLCache } from "../../lib/url-sign";
import { mockUrlSignFetch } from "../../test/url-sign-fixture";
import { DocumentCards, FileCards, ReplyFiles } from "./FileCards";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;

const stats: Record<string, PathStat> = {
  "/w/报告.docx": { kind: "file", size: 2048 },
  "/w/slides.pptx": { kind: "file", size: 4096 },
  "/w/run.csv": { kind: "file", size: 10 },
  "/w/gone.pdf": { kind: "missing" },
};
vi.mock("../../lib/path-presence", async (orig) => ({
  ...(await orig<typeof import("../../lib/path-presence")>()),
  usePathLinks: () => ({ stat: (p: string) => stats[p], key: "k" }),
}));

describe("documents an answer names (iOS DocumentCards)", () => {
  beforeEach(() => {
    resetSignedURLCache();
    setToken("tok");
    vi.stubGlobal("fetch", mockUrlSignFetch());
  });
  afterEach(() => {
    resetSignedURLCache();
    vi.unstubAllGlobals();
  });

  it("draws each as a card with its first page from file/thumb, its name and what it is", async () => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    try {
      await act(async () => root.render(<DocumentCards files={[{ kind: "file", path: "/w/报告.docx", name: "报告.docx" }]} mid="m1" cwd="/w" />));
      for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
      expect(host.querySelector('[data-testid="document-card"]')).not.toBeNull();
      const src = host.querySelector("img")?.getAttribute("src") ?? "";
      expect(src).toMatch(/^\/api\/v1\/machines\/m1\/file\/thumb\?path=%2Fw%2F%E6%8A%A5%E5%91%8A\.docx&cwd=%2Fw&size=128.*&sig=v1\.test$/);
      expect(src).not.toContain("token=");
      expect(host.textContent).toContain("报告.docx");
      expect(host.textContent).toContain("Word 文档");
      expect(host.querySelector('[title="/w/报告.docx"]')).not.toBeNull();
    } finally {
      act(() => root.unmount());
      host.remove();
    }
  });

  it("folds the files that are there into one row (#25541) and leaves out the missing", () => {
    const html = renderToStaticMarkup(<ReplyFiles text={"写好了 `/w/报告.docx`、`/w/slides.pptx`，日志在 `/w/run.csv`，`/w/gone.pdf` 还没生成"} mid="m1" cwd="/w" />);
    expect(html).toContain('data-testid="reply-files-fold"');
    expect(html).toContain("3 个文件");
    expect(html).not.toContain('data-testid="document-card"');
    expect(html).not.toContain("gone.pdf");
  });

  it("shows a lone document as its card, with no fold", () => {
    const html = renderToStaticMarkup(<ReplyFiles text={"写好了 `/w/slides.pptx`"} mid="m1" cwd="/w" />);
    expect(html.match(/data-testid="document-card"/g)).toHaveLength(1);
    expect(html).toContain("PowerPoint 演示文稿");
    expect(html).not.toContain('data-testid="reply-files-fold"');
  });
});

describe("files sent with your message (#8361, iOS AttachedFileCards)", () => {
  beforeEach(() => setToken("tok"));
  const files = (n: number) => Array.from({ length: n }, (_, i) => ({ kind: "file", path: `/u/${i + 1}.pdf`, name: `${i + 1}.pdf`, size: 10 }));

  it("shows four or fewer whole", () => {
    const html = renderToStaticMarkup(<FileCards files={files(4)} mid="m1" />);
    expect(html.match(/4\.pdf/g)).toBeTruthy();
    expect(html).not.toContain('data-testid="file-cards-more"');
  });

  it("folds more than four to three and a row for the rest", () => {
    const html = renderToStaticMarkup(<FileCards files={files(8)} mid="m1" />);
    expect(html).toContain("3.pdf");
    expect(html).not.toContain("4.pdf");
    expect(html).toMatch(/text-accent-ink[^>]*data-testid="file-cards-more"/);
    expect(html).toContain('data-testid="file-cards-more"');
    expect(html).toContain("还有 5 个文件");
    expect(html).toContain('aria-expanded="false"');
  });

  it("does not fold an answer's files", () => {
    const html = renderToStaticMarkup(<FileCards files={files(8)} mid="m1" align="start" />);
    expect(html).toContain("8.pdf");
    expect(html).not.toContain('data-testid="file-cards-more"');
  });
});
