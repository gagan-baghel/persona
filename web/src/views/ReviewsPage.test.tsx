// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../i18n";
import { setToken } from "../lib/api";
import { storedPageDraft, storeDraft } from "../lib/drafts";
import { getContexts, removeContext } from "../lib/links";
import { reset as resetStore, getState } from "../lib/store";
import { rewriteReviewMarkdownAssets } from "../sharing/review-assets";
import { resetReviewsUnreadForTest } from "../sharing/review-unread";
import { ReviewsPage } from "./ReviewsPage";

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
  for (let i = 0; i < 10; i++) {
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

function jsonResp(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("zh-Hans");
  setToken("synthetic-token");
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
});

describe("ReviewsPage Review Center Workspace", () => {
  it("renders threads with recovered section labels, supports owner reply, resolution update, and ledger view", async () => {
    const replyRequests: Array<Record<string, unknown>> = [];
    const resolutionRequests: Array<Record<string, unknown>> = [];

    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input, init) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/review-shares" && (!init?.method || init.method === "GET")) {
          return jsonResp({
            reviews: [
              {
                id: "rev_1",
                token_preview: "ZYE…NcQ",
                title: "功能蓝图 v3.1",
                source_machine: "m1",
                source_session: "conv-md",
                source_item_id: "/docs/blueprint.md",
                has_passcode: false,
                locked: false,
                status: "active",
                expires_at: null,
                revoked_at: null,
                created_at: "2026-12-05T02:23:02Z",
                updated_at: "2026-12-05T02:23:02Z",
                comment_count: 1,
                unread_comment_count: 1,
                open_comment_count: 1,
                resolved_comment_count: 0,
                asset_count: 0,
              },
            ],
          });
        }
        if (u.pathname === "/api/v1/review-shares/rev_1" && (!init?.method || init.method === "GET")) {
          return jsonResp({
            review: {
              id: "rev_1",
              token_preview: "ZYE…NcQ",
              title: "功能蓝图 v3.1",
              markdown: "# 功能蓝图 v3.1\n\n## 七、平台硬底线\n\n仅保留收盘数据口径。\n",
              source_machine: "m1",
              source_session: "conv-md",
              source_item_id: "/docs/blueprint.md",
              has_passcode: false,
              locked: false,
              status: "active",
              expires_at: null,
              revoked_at: null,
              created_at: "2026-12-05T02:23:02Z",
              updated_at: "2026-12-05T02:23:02Z",
              comment_count: 1,
              unread_comment_count: 1,
              open_comment_count: 1,
              resolved_comment_count: 0,
              asset_count: 0,
            },
            assets: [],
            invites: [],
            section_titles: { "sec-2": "七、平台硬底线" },
            comments: [
              {
                id: "cmt_1",
                parent_id: null,
                section_key: "sec-99",
                section_label: "七、平台硬底线",
                author_name: "zyc",
                author_role: "reviewer",
                visibility: "public",
                resolution_status: "open",
                body: "我们应该只会记录收盘数据吧？",
                quote_text: "收盘数据口径",
                created_at: "2026-12-05T02:27:03Z",
              },
            ],
            events: [],
          });
        }
        if (u.pathname === "/api/v1/review-shares/rev_1/seen" && init?.method === "POST") {
          return jsonResp({ review: { id: "rev_1", unread_comment_count: 0 } });
        }
        if (u.pathname === "/api/v1/review-shares/rev_1/comments" && init?.method === "POST") {
          const parsed = JSON.parse(String(init.body)) as Record<string, unknown>;
          replyRequests.push(parsed);
          return jsonResp({
            comment: {
              id: "cmt_reply_1",
              parent_id: parsed.parent_id,
              section_key: parsed.section_key,
              author_name: "作者",
              author_role: "owner",
              visibility: parsed.visibility,
              body: parsed.body,
              created_at: "2026-12-05T03:00:00Z",
            },
          }, 201);
        }
        if (u.pathname === "/api/v1/review-shares/rev_1/comments/cmt_1/resolution" && init?.method === "PATCH") {
          const parsed = JSON.parse(String(init.body)) as Record<string, unknown>;
          resolutionRequests.push(parsed);
          return jsonResp({
            comment: {
              id: "cmt_1",
              parent_id: null,
              section_key: "sec-99",
              section_label: "七、平台硬底线",
              author_name: "zyc",
              author_role: "reviewer",
              visibility: "public",
              resolution_status: parsed.resolution_status,
              resolution_note: parsed.resolution_note,
              body: "我们应该只会记录收盘数据吧？",
              quote_text: "收盘数据口径",
              created_at: "2026-12-05T02:27:03Z",
            },
            event: {
              id: "ev_1",
              snapshot_id: "rev_1",
              comment_id: "cmt_1",
              actor_role: "owner",
              actor_name: "作者",
              event_kind: "status_change",
              from_status: "open",
              to_status: String(parsed.resolution_status),
              note: String(parsed.resolution_note ?? ""),
              created_at: "2026-12-05T03:01:00Z",
            },
          });
        }
        return jsonResp({});
      }),
    );

    await act(async () => root.render(<ReviewsPage selectedId="rev_1" onToggleSidebar={() => {}} />));
    await waitFor(() => Boolean(host.querySelector('[data-review-thread-id="cmt_1"]')));

    const thread = host.querySelector('[data-review-thread-id="cmt_1"]')!;
    expect(thread.textContent).toContain("七、平台硬底线");
    expect(thread.textContent).toContain("我们应该只会记录收盘数据吧？");

    const replyToggleBtn = [...thread.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.reply_action"),
    )!;
    await act(async () => replyToggleBtn.click());

    const replyBox = thread.querySelector("textarea")!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(replyBox, "已确认：全量采用收盘口径。");
      replyBox.dispatchEvent(new Event("input", { bubbles: true }));
      replyBox.dispatchEvent(new Event("change", { bubbles: true }));
    });
    const submitReply = [...thread.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.reply_submit"),
    )!;
    await act(async () => submitReply.click());
    await flush();

    expect(replyRequests).toHaveLength(1);
    expect(replyRequests[0].visibility).toBe("public");
    expect(thread.textContent).toContain("已确认：全量采用收盘口径。");

    const statusBtn = [...thread.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.status_label"),
    )!;
    await act(async () => statusBtn.click());

    const resolvedPillBtn = [...thread.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.status_resolved"),
    )!;
    await act(async () => resolvedPillBtn.click());

    const noteArea = thread.querySelector("textarea")!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(noteArea, "已在 7.1 节删除盘中轮询字样。");
      noteArea.dispatchEvent(new Event("input", { bubbles: true }));
      noteArea.dispatchEvent(new Event("change", { bubbles: true }));
    });

    const saveFixBtn = [...thread.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.save_resolution"),
    )!;
    await act(async () => saveFixBtn.click());
    await flush();

    expect(resolutionRequests).toHaveLength(1);
    expect(resolutionRequests[0].resolution_status).toBe("resolved");
    expect(resolutionRequests[0].resolution_note).toBe("已在 7.1 节删除盘中轮询字样。");

    const ledgerTab = [...host.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("修复记录"),
    )!;
    await act(async () => ledgerTab.click());
    await flush();
    expect(host.textContent).toContain("已在 7.1 节删除盘中轮询字样。");
  });

  it("rewrites embedded snapshot assets to owner asset URLs and routes handoff drafts to mainConversationMachine when source_session is empty", async () => {
    resetStore();
    Object.assign(getState(), {
      machines: [{ id: "m1" }, { id: "nas" }],
      assistant: {
        main: "main-nas",
        machine_id: "m1",
        main_machine_id: "nas",
        conversations: [{ session_id: "main-nas", machine_id: "nas", title: "Persona", assistant: true }],
      },
    });
    const clearKey = (k: string) => {
      storeDraft(k, "");
      for (const c of getContexts(k)) removeContext(k, c.id);
    };
    clearKey("nas/main-nas");
    clearKey("m1/main-nas");

    const md = [
      "# 架构评审",
      "",
      "![流程图](diagrams/v3_1/arch.png)",
      "",
      "```md",
      "![code-ignored](diagrams/v3_1/arch.png)",
      "```",
    ].join("\n");
    const rewritten = rewriteReviewMarkdownAssets(md, "rev_asset", [
      { id: "asset_1", original_ref: "diagrams/v3_1/arch.png", filename: "arch.png" },
    ]);
    expect(rewritten).toContain("/api/v1/review-shares/rev_asset/assets/asset_1)");
    expect(rewritten).not.toContain("token=");
    expect(rewritten).toContain("![code-ignored](diagrams/v3_1/arch.png)");

    const scrolled: string[] = [];
    const origScroll = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function () {
      scrolled.push(this.textContent ?? "");
    };

    try {
      vi.stubGlobal(
        "fetch",
        vi.fn<typeof fetch>(async (input, init) => {
          const u = new URL(String(input), "https://hub.invalid");
          if (u.pathname === "/api/v1/auth/url-sign") {
            const body = JSON.parse(String(init?.body ?? "{}")) as { urls?: string[] };
            return jsonResp({
              urls: (body.urls ?? []).map((x) => `${x}${x.includes("?") ? "&" : "?"}sig=v1.test`),
              expires_at: new Date(Date.now() + 300_000).toISOString(),
            });
          }
          if (u.pathname === "/api/v1/review-shares") {
            return jsonResp({ reviews: [] });
          }
          if (u.pathname === "/api/v1/review-shares/rev_asset") {
            return jsonResp({
              review: {
                id: "rev_asset",
                token_preview: "tok…123",
                title: "架构评审",
                markdown: "# 架构评审\n\n![流程图](diagrams/v3_1/arch.png)\n\n## 七、平台硬底线\n\n仅保留收盘口径。\n",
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
                unread_comment_count: 0,
                open_comment_count: 1,
                resolved_comment_count: 0,
                asset_count: 1,
              },
              assets: [{ id: "asset_1", original_ref: "diagrams/v3_1/arch.png", filename: "arch.png", mime_type: "image/png", size_bytes: 123 }],
              invites: [],
              section_titles: { "sec-2": "七、平台硬底线" },
              comments: [
                {
                  id: "cmt_asset",
                  parent_id: null,
                  section_key: "sec-2",
                  section_label: "七、平台硬底线",
                  author_name: "zyc",
                  author_role: "reviewer",
                  visibility: "public",
                  resolution_status: "open",
                  body: "请补充图示说明",
                  quote_text: "仅保留收盘口径。",
                  created_at: "2026-12-05T02:27:03Z",
                },
              ],
              events: [],
            });
          }
          if (u.pathname === "/api/v1/review-shares/rev_asset/comments/cmt_asset/resolution") {
            return jsonResp({
              comment: {
                id: "cmt_asset",
                parent_id: null,
                section_key: "sec-2",
                section_label: "七、平台硬底线",
                author_name: "zyc",
                author_role: "reviewer",
                visibility: "public",
                resolution_status: "in_progress",
                created_at: "2026-12-05T02:27:03Z",
              },
              event: {
                id: "ev_asset",
                snapshot_id: "rev_asset",
                comment_id: "cmt_asset",
                actor_role: "owner",
                actor_name: "作者",
                event_kind: "handoff_session",
                created_at: "2026-12-05T03:05:00Z",
              },
            });
          }
          return jsonResp({});
        }),
      );

      await act(async () => root.render(<ReviewsPage selectedId="rev_asset" onToggleSidebar={() => {}} />));
      await waitFor(() => Boolean(host.querySelector('img[src*="/api/v1/review-shares/rev_asset/assets/asset_1"]')));

      const img = host.querySelector<HTMLImageElement>('img[src*="/api/v1/review-shares/rev_asset/assets/asset_1"]')!;
      expect(img.src).toContain("sig=v1.test");
      expect(img.src).not.toContain("token=");

      const thread = host.querySelector('[data-review-thread-id="cmt_asset"]')!;
      const sectionBtn = [...thread.querySelectorAll("button")].find((b) =>
        b.textContent?.includes("七、平台硬底线"),
      )!;
      await act(async () => sectionBtn.click());
      expect(scrolled.some((s) => s.includes("仅保留收盘口径"))).toBe(true);

      const handoffBtn = [...thread.querySelectorAll("button")].find(
        (b) => b.textContent?.trim() === t("review-sharing.handoff_to_ai"),
      )!;
      await act(async () => handoffBtn.click());
      await flush();

      expect(getContexts("nas/main-nas")).toHaveLength(1);
      expect(getContexts("m1/main-nas")).toHaveLength(0);
    } finally {
      Element.prototype.scrollIntoView = origScroll;
      clearKey("nas/main-nas");
      resetStore();
    }
  });

  it("ignores stale detail responses on rapid snapshot switch and hides previous snapshot actions while loading", async () => {
    let resolveA!: (res: Response) => void;
    let resolveB!: (res: Response) => void;
    const seenCalls: string[] = [];

    const summaryA = {
      id: "rev_a",
      token_preview: "AAA…111",
      title: "Snapshot A",
      source_machine: "m1",
      source_session: "s1",
      source_item_id: "/a.md",
      has_passcode: false,
      locked: false,
      status: "active",
      expires_at: null,
      revoked_at: null,
      created_at: "2026-12-05T02:00:00Z",
      updated_at: "2026-12-05T02:00:00Z",
      comment_count: 0,
      unread_comment_count: 1,
      open_comment_count: 0,
      resolved_comment_count: 0,
      asset_count: 0,
    };
    const summaryB = {
      ...summaryA,
      id: "rev_b",
      token_preview: "BBB…222",
      title: "Snapshot B",
      source_item_id: "/b.md",
    };

    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input, init) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/review-shares" && (!init?.method || init.method === "GET")) {
          return jsonResp({ reviews: [summaryA, summaryB] });
        }
        if (u.pathname === "/api/v1/review-shares/rev_a" && (!init?.method || init.method === "GET")) {
          return new Promise<Response>((r) => {
            resolveA = r;
          });
        }
        if (u.pathname === "/api/v1/review-shares/rev_b" && (!init?.method || init.method === "GET")) {
          return new Promise<Response>((r) => {
            resolveB = r;
          });
        }
        if (u.pathname.endsWith("/seen") && init?.method === "POST") {
          seenCalls.push(u.pathname);
          return jsonResp({ review: { id: u.pathname.split("/")[4], unread_comment_count: 0 } });
        }
        return jsonResp({});
      }),
    );

    await act(async () => root.render(<ReviewsPage selectedId="rev_a" onToggleSidebar={() => {}} />));
    await waitFor(() => typeof resolveA === "function");
    await flush();

    // Switch immediately to B before A resolves
    await act(async () => root.render(<ReviewsPage selectedId="rev_b" onToggleSidebar={() => {}} />));
    await waitFor(() => typeof resolveB === "function");
    await flush();

    // While B is loading, stale A actions (revoke / lock) must not be mounted in the detail pane
    expect(host.textContent).not.toContain(t("review-sharing.revoke_btn"));
    expect(host.textContent).not.toContain("Doc A");

    // Resolve B first, then A arrives late out-of-order
    await act(async () => {
      resolveB(
        jsonResp({
          review: { ...summaryB, markdown: "# Doc B" },
          assets: [],
          invites: [],
          section_titles: {},
          comments: [],
          events: [],
        }),
      );
      await Promise.resolve();
    });
    await waitFor(() => host.textContent?.includes("Doc B") ?? false);

    await act(async () => {
      resolveA(
        jsonResp({
          review: { ...summaryA, markdown: "# Doc A" },
          assets: [],
          invites: [],
          section_titles: {},
          comments: [],
          events: [],
        }),
      );
      await Promise.resolve();
    });
    await flush();

    // Must still display Snapshot B (never overwritten by stale A) and never mark A seen
    expect(host.textContent).toContain("Doc B");
    expect(host.textContent).not.toContain("Doc A");
    expect(seenCalls).toEqual(["/api/v1/review-shares/rev_b/seen"]);
  });

  it("deduplicates same-snapshot comments by ID when a reply resolves after switching back to an already-refetched snapshot", async () => {
    let resolveReply!: (res: Response) => void;
    let detailFetchCount = 0;

    const summaryA = {
      id: "rev_same",
      token_preview: "SAM…111",
      title: "Same Snap",
      source_machine: "m1",
      source_session: "s1",
      source_item_id: "/same.md",
      has_passcode: false,
      locked: false,
      status: "active",
      expires_at: null,
      revoked_at: null,
      created_at: "2026-12-05T02:00:00Z",
      updated_at: "2026-12-05T02:00:00Z",
      comment_count: 1,
      unread_comment_count: 0,
      open_comment_count: 1,
      resolved_comment_count: 0,
      asset_count: 0,
    };
    const rootComment = {
      id: "c_root",
      snapshot_id: "rev_same",
      section_key: "sec-1",
      quote_text: "hello",
      body: "Original comment",
      author_name: "Alice",
      author_role: "reviewer",
      resolution_status: "open",
      created_at: "2026-12-05T02:01:00Z",
    };
    const replyComment = {
      id: "c_reply_late",
      snapshot_id: "rev_same",
      parent_id: "c_root",
      body: "Persisted reply body",
      author_name: "Owner",
      author_role: "owner",
      created_at: "2026-12-05T02:02:00Z",
    };
    const summaryB = { ...summaryA, id: "rev_other", title: "Other Snap", comment_count: 0, open_comment_count: 0 };

    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input, init) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/review-shares" && (!init?.method || init.method === "GET")) {
          return jsonResp({ reviews: [summaryA, summaryB] });
        }
        if (u.pathname === "/api/v1/review-shares/rev_same" && (!init?.method || init.method === "GET")) {
          detailFetchCount++;
          const alreadyLoadedReply = detailFetchCount >= 2;
          return jsonResp({
            review: { ...summaryA, markdown: "# Doc Same", comment_count: alreadyLoadedReply ? 2 : 1 },
            assets: [],
            invites: [],
            section_titles: { "sec-1": "Sec 1" },
            comments: alreadyLoadedReply ? [rootComment, replyComment] : [rootComment],
            events: [],
          });
        }
        if (u.pathname === "/api/v1/review-shares/rev_other" && (!init?.method || init.method === "GET")) {
          return jsonResp({
            review: { ...summaryB, markdown: "# Doc Other" },
            assets: [],
            invites: [],
            section_titles: {},
            comments: [],
            events: [],
          });
        }
        if (u.pathname === "/api/v1/review-shares/rev_same/comments" && init?.method === "POST") {
          return new Promise<Response>((r) => {
            resolveReply = r;
          });
        }
        if (u.pathname.endsWith("/seen") && init?.method === "POST") {
          return jsonResp({ review: { id: u.pathname.split("/")[4], unread_comment_count: 0 } });
        }
        return jsonResp({});
      }),
    );

    await act(async () => root.render(<ReviewsPage selectedId="rev_same" onToggleSidebar={() => {}} />));
    await waitFor(() => host.textContent?.includes("Original comment") ?? false);

    // Start a reply on rev_same without resolving yet
    const replyBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("review-sharing.reply_action"));
    expect(replyBtn).toBeTruthy();
    await act(async () => replyBtn!.click());
    const ta = host.querySelector("textarea") as HTMLTextAreaElement;
    expect(ta).toBeTruthy();
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set;
      setter?.call(ta, "Persisted reply body");
      ta.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const sendBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("review-sharing.reply_submit"));
    expect(sendBtn).toBeTruthy();
    await act(async () => sendBtn!.click());
    await waitFor(() => typeof resolveReply === "function");

    // Switch to another snapshot and back; GET rev_same already returns replyComment
    await act(async () => root.render(<ReviewsPage selectedId="rev_other" onToggleSidebar={() => {}} />));
    await waitFor(() => host.textContent?.includes("Doc Other") ?? false);
    await act(async () => root.render(<ReviewsPage selectedId="rev_same" onToggleSidebar={() => {}} />));
    await waitFor(() => host.textContent?.includes("Persisted reply body") ?? false);

    // Late POST response arrives for the already-fetched reply
    await act(async () => {
      resolveReply(jsonResp({ comment: replyComment }));
      await Promise.resolve();
    });
    await flush();

    const matches = host.textContent?.match(/Persisted reply body/g) ?? [];
    expect(matches).toHaveLength(1);
  });

  it("packages all unresolved review threads into one AI composer handoff and skips resolved ones", async () => {
    const resolutionCalls: Array<{ id: string; body: Record<string, unknown> }> = [];
    const summary = {
      id: "rev_batch",
      title: "Architecture Spec",
      status: "active",
      locked: false,
      source_machine: "m1",
      source_session: "sess_batch",
      source_item_id: "/tmp/spec.md",
      comment_count: 4,
      unread_comment_count: 2,
      open_comment_count: 2,
      created_at: "2026-12-07T01:00:00Z",
      expires_at: null,
    };
    const cOpen1 = {
      id: "c_open_1",
      parent_id: null,
      section_key: "sec-1",
      section_label: "一、核心原则",
      author_name: "Alice",
      author_role: "reviewer",
      visibility: "public",
      resolution_status: "open",
      body: "补充幂等说明",
      quote_text: "必须同时执行",
      created_at: "2026-12-07T01:01:00Z",
    };
    const cReply1 = {
      id: "c_rep_1",
      parent_id: "c_open_1",
      section_key: "sec-1",
      author_name: "Bob",
      author_role: "reviewer",
      visibility: "public",
      body: "需要补充重试举例",
      created_at: "2026-12-07T01:02:00Z",
    };
    const cProg2 = {
      id: "c_prog_2",
      parent_id: null,
      section_key: "sec-2",
      section_label: "二、风险清单",
      author_name: "Carol",
      author_role: "reviewer",
      visibility: "public",
      resolution_status: "in_progress",
      body: "明确月失控预演表阈值",
      created_at: "2026-12-07T01:03:00Z",
    };
    const cResolved = {
      id: "c_res_3",
      parent_id: null,
      section_key: "sec-3",
      section_label: "三、已解决",
      author_name: "Dave",
      author_role: "reviewer",
      visibility: "public",
      resolution_status: "resolved",
      body: "这条已解决不应打包",
      created_at: "2026-12-07T01:04:00Z",
    };

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const u = new URL(String(input), "http://localhost");
        if (u.pathname === "/api/v1/review-shares" && (!init?.method || init.method === "GET")) {
          return jsonResp({ reviews: [summary] });
        }
        if (u.pathname === "/api/v1/review-shares/rev_batch" && (!init?.method || init.method === "GET")) {
          return jsonResp({
            review: { ...summary, markdown: "# Architecture Spec" },
            assets: [],
            invites: [],
            section_titles: { "sec-1": "一、核心原则", "sec-2": "二、风险清单", "sec-3": "三、已解决" },
            comments: [cOpen1, cReply1, cProg2, cResolved],
            events: [],
          });
        }
        const m = u.pathname.match(/^\/api\/v1\/review-shares\/rev_batch\/comments\/([^/]+)\/resolution$/);
        if (m && init?.method === "PATCH") {
          const parsed = JSON.parse(String(init.body)) as Record<string, unknown>;
          resolutionCalls.push({ id: m[1], body: parsed });
          const orig = [cOpen1, cProg2].find((c) => c.id === m[1])!;
          return jsonResp({
            comment: { ...orig, resolution_status: parsed.resolution_status ?? orig.resolution_status },
            event: {
              id: `ev_${m[1]}`,
              snapshot_id: "rev_batch",
              comment_id: m[1],
              actor_role: "owner",
              actor_name: "作者",
              event_kind: "handoff_session",
              created_at: "2026-12-07T01:05:00Z",
            },
          });
        }
        return jsonResp({});
      }),
    );

    const draftKey = "m1/sess_batch";
    storeDraft(draftKey, "");
    for (const ctx of getContexts(draftKey)) removeContext(draftKey, ctx.id);

    await act(async () => root.render(<ReviewsPage selectedId="rev_batch" onToggleSidebar={() => {}} />));
    await waitFor(() => host.textContent?.includes(t("review-sharing.handoff_all_to_ai", { count: 2 })) ?? false);

    const batchBtn = [...host.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.handoff_all_to_ai", { count: 2 }),
    );
    expect(batchBtn).toBeTruthy();
    await act(async () => batchBtn!.click());
    await flush();

    expect(resolutionCalls.map((r) => r.id)).toEqual(["c_open_1", "c_prog_2"]);
    expect(resolutionCalls[0].body.resolution_status).toBe("in_progress");
    expect(resolutionCalls[1].body.resolution_status).toBeUndefined();

    const contexts = getContexts(draftKey);
    expect(contexts).toHaveLength(1);
    expect(contexts[0].text).toContain("补充幂等说明");
    expect(contexts[0].text).toContain("需要补充重试举例");
    expect(contexts[0].text).toContain("明确月失控预演表阈值");
    expect(contexts[0].text).not.toContain("这条已解决不应打包");
    expect(storedPageDraft(draftKey)).toContain("2");
  });
});
