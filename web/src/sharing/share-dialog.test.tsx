// @vitest-environment jsdom
// The Share dialog and its model (#26515): one flow for a Persona conversation and an Agent session, every
// prerequisite listed at once with its fix, links as one row with Copy and Stop sharing, Markdown previews that keep
// every character, and the same options (work details included) for both kinds.
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { setToken } from "../lib/api";
import type { Session } from "../lib/types";
import { openConfirm } from "../ui/confirm";
import { loadMarkdown } from "../ui/MarkdownOnDemand";
import { SharesClient } from "./client";
import { missingFor, publicBrowserOrigin, SharingModel } from "./model";
import SharingDialog from "./SharingDialog";
import type { Catalog, ShareMetadata, SharingSite } from "./types";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const response = (data: unknown, status = 200) => new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
const futureISO = (ms = 600_000) => new Date(Date.now() + ms).toISOString();
const LINK = `https://share.example.test/share/${"B".repeat(64)}`;
// The characters the old preview dropped: underscores, tildes; and Markdown it showed raw: a heading, a table.
const MARKDOWN = "### 1. Uptime\n\n| Check | Result |\n|---|---:|\n| uptime | 50 days |\n\n`render_markdown` lives in ~/persona-test-hub and snake_case_names.md ~approx~.";
const catalog = (patch: Partial<Catalog> = {}): Catalog => ({
  can_share: true, reason: null, can_include_future: true, snapshot_id: "snap-1", snapshot_version: "ver-1", expires_at: futureISO(), complete: true,
  total_messages: 2, omitted_messages: 3, omissions: ["tool_output"], omission_counts: { tool_output: 3 },
  messages: [
    { message_id: "m1", role: "user", text: "List ~/persona-test-hub, keep render_markdown as is", selectable: true },
    { message_id: "m2", role: "assistant", text: MARKDOWN, selectable: true },
  ],
  next_cursor: null, ...patch,
});
const share = (patch: Partial<ShareMetadata> = {}): ShareMetadata => ({
  share_id: "share-1", revision: 1, content_version: 1, selection: { mode: "all", count: 2 }, include_future: false, show_tools: false,
  created_at: new Date().toISOString(), updated_at: new Date().toISOString(), expires_at: futureISO(2 * 86_400_000), status: "active",
  publication_status: "frozen", pause_reason: null, public_url: LINK, ...patch,
});
const PRIVATE_IPV4_LAN = [192, 168, 1, 10].join(".");
const PRIVATE_IPV4_NET10 = [10, 0, 0, 5].join(".");
const PRIVATE_IPV4_NET172 = [172, 16, 0, 10].join(".");
const PRIVATE_IPV4_CGNAT = [100, 64, 1, 2].join(".");
const READY: SharingSite = { origin: "https://hub.example.test", default_origin: "https://hub.example.test", source: "default", ready: true, http: false, can_edit: true };
const PRIVATE_HUB: SharingSite = { origin: "", source: "", ready: false, http: false, private_network: true, can_edit: true };

type Call = { url: string; method: string; body?: Record<string, unknown> };
/** A synthetic hub: `site` and `blocked` say what it answers, `shares` what it holds. */
function hub(opts: { site?: SharingSite | null; blocked?: string; catalog?: Catalog; shares?: ShareMetadata[]; kind?: "agent" | "assistant" } = {}) {
  const calls: Call[] = [];
  let site = opts.site === undefined ? READY : opts.site;
  let shares = opts.shares ?? [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input); const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ url, method, body });
    const path = new URL(url, "http://x").pathname;
    if (path.endsWith("/sharing/site")) {
      if (!site) return response({ code: "not_found" }, 404);
      if (method === "PUT") {
        if (String(body?.origin).includes(PRIVATE_IPV4_LAN) || /localhost|127\.0\.0\.1/.test(String(body?.origin))) return response({ code: "site_private_address", error: "private" }, 400);
        site = { ...site, origin: `https://${String(body!.origin).replace(/^https?:\/\//, "")}`, source: "settings", ready: true, private_network: false };
      }
      return response(site);
    }
    if (opts.blocked) return response({ code: opts.blocked }, 403);
    if (path.endsWith("/share-catalog")) return response(opts.catalog ?? catalog());
    if (path.endsWith("/share-preview")) return response({ preview_id: "pv", policy_version: 1, expires_at: futureISO(), selected_count: 2, omitted_count: 3, messages: [], next_cursor: null });
    if (method === "POST" && /-shares$/.test(path)) { const made = share({ share_id: "share-new" }); shares = [made, ...shares]; return response({ share: made, public_url: LINK }, 201); }
    if (method === "DELETE") { shares = shares.map((s) => ({ ...s, status: "revoked" as const })); return response({ share_id: "share-1", revision: 2, status: "revoked" }); }
    if (path.endsWith("/messages")) return response({ revision: 1, content_version: 1, messages: catalog().messages, next_cursor: null });
    if (method === "PATCH") return response({ share: share({ revision: 2, ...(body?.show_tools !== undefined ? { show_tools: Boolean(body.show_tools) } : {}) }) });
    if (/-shares\/share-1$/.test(path)) return response({ share: shares[0] ?? share(), can_widen: true, reason: null });
    return response({ shares });
  });
  vi.stubGlobal("fetch", fetch);
  return { fetch, calls };
}
const model = (kind: "agent" | "assistant" = "agent") => new SharingModel(new SharesClient("assistant-synthetic", "computer-synthetic", "session-synthetic", () => true, kind), () => {});

async function flush() {
  for (let i = 0; i < 12; i++) await act(async () => { await Promise.resolve(); });
}
async function render(kind: "agent" | "assistant" = "assistant", title?: string) {
  const session = { machine_id: "computer-synthetic", session_id: "session-synthetic", manager: "assistant-synthetic" } as Session;
  const host = document.createElement("div"); document.body.append(host);
  const root = createRoot(host);
  await act(async () => root.render(createElement(SharingDialog, { session, targetKind: kind, title, onClose: () => {} })));
  await flush();
  return { cleanup: async () => { await act(async () => root.unmount()); host.remove(); } };
}
const dialog = () => document.querySelector<HTMLElement>("[data-sharing-dialog]")!;
const button = (text: string) => [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === text);

beforeAll(() => loadMarkdown());
beforeEach(() => setToken("synthetic-credential"));
afterEach(async () => { vi.unstubAllGlobals(); setToken(""); localStorage.removeItem("persona.share.open_at"); await initI18n("zh-Hans"); });

describe("the Share dialog's model", () => {
  it("checks the links, the conversation and the sharing site together, and is ready when nothing is missing", async () => {
    const { calls } = hub();
    const m = model();
    await m.open();
    expect(calls.map((c) => `${c.method} ${new URL(c.url, "http://x").pathname}`).sort()).toEqual([
      "GET /api/v1/agent-shares", "GET /api/v1/sessions/computer-synthetic/session-synthetic/share-catalog", "GET /api/v1/sharing/site",
    ]);
    // The sharing site is the hub's own route: no manager header.
    const siteCall = (vi.mocked(fetch).mock.calls.find(([u]) => String(u).endsWith("/sharing/site"))![1]!.headers ?? {}) as Record<string, string>;
    expect(siteCall["X-Persona-Manager"]).toBeUndefined();
    expect(m.missing()).toEqual([]);
    expect(m.canCreate()).toBe(true);
    m.dispose();
  });

  it("a private-network hub needs an internet address, rejects private addresses, and unlocks after one PUT", async () => {
    const { calls } = hub({ site: PRIVATE_HUB });
    const m = model();
    await m.open();
    expect(m.missing()).toEqual([{ code: "site" }]);
    expect(m.canCreate()).toBe(false);
    const privateURL = `http://${PRIVATE_IPV4_LAN}:18660`;
    await m.saveSite(privateURL);
    expect(m.state.siteError).toBe("site_private_address");
    await m.saveSite("hub.example.test");
    expect(calls.filter((c) => c.method === "PUT").map((c) => c.body)).toEqual([{ origin: privateURL }, { origin: "hub.example.test" }]);
    expect(m.state.site?.ready).toBe(true);
    expect(m.missing()).toEqual([]);
    expect(m.canCreate()).toBe(true);
    m.dispose();
  });

  it("classifies public vs private browser origins for the one-click sharing fix", () => {
    expect(publicBrowserOrigin("https://hub.example.com")).toBe("https://hub.example.com");
    expect(publicBrowserOrigin("https://hub.example.com:8443")).toBe("https://hub.example.com:8443");
    expect(publicBrowserOrigin("http://203.0.113.5:18660")).toBe("http://203.0.113.5:18660");
    expect(publicBrowserOrigin("https://[2001:db8::1]")).toBe("https://[2001:db8::1]");
    for (const priv of [
      "http://127.0.0.1:18660",
      "http://localhost:5173",
      `http://${PRIVATE_IPV4_LAN}:18660`,
      `http://${PRIVATE_IPV4_NET10}:18660`,
      `http://${PRIVATE_IPV4_NET172}:18660`,
      `http://${PRIVATE_IPV4_CGNAT}:18660`,
      "http://[::1]:18660",
      "http://[fd00::1]:18660",
      "http://[fe80::1]:18660",
      "http://my-mac:18660",
      "https://my-mac.local",
      "https://hub.internal",
      "https://router.home.arpa",
    ]) {
      expect(publicBrowserOrigin(priv)).toBe("");
    }
  });

  it("on a hub with more people lists the device and the address together, device first, and reads nothing else", async () => {
    const { calls } = hub({ blocked: "owner_enrollment_required", site: { ...PRIVATE_HUB, can_edit: false, reason: "needs_admin" } });
    const m = model();
    await m.open();
    expect(m.missing().map((x) => x.code)).toEqual(["device", "site"]);
    expect(m.state.error).toBeNull();
    expect(calls.some((c) => c.url.includes("share-catalog"))).toBe(false);
    m.dispose();
  });

  it("maps every refusal to one plain prerequisite", () => {
    expect(missingFor("ownership_unbound", true)).toEqual({ code: "claim" });
    expect(missingFor("ownership_unbound")).toEqual({ code: "ownership" });
    expect(missingFor("manager_owner_unbound")).toEqual({ code: "assistant" });
    expect(missingFor("machine_offline")).toEqual({ code: "offline" });
    expect(missingFor("node_outdated")).toEqual({ code: "outdated" });
    expect(missingFor("mesh_machine_unsupported")).toEqual({ code: "mesh" });
    expect(missingFor("empty_after_filter")).toEqual({ code: "empty" });
    expect(missingFor("public_origin_unavailable")).toEqual({ code: "site" });
    expect(missingFor("source_limit")).toEqual({ code: "unsupported", reason: "source_limit" });
    expect(missingFor("something_new")).toEqual({ code: "unavailable", reason: "something_new" });
  });

  it("creates on HTTPS with no preview and no acknowledgement; HTTP sends the transport go-ahead with the press", async () => {
    const { calls } = hub();
    const m = model();
    await m.open();
    expect(m.canSave()).toBe(true);
    await m.save();
    const post = calls.find((c) => c.method === "POST" && /agent-shares$/.test(new URL(c.url, "http://x").pathname))!;
    expect(post.body).toMatchObject({ selection: { mode: "all" }, include_future: false, show_tools: false, expires_in_days: 3 });
    expect(post.body?.acknowledgement).toBeUndefined();
    expect(post.body).not.toHaveProperty("title"); // no name of its own: the hub titles it
    expect(calls.some((c) => c.url.includes("share-preview"))).toBe(false);
    expect(m.state.createdID).toBe("share-new");
    expect(m.state.shares[0].share_id).toBe("share-new");
    m.dispose();

    const http = hub({ site: { ...READY, http: true } });
    const h = model();
    await h.open();
    expect(h.requiresTransportAck()).toBe(true);
    expect(h.canSave()).toBe(true);
    await h.save();
    expect(http.calls.find((c) => c.method === "POST")?.body?.acknowledgement).toEqual({ insecure_transport: true });
    h.dispose();
  });

  it("says what is missing instead of a silent disabled button", async () => {
    hub();
    const m = model();
    await m.open();
    m.change({ selection: { mode: "individual", message_ids: [] } });
    expect(m.canSave()).toBe(false);
    expect(m.blocker()).toBe("unselected");
    m.change({ selection: { mode: "from", from_message_id: "" } });
    expect(m.blocker()).toBe("pick_from");
    m.change({ selection: { mode: "from", from_message_id: "m2" } });
    expect(m.blocker()).toBeNull();
    expect(m.canSave()).toBe(true);
    m.dispose();
  });

  it("edits with the same expiry choices as creation, capped at 30 days from creation, and keeps the expiry by default", async () => {
    const created = new Date(Date.now() - 28 * 86_400_000).toISOString();
    const { calls } = hub({ shares: [share({ created_at: created })] });
    const m = model();
    await m.open();
    await m.edit("share-1");
    expect(m.state.expiry).toBe("keep");
    expect(m.expiryAllowed(1)).toBe(true);
    expect(m.expiryAllowed(3)).toBe(false);
    expect(m.blocker()).toBe("unchanged");
    m.change({ expiry: 1 });
    expect((m.policy() as { expires_at?: string }).expires_at).toBeDefined();
    m.change({ expiry: "keep", openAt: "latest" });
    expect(m.policy()).toEqual({ expected_revision: 1, open_at: "latest" });
    await m.save();
    expect(calls.find((c) => c.method === "PATCH")?.body).toEqual({ expected_revision: 1, open_at: "latest" });
    expect(m.state.stage).toBe("home");
    m.dispose();
  });

  it("stops sharing one link without reading the conversation again", async () => {
    const { calls } = hub({ shares: [share()] });
    const m = model();
    await m.open();
    const before = calls.length;
    await m.revoke(m.state.shares[0]);
    expect(m.state.shares[0].status).toBe("revoked");
    expect(m.state.shares[0].public_url).toBeUndefined();
    expect(calls.slice(before).map((c) => c.method)).toEqual(["DELETE"]);
    m.dispose();
  });

  it("gives a Persona conversation the same options, work details included", async () => {
    const { calls } = hub({ kind: "assistant" });
    const m = model("assistant");
    await m.open();
    m.change({ showTools: true });
    expect(m.state.showTools).toBe(true);
    await m.preview();
    await m.save();
    expect(calls.find((c) => c.url.includes("/assistant-shares/conversations/") && c.url.includes("share-preview"))?.body?.show_tools).toBe(true);
    expect(calls.find((c) => c.method === "POST" && /assistant-shares$/.test(new URL(c.url, "http://x").pathname))?.body?.show_tools).toBe(true);
    expect(calls.some((c) => c.url.includes("/agent-shares") || c.url.includes("/sessions/"))).toBe(false);
    m.dispose();
  });

  it("remembers where links open and edits only that", async () => {
    hub();
    const m = model();
    await m.open();
    expect(m.state.openAt).toBe("start");
    m.change({ openAt: "latest" });
    m.dispose();
    hub();
    const again = model();
    await again.open();
    expect(again.state.openAt).toBe("latest");
    again.dispose();
  });
});

describe("the Share dialog", () => {
  it.each(["en", "zh-Hans", "ja"] as const)("explains why a private-network hub cannot share yet and explains disabled Save in %s", async (lang) => {
    await initI18n(lang);
    hub({ site: PRIVATE_HUB });
    const view = await render();
    try {
      expect(document.querySelector("[data-sharing-missing]")?.getAttribute("data-sharing-missing")).toBe("site");
      expect(dialog().querySelector("input[type=url]")).not.toBeNull();
      expect(dialog().querySelector<HTMLButtonElement>('[data-testid="sharing-site-save"]')?.disabled).toBe(true);
      expect(dialog().querySelector("[data-sharing-site-hint]")?.textContent?.trim()).not.toBe("");
      expect(document.querySelector("[data-sharing-form]")).toBeNull();
      expect(dialog().textContent).not.toMatch(/agent-sharing\./);
    } finally { await view.cleanup(); }
  });

  it("offers a one-click fix when a private-network hub is opened through a public address", async () => {
    await initI18n("en");
    const prevLocation = window.location;
    vi.stubGlobal("location", new URL("https://proxy.example.com/persona/c1"));
    const { calls } = hub({ site: PRIVATE_HUB });
    const view = await render();
    try {
      expect(dialog().querySelector("[data-sharing-site-suggested]")?.textContent).toBe("https://proxy.example.com");
      const btn = dialog().querySelector<HTMLButtonElement>('[data-testid="sharing-site-use-current"]')!;
      expect(btn.textContent?.trim()).toBe("Use this address");
      await act(async () => btn.click());
      await flush();
      expect(calls.find((c) => c.method === "PUT" && c.url.endsWith("/sharing/site"))?.body).toEqual({ origin: "https://proxy.example.com" });
      expect(document.querySelector("[data-sharing-form]")).not.toBeNull();
    } finally {
      vi.stubGlobal("location", prevLocation);
      await view.cleanup();
    }
  });

  it("shows the unready viewer message even when can_edit is true", async () => {
    await initI18n("en");
    hub({ site: { origin: "https://hub.example.test", default_origin: "https://hub.example.test", source: "default", ready: false, http: false, can_edit: true } });
    const view = await render();
    try {
      expect(dialog().textContent).toContain("Sharing pages aren't installed yet");
      expect(dialog().querySelector("input[type=url]")).toBeNull();
    } finally { await view.cleanup(); }
  });

  it("shows the device and the address together on a hub with more people", async () => {
    await initI18n("en");
    hub({ blocked: "owner_enrollment_required", site: { ...PRIVATE_HUB, can_edit: false, reason: "needs_admin" } });
    const view = await render("agent");
    try {
      const needs = [...document.querySelectorAll("[data-sharing-need]")].map((n) => n.getAttribute("data-sharing-need"));
      expect(needs).toEqual(["device", "site"]);
      expect(dialog().textContent).toContain("Allow this device to share");
      expect(dialog().querySelector("input[type=url]")).toBeNull();
      expect(document.querySelector("[data-sharing-form]")).toBeNull();
    } finally { await view.cleanup(); }
  });

  it("labels the assistant with the Persona name for a conversation but Agent for an Agent session", async () => {
    await initI18n("en");
    for (const kind of ["assistant", "agent"] as const) {
      hub({ kind });
      const view = await render(kind);
      try {
        await vi.waitFor(() => expect(document.querySelector("[data-sharing-recent] .share-snippet-role")).not.toBeNull());
        const recentRoles = [...document.querySelectorAll<HTMLElement>("[data-sharing-recent] .share-snippet-role")].map((el) => el.textContent);
        // The catalog's last three messages are the user and the assistant.
        expect(recentRoles).toContain("You");
        if (kind === "assistant") {
          expect(recentRoles).toContain("Persona");
          expect(recentRoles).not.toContain("Agent");
        } else {
          expect(recentRoles).toContain("Agent");
          expect(recentRoles).not.toContain("Persona");
        }

        // The "Choose" picker rows carry the same speaker word.
        await act(async () => button("Choose")!.click());
        await vi.waitFor(() => expect(document.querySelector("[data-sharing-picker] .share-snippet-role")).not.toBeNull());
        const pickerRoles = [...document.querySelectorAll<HTMLElement>("[data-sharing-picker] .share-snippet-role")].map((el) => el.textContent);
        expect(pickerRoles).toContain("You");
        expect(pickerRoles).toContain(kind === "assistant" ? "Persona" : "Agent");
      } finally {
        await view.cleanup();
      }
    }
  });

  it("uses the frozen snapshot assistant name from the catalog instead of a hard-coded brand", async () => {
    await initI18n("en");
    hub({ catalog: catalog({ agent_label: "Nova" }) });
    const view = await render("assistant");
    try {
      await vi.waitFor(() => expect(document.querySelector("[data-sharing-recent] .share-snippet-role")).not.toBeNull());
      const roles = [...document.querySelectorAll<HTMLElement>("[data-sharing-recent] .share-snippet-role")].map((el) => el.textContent);
      expect(roles).toContain("Nova");
      expect(roles).not.toContain("Persona");
    } finally {
      await view.cleanup();
    }
  });

  it("renders message previews as Markdown without losing a character", async () => {
    await initI18n("en");
    hub();
    const view = await render();
    try {
      await vi.waitFor(() => expect(document.querySelector("[data-sharing-recent] table")).not.toBeNull());
      const text = document.querySelector("[data-sharing-recent]")!.textContent!;
      for (const kept of ["render_markdown", "~/persona-test-hub", "snake_case_names.md", "1. Uptime", "50 days"]) expect(text).toContain(kept);
      expect(text).not.toContain("|---");
      expect(text).not.toContain("###");
      expect(document.querySelector("[data-sharing-recent] h3")?.textContent).toBe("1. Uptime");
    } finally { await view.cleanup(); }
  });

  it("titles a new link with the name the app shows, and says that title in the dialog", async () => {
    const { calls } = hub();
    const m = new SharingModel(new SharesClient("assistant-synthetic", "computer-synthetic", "session-synthetic", () => true, "agent"), () => {}, () => "Read-only folder check");
    await m.open();
    await m.save();
    expect(calls.find((c) => c.method === "POST" && /agent-shares$/.test(new URL(c.url, "http://x").pathname))?.body?.title).toBe("Read-only folder check");
    m.dispose();

    await initI18n("en");
    hub();
    const view = await render("agent", "Read-only folder check");
    try {
      expect(document.querySelector("[data-sharing-summary] [data-sharing-title]")?.textContent).toBe("Read-only folder check");
    } finally { await view.cleanup(); }
  });

  it("shows the owner's words as typed and a reply's table as a table in Latest messages", async () => {
    await initI18n("en");
    const typed = "Run each verbatim:\n1) find ~/project -not -path '*/.*' | sort\n2) du -sh ~/project/*\nThen summarize **briefly**.";
    // what the hub sends for the latest messages: each message's lines as written (shareRecentSnippet)
    const reply = "Here is a summary.\n\n| Item | Notes |\n| --- | --- |\n| Calendar | Meetings and reminders |";
    hub({ catalog: catalog({ recent_messages: [
      { message_id: "m1", role: "user", text: typed },
      { message_id: "m2", role: "assistant", text: reply },
    ] }) });
    const view = await render("agent");
    try {
      await vi.waitFor(() => expect(document.querySelector("[data-sharing-recent] table")).not.toBeNull());
      const own = document.querySelector<HTMLElement>("[data-sharing-recent] [data-sharing-plain]")!;
      expect(own.textContent).toBe(typed);
      expect(own.querySelector("ol, li, em, strong")).toBeNull();
      const recent = document.querySelector("[data-sharing-recent]")!.textContent!;
      expect(recent).not.toContain("| --- |");
      expect(recent).toContain("Meetings and reminders");
    } finally { await view.cleanup(); }
  });

  it("shows each link as one row with Copy and Stop sharing, and stops it after one confirmation", async () => {
    await initI18n("en");
    const { calls } = hub({ shares: [share()] });
    const view = await render();
    try {
      expect(document.querySelector('[data-sharing-link="share-1"]')?.textContent).toBe(LINK);
      expect(document.querySelector('[data-sharing-copy="share-1"]')).not.toBeNull();
      const stop = document.querySelector<HTMLButtonElement>('[data-sharing-stop="share-1"]')!;
      expect(stop.textContent).toBe("Stop sharing");
      await act(async () => stop.click());
      expect(openConfirm()).toMatchObject({ title: "Stop sharing this link?", confirmLabel: "Stop sharing", destructive: true });
      const confirm = [...document.querySelectorAll<HTMLButtonElement>("[role=dialog] button")].filter((b) => b.textContent === "Stop sharing").at(-1)!;
      await act(async () => confirm.click());
      await flush();
      expect(calls.filter((c) => c.method === "DELETE")).toHaveLength(1);
      expect(document.querySelector('[data-sharing-stop="share-1"]')).toBeNull();
    } finally { await view.cleanup(); }
  });

  it("says why Create link is off", async () => {
    await initI18n("en");
    hub();
    const view = await render();
    try {
      const choose = [...document.querySelectorAll<HTMLButtonElement>("[role=radio]")].find((b) => b.textContent === "Choose")!;
      await act(async () => choose.click());
      expect(button("Create link")?.disabled).toBe(true);
      expect(document.querySelector("[data-sharing-blocker]")?.textContent).toBe("Choose at least one message.");
    } finally { await view.cleanup(); }
  });

  it("offers work details for a Persona conversation and an Agent alike", async () => {
    await initI18n("en");
    for (const kind of ["assistant", "agent"] as const) {
      hub({ kind });
      const view = await render(kind);
      try {
        expect([...document.querySelectorAll("[role=switch]")].map((s) => s.getAttribute("aria-label"))).toEqual(["Include work details", "Keep adding new messages"]);
      } finally { await view.cleanup(); }
    }
  });
});

describe("the Share dialog's words", () => {
  it.each(["en", "zh-Hans", "ja"])("use no internal terms in %s", async (lang) => {
    const words = (await import(`../i18n/locales/${lang}/agent-sharing.json`)).default as Record<string, string>;
    const text = Object.values(words).join("\n");
    for (const term of [/enroll/i, /verified (sharing )?owner/i, /primary hub/i, /trusted administrator/i, /登记/, /可信/, /中心 hub/, /登録/]) expect(text).not.toMatch(term);
  });
});
