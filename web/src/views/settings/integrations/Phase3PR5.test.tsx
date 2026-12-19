// @vitest-environment jsdom
// Targeted unit & component tests for Phase 3 PR 5 (#18077 / Refs #14802):
//   1. Built-in Feishu Bot (§3.5): L1 Hero master switch/actions/alerts, deduplication, L2-A routing/group-access/6-core+folded-advanced,
//      L2-B larkcli/LarkSync/PolicySummaryRow/Subscriptions, L3 conditional ConnectedWorkGroup + folded agents, L4 folded credentials + DangerZone Dialogs.
//   2. Auth + Data-stream Extension (§3.8, e.g. Steam): zero duplicate status/sign-in/sign-out, last_sync in Hero, L2 PolicySummaryRow + hideEmptyFlows, L4 unified DangerZone.
//   3. Channel + Multi-config Extension (§3.9 & §2.3, e.g. larkx): merged routing+delivery+features card, redundant enable switch suppression,
//      conditional thread_idle_hours + presets, folded L3 activity/capabilities, zero-schema secret & >6 field auto-tiering + validation auto-open + draft count.
//   4. Tool Extensions & iMessage (§3.10): uiPages + device toggles promoted in L2; iMessage delete moved to L4 DangerZone with Dialog.
//   5. Legacy 4-page zero-regression: default props on shared legacy components remain 100% unchanged.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../../i18n";
import { setPairedToken } from "../../../lib/api";
import { forgetChannels, type ChannelDetail } from "../../../lib/channels";
import type { HubConnector } from "../../../lib/connectors";
import { signInLabel } from "../../../lib/extension-auth";
import type { ExtensionField, ExtensionSecret, HubExtensionDetail } from "../../../lib/extensions";
import type { FeishuBotStatus } from "../../../lib/feishu-bot";
import { ago } from "../../../lib/format";
import { resetManagerChoice } from "../../../lib/manager-choice";
import { setRoster } from "../../../lib/managers";
import { applyCompleteSessions } from "../../../lib/store";
import { FEATURES } from "./FeishuBotControls";
import { IntegrationDetail } from "../../../test/legacy-integration-detail";
import { FEISHU_CORE_FEATURE_KEYS } from "./FeishuBotSection";
import { partitionExtensionFields, partitionExtensionSecrets } from "./model";
import { toast } from "../../../ui/atoms";

vi.mock("../../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../../ui/atoms")>()),
  toast: vi.fn(),
}));
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

interface RecordedRequest {
  url: string;
  method: string;
  body: unknown;
}

const ok = (body: unknown) => ({
  ok: true,
  status: 200,
  text: async () => JSON.stringify(body),
  headers: new Headers(),
});
const notFound = () => ({
  ok: false,
  status: 404,
  text: async () => JSON.stringify({ error: "not found" }),
  headers: new Headers(),
});

const SEED_SESSION = { machine_id: "hub", session_id: "seed-1", status: "idle", updated_at: "2026-01-01T00:00:00Z" } as never;

let host: HTMLDivElement;
let root: Root;
let requests: RecordedRequest[];
let feishuBot: FeishuBotStatus;
let groupAccess: Record<string, unknown>;
let larkSyncConfig: Record<string, unknown>;
let channels: Record<string, ChannelDetail>;
let connectors: HubConnector[];
let extensions: Record<string, HubExtensionDetail>;
let policies: Record<string, Record<string, unknown>>;
let bindingsByProvider: Record<string, unknown[]>;
let imessageAI: boolean | undefined;
let invalidArrayPath: string;

const flush = async () => {
  for (let i = 0; i < 16; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

const sectionIds = () =>
  [...host.querySelectorAll<HTMLElement>("[data-integration-section]")].map((el) => el.getAttribute("data-integration-section") || "");
const section = (id: string) => host.querySelector<HTMLElement>(`[data-integration-section="${id}"]`);

function setInputValue(input: HTMLInputElement, value: string) {
  const proto = Object.getPrototypeOf(input);
  const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
  input.dispatchEvent(new Event("change", { bubbles: true }));
}

function makeFeishuBot(over: Partial<FeishuBotStatus> = {}): FeishuBotStatus {
  return {
    enabled: true,
    connected: true,
    has_secret: true,
    from_config: false,
    app_id: "cli_a1b2c3d4e5f67890",
    domain: "feishu",
    bot_name: "Persona Feishu",
    last_event_at: Math.floor(Date.now() / 1000) - 120,
    owner: { name: "Alice", paired_at: 1700000000 },
    target: "Main chat",
    topic_chats: [{ chat_id: "oc_home_1", name: "Daily Hub", home: true }],
    agents: [
      { title: "Release helper", machine_id: "mac-1", session_id: "sess-1" },
      { title: "Docs bot", machine_id: "mac-2", session_id: "sess-2" },
    ],
    features: {
      main: true,
      cards: true,
      all_cards: false,
      pushes: true,
      agent_done: false,
      sync: true,
      reports: true,
      board: false,
      workbench: false,
      only_conclusions: false,
      report_steps: true,
      answer_new_card: true,
      topic_cot: false,
      dm_cot: false,
      cot_answer: false,
      read_group: false,
      read_group_direct: false,
      agents: true,
    },
    nudge_after: 60,
    source_report_full_reply: false,
    source_report_delay_minutes: 5,
    larkcli: {
      profile: "default",
      app_id: "cli_a1b2c3d4e5f67890",
      same_app: true,
      mode: "bot",
      choice: "",
      profiles: [{ name: "work", user: "Alice", app_id: "cli_work_9876543210" }],
    },
    ...over,
  };
}

beforeEach(() => {
  forgetChannels();
  requests = [];
  imessageAI = true;
  invalidArrayPath = "";
  feishuBot = makeFeishuBot();
  groupAccess = {
    paired: true,
    revision: 1,
    policy: {
      mode: "allowlist",
      per_chat_hourly: 20,
      allowed_chats: [{ id: "oc_team_1", name: "Engineering" }],
      allowed_users: [{ id: "ou_bob", name: "Bob" }],
      blocked_users: [{ id: "ou_spam", name: "Spammer" }],
      blocked_chats: [],
      guest_tools: ["web_search"],
    },
    limits: { max_chats: 20, max_users: 20, max_blocked: 50 },
    available_tools: [{ id: "web_search", title: "Web Search" }],
    recent_requests: [],
  };
  larkSyncConfig = {
    available: true,
    schedule_hour: 8,
    im_poll: true,
    accounts: [{ id: "acc-1", label: "Alice Corp", brand: "feishu", name: "Alice Corp" }],
    bots: [{ bot_id: "primary", label: "Persona Feishu", app_id: "cli_a1b2c3d4e5f67890", domain: "feishu", primary: true, has_secret: true }],
    bindings: [
      {
        key: "primary:acc-1",
        bot_id: "primary",
        account_id: "acc-1",
        label: "Alice Corp",
        tier: "full_with_im",
        enabled: true,
        health: "ok",
        last_run_at: new Date(Date.now() - 300_000).toISOString(),
      },
    ],
  };
  channels = {
    feishu: {
      id: "feishu",
      name: "Feishu",
      kind: "im",
      source: "builtin",
      installed: true,
      enabled: true,
      state: "connected",
      account: { name: "Alice" },
      capabilities: { push: true, threads: true, asks: "buttons" },
      bind: "fields",
      target: { kind: "main" },
      settings_url: "settings/connectors/feishu-bot",
      target_override: { mode: "topics" },
      waiting: { answers: 0, asks: 0 },
      features: FEATURES.map(({ key, title }) => ({ id: key, title, on: Boolean(feishuBot.features[key]) })),
    },
    larkx_chat: {
      id: "larkx_chat",
      name: "LarkX Chat",
      kind: "im",
      source: "plugin",
      installed: true,
      enabled: true,
      state: "connected",
      account: { name: "LarkX Bot" },
      last_event_at: new Date(Date.now() - 180_000).toISOString(),
      capabilities: { push: true, threads: true, asks: "buttons" },
      bind: "fields",
      target: { kind: "main" },
      thread_mode: "channel_default",
      thread_idle_hours: 0,
      features: [{ id: "asks", title: "Questions & approvals", on: true }],
      conversations: [{ machine_id: "hub", session_id: "c1", title: "Sprint planning", at: new Date(Date.now() - 600_000).toISOString() }],
      waiting: { answers: 0, asks: 0 },
    },
  };
  connectors = [
    {
      id: "larkcli",
      name: "Lark CLI",
      status: "ok",
      account: "Alice",
      enabled: true,
      archive: true,
      inbox: true,
      capabilities: ["login", "archive", "inbox"],
      options: { inbox_all_chats: [], documents: ["https://example.com/doc/1"], wiki_spaces: [], owned_all_comments: true, triage_rules: "Prioritize P0" },
    },
    {
      id: "imessage",
      name: "Messages",
      status: "ok",
      via: "MacBook Pro",
      last_sync: new Date(Date.now() - 240_000).toISOString(),
      enabled: true,
      inbox: true,
      archive: false,
      capabilities: ["inbox", "archive"],
    },
    {
      id: "steam_conn",
      name: "Steam",
      status: "ok",
      account: "gamer42",
      last_sync: new Date(Date.now() - 180_000).toISOString(),
      enabled: true,
      inbox: true,
      archive: true,
      capabilities: ["login", "inbox", "archive"],
    },
  ];
  extensions = {
    steam: {
      id: "steam",
      name: "Steam",
      kind: "process",
      source: "installed",
      status: "running",
      version: "1.2.0",
      enabled: true,
      description: "Track game releases, wishlist sales, and friend activity.",
      contributes: { connectors: ["steam_conn"] },
      auth: {
        title: "Steam account",
        state: "signed_in",
        account: "gamer42",
      },
    },
    larkx: {
      id: "larkx",
      name: "Lark Extended",
      kind: "process",
      source: "installed",
      status: "running",
      version: "2.4.0",
      enabled: true,
      description: "Extended Lark messaging and workspace automation.",
      contributes: { channel: ["larkx_chat"] },
      contributions: [{ point: "channel", id: "larkx_chat", title: "LarkX Chat", enabled: true, can_disable: true }],
      secrets: [
        { name: "app_secret", title: "App Secret", required: true, set: true, hint: "8899" },
        { name: "webhook_signing_key", title: "Webhook Signing Key", required: false, set: false },
      ],
      form: {
        fields: [
          { name: "workspace_id", type: "string", title: "Workspace ID", required: true },
          { name: "auto_reply", type: "boolean", title: "Auto Reply" },
          { name: "filters", type: "object", title: "Filter Rules", fields: [{ name: "keyword", type: "string", title: "Keyword" }] },
          { name: "rate_limit", type: "integer", title: "Rate Limit", minimum: 1, maximum: 100, section: "advanced" },
          { name: "custom_prefix", type: "string", title: "Custom Prefix" },
          { name: "retry_count", type: "integer", title: "Retry Count" },
          { name: "proxy_url", type: "string", format: "uri", title: "Proxy URL" },
          { name: "extra_group", type: "object", title: "Extra Tuning", fields: [{ name: "timeout", type: "integer", title: "Timeout" }] },
        ],
      },
      config: {
        workspace_id: "ws_123",
        auto_reply: true,
        filters: { keyword: "alert" },
        rate_limit: 20,
        custom_prefix: "[bot]",
        retry_count: 3,
        proxy_url: "https://proxy.example.com",
        extra_group: { timeout: 30 },
      },
    },
    toolkit: {
      id: "toolkit",
      name: "Workspace Toolkit",
      kind: "process",
      source: "installed",
      status: "running",
      version: "1.0.0",
      enabled: true,
      description: "Visual board and local device helpers.",
      ui: [{ extension: "toolkit", id: "board", title: "Kanban Board", placement: "plugin_page" }],
      form: {
        fields: [
          { name: "node_machines", type: "array", title: "Enabled Computers", items: { name: "m", type: "string", format: "machine" } },
          { name: "refresh_interval", type: "integer", title: "Refresh Interval" },
        ],
      },
      config: { node_machines: ["mac-1"], refresh_interval: 30 },
    },
  };
  policies = {
    lark: { mode: "realtime", action_role: "owner" },
    steam: { mode: "digest", digest_interval_minutes: 120, action_role: "fyi" },
    larkx_chat: { mode: "realtime", action_role: "fyi" },
    imessage: { mode: "digest", digest_interval_minutes: 60, action_role: "fyi" },
  };
  bindingsByProvider = {
    lark: [],
    steam: [],
    larkx_chat: [],
    imessage: [],
  };

  resetManagerChoice();
  setPairedToken("");
  setRoster({ default: "assistant", managers: [{ id: "assistant", name: "Default", builtin: true, online: true }] });
  applyCompleteSessions([SEED_SESSION], [], {
    features: ["channels", "extensions", "modules", "module.lark", "imessage", "lark", "feishu_bot", "lark_sync", "external_sources"],
    assistant: { manager: "assistant", integrations_v2: true } as never,
    machines: [
      { id: "mac-1", name: "MacBook Pro", online: true } as never,
      { id: "mac-2", name: "Studio Mac", online: true } as never,
    ],
  });

  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const method = (init?.method ?? "GET").toUpperCase();
    let body: unknown = undefined;
    if (typeof init?.body === "string" && init.body) {
      try {
        body = JSON.parse(init.body);
      } catch {
        body = init.body;
      }
    }
    requests.push({ url, method, body });

    if (url.includes("/api/v1/integrations/detail")) return notFound();
    if (url.includes("/api/v1/bots/feishu/group-access")) {
      if (method === "GET") return ok(groupAccess);
      return ok(groupAccess);
    }
    if (url.includes("/api/v1/bots/feishu/test") && method === "POST") return ok({ ok: true });
    if (url.includes("/api/v1/bots/feishu/owner") && method === "DELETE") {
      feishuBot = { ...feishuBot, owner: null, connected: false };
      return ok(feishuBot);
    }
    if (url.includes("/api/v1/bots/feishu/pair") && method === "POST") {
      feishuBot = { ...feishuBot, pairing: { code: "654321", expires_at: Math.floor(Date.now() / 1000) + 300 } };
      return ok(feishuBot);
    }
    if (url.includes("/api/v1/bots/feishu/sync")) return ok(larkSyncConfig);
    if (url.includes("/api/v1/bots/feishu")) {
      if (method === "PUT" && body && typeof body === "object") {
        feishuBot = { ...feishuBot, ...(body as Partial<FeishuBotStatus>) };
      }
      return ok(feishuBot);
    }
    if (url.includes("/api/v1/imessage/data") && method === "DELETE") return ok({ chats: 2, people: 1, inbox: 3 });
    if (url.includes("/api/v1/imessage/settings")) {
      if (method === "PUT" && body && typeof body === "object") {
        const next = (body as { ai?: boolean }).ai;
        if (typeof next === "boolean") imessageAI = next;
      }
      return ok({ ai: imessageAI });
    }
    if (url.endsWith("/api/v1/imessage")) return ok({ ai: imessageAI });
    if (url.match(/\/api\/v1\/connectors\/[^/?]+\/data/) && method === "DELETE") return ok({ deleted: 7 });
    if (url.match(/\/api\/v1\/connectors\/[^/?]+\/archive/) && method === "DELETE") return ok({ deleted: 4 });
    if (url.includes("/api/v1/connectors")) {
      if (method === "GET") return ok({ connectors });
      return ok({ connectors });
    }
    if (url.match(/\/api\/v1\/channels\/([^/?]+)\/test/) && method === "POST") return ok({ ok: true });
    const chanMatch = url.match(/\/api\/v1\/channels\/([^/?]+)/);
    if (chanMatch) {
      const id = decodeURIComponent(chanMatch[1]);
      if (method === "PUT" && channels[id] && body && typeof body === "object") {
        channels[id] = { ...channels[id], ...(body as Partial<ChannelDetail>) };
      }
      return channels[id] ? ok(channels[id]) : notFound();
    }
    if (url.includes("/api/v1/channels")) return ok({ channels: Object.values(channels) });
    if (url.match(/\/api\/v1\/extensions\/([^/?]+)\/-\/auth\/logout/) && method === "POST") {
      const id = decodeURIComponent(url.match(/\/api\/v1\/extensions\/([^/?]+)\/-\/auth\/logout/)![1]);
      if (extensions[id]?.auth) extensions[id] = { ...extensions[id], auth: { ...extensions[id].auth!, state: "signed_out", account: undefined } };
      return ok(extensions[id]?.auth ?? { state: "signed_out" });
    }
    if (url.match(/\/api\/v1\/extensions\/([^/?]+)\/-\/config/) && method === "PUT") {
      const id = decodeURIComponent(url.match(/\/api\/v1\/extensions\/([^/?]+)\/-\/config/)![1]);
      const payload = body && typeof body === "object" ? (body as { config?: Record<string, unknown> }) : {};
      const cfg = payload.config ?? {};
      if (id === "larkx" && invalidArrayPath) return Response.json({
        code: "invalid_config", field: invalidArrayPath, message: "Choose a valid label",
      }, { status: 400 });
      if (id === "larkx" && typeof cfg.rate_limit === "number" && cfg.rate_limit > 100) {
        return {
          ok: false,
          status: 400,
          text: async () => JSON.stringify({ code: "invalid_config", field: "rate_limit", message: "must be <= 100" }),
          headers: new Headers(),
        };
      }
      if (extensions[id]) {
        extensions[id] = { ...extensions[id], config: { ...(extensions[id].config ?? {}), ...cfg } as never };
      }
      return ok(extensions[id]);
    }
    if (url.includes("/extensions/larkx/-/contributions/channel/larkx_chat") && method === "PUT") {
      const enabled = (body as { enabled: boolean }).enabled;
      extensions.larkx = { ...extensions.larkx, contributions: [{ ...extensions.larkx.contributions![0], enabled }] };
      return ok(extensions.larkx);
    }
    const extMatch = url.match(/\/api\/v1\/extensions\/([^/?]+)/);
    if (extMatch) {
      const id = decodeURIComponent(extMatch[1]);
      if (method === "DELETE") return ok({ ok: true });
      return extensions[id] ? ok(extensions[id]) : notFound();
    }
    if (url.includes("/api/v1/extensions")) return ok({ extensions: Object.values(extensions) });
    if (url.includes("/api/v1/external-sources/policies/effective")) {
      const provider = new URL(url, "http://localhost").searchParams.get("provider") || "";
      return ok({ policy: policies[provider] ?? { mode: "digest", digest_interval_minutes: 60, action_role: "fyi" } });
    }
    if (url.includes("/api/v1/assistant/external-source-bindings/summary")) {
      const parsed = new URL(url, "http://localhost");
      const provider = parsed.searchParams.get("provider") || "";
      const doneOnly = parsed.searchParams.get("done_only") === "true";
      const list = doneOnly ? [] : (bindingsByProvider[provider] ?? []);
      return ok({ bindings: list, total_count: list.length, omitted_done_count: 0, done_only_supported: true });
    }
    if (url.includes("/api/v1/external-sources/bindings")) {
      const provider = new URL(url, "http://localhost").searchParams.get("provider") || "";
      return ok({ bindings: bindingsByProvider[provider] ?? [], omitted_done_count: 0 });
    }
    if (url.includes("/api/v1/external-sources/providers/")) {
      const prov = url.split("/providers/")[1]?.split(/[/?]/)[0] || "";
      return ok({
        provider: prov,
        label: prov,
        flows: [
          { id: "notifications", label: "Notifications", policy: policies[prov] ?? { mode: "digest", digest_interval_minutes: 60, action_role: "fyi" }, has_items: false },
        ],
      });
    }
    if (url.includes("/api/v1/subscriptions/summary")) return ok({ active: 3, paused: 0, error: 0, total: 3 });
    if (url.includes("/api/v1/subscriptions")) return ok({ subscriptions: [] });
    return ok({});
  }));

  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("Phase 3 PR 5 — 1. Feishu Bot (§3.5)", () => {
  it("keeps only the file-managed credentials read-only when a hub has no projection", async () => {
    feishuBot = makeFeishuBot({ from_config: true });
    await act(async () => root.render(<IntegrationDetail target={{ kind: "builtin", id: "feishu-bot", manager: "assistant" }} />));
    await flush();
    const credentials = host.querySelector<HTMLButtonElement>('[data-disclosure-row="feishu-credentials"] > button')!;
    await act(async () => credentials.click());
    expect(host.querySelector<HTMLInputElement>('input[aria-label="App ID"]')?.disabled).toBe(true);
    expect(host.querySelector<HTMLInputElement>('input[aria-label="App Secret"]')?.disabled).toBe(true);
    expect(host.textContent).toContain(t("settings-feishubot.credentials_managed"));
    const enable = host.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${t("settings-feishubot.enable")}"]`)!;
    expect(enable.disabled).toBe(false);
  });

  it("renders L1 Hero with unique master switch, eliminates duplicates, relocates LarkSync to L2-B, splits 6 core + folded advanced, folds blocked/agents/credentials, and isolates DangerZone Dialogs", async () => {
    bindingsByProvider.lark = [
      {
        external_ref: { provider: "lark", container: { kind: "chat", id: "oc_team_1" } },
        target_kind: "todo",
        target_id: "todo-1",
        target_title: "Release checklist",
        target_status: "open",
        source: "explicit",
        binding_id: "b1",
      },
    ];
    act(() => {
      root.render(<IntegrationDetail target={{ kind: "builtin", id: "feishu-bot", manager: "assistant" }} onOpenSources={vi.fn()} onSettings={vi.fn()} />);
    });
    await flush();

    // L1 Hero: unique master enable switch + owner + quick Send test action; no 36px duplicate status card or local refresh.
    const hero = host.querySelector("[data-integration-hero]")!;
    expect(hero.querySelectorAll(`[role="switch"][aria-label="${t("settings-feishubot.enable")}"]`)).toHaveLength(1);
    expect(host.querySelectorAll(`[role="switch"][aria-label="${t("settings-feishubot.enable")}"]`)).toHaveLength(1);
    expect(hero.textContent).toContain("Alice");
    const heroButtons = [...hero.querySelectorAll<HTMLButtonElement>("button")];
    expect(heroButtons.filter((b) => b.textContent?.includes(t("settings-feishubot.send_test")))).toHaveLength(1);
    expect(host.textContent).not.toContain(t("settings-feishubot.read_more"));

    // Section order: L2-A channel -> L2-B inbox -> L3 externalSources -> L4 management (no empty connection section when paired & healthy).
    expect(sectionIds()).toEqual(["channel", "inbox", "management"]);

    // L2-A Card 1 (routing + topic groups) without duplicate pairing target row.
    const chatSec = section("channel")!;
    expect(chatSec.textContent).toContain(t("settings-integrations.feishu_card_routing_topics"));
    expect(chatSec.textContent).toContain(t("settings-channels.target_row"));
    expect(chatSec.textContent).toContain("Daily Hub");
    expect(chatSec.textContent).not.toContain(t("settings-feishubot.target"));

    // L2-A Card 2 (Group access): Blocked people & groups folded by default with count summary.
    const blockedToggle = chatSec.querySelector<HTMLButtonElement>('[data-disclosure-row="group-access-blocked"] > button')!;
    expect(blockedToggle).not.toBeNull();
    expect(blockedToggle.getAttribute("aria-expanded")).toBe("false");
    expect(blockedToggle.textContent).toContain("1");
    expect(chatSec.textContent).not.toContain("Spammer");
    act(() => blockedToggle.click());
    await flush();
    expect(chatSec.textContent).toContain("Spammer");

    // L2-A Card 3: 6 core switches immediately visible; advanced tuning folded until expanded.
    for (const key of FEISHU_CORE_FEATURE_KEYS) {
      const f = FEATURES.find((x) => x.key === key)!;
      expect(chatSec.querySelector(`[role="switch"][aria-label="${f.title}"]`), `core ${key}`).not.toBeNull();
    }
    const advToggle = chatSec.querySelector<HTMLButtonElement>('[data-disclosure-row="feishu-advanced-tuning"] > button')!;
    expect(advToggle.getAttribute("aria-expanded")).toBe("false");
    expect(chatSec.querySelector(`[aria-label="${t("settings-feishubot.nudge_title")}"]`)).toBeNull();
    act(() => advToggle.click());
    await flush();
    expect(chatSec.querySelector(`[aria-label="${t("settings-feishubot.nudge_title")}"]`)).not.toBeNull();
    expect(chatSec.querySelector(`[aria-label="${t("settings-feishubot.source_report_delay_title")}"]`)).not.toBeNull();

    // L2-B: larkcli reading + folded triage/docs + relocated LarkSync (Remove inside ⋯ menu + KnowledgeScopeRow) + PolicySummaryRow + Subscriptions.
    const inboxSec = section("inbox")!;
    expect(inboxSec.querySelector("[data-feishu-read-card]")).not.toBeNull();
    const triageToggle = inboxSec.querySelector<HTMLButtonElement>('[data-disclosure-row="feishu-triage-docs"] > button')!;
    expect(triageToggle.getAttribute("aria-expanded")).toBe("false");
    expect(inboxSec.textContent).toContain("Alice Corp");
    expect(inboxSec.querySelector('[data-settings-row="knowledge-scope-shortcut"]')).not.toBeNull();
    expect(inboxSec.querySelector('[data-policy-provider="lark"]')).not.toBeNull();
    expect(inboxSec.textContent).not.toContain(t("settings-feishubot.read_more"));

    // L3 Related context: ConnectedWorkGroup + folded Agents driven in Feishu with resolved machine names.
    const related = host.querySelector("[data-feishu-related]")!;
    expect(related.textContent).toContain("Release checklist");
    const agentsToggle = related.querySelector<HTMLButtonElement>('[data-disclosure-row="feishu-agents"] > button')!;
    expect(agentsToggle.getAttribute("aria-expanded")).toBe("false");
    expect(agentsToggle.textContent).toContain("2");
    act(() => agentsToggle.click());
    await flush();
    expect(related.textContent).toContain("MacBook Pro");
    expect(related.textContent).toContain("Studio Mac");

    // L4 Credentials & DangerZone: folded credentials + lark-cli profile; DangerZone opens Dialog before unpairing.
    const mgmtSec = section("management")!;
    const credToggle = mgmtSec.querySelector<HTMLButtonElement>('[data-disclosure-row="feishu-credentials"] > button')!;
    expect(credToggle.getAttribute("aria-expanded")).toBe("false");
    act(() => credToggle.click());
    await flush();
    expect(mgmtSec.querySelector('input[aria-label="App ID"]')).not.toBeNull();
    expect(mgmtSec.querySelector(`select[aria-label="${t("settings-feishubot.larkcli_profile_title")}"]`)).not.toBeNull();

    const danger = mgmtSec.querySelector("[data-integration-danger]")!;
    const unpairBtn = [...danger.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("settings-feishubot.unpair"))!;
    act(() => unpairBtn.click());
    await flush();
    const dialog = document.body.querySelector('[role="dialog"]')!;
    expect(dialog).not.toBeNull();
    expect(dialog.textContent).toContain(t("settings-feishubot.unpair_confirm"));
    const confirmBtn = [...dialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("settings-feishubot.unpair"))!;
    await act(async () => confirmBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "DELETE" && r.url.includes("/bots/feishu/owner"))).toBe(true);
  });

  it("shows conditional Hero alert bar for missing lark-cli scopes and quick actions when unpaired or missing secret", async () => {
    connectors[0] = {
      ...connectors[0],
      status: "no_permission",
      missing_scopes: ["im:message:readonly"],
      guide_url: "https://open.feishu.cn/app",
    };
    feishuBot = makeFeishuBot({ owner: null, connected: false });
    act(() => {
      root.render(<IntegrationDetail target={{ kind: "builtin", id: "feishu-bot", manager: "assistant" }} />);
    });
    await flush();

    const hero = host.querySelector("[data-integration-hero]")!;
    expect(hero.textContent).toContain(t("settings-feishubot.pair"));
    expect(hero.textContent).toContain(t("settings-feishubot.read_missing_title"));
    expect(hero.textContent).toContain(t("settings-feishubot.read_open_platform"));

    // Without secret: Hero quick action offers scan-to-create.
    feishuBot = makeFeishuBot({ has_secret: false, app_id: "", owner: null, connected: false });
    act(() => {
      root.render(<IntegrationDetail target={{ kind: "builtin", id: "feishu-bot", manager: "assistant" }} key="no-secret" />);
    });
    await flush();
    expect(host.querySelector("[data-integration-hero]")!.textContent).toContain(t("settings-feishubot.create_start"));
  });
});

describe("Phase 3 PR 5 — 2. Auth + Data-stream Extension (Steam, §3.8)", () => {
  it("deduplicates Connection status & Sign out when showAuth is true, shows last_sync in Hero, renders PolicySummaryRow with hideEmptyFlows, and consolidates destructive actions in L4 DangerZone", async () => {
    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "steam", connectorId: "steam_conn", manager: "assistant" }} />);
    });
    await flush();

    const hero = host.querySelector("[data-integration-hero]")!;
    expect(hero.textContent).toContain("gamer42");
    expect(hero.textContent).toContain(ago(connectors[2].last_sync!));

    // No duplicate Connection status card and no Sign out inside top connection or inbox sections.
    expect(host.textContent).not.toContain(t("settings-integrations.connector_status_title"));
    const inboxSec = section("inbox")!;
    expect(inboxSec.textContent).not.toContain(t("settings-extensionauth.sign_out"));
    expect(inboxSec.textContent).not.toContain(t("settings-hubconnector.delete_data"));
    expect(inboxSec.textContent).not.toContain(t("settings-hubconnector.delete_archive"));
    expect(inboxSec.querySelector('[data-policy-provider="steam_conn"]')).not.toBeNull();

    // Empty ConnectedWorkGroup is hidden.
    expect(host.querySelector("[data-connected-work-count]")).toBeNull();

    // All destructive actions consolidated in L4 DangerZone with Dialog confirmation.
    const danger = section("management")!.querySelector("[data-integration-danger]")!;
    expect(danger.textContent).toContain(t("settings-extensionauth.sign_out"));
    expect(danger.textContent).toContain(t("settings-hubconnector.delete_data"));
    expect(danger.textContent).toContain(t("settings-hubconnector.delete_archive"));
    expect(danger.textContent).toContain(t("settings-extensions.uninstall"));

    const signOutBtn = [...danger.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("settings-extensionauth.sign_out"))!;
    act(() => signOutBtn.click());
    await flush();
    const dialog = document.body.querySelector('[role="dialog"]')!;
    expect(dialog).not.toBeNull();
    const confirmBtn = [...dialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("settings-extensionauth.sign_out"))!;
    await act(async () => confirmBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.url.includes("/extensions/steam/-/auth/logout"))).toBe(true);
  });

  it("shows a single Sign in CTA in Hero when signed out without duplicating Sign in in body", async () => {
    extensions.steam = {
      ...extensions.steam,
      auth: { title: "Steam account", state: "signed_out" },
    };
    connectors = connectors.map((c) => (c.id === "steam_conn" ? { ...c, status: "not_signed_in", account: undefined } : c));
    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "steam", connectorId: "steam_conn", manager: "assistant" }} />);
    });
    await flush();

    const signInText = signInLabel(extensions.steam.auth!);
    const signInButtons = [...host.querySelectorAll<HTMLButtonElement>("button")].filter((b) => b.textContent?.includes(signInText));
    expect(signInButtons).toHaveLength(1);
    expect(host.querySelector("[data-integration-hero]")!.contains(signInButtons[0])).toBe(true);
    expect(host.textContent).not.toContain(t("settings-integrations.connector_status_title"));
  });
});

describe("Phase 3 PR 5 — 3. Channel + Multi-config Extension & Deterministic Sectioning (§3.9)", () => {
  it("partitions secrets purely from static declarations (section and required), never runtime set state", () => {
    const secrets: ExtensionSecret[] = [
      { name: "req_set", title: "Req Set", required: true, set: true },
      { name: "req_unset", title: "Req Unset", required: true, set: false },
      { name: "conn_opt_unset", title: "Conn Opt Unset", section: "connection", required: false, set: false },
      { name: "conn_opt_set", title: "Conn Opt Set", section: "connection", required: false, set: true },
      { name: "implicit_unset", title: "Implicit Unset", set: false },
      { name: "implicit_set", title: "Implicit Set", set: true },
      { name: "opt_unset", title: "Opt Unset", required: false, set: false },
      { name: "opt_set", title: "Opt Set", required: false, set: true },
      { name: "chan_secret", title: "Chan Secret", section: "channel", set: false },
      { name: "inbox_secret", title: "Inbox Secret", section: "inbox", set: true },
      { name: "adv_secret", title: "Adv Secret", section: "advanced", set: false },
      { name: "list_secret", title: "List Secret", list: "items", required: true, set: false },
    ];
    const res = partitionExtensionSecrets(secrets);
    expect(res.connection.map((s) => s.name)).toEqual(["req_set", "req_unset", "conn_opt_unset", "conn_opt_set"]);
    expect(res.channel.map((s) => s.name)).toEqual(["chan_secret"]);
    expect(res.inbox.map((s) => s.name)).toEqual(["inbox_secret"]);
    expect(res.general.map((s) => s.name)).toEqual(["implicit_unset", "implicit_set", "opt_unset", "opt_set"]);
    expect(res.advanced.map((s) => s.name)).toEqual(["adv_secret"]);

    const fallback = partitionExtensionSecrets(secrets, { hasChannelSection: false, hasInboxSection: false });
    expect(fallback.channel).toEqual([]);
    expect(fallback.inbox).toEqual([]);
    expect(fallback.general.map((s) => s.name)).toEqual(["implicit_unset", "implicit_set", "opt_unset", "opt_set", "chan_secret", "inbox_secret"]);
  });

  it("keeps all unsectioned config fields in general in manifest order without >6 auto-folding", () => {
    const fields: ExtensionField[] = [
      { name: "api_key", type: "string", title: "API Key", required: true },
      { name: "enabled_flag", type: "boolean", title: "Enabled Flag" },
      { name: "node_machines", type: "array", title: "Devices" },
      { name: "first_obj", type: "object", title: "First Obj", fields: [{ name: "a", type: "string" }] },
      { name: "opt_1", type: "string", title: "Opt 1" },
      { name: "opt_2", type: "integer", title: "Opt 2" },
      { name: "second_obj", type: "object", title: "Second Obj", fields: [{ name: "b", type: "string" }] },
      { name: "adv_only", type: "integer", title: "Adv Only", section: "advanced" },
    ];
    const parts = partitionExtensionFields(fields);
    expect(parts.general.map((f) => f.name)).toEqual(["api_key", "enabled_flag", "node_machines", "first_obj", "opt_1", "opt_2", "second_obj"]);
    expect(parts.advanced.map((f) => f.name)).toEqual(["adv_only"]);
  });

  it("merges channel delivery, routing and features with an independent switch and opens folded validation errors", async () => {
    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "larkx", channelId: "larkx_chat", manager: "assistant" }} />);
    });
    await flush();

    // Hero has Send test button once.
    const hero = host.querySelector("[data-integration-hero]")!;
    expect([...hero.querySelectorAll("button")].some((b) => b.textContent?.includes(t("settings-channels.send_test")))).toBe(true);

    // L2 Connection has required App Secret, NOT unsectioned optional Webhook Signing Key.
    const connSec = section("connection")!;
    expect(connSec.textContent).toContain("App Secret");
    expect(connSec.textContent).not.toContain("Webhook Signing Key");

    // L2 Channel merges Send-to, routing, features and the independent switch in one card.
    const chanSec = section("channel")!;
    expect(chanSec.textContent).toContain(t("settings-channels.target_row"));
    expect(chanSec.textContent).toContain(t("settings-integrations.thread_mode_title"));
    expect(chanSec.textContent).toContain("Questions & approvals");
    expect(chanSec.textContent).toContain(t("settings-channels.enable", { name: "LarkX Chat" }));
    expect(chanSec.textContent).not.toContain(t("settings-integrations.thread_idle_hours_title"));
    // Zero nested 3-layer h2 headings inside the merged channel routing card.
    const mergedCard = chanSec.querySelector('[data-settings-group="channel-routing-delivery"]')!;
    expect(mergedCard.querySelectorAll("h2")).toHaveLength(0);

    // Switching thread_mode to per_group_and_topic reveals thread_idle_hours and quick preset chips.
    const groupTopicOpt = [...chanSec.querySelectorAll<HTMLButtonElement>('[role="radio"], button')].find((b) =>
      b.textContent?.includes(t("settings-integrations.thread_mode_group_topic_title")),
    )!;
    await act(async () => groupTopicOpt.click());
    await flush();
    expect(chanSec.textContent).toContain(t("settings-integrations.thread_idle_hours_title"));
    const preset72 = chanSec.querySelector<HTMLButtonElement>('[data-idle-preset="72"]')!;
    expect(preset72).not.toBeNull();
    await act(async () => preset72.click());
    await flush();
    expect(requests.some((r) => r.method === "PUT" && r.url.includes("/channels/larkx_chat") && (r.body as { thread_idle_hours?: number })?.thread_idle_hours === 72)).toBe(true);

    // Static capabilities & recent chats are demoted into folded L3 DisclosureRow.
    const actToggle = host.querySelector<HTMLButtonElement>('[data-disclosure-row="channel-activity-capabilities"] > button')!;
    expect(actToggle.getAttribute("aria-expanded")).toBe("false");
    expect(host.textContent).not.toContain("Sprint planning");
    act(() => actToggle.click());
    await flush();
    expect(host.textContent).toContain("Sprint planning");

    // >6 unsectioned fields + optional unsectioned secret stay visible in L2 extension-settings; only explicit section="advanced" folds into DisclosureRow.
    const extSec = section("extension-settings")!;
    expect(extSec.textContent).toContain("Workspace ID");
    expect(extSec.textContent).toContain("Auto Reply");
    expect(extSec.textContent).toContain("Filter Rules");
    expect(extSec.textContent).toContain("Custom Prefix");
    expect(extSec.textContent).toContain("Proxy URL");
    expect(extSec.textContent).toContain("Extra Tuning");
    expect(extSec.textContent).toContain("Webhook Signing Key");
    const moreToggle = extSec.querySelector<HTMLButtonElement>('[data-disclosure-row="advanced"] > button')!;
    expect(moreToggle.getAttribute("aria-expanded")).toBe("false");
    expect(extSec.querySelector('[data-field="rate_limit"]')).toBeNull();

    // Open folded explicit section="advanced" disclosure, enter invalid value (rate_limit = 999 > max 100) and verify exact unsaved count + auto-open on validation error.
    act(() => moreToggle.click());
    await flush();
    const rateInput = extSec.querySelector<HTMLInputElement>('[data-field="rate_limit"] input')!;
    act(() => setInputValue(rateInput, "999"));
    await flush();
    expect(host.textContent).toContain(t("settings-integrations.extension_config_unsaved", { count: 1 }));

    // Re-collapse, then click Save -> server returns validation error on folded rate_limit -> disclosure auto-opens.
    act(() => moreToggle.click());
    await flush();
    expect(moreToggle.getAttribute("aria-expanded")).toBe("false");
    const saveBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("common.save"))!;
    await act(async () => saveBtn.click());
    await flush();
    expect(moreToggle.getAttribute("aria-expanded")).toBe("true");
  });

  it("keeps channel enable switch visible with a disabled notice when the channel itself is disabled", async () => {
    channels.larkx_chat = { ...channels.larkx_chat, enabled: false, state: "disabled" };
    extensions.larkx.contributions![0].enabled = false;
    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "larkx", channelId: "larkx_chat", manager: "assistant" }} />);
    });
    await flush();
    const chanSec = section("channel")!;
    expect(chanSec.textContent).toContain(t("settings-integrations.channel_disabled_notice"));
    expect(chanSec.querySelector(`[role="switch"][aria-label="${t("settings-channels.enable", { name: "LarkX Chat" })}"]`)).not.toBeNull();
  });

  it("pauses and resumes an independent channel on a composite extension without changing the extension or connector", async () => {
    const connector: HubConnector = { id: "larkx-records", name: "LarkX Records", status: "ok", enabled: true, capabilities: ["login", "archive"] };
    connectors.push(connector);
    extensions.larkx.contributes!.connectors = [connector.id];
    extensions.larkx.contributions!.push({ point: "connectors", id: connector.id, enabled: true, can_disable: false, via: "connector" });
    await act(async () => root.render(<IntegrationDetail target={{ kind: "extension", id: "larkx", manager: "assistant" }} />));
    await flush();
    const channel = () => section("channel")!.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${t("settings-channels.enable", { name: "LarkX Chat" })}"]`)!;
    const connectorSwitch = section("connection")!.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${t("lib-connectors.switch_sync", { name: connector.name })}"]`)!;
    expect(connectorSwitch.getAttribute("aria-checked")).toBe("true");
    expect(channel().getAttribute("aria-checked")).toBe("true");
    await act(async () => channel().click());
    await flush();
    expect(channel().getAttribute("aria-checked")).toBe("false");
    expect(section("channel")!.textContent).toContain(t("settings-integrations.channel_disabled_notice"));
    await act(async () => channel().click());
    await flush();
    expect(channel().getAttribute("aria-checked")).toBe("true");
    expect(requests.filter((request) => request.method === "PUT").map(({ url, body }) => ({ path: url.split("?")[0], body }))).toEqual([
      { path: "/api/v1/extensions/larkx/-/contributions/channel/larkx_chat", body: { enabled: false } },
      { path: "/api/v1/extensions/larkx/-/contributions/channel/larkx_chat", body: { enabled: true } },
    ]);
  });

  it.each(["list[0].field", "list.0.field"])("unfolds the entry field when a save returns %s", async (errorPath) => {
    invalidArrayPath = errorPath;
    extensions.larkx.form!.fields!.push({ name: "list", type: "array", title: "Saved entries", section: "advanced", secret: { name: "token", title: "Token" },
      items: { name: "entry", type: "object", fields: [{ name: "field", type: "string", title: "Entry label" }] } });
    extensions.larkx.config!.list = [{ _id: "example-entry", field: "Initial" }];
    await act(async () => root.render(<IntegrationDetail target={{ kind: "extension", id: "larkx", manager: "assistant" }} />));
    await flush();
    const disclosure = section("extension-settings")!.querySelector<HTMLButtonElement>('[data-disclosure-row="advanced"] > button')!;
    await act(async () => disclosure.click());
    const entry = host.querySelector<HTMLInputElement>('[data-field="list[0].field"] input')!;
    await act(async () => setInputValue(entry, "Rejected"));
    await act(async () => disclosure.click());
    expect(disclosure.getAttribute("aria-expanded")).toBe("false");
    const save = [...host.querySelectorAll<HTMLButtonElement>("button")].find((button) => button.textContent === t("common.save"))!;
    await act(async () => save.click());
    await flush();
    expect(disclosure.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector('[data-field="list[0].field"] [role="alert"]')?.textContent).toBe("Choose a valid label");
  });
});

describe("Phase 3 PR 5 — 4. Tool Extensions & iMessage (§3.10)", () => {
  it("promotes uiPages workbench and device toggles to top of L2 for tool extensions", async () => {
    const onPage = vi.fn();
    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "toolkit", manager: "assistant" }} onPage={onPage} />);
    });
    await flush();

    const sec = section("extension-settings")!;
    expect(sec.textContent).toContain("Kanban Board");
    expect(sec.textContent).toContain("Enabled Computers");
    // Extension workbench appears before management section.
    expect(sectionIds().indexOf("extension-settings")).toBeLessThan(sectionIds().indexOf("management"));
    const boardBtn = [...sec.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("Kanban Board"))!;
    act(() => boardBtn.click());
    expect(onPage).toHaveBeenCalledWith("toolkit", "board", "assistant");
  });

  it("isolates iMessage hub-data deletion into L4 DangerZone with Dialog and disables delete while Hand to Persona is on", async () => {
    act(() => {
      root.render(<IntegrationDetail target={{ kind: "builtin", id: "imessage", manager: "assistant" }} onSettings={vi.fn()} />);
    });
    await flush();

    // L2 inbox card has Hand to Persona & Inbox/Knowledge switches, NO inline red delete button.
    const inboxSec = section("inbox")!;
    expect(inboxSec.textContent).toContain(t("settings-hubconnector.imessage_ai"));
    expect(inboxSec.textContent).not.toContain(t("settings-hubconnector.imessage_delete"));

    // L4 DangerZone has imessage_delete disabled while ai === true with an explicit reason hint.
    const danger = section("management")!.querySelector("[data-integration-danger]")!;
    expect(danger.textContent).toContain(t("settings-hubconnector.imessage_delete_blocked"));
    const delBtn = [...danger.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("settings-hubconnector.delete"))!;
    expect(delBtn.disabled).toBe(true);

    // Turn off Hand to Persona -> delete becomes enabled and blocked hint clears -> opens Dialog -> confirms DELETE /imessage/data.
    const aiSwitch = inboxSec.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${t("settings-hubconnector.imessage_ai")}"]`)!;
    await act(async () => aiSwitch.click());
    await flush();
    expect(delBtn.disabled).toBe(false);
    expect(danger.textContent).not.toContain(t("settings-hubconnector.imessage_delete_blocked"));
    act(() => delBtn.click());
    await flush();
    const dialog = document.body.querySelector('[role="dialog"]')!;
    expect(dialog).not.toBeNull();
    const confirmBtn = [...dialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("settings-hubconnector.delete"))!;
    await act(async () => confirmBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "DELETE" && r.url.includes("/imessage/data"))).toBe(true);
    expect(danger.textContent).toContain(t("lib-connectors.deleted_with_inbox", { chats: 2, people: 1, inbox: 3 }));
  });

  it("shows the read-only note and no handing-off or deletion control when the hub omits the Messages setting", async () => {
    imessageAI = undefined;
    await act(async () => root.render(<IntegrationDetail target={{ kind: "builtin", id: "imessage", manager: "assistant" }} />));
    await flush();
    expect(host.textContent).toContain(t("settings-hubconnector.imessage_read_only"));
    expect(host.querySelector(`[role="switch"][aria-label="${t("settings-hubconnector.imessage_ai")}"]`)).toBeNull();
    expect(host.querySelector("[data-integration-danger]")).toBeNull();
  });

  it("blocks Messages changes and deletion while a write is pending, then displays its failure and restores the controls", async () => {
    imessageAI = false;
    const originalFetch = fetch;
    let fail!: (error: Error) => void;
    vi.stubGlobal("fetch", (input: RequestInfo | URL, init?: RequestInit) =>
      String(input).includes("/imessage/settings") && init?.method === "PUT"
        ? new Promise((_, reject) => { fail = reject; })
        : originalFetch(input, init));
    await act(async () => root.render(<IntegrationDetail target={{ kind: "builtin", id: "imessage", manager: "assistant" }} />));
    await flush();
    const handoff = host.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${t("settings-hubconnector.imessage_ai")}"]`)!;
    const remove = host.querySelector<HTMLButtonElement>("[data-integration-danger] button")!;
    expect(remove.disabled).toBe(false);
    await act(async () => handoff.click());
    expect(handoff.disabled).toBe(true);
    expect(remove.disabled).toBe(true);
    await act(async () => fail(new Error("Save failed")));
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("Save failed");
    expect(handoff.getAttribute("aria-checked")).toBe("false");
    expect(handoff.disabled).toBe(false);
    expect(remove.disabled).toBe(false);
  });
});

describe("Feishu Bot failure feedback", () => {
  it("surfaces Feishu Bot write failures via toast & inline credential alert and hides 404 PolicySummaryGroup without ghost card", async () => {
    vi.mocked(toast).mockClear();
    const fetchBase = fetch;
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes("/assistant/external-source-policies")) return Promise.resolve(notFound());
      if (url.includes("/api/v1/subscriptions/summary")) return Promise.resolve(ok({ active: 0, paused: 0, error: 0, total: 0 }));
      if (url.includes("/api/v1/bots/feishu") && init?.method === "PUT") {
        return Promise.resolve({
          ok: false,
          status: 500,
          text: async () => JSON.stringify({ error: "Feishu save rejected" }),
          headers: new Headers(),
        });
      }
      return fetchBase(input, init);
    }));

    await act(async () => root.render(<IntegrationDetail target={{ kind: "builtin", id: "feishu-bot", manager: "assistant" }} />));
    await flush();

    // 404 policy + 0 subscriptions -> entire feishu-policy-subs Group self-hides (no 0px ghost card).
    expect(host.querySelector('[data-settings-group="feishu-policy-subs"]')).toBeNull();
    // Section heading no longer duplicates "Danger" above DangerZone.
    const credDangerSec = section("management")!;
    expect(credDangerSec.querySelector("h2")?.textContent).toBe(t("settings-integrations.feishu_section_credentials_danger"));

    // Expanding credentials, editing App Secret, and clicking Save when PUT fails emits error toast AND shows inline alert inside credentials card.
    const credToggle = host.querySelector<HTMLButtonElement>('[data-disclosure-row="feishu-credentials"] > button')!;
    await act(async () => credToggle.click());
    await flush();
    const secretInput = host.querySelector<HTMLInputElement>('[data-disclosure-row="feishu-credentials"] input[aria-label="App Secret"]')!;
    act(() => setInputValue(secretInput, "new-secret-value"));
    await flush();
    const saveCredBtn = [...host.querySelectorAll<HTMLButtonElement>('[data-disclosure-row="feishu-credentials"] button')]
      .find((b) => b.textContent === t("settings-feishubot.verify_save"))!;
    await act(async () => saveCredBtn.click());
    await flush();

    expect(vi.mocked(toast)).toHaveBeenCalledWith(expect.stringContaining("Feishu save rejected"), "error");
    const inlineAlert = host.querySelector('[data-disclosure-row="feishu-credentials"] [role="alert"]');
    expect(inlineAlert?.textContent).toContain("Feishu save rejected");
  });
});
