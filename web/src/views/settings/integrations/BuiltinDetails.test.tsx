// @vitest-environment jsdom
// Targeted unit & component tests for Phase 3 PR 4 built-in service detail refinements (#18077 / Refs #14802):
//   - Persona (kind === "app"): green "Available by default", direct Notifications/Devices shortcuts, conditional L3 recent, folded L4 capabilities
//   - GitHub: L1 Hero master switch + integrated status/alert strip, dynamic L2 priority (disconnected vs connected), PolicySummaryRow refresh, adjacent Saved repos, bottom DangerZone with Dialog
//   - Mail: L1 Hero "+ Add email" CTA without duplicates, compact L2 Inbox & Sync card with PolicySummaryRow, L3 ConnectedWorkGroup slot fix
//   - Lark Gateway & standalone connector:larkcli: no duplicate status/refresh, L2 accounts/display/policy, L3 ConnectedWorkGroup, L4 folded USES, larkcli jump hint to feishu-bot
import { installedMailbox, preloadMailbox } from "../../../test/installed-mailbox";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { connectModuleHub } from "../../../core/module-host";
import { policyOptionLabel } from "../../../features/external-sources/PolicyFields";
import { t } from "../../../i18n";
import { setPairedToken } from "../../../lib/api";
import type { ChannelDetail } from "../../../lib/channels";
import type { GitHubAuth, HubConnector } from "../../../lib/connectors";
import { integrationManagerID, integrationResourceID, type IntegrationCatalogItem } from "../../../lib/integrations-projection-wire";
import { resetManagerChoice } from "../../../lib/manager-choice";
import { setRoster } from "../../../lib/managers";
import { applyCompleteSessions, getState, subscribe } from "../../../lib/store";
import { IntegrationDetail } from "../../../test/legacy-integration-detail";
import { buildIntegrationCatalog } from "./catalog";
import { projectedCatalogItem, projectionStatus } from "./projectedCatalog";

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
let channels: Record<string, ChannelDetail>;
let connectors: HubConnector[];
let ghAuth: GitHubAuth;
let policies: Record<string, Record<string, unknown>>;
let bindingsByProvider: Record<string, unknown[]>;
let mailAccounts: { id: string; email: string; provider: string; status: string; last_error?: string }[];
let larkStatus: { configured: boolean; connected: boolean; name?: string; error?: string; last_event_at?: number };
let larkAccounts: { default: number; accounts: { id: number; name: string; tenant?: string; signed_in: boolean; unread: number }[] };

const flush = async () => {
  for (let i = 0; i < 14; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

const sectionIds = () =>
  [...host.querySelectorAll<HTMLElement>("[data-integration-section]")].map((el) => el.getAttribute("data-integration-section") || "");
const section = (id: string) => host.querySelector<HTMLElement>(`[data-integration-section="${id}"]`);

beforeEach(() => {
  requests = [];
  channels = {
    apps: {
      id: "apps",
      name: "Persona",
      kind: "app",
      source: "builtin",
      installed: true,
      enabled: true,
      state: "connected",
      read_only: true,
      description: "Chat and receive notifications across iPhone, Mac, Android, and web.",
      capabilities: { push: true, format: "markdown", asks: "buttons", images_in: true },
      surfaces: ["iPhone", "Mac", "Web"],
      bind: "none",
      waiting: { answers: 0, asks: 0 },
      conversations: [],
    },
  };
  connectors = [
    {
      id: "github",
      name: "GitHub",
      status: "ok",
      account: "@octocat",
      via: "MacBook Pro (gh)",
      last_sync: new Date(Date.now() - 120_000).toISOString(),
      enabled: true,
      archive: true,
      inbox: true,
      capabilities: ["login", "archive", "inbox"],
      options: { ci: "mine", muted_repos: ["org/noisy"], ignore_branches: ["train/*"] },
    },
    { id: "mail", name: "Mail", status: "ok", enabled: true, inbox: true, capabilities: ["inbox"] },
    {
      id: "larkcli",
      name: "Lark CLI",
      status: "ok",
      account: "Alice",
      enabled: true,
      archive: true,
      inbox: true,
      capabilities: ["login", "archive", "inbox"],
      options: { inbox_all_chats: [], documents: [], wiki_spaces: [], owned_all_comments: false, triage_rules: "" },
    },
  ];
  ghAuth = {
    source: "machine",
    machine: "m-mac",
    machines: [{ id: "m-mac", name: "MacBook Pro", state: "signed_in", account: "octocat" }],
    missing: [],
  };
  policies = {
    github: { mode: "realtime", action_role: "owner" },
    mail: { mode: "digest", digest_interval_minutes: 60, action_role: "fyi" },
    lark: { mode: "realtime", action_role: "fyi" },
  };
  bindingsByProvider = {
    github: [],
    mail: [],
    lark: [],
  };
  mailAccounts = [
    { id: "m1", email: "alice@example.com", provider: "imap", status: "ok" },
    { id: "m2", email: "bob@example.com", provider: "feishu", status: "ok" },
  ];
  larkStatus = {
    configured: true,
    connected: true,
    name: "Workspace Lark",
    last_event_at: Math.floor(Date.now() / 1000) - 120,
  };
  larkAccounts = {
    default: 1,
    accounts: [
      { id: 1, name: "Alice", tenant: "Acme", signed_in: true, unread: 3 },
      { id: 2, name: "Alice Personal", tenant: "Personal", signed_in: true, unread: 0 },
    ],
  };

  resetManagerChoice();
  setPairedToken("");
  setRoster({ default: "assistant", managers: [{ id: "assistant", name: "Default", builtin: true, online: true }] });
  applyCompleteSessions([SEED_SESSION]);
  applyCompleteSessions([SEED_SESSION], [], {
    features: ["channels", "connectors", "extensions", "lark", "source_subscriptions"],
    assistant: { machine_id: "hub", session_id: "main-1", manager: "assistant", integrations_v2: true, conversations: [] } as never,
  });
  connectModuleHub(getState, subscribe);

  vi.stubGlobal("fetch", vi.fn(async (input: string | URL, init?: RequestInit) => {
    const url = String(input);
    const method = (init?.method || "GET").toUpperCase();
    let body: unknown = undefined;
    if (typeof init?.body === "string" && init.body) {
      try { body = JSON.parse(init.body); } catch { body = init.body; }
    }
    requests.push({ url, method, body });

    if (url.includes("/channels/")) {
      const id = decodeURIComponent(/\/channels\/([^/?]+)/.exec(url)?.[1] ?? "");
      return channels[id] ? ok(channels[id]) : notFound();
    }
    if (url.includes("/connectors/github/auth")) {
      return ok(ghAuth);
    }
    if (url.includes("/connectors/github/data") && method === "DELETE") {
      return ok({ chats: 3, people: 2, inbox: 4 });
    }
    if (url.includes("/connectors/github/archive") && method === "DELETE") {
      return ok({ chats: 1, people: 1 });
    }
    if (url.includes("/connectors/") && url.endsWith("/settings") && method === "PUT") {
      const cid = decodeURIComponent(/\/connectors\/([^/]+)\/settings/.exec(url)?.[1] ?? "");
      const found = connectors.find((c) => c.id === cid);
      if (found && body && typeof body === "object") {
        Object.assign(found, body);
        return ok(found);
      }
      return notFound();
    }
    if (/\/connectors(\?|$)/.test(url)) {
      return ok({ connectors });
    }
    if (url.includes("/assistant/repositories")) {
      return ok({ repositories: [{ id: "r1", provider: "github" }, { id: "r2", provider: "github" }] });
    }
    if (url.includes("/assistant/external-source-policies")) {
      const q = new URL(url, "http://localhost").searchParams;
      const rawRef = q.get("external_ref");
      const ref = rawRef ? JSON.parse(rawRef) as { provider?: string } : {};
      const provider = ref.provider ?? "github";
      if (method === "PUT" && body && typeof body === "object") {
        policies[provider] = body as Record<string, unknown>;
        return ok({ external_ref: ref, policy: policies[provider] });
      }
      if (url.includes("/effective")) {
        return ok({ external_ref: ref, policy: policies[provider] ?? {}, provenance: {} });
      }
      return ok({ external_ref: ref, policy: policies[provider] ?? {} });
    }
    if (url.includes("/assistant/external-source-bindings")) {
      const q = new URL(url, "http://localhost").searchParams;
      const provider = q.get("provider") ?? "github";
      const rows = bindingsByProvider[provider] ?? [];
      return ok({ bindings: rows, total_count: rows.length, omitted_done_count: 0, done_only_supported: true });
    }
    if (url.includes("/mail/accounts")) {
      return ok({ accounts: mailAccounts });
    }
    if (url.includes("/mail/oauth/google/config")) {
      return ok({ configured: false });
    }
    if (url.includes("/lark/status")) {
      return ok(larkStatus);
    }
    if (url.includes("/lark/accounts")) {
      return ok(larkAccounts);
    }
    if (url.includes("/subscriptions/summary")) {
      return ok({ connectors: [] });
    }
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
  resetManagerChoice();
});

describe("Persona (kind === 'app') built-in detail & status", () => {
  it("maps read_only apps projection and legacy catalog items to green 'Available by default'", () => {
    const projected: IntegrationCatalogItem = {
      ref: { manager: integrationManagerID("assistant"), kind: "channel", id: integrationResourceID("apps") },
      name: "Persona",
      origin: "builtin_service",
      availability: { state: "read_only" },
      capabilities: ["channels"],
    };
    expect(projectionStatus(projected.availability, projected.ref)).toEqual({
      text: t("settings-integrations.status_default_available"),
      tone: "green",
    });
    const projRow = projectedCatalogItem(projected);
    expect(projRow.tone).toBe("green");
    expect(projRow.statusText).toBe(t("settings-integrations.status_default_available"));
    expect(projRow.subtitle).toBe(t("settings-integrations.persona_auto_subtitle"));

    const legacyItems = buildIntegrationCatalog({
      extensions: [],
      channels: [channels.apps],
      connectors: [],
      hasMail: false,
      hasLark: false,
      hasFeishuBot: false,
    });
    expect(legacyItems[0]?.tone).toBe("green");
    expect(legacyItems[0]?.statusText).toBe(t("settings-integrations.status_default_available"));
  });

  it("renders positive Hero status, direct Notifications/Devices + merged settings_url shortcuts, conditional recent activity, and bottom DisclosureRow capabilities", async () => {
    channels.apps.settings_url = "settings/general";
    const onSettings = vi.fn();

    await act(async () => {
      root.render(
        <IntegrationDetail
          target={{ kind: "builtin", id: "apps", channelId: "apps", connectorId: null, manager: "assistant" }}
          onSettings={onSettings}
        />,
      );
    });
    await flush();

    // L1 Hero: green dot + Available by default + auto-work subtitle, never "Read only" or "Chat & delivery" shell.
    const hero = host.querySelector("[data-integration-hero]")!;
    expect(hero.textContent).toContain(t("settings-integrations.status_default_available"));
    expect(hero.textContent).toContain(t("settings-integrations.persona_auto_subtitle"));
    expect(hero.textContent).not.toContain(t("settings-integrations.projection_read_only"));
    expect(hero.querySelector(".bg-green")).not.toBeNull();
    expect(section("channel")).toBeNull();
    expect(section("connection")).toBeNull();

    // L2 Related settings: Notifications, Paired devices, and merged channel.settings_url in ONE card.
    const relatedGroup = host.querySelector('[data-settings-group="persona-related-settings"]')!;
    expect(relatedGroup).not.toBeNull();
    const notifBtn = relatedGroup.querySelector<HTMLButtonElement>('[data-settings-row="persona-notifications"]')!;
    const devicesBtn = relatedGroup.querySelector<HTMLButtonElement>('[data-settings-row="persona-devices"]')!;
    const moreBtn = relatedGroup.querySelector<HTMLButtonElement>('[data-settings-row="persona-more-settings"]')!;
    expect(notifBtn).not.toBeNull();
    expect(devicesBtn).not.toBeNull();
    expect(moreBtn).not.toBeNull();

    act(() => notifBtn.click());
    act(() => devicesBtn.click());
    act(() => moreBtn.click());
    expect(onSettings).toHaveBeenNthCalledWith(1, "settings/notifications", "assistant");
    expect(onSettings).toHaveBeenNthCalledWith(2, "settings/devices", "assistant");
    expect(onSettings).toHaveBeenNthCalledWith(3, "settings/general", "assistant");

    // L3 Recent activity hidden when empty.
    expect(host.querySelector("[data-persona-recent]")).toBeNull();

    // L4 Capabilities folded in DisclosureRow and expandable.
    const capBtn = host.querySelector<HTMLButtonElement>('[data-disclosure-row="persona-capabilities"] > button')!;
    expect(capBtn.getAttribute("aria-expanded")).toBe("false");
    expect(capBtn.textContent).toContain("iPhone · Mac · Web");
    act(() => capBtn.click());
    expect(capBtn.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector('[data-disclosure-content="persona-capabilities"]')?.textContent).toContain("iPhone");

    // Now render with active waiting/conversations -> L3 Recent activity appears.
    channels.apps.waiting = { answers: 2, asks: 1 };
    channels.apps.conversations = [{ machine_id: "hub", session_id: "c1", title: "Trip planning", at: new Date().toISOString() }];
    act(() => root.render(null));
    await act(async () => {
      root.render(
        <IntegrationDetail
          target={{ kind: "builtin", id: "apps", channelId: "apps", connectorId: null, manager: "assistant" }}
          onSettings={onSettings}
        />,
      );
    });
    await flush();
    expect(host.querySelector("[data-persona-recent]")?.textContent).toContain("Trip planning");
  });
});

describe("GitHub built-in dynamic L1-L4 detail", () => {
  it("elevates Inbox & rules (with PolicySummaryRow & adjacent Saved repos) when connected, removes duplicate status card, and isolates destructive actions in L4 DangerZone", async () => {
    ghAuth.missing = [{ scope: "repo", affects: ["Private repository notifications"] }];
    bindingsByProvider.github = [
      { source: "explicit", binding_id: "b1", target_kind: "todo", target_id: "t1", target_title: "Ship PR 4", external_ref: { provider: "github", container: { kind: "repo", id: "nwverse/persona" } } },
    ];

    await act(async () => {
      root.render(<IntegrationDetail target={{ kind: "builtin", id: "github", manager: "assistant" }} />);
    });
    await flush();

    // L1 Hero: sole master switch + integrated account/via/last_sync + missing-scopes alert strip; NO duplicate Connection status card.
    const hero = host.querySelector("[data-integration-hero]")!;
    expect(hero.textContent).toContain("@octocat");
    expect(hero.textContent).toContain("MacBook Pro (gh)");
    expect(hero.querySelector('[data-integration-hero-control] [role="switch"]')).not.toBeNull();
    expect(hero.querySelector("[data-github-alert-strip]")?.textContent).toContain("Private repository notifications");
    expect(host.textContent).not.toContain(t("settings-integrations.connector_status_title"));

    // Dynamic order when connected: inbox (L2) -> connection (L3) -> management/danger (L4).
    expect(sectionIds()).toEqual(["inbox", "connection", "management"]);

    // L2 Card A (Sync & policy): inbox + archive switches + PolicySummaryRow (live summary, no inline delete archive!).
    const syncCard = section("inbox")!.querySelector('[data-settings-group="github-sync-policy"]')!;
    expect(syncCard.textContent).toContain(t("settings-hubconnector.to_inbox"));
    expect(syncCard.textContent).toContain(t("settings-hubconnector.to_knowledge"));
    const policyRow = syncCard.querySelector<HTMLElement>('[data-policy-provider="github"]')!;
    expect(policyRow.textContent).toContain(policyOptionLabel("realtime"));
    expect(policyRow.textContent).toContain(policyOptionLabel("owner"));
    expect(syncCard.textContent).not.toContain(t("settings-hubconnector.delete_archive"));

    // Clicking PolicySummaryRow opens ChannelDefaultsDialog, saves a change, and immediately refreshes summary.
    act(() => policyRow.querySelector<HTMLButtonElement>("button")!.click());
    await flush();
    const policyDialog = document.querySelector('[role="dialog"]')!;
    expect(policyDialog).not.toBeNull();
    const selects = [...policyDialog.querySelectorAll<HTMLSelectElement>("select")];
    const modeSelect = selects.find((s) => [...s.options].some((o) => o.value === "on_demand"))!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!.call(modeSelect, "on_demand");
      modeSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    const savePolicyBtn = [...policyDialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("common.save"))!;
    await act(async () => savePolicyBtn.click());
    await flush();
    expect(syncCard.querySelector('[data-policy-provider="github"]')?.textContent).toContain(policyOptionLabel("on_demand"));

    // L2 Card B (Repos & CI filters): muted repos + adjacent Saved repositories shortcut.
    expect(section("inbox")!.textContent).toContain("org/noisy");
    expect(section("inbox")!.querySelector('[data-settings-row="saved-repositories-shortcut"]')).not.toBeNull();

    // L3 (Account auth & connected work): auth source + ConnectedWorkGroup + Knowledge sync scope.
    expect(section("connection")!.querySelector('[data-settings-group="github-auth-source"]')).not.toBeNull();
    expect(section("connection")!.textContent).toContain("Ship PR 4");
    expect(section("connection")!.querySelector('[data-settings-row="knowledge-scope-shortcut"]')).not.toBeNull();

    // L4 DangerZone: Clear sync data & Delete knowledge archive with Dialog confirmation.
    const danger = host.querySelector("[data-integration-danger]")!;
    expect(danger).not.toBeNull();
    expect(danger.textContent).toContain(t("settings-hubconnector.delete_data"));
    expect(danger.textContent).toContain(t("settings-hubconnector.delete_archive"));

    // Clicking delete data opens Dialog and confirms DELETE /connectors/github/data.
    const deleteBtns = [...danger.querySelectorAll<HTMLButtonElement>("button")];
    act(() => deleteBtns[0].click());
    await flush();
    const dialog = document.querySelector('[role="dialog"]')!;
    expect(dialog.textContent).toContain(t("settings-hubconnector.delete_data_title", { name: "GitHub" }));
    const confirmBtn = [...dialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("settings-hubconnector.delete"))!;
    await act(async () => confirmBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "DELETE" && r.url.includes("/connectors/github/data"))).toBe(true);
  });

  it("floats Auth source & sign-in to L2 first when GitHub is disconnected", async () => {
    connectors[0] = {
      ...connectors[0],
      status: "not_signed_in",
      account: undefined,
      via: undefined,
      last_sync: undefined,
    };
    ghAuth = { source: "device", machines: [], missing: [] };

    await act(async () => {
      root.render(<IntegrationDetail target={{ kind: "builtin", id: "github", manager: "assistant" }} />);
    });
    await flush();

    // Dynamic order when disconnected: connection (L2 auth first!) -> inbox -> management.
    expect(sectionIds()).toEqual(["connection", "inbox", "management"]);
    expect(section("connection")!.querySelector('[data-settings-group="github-auth-source"]')).not.toBeNull();
    expect(section("connection")!.textContent).toContain(t("settings-hubconnector.sign_in_to", { name: "GitHub" }));
  });
});

describe("Mail built-in v2 detail", () => {
  it.skipIf(!installedMailbox)("places '+ Add email' in L1 Hero without duplicates, merges L2 Inbox & Sync + PolicySummaryRow, and lifts ConnectedWorkGroup to L3 after Inbox", async () => {
    await preloadMailbox("Settings");
    await preloadMailbox("InboxSwitch");
    mailAccounts = [
      { id: "m1", email: "alice@example.com", provider: "imap", status: "ok" },
      { id: "m2", email: "broken@example.com", provider: "imap", status: "error", last_error: "Auth failed" },
    ];
    bindingsByProvider.mail = [
      { source: "explicit", binding_id: "bm1", target_kind: "todo", target_id: "t2", target_title: "Follow up invoice", external_ref: { provider: "mail", channel: "m1" } },
    ];

    await act(async () => {
      root.render(<IntegrationDetail target={{ kind: "builtin", id: "mail", manager: "assistant" }} />);
    });
    await flush();

    // L1 Hero: "+ Add email" button in top-right control slot (only ONE on the page!), red dot for error account.
    const hero = host.querySelector("[data-integration-hero]")!;
    expect(hero.querySelector(".bg-red")).not.toBeNull();
    const heroAdd = hero.querySelector<HTMLButtonElement>('[data-testid="mail-hero-add"]')!;
    expect(heroAdd).not.toBeNull();
    const allAddButtons = [...host.querySelectorAll<HTMLButtonElement>("button")].filter((b) => b.textContent?.includes(t("settings-connectors.add_mail")));
    expect(allAddButtons).toHaveLength(1);

    // L2 Accounts card removes duplicate "Mail" group heading and does NOT embed ExternalSourceSettingsEntry inside connection.
    const connSection = section("connection")!;
    expect(connSection.textContent).toContain("alice@example.com");
    expect(connSection.querySelector("[data-external-source-settings]")).toBeNull();

    // L2 Inbox & Sync compact card holds MailInboxSwitch + PolicySummaryRow + Knowledge sync scope.
    const inboxSection = section("inbox")!;
    const syncCard = inboxSection.querySelector('[data-settings-group="mail-inbox-sync"]')!;
    expect(syncCard.textContent).toContain(t("settings-hubconnector.to_inbox"));
    expect(syncCard.querySelector('[data-policy-provider="mail"]')?.textContent).toContain("60");
    expect(syncCard.querySelector('[data-settings-row="knowledge-scope-shortcut"]')).not.toBeNull();

    // L3 ConnectedWorkGroup sits strictly AFTER L2 Inbox & Sync!
    const extSlot = host.querySelector('[data-integration-slot="external_sources"]')!;
    expect(extSlot.textContent).toContain("Follow up invoice");
    expect(inboxSection.compareDocumentPosition(extSlot) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    // Clicking L1 Hero "+ Add email" opens Add Mail dialog directly.
    act(() => heroAdd.click());
    await flush();
    expect(document.querySelector('[role="dialog"]')?.textContent).toContain(t("settings-connectors.add_mail_title"));
  });
});

describe("Lark Gateway (lark) & standalone connector:larkcli", () => {
  it("eliminates duplicate status/refresh, separates L2 accounts/display/policy, lifts L3 ConnectedWorkGroup, and folds USES into L4 DisclosureRow", async () => {
    bindingsByProvider.lark = [
      { source: "explicit", binding_id: "bl1", target_kind: "direction", target_id: "d1", target_title: "Design sync", external_ref: { provider: "lark" } },
    ];

    await act(async () => {
      root.render(<IntegrationDetail target={{ kind: "builtin", id: "lark", manager: "assistant" }} />);
    });
    await flush();

    // L1 Hero: connected status + account summary + last message time; NO local refresh button inside connection section!
    const hero = host.querySelector("[data-integration-hero]")!;
    expect(hero.querySelector(".bg-green")).not.toBeNull();
    expect(hero.textContent).toContain("Alice");
    expect(section("connection")!.querySelector(`button[aria-label="${t("settings-connectors.recheck")}"]`)).toBeNull();

    // L2 Accounts + Display cards in connection; Knowledge + PolicySummaryRow in inbox.
    expect(section("connection")!.querySelector('[data-settings-group="lark"]')?.textContent).toContain("Alice Personal");
    expect(section("connection")!.querySelector('[data-settings-group="lark-display"]')?.textContent).toContain(t("settings-larkdisplay.anti_recall"));
    expect(section("connection")!.querySelector("[data-external-source-settings]")).toBeNull();

    const inboxSection = section("inbox")!;
    expect(inboxSection.querySelector('[data-settings-row="knowledge-scope-shortcut"]')).not.toBeNull();
    expect(inboxSection.querySelector('[data-policy-provider="lark"]')?.textContent).toContain(policyOptionLabel("realtime"));

    // L3 ConnectedWorkGroup sits strictly after inbox.
    const extSlot = host.querySelector('[data-integration-slot="external_sources"]')!;
    expect(extSlot.textContent).toContain("Design sync");
    expect(inboxSection.compareDocumentPosition(extSlot) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    // L4 static USES folded in DisclosureRow and expandable.
    const usesBtn = host.querySelector<HTMLButtonElement>('[data-disclosure-row="lark-uses"] > button')!;
    expect(usesBtn.getAttribute("aria-expanded")).toBe("false");
    act(() => usesBtn.click());
    expect(usesBtn.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector('[data-disclosure-content="lark-uses"]')?.textContent).toContain(t("settings-connectors.use_inbox_detail"));
  });

  it("shows a gentle jump banner to feishu-bot on standalone connector:larkcli while keeping controls usable", async () => {
    const onOpenBuiltin = vi.fn();
    await act(async () => {
      root.render(
        <IntegrationDetail
          target={{ kind: "builtin", id: "larkcli", connectorId: "larkcli", manager: "assistant" }}
          hasFeishuBot
          onOpenBuiltin={onOpenBuiltin}
        />,
      );
    });
    await flush();

    const hint = host.querySelector("[data-larkcli-integrated-hint]")!;
    expect(hint).not.toBeNull();
    expect(hint.textContent).toContain(t("settings-integrations.larkcli_integrated_hint"));
    // Original larkcli controls remain readable & usable.
    expect(section("inbox")?.textContent).toContain(t("settings-hubconnector.to_inbox"));

    const jumpBtn = hint.querySelector<HTMLButtonElement>('[data-testid="larkcli-open-feishu-bot"]')!;
    act(() => jumpBtn.click());
    expect(onOpenBuiltin).toHaveBeenCalledWith("feishu-bot", "assistant");

    // Hidden when the assistant does not have feishu-bot.
    act(() => root.render(null));
    await act(async () => {
      root.render(
        <IntegrationDetail
          target={{ kind: "builtin", id: "larkcli", connectorId: "larkcli", manager: "assistant" }}
          hasFeishuBot={false}
          onOpenBuiltin={onOpenBuiltin}
        />,
      );
    });
    await flush();
    expect(host.querySelector("[data-larkcli-integrated-hint]")).toBeNull();
  });
});
