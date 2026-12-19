// @vitest-environment jsdom
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { setToken } from "../lib/api";
import type { Session } from "../lib/types";
import { loadMarkdown } from "../ui/MarkdownOnDemand";
import { SharesClient } from "./client";
import { SharingModel } from "./model";
import SharingDialog, { formatTimeRange, PlainMessage, selectedCount, sharingError } from "./SharingDialog";
import type { ShareMetadata } from "./types";
const response = (data: unknown, status = 200) => new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
const now = () => new Date(Date.now() + 600000).toISOString();
const share = (patch: Partial<ShareMetadata> = {}): ShareMetadata => ({ share_id: "share-1", revision: 1, content_version: 1, selection: { mode: "all", count: 101 }, include_future: false, show_tools: false, created_at: new Date().toISOString(), updated_at: new Date().toISOString(), expires_at: now(), status: "active", publication_status: "frozen", pause_reason: null, ...patch });
function setup(fetch: typeof globalThis.fetch) { vi.stubGlobal("fetch", fetch); const client = new SharesClient("assistant-synthetic", "computer-synthetic", "session-synthetic", () => true); return new SharingModel(client, () => {}); }
beforeAll(() => loadMarkdown());
beforeEach(() => setToken("synthetic-credential-a"));
afterEach(() => { vi.unstubAllGlobals(); setToken(""); localStorage.removeItem("persona.share.open_at"); });
describe("sharing uses the frozen HTTP contract", () => {
  it("pins explicit authority, never retries creation, and fences credential A/B/A", async () => {
    let finish!: (res: Response) => void; let current = true;
    const fetch = vi.fn<typeof globalThis.fetch>(() => new Promise((resolve) => { finish = resolve; })); vi.stubGlobal("fetch", fetch);
    const client = new SharesClient("assistant-synthetic", "computer-synthetic", "session-synthetic", () => current);
    const list = client.list(); const init = fetch.mock.calls[0][1]!;
    expect(init).toMatchObject({ credentials: "omit", cache: "no-store", redirect: "error" });
    expect(init.headers).toMatchObject({ Authorization: "Bearer synthetic-credential-a", "X-Persona-Manager": "assistant-synthetic" });
    setToken("synthetic-credential-b"); setToken("synthetic-credential-a"); finish(response({ shares: [] })); await expect(list).rejects.toMatchObject({ code: "scope_changed" });
    current = false; await expect(client.list()).rejects.toMatchObject({ code: "scope_changed" }); expect(fetch).toHaveBeenCalledTimes(1); client.dispose();
  });
  it("uses the existing CSPRNG UUID fallback when an HTTP app has no crypto.randomUUID", async () => {
    const real = crypto; vi.stubGlobal("crypto", { getRandomValues: (a: Uint8Array) => real.getRandomValues(a) });
    const fetch = vi.fn<typeof globalThis.fetch>(async () => response({ share: share(), public_url: `https://share.example.test/share/${"A".repeat(64)}` })); vi.stubGlobal("fetch", fetch);
    const client = new SharesClient("assistant-synthetic", "computer-synthetic", "session-synthetic", () => true);
    await client.create({ snapshot_id: "snapshot-1", snapshot_version: "version-1", selection: { mode: "all" }, include_future: false, show_tools: false, expires_in_days: 3 }, { sensitive_content: true, policy_version: 1, preview_id: "preview" });
    expect(JSON.parse(String(fetch.mock.calls[0][1]?.body)).client_request_id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/); client.dispose();
  });
  it("renders safe Markdown in share previews: GFM features work, raw HTML stays text, only http/https links, no remote images", async () => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    await initI18n("en");
    const sampleMarkdown = [
      "## Heading",
      "",
      "Some **bold**, *italic*, and `inlineCode`.",
      "",
      "- list item one",
      "- list item two",
      "",
      "> quoted line",
      "",
      "| Col A | Col B |",
      "| --- | --- |",
      "| val1 | val2 |",
      "",
      "```ts",
      "const x = 1;",
      "```",
      "",
      "[Safe HTTPS](https://example.test/docs) [Safe HTTP](http://example.test/info)",
      "[Bad JS](javascript:alert(1)) [Bad Mail](mailto:user@example.test) [Bad App](persona://session/m/s) [Bad Rel](/etc/passwd)",
      "![Remote tracker](https://tracker.example.test/pixel.png)",
      "<script>window.__xss=1</script><img src=x onerror=alert(1)><b>rawHtml</b>",
    ].join("\n");

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    try {
      await act(async () => root.render(createElement(PlainMessage, { message: { message_id: "md-1", role: "assistant", text: sampleMarkdown } })));
      for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });

      expect(host.querySelector("h2")?.textContent).toBe("Heading");
      expect(host.querySelector("strong")?.textContent).toBe("bold");
      expect(host.querySelector("em")?.textContent).toBe("italic");
      expect([...host.querySelectorAll("code")].some((el) => el.textContent === "inlineCode")).toBe(true);
      expect(host.querySelector("pre code")?.textContent).toContain("const x = 1;");
      expect(host.querySelectorAll("ul li").length).toBe(2);
      expect(host.querySelector("blockquote")?.textContent).toContain("quoted line");
      expect(host.querySelectorAll("table td").length).toBe(2);

      // Only http/https links render as <a>.
      const links = [...host.querySelectorAll("a")].map((a) => a.getAttribute("href"));
      expect(links).toEqual(["https://example.test/docs", "http://example.test/info"]);
      for (const a of host.querySelectorAll("a")) {
        expect(a.getAttribute("rel")).toContain("noopener");
      }

      // No remote images or raw HTML elements rendered.
      expect(host.querySelectorAll("img").length).toBe(0);
      expect(host.querySelectorAll("script").length).toBe(0);
      expect(host.querySelectorAll("b").length).toBe(0);
      expect(host.textContent).toContain("[Remote tracker]");
      expect(host.textContent).toContain("Bad JS");
      expect(host.textContent).toContain("Bad Mail");
      expect(host.textContent).toContain("Bad App");
      expect(host.textContent).toContain("<script>");
    } finally {
      await act(async () => root.unmount());
      host.remove();
      await initI18n("zh-Hans");
    }
  });

  it("labels preview assistant messages with the Persona name or the generic Agent word by kind", async () => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    await initI18n("en");
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const message = { message_id: "p-1", role: "assistant" as const, text: "I use seed-lite." };
    try {
      await act(async () => root.render(createElement(PlainMessage, { message, kind: "assistant" })));
      expect(host.querySelector(".share-label")?.textContent).toBe("Persona");
      await act(async () => root.render(createElement(PlainMessage, { message, kind: "assistant", assistantName: "Nova" })));
      expect(host.querySelector(".share-label")?.textContent).toBe("Nova");
      await act(async () => root.render(createElement(PlainMessage, { message, kind: "agent" })));
      expect(host.querySelector(".share-label")?.textContent).toBe("Agent");
    } finally {
      await act(async () => root.unmount());
      host.remove();
      await initI18n("zh-Hans");
    }
  });

  it("renders only non-empty tool results in the authenticated share preview", async () => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    await initI18n("en");
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const message = {
      message_id: "exec-1",
      role: "assistant" as const,
      text: "Done.",
      execution: [
        // Completed Codex MCP call whose result had no publishable text: the
        // server records empty/whitespace-only result entries (completed-empty marker).
        { kind: "tool" as const, tool_id: "t-image", name: "mcp__example__frame", arguments: "{}", results: [{ text: "" }, { text: "\n" }] },
        { kind: "tool" as const, tool_id: "t-ok", name: "Bash", arguments: '{"command":"echo ok"}', results: [{ text: "ok output" }] },
        // Genuinely pending call with no result record.
        { kind: "tool" as const, tool_id: "t-pending", name: "Bash", arguments: '{"command":"sleep"}' },
      ],
    };
    try {
      await act(async () => root.render(createElement(PlainMessage, { message })));
      // The work disclosure is folded and mounts its panel on click.
      const toggle = host.querySelector<HTMLButtonElement>(".share-work button");
      expect(toggle).not.toBeNull();
      await act(async () => { toggle?.click(); await Promise.resolve(); });
      for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });

      const pres = [...host.querySelectorAll("pre")].map((el) => el.textContent ?? "");
      expect(pres).toContain("ok output");
      // Empty and whitespace-only marker results (and the pending call) must not
      // produce an empty/blank result block; the preview filters with trim().
      expect(pres.some((text) => text.trim().length === 0)).toBe(false);
      expect(host.textContent).toContain("mcp__example__frame");
      expect(host.textContent).toContain("ok output");
    } finally {
      await act(async () => root.unmount());
      host.remove();
      await initI18n("zh-Hans");
    }
  });

  it.each([
    { lang: "en", kind: "agent", message: "Couldn't retrieve a copy of this link. Your previously shared links were kept." },
    { lang: "zh-Hans", kind: "assistant", message: "无法取回这个链接。此前分享的链接已保留。" },
    { lang: "ja", kind: "agent", message: "このリンクを取得できませんでした。共有済みのリンクは保持されています。" },
  ] as const)("explains a link recovery conflict in $lang", async ({ lang, kind, message }) => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    await initI18n(lang);
    const session = { machine_id: "computer-synthetic", session_id: "session-synthetic", manager: "assistant-synthetic" } as Session;
    const issuePath = `/api/v1/${kind}-shares/share-1/link`;
    let errorCode = "share_link_unrecoverable";
    const fetch = vi.fn<typeof globalThis.fetch>(async (url, init) => {
      if (init?.method === "POST" && String(url).endsWith(issuePath)) {
        return response({ code: errorCode }, 409);
      }
      return response({ shares: [share()] });
    });
    vi.stubGlobal("fetch", fetch);

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    try {
      await act(async () => root.render(createElement(SharingDialog, { session, targetKind: kind, onClose: () => {} })));
      const issueButton = await vi.waitFor(() => {
        const button = document.querySelector<HTMLButtonElement>('[data-sharing-issue-link="share-1"]');
        expect(button).not.toBeNull();
        return button!;
      });
      await act(async () => issueButton.click());
      await vi.waitFor(() => expect(document.querySelector('[role="alert"]')?.textContent).toContain(message));
      expect(document.querySelector('[role="alert"]')?.textContent).not.toContain(errorCode);
      expect(document.querySelector("[data-sharing-link], [data-sharing-legacy-issued]")).toBeNull();

      errorCode = "unrecognized_share_error";
      await act(async () => issueButton.click());
      await vi.waitFor(() => expect(document.querySelector('[role="alert"]')?.textContent).toContain(sharingError("failure")));
      expect(document.querySelector('[role="alert"]')?.textContent).not.toContain(errorCode);
      expect(fetch.mock.calls.filter(([url, init]) => init?.method === "POST" && String(url).endsWith(issuePath))).toHaveLength(2);
    } finally {
      await act(async () => root.unmount());
      host.remove();
      await initI18n("zh-Hans");
    }
  });

  it("counts a selection against the complete catalog and names a time range once per day", () => {
    const c = { total_messages: 10, messages: [{ message_id: "a" }, { message_id: "b" }] };
    expect(selectedCount(c, { mode: "all" })).toBe(10);
    expect(selectedCount(c, { mode: "individual", message_ids: ["a"] })).toBe(1);
    expect(selectedCount(c, { mode: "from", from_message_id: "b" })).toBe(9);
    expect(selectedCount(c, { mode: "from", from_message_id: "missing" })).toBeNull();
    expect(formatTimeRange(null, null)).toBe("");
    const day = "2026-12-08T10:00:00Z";
    expect(formatTimeRange(day, day)).not.toContain("–");
  });

  it("accepts valid same-origin share URLs while still rejecting invalid shapes", async () => {
    const sameOriginLink = `${location.origin}/share/${"A".repeat(64)}`;
    const fetch = vi.fn<typeof globalThis.fetch>(async (url, init) => {
      if (String(url).endsWith("/link") && init?.method === "POST") {
        if (String(url).includes("/bad-path/")) {
          return response({ share: share({ share_id: "bad-path" }), public_url: "https://share.example.com/not-share/short" });
        }
        return response({ share: share({ share_id: "same-origin" }), public_url: sameOriginLink });
      }
      return response({
        shares: [
          share({ share_id: "same-origin", public_url: sameOriginLink }),
          share({ share_id: "bad-path", public_url: "https://share.example.com/not-share/short" }),
          share({ share_id: "bad-query", public_url: `https://share.example.com/share/${"C".repeat(64)}?x=1` }),
          share({ share_id: "good", public_url: `https://share.example.com/share/${"B".repeat(64)}` }),
        ],
      });
    });
    const model = setup(fetch);
    await model.list();
    expect(model.state.shares.find((s) => s.share_id === "same-origin")?.public_url).toBe(sameOriginLink);
    expect(model.state.shares.find((s) => s.share_id === "bad-path")?.public_url).toBeUndefined();
    expect(model.state.shares.find((s) => s.share_id === "bad-query")?.public_url).toBeUndefined();
    expect(model.state.shares.find((s) => s.share_id === "good")?.public_url).toBe(`https://share.example.com/share/${"B".repeat(64)}`);
    await model.issueLink("same-origin");
    expect(model.state.error).toBeNull();
    expect(model.state.shares.find((s) => s.share_id === "same-origin")?.public_url).toBe(sameOriginLink);
    await model.issueLink("bad-path");
    expect(model.state.error).toBe("invalid_response");
    expect(model.state.shares.find((s) => s.share_id === "bad-path")?.public_url).toBeUndefined();
    model.dispose();
  });

});
