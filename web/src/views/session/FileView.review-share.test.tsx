// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { setToken } from "../../lib/api";
import { resetReviewsUnreadForTest } from "../../sharing/review-unread";
import type { FileContent } from "../../lib/files";
import { FileView } from "./files/FileView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.hoisted(() => {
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

const flush = async () => {
  for (let i = 0; i < 12; i++) {
    await act(async () => {
      await Promise.resolve();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
  }
};

const waitFor = async (predicate: () => boolean, timeoutMs = 3000) => {
  const deadline = Date.now() + timeoutMs;
  while (!predicate() && Date.now() < deadline) {
    await act(async () => {
      await Promise.resolve();
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
  }
  await flush();
};

function publishButton(rootEl: ParentNode): HTMLButtonElement | undefined {
  return [...rootEl.querySelectorAll("button")].find(
    (b) => b.getAttribute("aria-label") === t("review-sharing.action") || b.textContent?.trim() === t("review-sharing.action"),
  );
}

function jsonResp(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  setToken("synthetic-token");
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  setToken("");
  resetReviewsUnreadForTest();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  await initI18n("zh-Hans");
});

describe("FileView external review snapshot button", () => {
  it("shows the publish button for a loaded markdown file and opens ReviewShareDialog with dirName(full) as cwd", async () => {
    const mdPath = "/work/docs/product/blueprint.md";
    const mdText = "# Functional Blueprint\n\n![Architecture](diagrams/v3/arch.svg)\n";
    const assetRequests: Array<{ path: string | null; cwd: string | null }> = [];
    const postedBodies: Array<Record<string, unknown>> = [];

    const mdFile: FileContent = {
      path: mdPath,
      name: "blueprint.md",
      size: mdText.length,
      mime: "text/markdown",
      text: mdText,
      next: 0,
      revision: "r1",
      truncated: false,
      is_dir: false,
    };

    const svgBytes = new TextEncoder().encode('<svg xmlns="http://www.w3.org/2000/svg"><circle r="4"/></svg>');

    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input, init) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/machines/m1/file") {
          const p = u.searchParams.get("path");
          if (p === mdPath) return jsonResp(mdFile);
          if (p === "/work/docs/product/diagrams/v3/arch.svg") {
            return jsonResp({
              path: p,
              name: "arch.svg",
              size: svgBytes.length,
              mime: "image/svg+xml",
              text: '<svg xmlns="http://www.w3.org/2000/svg"><circle r="4"/></svg>',
              truncated: false,
              is_dir: false,
            });
          }
          return jsonResp({ error: "not_found", code: "not_found" }, 404);
        }
        if (u.pathname === "/api/v1/machines/m1/file/download") {
          assetRequests.push({
            path: u.searchParams.get("path"),
            cwd: u.searchParams.get("cwd"),
          });
          return new Response(svgBytes, { status: 200, headers: { "Content-Type": "image/svg+xml" } });
        }
        if (u.pathname === "/api/v1/review-shares" && (!init?.method || init.method === "GET")) return jsonResp({ reviews: [] });
        if (u.pathname === "/api/v1/review-shares" && init?.method === "POST") {
          const body = JSON.parse(String(init.body)) as Record<string, unknown>;
          postedBodies.push(body);
          return jsonResp(
            {
              review: {
                id: "rev-1",
                token_preview: "abcd…wxyz",
                title: body.title,
                has_passcode: false,
                locked: false,
                status: "active",
                expires_at: null,
                revoked_at: null,
                created_at: "2026-12-04T09:00:00Z",
                updated_at: "2026-12-04T09:00:00Z",
                comment_count: 0,
                asset_count: 1,
              },
              public_url: "/r/tok12345678901234567890123",
            },
            201,
          );
        }
        throw new Error(`unexpected fetch: ${u.pathname}${u.search}`);
      }),
    );

    await act(async () =>
      root.render(
        <FileView mid="m1" sid="s1" path={mdPath} cwd="/work/other-cwd" onClose={() => {}} onOpenPath={() => {}} />,
      ),
    );
    await flush();

    await waitFor(() => Boolean(publishButton(host)));

    const btn = publishButton(host);
    expect(btn).toBeTruthy();

    await act(async () => btn!.click());
    await waitFor(() => Boolean(document.body.querySelector('[role="dialog"]')));
    // Publish is the go-ahead (no checkbox); it can be pressed once the document's images are read.
    await waitFor(() => Boolean(document.body.querySelector('[role="dialog"] [data-testid="review-publish"]:not(:disabled)')));

    const dialog = document.body.querySelector('[role="dialog"]');
    expect(dialog).toBeTruthy();
    expect(dialog!.textContent).toContain(t("review-sharing.title"));
    expect(assetRequests).toContainEqual({
      path: "/work/docs/product/diagrams/v3/arch.svg",
      cwd: "/work/docs/product",
    });

    expect(dialog!.querySelector('input[type="checkbox"]')).toBeNull();

    const submit = [...dialog!.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.publish"),
    );
    expect(submit).toBeTruthy();
    await act(async () => submit!.click());
    await flush();

    expect(postedBodies).toHaveLength(1);
    expect(postedBodies[0]).toMatchObject({
      title: "Functional Blueprint",
      markdown: mdText,
      source_machine: "m1",
      source_session: "s1",
      source_item_id: mdPath,
      confirmed: true,
    });
    expect(postedBodies[0].assets).toEqual([
      expect.objectContaining({
        original_ref: "diagrams/v3/arch.svg",
        filename: "arch.svg",
        mime_type: "image/svg+xml",
      }),
    ]);

    const done = [...dialog!.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.done"),
    );
    expect(done).toBeTruthy();
    await act(async () => done!.click());
    await flush();
    expect(document.body.querySelector('[role="dialog"]')).toBeNull();
  });

  it("hides the publish button for non-markdown, whitespace-only, errored, and readOnly files", async () => {
    const cases: Array<{ path: string; cwd?: string; readOnly?: boolean; response: () => Response }> = [
      {
        path: "/work/src/app.ts",
        cwd: "/work",
        response: () =>
          jsonResp({
            path: "/work/src/app.ts",
            name: "app.ts",
            size: 20,
            mime: "text/typescript",
            text: "export const x = 1;\n",
            next: 0,
            revision: "r1",
            truncated: false,
            is_dir: false,
          } satisfies FileContent),
      },
      {
        path: "/work/docs/empty.md",
        cwd: "/work",
        response: () =>
          jsonResp({
            path: "/work/docs/empty.md",
            name: "empty.md",
            size: 3,
            mime: "text/markdown",
            text: "   \n",
            next: 0,
            revision: "r2",
            truncated: false,
            is_dir: false,
          } satisfies FileContent),
      },
      {
        path: "/work/docs/broken.md",
        cwd: "/work",
        response: () => jsonResp({ error: "read failed", code: "internal" }, 500),
      },
      {
        path: "/work/docs/shared.md",
        cwd: "/work",
        readOnly: true,
        response: () =>
          jsonResp({
            path: "/work/docs/shared.md",
            name: "shared.md",
            size: 16,
            mime: "text/markdown",
            text: "# Shared Notes\n",
            next: 0,
            revision: "r3",
            truncated: false,
            is_dir: false,
          } satisfies FileContent),
      },
    ];

    for (const c of cases) {
      vi.stubGlobal(
        "fetch",
        vi.fn<typeof fetch>(async () => c.response()),
      );
      await act(async () =>
        root.render(
          <FileView
            key={c.path}
            mid="m1"
            sid="s1"
            path={c.path}
            cwd={c.cwd}
            readOnly={c.readOnly}
            onClose={() => {}}
            onOpenPath={() => {}}
          />,
        ),
      );
      await flush();
      expect(publishButton(host), c.path).toBeUndefined();
    }
  });

  it("surfaces matching external review comments in FileView toolbar and inline banner", async () => {
    const mdPath = "/Users/g_developer/.persona/assistant/meridian-design/product/functional_blueprint_v3_1.md";
    const mdText = "# 功能蓝图 v3.1\n\n核心内容。\n";
    let seenCalls = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input, init) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/machines/m1/file") {
          return jsonResp({
            path: mdPath,
            name: "functional_blueprint_v3_1.md",
            size: mdText.length,
            mime: "text/markdown",
            text: mdText,
            next: 0,
            revision: "r1",
            truncated: false,
            is_dir: false,
          } satisfies FileContent);
        }
        if (u.pathname === "/api/v1/review-shares" && (!init?.method || init.method === "GET")) {
          return jsonResp({
            reviews: [
              {
                id: "f835",
                token_preview: "ZYE…NcQ",
                title: "功能蓝图 v3.1",
                source_machine: "m1",
                source_session: "",
                source_item_id: "",
                has_passcode: false,
                locked: false,
                status: "active",
                expires_at: null,
                revoked_at: null,
                created_at: "2026-12-05T02:23:02Z",
                updated_at: "2026-12-05T02:23:02Z",
                comment_count: 1,
                unread_comment_count: 1,
                asset_count: 0,
              },
            ],
          });
        }
        if (u.pathname === "/api/v1/review-shares/f835" && (!init?.method || init.method === "GET")) {
          return jsonResp({
            review: {
              id: "f835",
              token_preview: "ZYE…NcQ",
              title: "功能蓝图 v3.1",
              markdown: mdText,
              source_machine: "m1",
              has_passcode: false,
              locked: false,
              status: "active",
              expires_at: null,
              revoked_at: null,
              created_at: "2026-12-05T02:23:02Z",
              updated_at: "2026-12-05T02:23:02Z",
              comment_count: 1,
              unread_comment_count: 1,
              asset_count: 0,
            },
            assets: [],
            invites: [],
            section_titles: {
              "sec-2": "核心内容",
            },
            comments: [
              {
                id: "c-1",
                parent_id: null,
                section_key: "sec-2",
                author_name: "zyc",
                body: "排版需要优化",
                quote_text: "核心内容",
                created_at: "2026-12-05T10:25:00Z",
              },
            ],
          });
        }
        if (u.pathname === "/api/v1/review-shares/f835/seen" && init?.method === "POST") {
          seenCalls++;
          return jsonResp({ review: { id: "f835", unread_comment_count: 0 } });
        }
        return jsonResp({});
      }),
    );

    await act(async () =>
      root.render(
        <FileView mid="m1" sid="s1" path={mdPath} cwd="/work" onClose={() => {}} onOpenPath={() => {}} />,
      ),
    );
    await waitFor(() => Boolean(host.querySelector("[data-file-external-reviews]")));

    expect(host.querySelector("[data-file-external-unread]")?.textContent).toContain("1 unread");
    const toolbarBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) =>
      b.textContent?.includes(t("review-sharing.file_comments_action", { count: 1 })),
    );
    expect(toolbarBtn).toBeTruthy();

    const expandBtn = [...host.querySelectorAll<HTMLButtonElement>("[data-file-external-reviews] button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.file_banner_expand"),
    )!;
    await act(async () => expandBtn.click());
    await waitFor(() => Boolean(host.querySelector("[data-file-external-comment]")));

    const commentCard = host.querySelector("[data-file-external-comment]")!;
    expect(commentCard.textContent).toContain("zyc");
    expect(commentCard.textContent).toContain("核心内容");
    expect(commentCard.textContent).toContain("排版需要优化");
    expect(seenCalls).toBe(1);

    await act(async () => toolbarBtn!.click());
    await waitFor(() => Boolean(document.body.querySelector('[role="dialog"]')));
    expect(document.body.querySelector('[role="dialog"]')?.textContent).toContain("排版需要优化");
  });

  it("keeps the external review banner visible when opened at a line in source mode", async () => {
    const mdPath = "/work/docs/source-mode.md";
    const mdText = "# Source Doc\n\nLine 3 content\n";

    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/machines/m1/file") {
          return jsonResp({
            path: mdPath,
            name: "source-mode.md",
            size: mdText.length,
            mime: "text/markdown",
            text: mdText,
            next: 0,
            revision: "r1",
            truncated: false,
            is_dir: false,
          } satisfies FileContent);
        }
        if (u.pathname === "/api/v1/review-shares") {
          return jsonResp({
            reviews: [
              {
                id: "rev_src",
                token_preview: "abc…xyz",
                title: "Source Doc",
                source_machine: "m1",
                source_item_id: mdPath,
                has_passcode: false,
                locked: false,
                status: "active",
                expires_at: null,
                revoked_at: null,
                created_at: "2026-12-05T02:23:02Z",
                updated_at: "2026-12-05T02:23:02Z",
                comment_count: 2,
                unread_comment_count: 1,
                asset_count: 0,
              },
            ],
          });
        }
        return jsonResp({});
      }),
    );

    await act(async () =>
      root.render(
        <FileView mid="m1" sid="s1" path={mdPath} cwd="/work" line={3} onClose={() => {}} onOpenPath={() => {}} />,
      ),
    );
    await waitFor(() => Boolean(host.querySelector("[data-file-external-reviews]")));
    expect(host.querySelector('[data-testid="file-code"]')).toBeTruthy();
    expect(host.querySelector("[data-file-external-reviews]")?.textContent).toContain("2 external comment");
  });
});
