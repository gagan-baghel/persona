// @vitest-environment jsdom
/// <reference types="node" />
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../i18n";
import { setToken } from "../lib/api";
import type { FileContent } from "../lib/files";
import { closePanel, getPanel } from "../lib/panel";
import { Toasts } from "./atoms";
import { Markdown, MarkdownReviewPopover } from "./Markdown";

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
  await act(async () => {
    await vi.dynamicImportSettled();
  });
  for (let i = 0; i < 8; i++) {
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
      await vi.dynamicImportSettled();
      await Promise.resolve();
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
  }
  await flush();
};

function jsonResp(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
}

function popoverEl(): HTMLElement | null {
  return document.body.querySelector<HTMLElement>("[data-markdown-review-popover]");
}

function publishButton(): HTMLButtonElement | undefined {
  const pop = popoverEl();
  if (!pop) return undefined;
  return [...pop.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("review-sharing.action"));
}

function dialogTitleInput(): HTMLInputElement | null {
  return document.body.querySelector<HTMLInputElement>('[role="dialog"] input[data-review-title-input]');
}

async function pointer(
  el: Element,
  type: "pointerover" | "pointerout",
  pointerType = "mouse",
  relatedTarget: EventTarget | null = document.body,
) {
  await act(async () => {
    el.dispatchEvent(new PointerEvent(type, { bubbles: true, pointerType, relatedTarget }));
  });
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  setToken("synthetic-token");
  closePanel();
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  for (const btn of [...document.body.querySelectorAll<HTMLButtonElement>(`[aria-live="polite"] button[aria-label="${t("ui-atoms.close")}"]`)]) {
    act(() => btn.click());
  }
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  closePanel();
  setToken("");
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  await initI18n("zh-Hans");
});

describe("Markdown file link hover review popover", () => {
  it("keeps heavy review modules out of Markdown.tsx static imports", () => {
    const src = readFileSync(join(__dirname, "Markdown.tsx"), "utf8");
    expect(src).not.toMatch(/ReviewShareDialog|review-assets|review-client/);
    expect(src).toMatch(/lazyOverlay\(\(\) => import\("\.\/MarkdownReviewPopover"\)\.then\(\(m\) => m\.MarkdownReviewPopover\)\)/);
  });

  it("does not open the review hover popover for non-markdown, readOnly, web, or machine-less links", async () => {
    expect(MarkdownReviewPopover.ready()).toBe(false);
    await act(async () =>
      root.render(
        <>
          <Markdown
            text={[
              "[Image](diagrams/arch.png)",
              "[Source](src/app.ts)",
              "[Web Doc](https://example.com/report.md)",
            ].join(" · ")}
            mid="m1"
            cwd="/work"
          />
          <Markdown text="[ReadOnly Doc](/work/docs/read-only.md)" mid="m1" cwd="/work" readOnly />
          <Markdown text="[NoMachine Doc](./local.md)" />
        </>,
      ),
    );
    await flush();

    const links = [...host.querySelectorAll<HTMLAnchorElement>("a")];
    expect(links).toHaveLength(5);
    for (const link of links) {
      await pointer(link, "pointerover");
      await act(async () => link.focus());
      await flush();
      expect(popoverEl()).toBeNull();
    }
    expect(MarkdownReviewPopover.ready()).toBe(false);
  });

  it("shows the hover popover with path and publish button, suppresses native title while open, and stays open across link->popover hover", async () => {
    const mdPath = "/Users/g_developer/.persona/assistant/meridian-design/product/functional_blueprint_v3_1.md";
    await act(async () =>
      root.render(
        <Markdown
          text={`[Blueprint](${mdPath} "Native Tooltip")`}
          mid="m1"
          cwd="/Users/g_developer/.persona/assistant/meridian-design"
        />,
      ),
    );
    await flush();

    const link = host.querySelector<HTMLAnchorElement>("a")!;
    expect(link).toBeTruthy();
    expect(link.getAttribute("data-path")).toBe(mdPath);
    expect(link.getAttribute("title")).toBe("Native Tooltip");

    await pointer(link, "pointerover");
    await waitFor(() => Boolean(popoverEl()));

    const pop = popoverEl()!;
    expect(pop.getAttribute("role")).toBe("dialog");
    expect(pop.querySelector("[data-markdown-review-path]")?.textContent).toBe(mdPath);
    expect(publishButton()).toBeTruthy();
    // Native browser title tooltip is suppressed while the interactive popover is open.
    expect(link.getAttribute("title")).toBeNull();

    // Moving cursor from <a> into the popover within the 150ms grace window keeps it open.
    vi.useFakeTimers();
    await pointer(link, "pointerout", "mouse", pop);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(80);
    });
    await pointer(pop, "pointerover", "mouse", link);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(400);
    });
    expect(popoverEl()).not.toBeNull();

    // Moving cursor out of the popover closes it after the 150ms grace window.
    await pointer(pop, "pointerout", "mouse", document.body);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(200);
    });
    expect(popoverEl()).toBeNull();
    expect(link.getAttribute("title")).toBe("Native Tooltip");
  });

  it("supports keyboard focus + Escape dismissal and leaves touch taps unintercepted", async () => {
    const mdPath = "/work/docs/plan.markdown";
    await act(async () =>
      root.render(<Markdown text="[Plan](./docs/plan.markdown)" mid="m1" cwd="/work" />),
    );
    await flush();

    const link = host.querySelector<HTMLAnchorElement>("a")!;

    // Touch pointer does not trigger the hover popover.
    await pointer(link, "pointerover", "touch");
    await flush();
    expect(popoverEl()).toBeNull();

    // Touch tap opens the file panel normally.
    await act(async () => {
      link.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, pointerType: "touch" }));
      link.focus();
      link.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
    });
    await flush();
    expect(popoverEl()).toBeNull();
    expect(getPanel()).toEqual({ kind: "file", mid: "m1", path: mdPath, cwd: "/work" });
    closePanel();

    // Move focus away first so subsequent link.focus() fires a focus event.
    await act(async () => link.blur());
    await act(async () => link.focus());
    await waitFor(() => Boolean(popoverEl()));
    expect(popoverEl()!.textContent).toContain(mdPath);

    await act(async () => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    await flush();
    expect(popoverEl()).toBeNull();
  });

  it("fetches the markdown file on click and opens ReviewShareDialog with dirName(path) as cwd, mid, and fileName(path) as defaultTitle", async () => {
    const mdPath = "/Users/g_developer/.persona/assistant/meridian-design/product/functional_blueprint_v3_1.md";
    const mdBody = "# Functional Blueprint\n\n![Diagram](diagrams/v3_1/flow.svg)\n";
    const fileReadRequests: string[] = [];
    const assetRequests: Array<{ path: string | null; cwd: string | null }> = [];
    const postedBodies: Array<Record<string, unknown>> = [];
    const svgBytes = new TextEncoder().encode('<svg xmlns="http://www.w3.org/2000/svg"><rect width="4" height="4"/></svg>');

    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input, init) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/machines/m1/file") {
          const p = u.searchParams.get("path");
          if (p === mdPath) {
            fileReadRequests.push(u.pathname + u.search);
            return jsonResp({
              path: mdPath,
              name: "functional_blueprint_v3_1.md",
              size: mdBody.length,
              mime: "text/markdown",
              text: mdBody,
              next: 0,
              revision: "rev-1",
              truncated: false,
              is_dir: false,
            } satisfies FileContent);
          }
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
        <Markdown
          text={`See [Blueprint](${mdPath})`}
          mid="m1"
          cwd="/work/unrelated-session-cwd"
        />,
      ),
    );
    await flush();

    const link = host.querySelector<HTMLAnchorElement>("a")!;
    await pointer(link, "pointerover");
    await waitFor(() => Boolean(publishButton()));

    await act(async () => publishButton()!.click());
    await waitFor(() => Boolean(dialogTitleInput()));
    // Publish is the go-ahead (no checkbox); it can be pressed once the document's images are read.
    await waitFor(() => Boolean(document.body.querySelector('[role="dialog"] [data-testid="review-publish"]:not(:disabled)')));

    expect(fileReadRequests).toHaveLength(1);
    const dialog = document.body.querySelector('[role="dialog"]')!;
    expect(dialog.textContent).toContain(t("review-sharing.title"));
    // Hover popover closes once dialog opens.
    expect(popoverEl()).toBeNull();
    expect(dialogTitleInput()!.value).toBe("Functional Blueprint");

    // Relative assets resolve using cwd = dirName(path), not the chat's session cwd.
    expect(assetRequests).toContainEqual({
      path: "/Users/g_developer/.persona/assistant/meridian-design/product/diagrams/v3_1/flow.svg",
      cwd: "/Users/g_developer/.persona/assistant/meridian-design/product",
    });

    // Publish to verify source_machine and markdown payload.
    expect(dialog.querySelector('input[type="checkbox"]')).toBeNull();
    const submit = [...dialog.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("review-sharing.publish"))!;
    await act(async () => submit.click());
    await flush();

    expect(postedBodies).toHaveLength(1);
    expect(postedBodies[0]).toMatchObject({
      title: "Functional Blueprint",
      markdown: mdBody,
      source_machine: "m1",
      confirmed: true,
    });
    expect(postedBodies[0].assets).toEqual([
      expect.objectContaining({
        original_ref: "diagrams/v3_1/flow.svg",
        filename: "flow.svg",
        mime_type: "image/svg+xml",
      }),
    ]);

    // Also verify MarkdownReviewPopover explicitly passes defaultTitle: fileName(path).
    const popoverSrc = readFileSync(join(__dirname, "MarkdownReviewPopover.tsx"), "utf8");
    expect(popoverSrc).toContain("cwd: dirName(path) || cwd");
    expect(popoverSrc).toContain("defaultTitle: fileName(path)");
  });

  it("shows an error toast and resets busy state when reading fails or returns empty markdown", async () => {
    const mdPath = "/work/docs/broken.md";
    let mode: "error" | "empty" | "ok" = "error";

    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/machines/m1/file") {
          if (mode === "error") return jsonResp({ error: "not_found", code: "not_found" }, 404);
          if (mode === "empty") {
            return jsonResp({
              path: mdPath,
              name: "broken.md",
              size: 3,
              mime: "text/markdown",
              text: "   \n",
              next: 0,
              revision: "rev-2",
              truncated: false,
              is_dir: false,
            } satisfies FileContent);
          }
          return jsonResp({
            path: mdPath,
            name: "broken.md",
            size: 10,
            mime: "text/markdown",
            text: "# Recovered",
            next: 0,
            revision: "rev-3",
            truncated: false,
            is_dir: false,
          } satisfies FileContent);
        }
        throw new Error(`unexpected fetch: ${u.pathname}`);
      }),
    );

    await act(async () =>
      root.render(
        <>
          <Markdown text={`[Broken](${mdPath})`} mid="m1" cwd="/work" />
          <Toasts />
        </>,
      ),
    );
    await flush();

    await pointer(host.querySelector("a")!, "pointerover");
    await waitFor(() => Boolean(publishButton()));

    // 1. Failed file read -> error toast, dialog stays closed, button becomes clickable again.
    await act(async () => publishButton()!.click());
    await waitFor(() => Boolean(document.body.querySelector('[aria-live="polite"]')?.textContent?.trim()));
    expect(document.body.querySelector('[aria-live="polite"]')!.textContent).toContain("404");
    expect(publishButton()!.disabled).toBe(false);
    expect(dialogTitleInput()).toBeNull();

    // 2. Empty markdown -> error toast, dialog stays closed, button resets.
    mode = "empty";
    await act(async () => publishButton()!.click());
    await waitFor(() => Boolean(document.body.querySelector('[aria-live="polite"]')?.textContent?.includes(t("session-files-fileview.empty_file"))));
    expect(document.body.querySelector('[aria-live="polite"]')!.textContent).toContain(t("session-files-fileview.empty_file"));
    expect(publishButton()!.disabled).toBe(false);
    expect(dialogTitleInput()).toBeNull();

    // 3. Subsequent retry succeeds cleanly.
    mode = "ok";
    await act(async () => publishButton()!.click());
    await waitFor(() => Boolean(dialogTitleInput()));
    expect(dialogTitleInput()!.value).toBe("Recovered");
  });
});
