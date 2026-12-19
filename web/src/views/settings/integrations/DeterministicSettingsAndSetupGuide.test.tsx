// @vitest-environment jsdom
// Regression tests for #18424 PR 2 (Refs #14802):
// - Deterministic extension field rendering (no >6 heuristic auto-folding; only explicit section="advanced" folds)
// - Static-only secret placement (never jumps on runtime !s.set; channel/inbox fallback never drops secrets)
// - Connection section ordering (sections.connection before connection secrets) and accurate non-misleading headings
// - Declarative Setup Guide Dialog in both unified IntegrationDetail (v2) and legacy Extensions settings
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../../i18n";
import { setPairedToken } from "../../../lib/api";
import type { ExtensionSecret, HubExtensionDetail } from "../../../lib/extensions";
import { resetManagerChoice } from "../../../lib/manager-choice";
import { setRoster } from "../../../lib/managers";
import { applyCompleteSessions } from "../../../lib/store";
import { safeSetupGuideUrl } from "../ExtensionSetupGuideDialog";
import { IntegrationDetail } from "../../../test/legacy-integration-detail";
import { partitionExtensionSecrets } from "./model";

vi.mock("../../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../../ui/atoms")>()),
  toast: vi.fn(),
}));
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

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
let extensions: Record<string, HubExtensionDetail>;

const flush = async () => {
  for (let i = 0; i < 14; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

function section(id: string): HTMLElement | null {
  return host.querySelector<HTMLElement>(`[data-integration-section="${id}"]`);
}

function setInputValue(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  setter.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
  input.dispatchEvent(new Event("change", { bubbles: true }));
}

beforeEach(() => {
  extensions = {};
  resetManagerChoice();
  setPairedToken("");
  setRoster({ default: "assistant", managers: [{ id: "assistant", name: "Default", builtin: true, online: true }] });
  applyCompleteSessions([SEED_SESSION], [], {
    features: ["channels", "extensions"],
    assistant: { manager: "assistant", integrations_v2: true } as never,
  });

  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const method = (init?.method ?? "GET").toUpperCase();
    if (url.includes("/api/v1/integrations/detail")) return notFound();
    if (url.includes("/api/v1/subscriptions/summary")) return ok({ active: 0, paused: 0, error: 0, total: 0 });
    if (url.includes("/api/v1/channels")) return ok({ channels: [] });
    if (url.includes("/api/v1/connectors")) return ok({ connectors: [] });
    if (url.includes("/assistant/extension-trust")) return notFound();

    const secretPut = url.match(/\/api\/v1\/extensions\/([^/?]+)\/-\/secrets\/([^/?]+)/);
    if (secretPut && method === "PUT") {
      const id = decodeURIComponent(secretPut[1]);
      const secretName = decodeURIComponent(secretPut[2]);
      const ext = extensions[id];
      if (!ext) return notFound();
      extensions[id] = {
        ...ext,
        secrets: (ext.secrets ?? []).map((s) => (s.name === secretName ? { ...s, set: true, hint: "9999" } : s)),
      };
      return ok(extensions[id]);
    }
    const extDetail = url.match(/\/api\/v1\/extensions\/([^/?]+)\/-\//);
    if (extDetail) {
      const id = decodeURIComponent(extDetail[1]);
      return extensions[id] ? ok(extensions[id]) : notFound();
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
  vi.restoreAllMocks();
});

describe("safeSetupGuideUrl", () => {
  it("accepts only absolute https:// URLs without credentials, whitespace, or backslashes", () => {
    expect(safeSetupGuideUrl("https://steamcommunity.com/dev/apikey")).toBe("https://steamcommunity.com/dev/apikey");
    expect(safeSetupGuideUrl("HTTPS://Example.COM/docs?step=1#api")).toBe("https://example.com/docs?step=1#api");
    expect(safeSetupGuideUrl("http://example.com/insecure")).toBeUndefined();
    expect(safeSetupGuideUrl("javascript:alert(1)")).toBeUndefined();
    expect(safeSetupGuideUrl("data:text/html,<h1>hi</h1>")).toBeUndefined();
    expect(safeSetupGuideUrl("https://user:pass@example.com/key")).toBeUndefined();
    expect(safeSetupGuideUrl("https://example.com/with space")).toBeUndefined();
    expect(safeSetupGuideUrl("https://example.com/back\\slash")).toBeUndefined();
    expect(safeSetupGuideUrl("/relative/path")).toBeUndefined();
    expect(safeSetupGuideUrl("")).toBeUndefined();
    expect(safeSetupGuideUrl(undefined)).toBeUndefined();
  });
});

describe("partitionExtensionSecrets static placement", () => {
  it("never changes placement when runtime set flips from false to true", () => {
    const base: ExtensionSecret[] = [
      { name: "conn_opt", title: "Conn Opt", section: "connection", required: false, set: false },
      { name: "conn_req", title: "Conn Req", section: "connection", required: true, set: false },
      { name: "legacy_req", title: "Legacy Req", required: true, set: false },
      { name: "legacy_opt", title: "Legacy Opt", required: false, set: false },
      { name: "legacy_implicit", title: "Legacy Implicit", set: false },
      { name: "empty_section_opt", title: "Empty Section Opt", section: "", set: false },
      { name: "empty_section_req", title: "Empty Section Req", section: "", required: true, set: false },
      { name: "adv_opt", title: "Adv Opt", section: "advanced", required: false, set: false },
      { name: "list_row", title: "List Row", list: "entries", required: true, set: false },
    ];
    const before = partitionExtensionSecrets(base);
    const after = partitionExtensionSecrets(base.map((s) => ({ ...s, set: true })));

    expect(before.connection.map((s) => s.name)).toEqual(["conn_opt", "conn_req", "legacy_req", "empty_section_req"]);
    expect(after.connection.map((s) => s.name)).toEqual(before.connection.map((s) => s.name));
    expect(before.general.map((s) => s.name)).toEqual(["legacy_opt", "legacy_implicit", "empty_section_opt"]);
    expect(after.general.map((s) => s.name)).toEqual(before.general.map((s) => s.name));
    expect(before.advanced.map((s) => s.name)).toEqual(["adv_opt"]);
    expect(after.advanced.map((s) => s.name)).toEqual(before.advanced.map((s) => s.name));
  });
});

describe("Deterministic Extension Settings Layout (IntegrationDetail v2)", () => {
  it("renders >6 unsectioned fields in exact manifest order without auto-folding non-boolean optional fields", async () => {
    extensions.steam_watcher = {
      id: "steam_watcher",
      name: "Steam Watcher",
      kind: "process",
      source: "installed",
      status: "running",
      version: "1.0.0",
      enabled: true,
      form: {
        fields: [
          { name: "steam_id", type: "string", title: "SteamID64" },
          { name: "region", type: "string", title: "Store Region" },
          { name: "currency", type: "string", title: "Currency" },
          { name: "wishlist_group", type: "object", title: "Wishlist Rules", fields: [{ name: "min_discount", type: "integer", title: "Min Discount" }] },
          { name: "poll_minutes", type: "integer", title: "Poll Minutes" },
          { name: "notify_friends", type: "boolean", title: "Notify Friends" },
          { name: "language", type: "string", title: "Language" },
          { name: "custom_tag", type: "string", title: "Custom Tag" },
        ],
      },
      config: {
        steam_id: "76561198000000000",
        region: "US",
        currency: "USD",
        wishlist_group: { min_discount: 40 },
        poll_minutes: 30,
        notify_friends: true,
        language: "en",
        custom_tag: "indie",
      },
    };

    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "steam_watcher", manager: "assistant" }} />);
    });
    await flush();

    const extSec = section("extension-settings")!;
    expect(extSec).not.toBeNull();
    // No explicit section="advanced" fields or secrets -> no Advanced disclosure at all.
    expect(extSec.querySelector("[data-integration-advanced]")).toBeNull();

    // All 8 unsectioned fields/groups are rendered immediately in exact manifest order.
    const fieldNames = [...extSec.querySelectorAll<HTMLElement>("[data-field]")].map((el) => el.getAttribute("data-field"));
    expect(fieldNames).toEqual([
      "steam_id",
      "region",
      "currency",
      "wishlist_group.min_discount",
      "poll_minutes",
      "notify_friends",
      "language",
      "custom_tag",
    ]);
  });

  it("places sections.connection before connection secrets, uses neutral heading for optional connection keys, and never jumps secrets after saving", async () => {
    extensions.steam_zero = {
      id: "steam_zero",
      name: "Steam Tracker",
      kind: "process",
      source: "installed",
      status: "running",
      version: "1.0.0",
      enabled: true,
      description: "Zero-session Steam profile and wishlist tracker.",
      form: {
        fields: [
          { name: "steam_id", type: "string", title: "SteamID64", section: "connection" },
          { name: "locale", type: "string", title: "Locale" },
          { name: "debug_http", type: "boolean", title: "Debug HTTP", section: "advanced" },
        ],
      },
      config: { steam_id: "76561198000000000", locale: "en", debug_http: false },
      secrets: [
        { name: "steam_api_key", title: "Steam Web API Key", description: "Optional key for higher rate limits", section: "connection", required: false, set: false },
        { name: "webhook_token", title: "Webhook Token", required: false, set: false },
        { name: "trace_token", title: "Trace Token", section: "advanced", required: false, set: false },
      ],
    };

    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "steam_zero", manager: "assistant" }} />);
    });
    await flush();

    const connSec = section("connection")!;
    expect(connSec).not.toBeNull();
    const steamFieldEl = connSec.querySelector('[data-field="steam_id"]')!;
    const connSecretsGroup = connSec.querySelector('[data-settings-group="extension-connection-secrets"]')!;
    expect(steamFieldEl).not.toBeNull();
    expect(connSecretsGroup).not.toBeNull();

    // sections.connection appears BEFORE connection secrets in DOM order.
    expect(Boolean(steamFieldEl.compareDocumentPosition(connSecretsGroup) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);

    // Optional connection secret uses neutral heading, NOT "required keys".
    expect(connSecretsGroup.textContent).toContain(t("settings-integrations.connection_secrets_title"));
    expect(connSecretsGroup.textContent).not.toContain(t("settings-integrations.required_secrets_title"));
    expect(connSecretsGroup.textContent).toContain("Steam Web API Key");

    // Unsectioned optional secret stays visible in extension-settings; only section="advanced" secret folds into Advanced.
    const extSec = section("extension-settings")!;
    const generalSecretsGroup = extSec.querySelector('[data-settings-group="extension-general-secrets"]')!;
    expect(generalSecretsGroup).not.toBeNull();
    expect(generalSecretsGroup.textContent).toContain("Webhook Token");
    expect(extSec.textContent).not.toContain("Trace Token");

    // Save the optional connection secret (set: false -> set: true) and verify it stays in Connection without jumping!
    const apiKeyRow = [...connSecretsGroup.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("Steam Web API Key"))!;
    act(() => apiKeyRow.click());
    await flush();
    const secretDialog = document.body.querySelector('[role="dialog"]')!;
    const secretInput = secretDialog.querySelector<HTMLInputElement>("input")!;
    act(() => setInputValue(secretInput, "super-secret-value-9999"));
    const saveSecretBtn = [...secretDialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("common.save"))!;
    await act(async () => saveSecretBtn.click());
    await flush();

    // Still in Connection section, still neutral heading, still NOT moved to extension-settings or Advanced!
    const connSecretsAfter = section("connection")!.querySelector('[data-settings-group="extension-connection-secrets"]')!;
    expect(connSecretsAfter.textContent).toContain("Steam Web API Key");
    expect(connSecretsAfter.textContent).toContain("9999");
    expect(connSecretsAfter.textContent).toContain(t("settings-integrations.connection_secrets_title"));
    expect(section("extension-settings")!.querySelector('[data-settings-group="extension-general-secrets"]')!.textContent).not.toContain("Steam Web API Key");

    // Save the unsectioned optional secret (set: false -> set: true) and verify it stays in extension-general-secrets!
    const webhookRow = [...section("extension-settings")!.querySelectorAll<HTMLButtonElement>('[data-settings-group="extension-general-secrets"] button')]
      .find((b) => b.textContent?.includes("Webhook Token"))!;
    act(() => webhookRow.click());
    await flush();
    const webhookDialog = document.body.querySelector('[role="dialog"]')!;
    act(() => setInputValue(webhookDialog.querySelector<HTMLInputElement>("input")!, "wh-9999"));
    const saveWhBtn = [...webhookDialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("common.save"))!;
    await act(async () => saveWhBtn.click());
    await flush();
    expect(section("extension-settings")!.querySelector('[data-settings-group="extension-general-secrets"]')!.textContent).toContain("Webhook Token");
    expect(section("connection")!.textContent).not.toContain("Webhook Token");

    // Expanding Advanced reveals explicit section="advanced" field AND section="advanced" secret.
    const advToggle = section("extension-settings")!.querySelector<HTMLButtonElement>('[data-disclosure-row="advanced"] > button')!;
    expect(advToggle.textContent).toContain(t("settings-integrations.advanced_title"));
    act(() => advToggle.click());
    await flush();
    expect(section("extension-settings")!.textContent).toContain("Debug HTTP");
    expect(section("extension-settings")!.textContent).toContain("Trace Token");
  });

  it("uses required-keys heading in connection when all connection secrets are required, and gracefully handles legacy hubs without section", async () => {
    extensions.legacy_ext = {
      id: "legacy_ext",
      name: "Legacy Ext",
      kind: "process",
      source: "installed",
      status: "running",
      version: "1.0.0",
      enabled: true,
      form: {
        fields: [{ name: "endpoint", type: "string", title: "Endpoint", section: "connection" }],
      },
      config: { endpoint: "https://api.example.com" },
      secrets: [
        // Legacy hub omits `section` on all secrets
        { name: "bot_token", title: "Bot Token", required: true, set: false },
        { name: "extra_key", title: "Extra Key", set: false },
      ],
    };

    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "legacy_ext", manager: "assistant" }} />);
    });
    await flush();

    const connSecrets = section("connection")!.querySelector('[data-settings-group="extension-connection-secrets"]')!;
    expect(connSecrets.textContent).toContain(t("settings-integrations.required_secrets_title"));
    expect(connSecrets.textContent).toContain("Bot Token");
    expect(connSecrets.textContent).not.toContain("Extra Key");

    // Implicit optional secret (omitted section & omitted required) stays stably in extension-settings even while unset.
    const generalSecrets = section("extension-settings")!.querySelector('[data-settings-group="extension-general-secrets"]')!;
    expect(generalSecrets.textContent).toContain("Extra Key");

    // No setup_guide -> no trigger button.
    expect(host.querySelector('[data-testid="extension-setup-guide-trigger"]')).toBeNull();
  });

  it("places channel/inbox secrets into matching sections when present and falls back to general secrets when absent", async () => {
    // 1. Extension WITHOUT channel or inbox sections: channel & inbox secrets must NOT be dropped.
    extensions.no_chan_inbox = {
      id: "no_chan_inbox",
      name: "Standalone Ext",
      kind: "process",
      source: "installed",
      status: "running",
      version: "1.0.0",
      enabled: true,
      secrets: [
        { name: "chan_token", title: "Channel Secret", section: "channel", required: false, set: false },
        { name: "inbox_token", title: "Inbox Secret", section: "inbox", required: false, set: false },
      ],
    };

    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "no_chan_inbox", manager: "assistant" }} />);
    });
    await flush();

    expect(section("channel")).toBeNull();
    expect(section("inbox")).toBeNull();
    const fallbackGroup = section("extension-settings")!.querySelector('[data-settings-group="extension-general-secrets"]')!;
    expect(fallbackGroup.textContent).toContain("Channel Secret");
    expect(fallbackGroup.textContent).toContain("Inbox Secret");

    // 2. Extension WITH channel and inbox sections: secrets land in their declared sections.
    extensions.with_chan_inbox = {
      id: "with_chan_inbox",
      name: "Full Ext",
      kind: "process",
      source: "installed",
      status: "running",
      version: "1.0.0",
      enabled: true,
      form: {
        fields: [
          { name: "chan_prefix", type: "string", title: "Channel Prefix", section: "channel" },
          { name: "inbox_rule", type: "string", title: "Inbox Rule", section: "inbox" },
        ],
      },
      config: { chan_prefix: "!", inbox_rule: "urgent" },
      secrets: [
        { name: "chan_token", title: "Channel Secret", section: "channel", required: false, set: false },
        { name: "inbox_token", title: "Inbox Secret", section: "inbox", required: false, set: false },
      ],
    };

    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "with_chan_inbox", manager: "assistant" }} />);
    });
    await flush();

    expect(section("channel")!.querySelector('[data-settings-group="extension-channel-secrets"]')!.textContent).toContain("Channel Secret");
    expect(section("inbox")!.querySelector('[data-settings-group="extension-inbox-secrets"]')!.textContent).toContain("Inbox Secret");
  });
});

describe("Declarative Setup Guide Dialog (IntegrationDetail v2 & legacy Extensions)", () => {
  const GUIDE_EXTENSION: HubExtensionDetail = {
    id: "steam_guide",
    name: "Steam Tracker",
    kind: "process",
    source: "installed",
    status: "running",
    version: "1.0.0",
    enabled: true,
    description: "Track Steam library and wishlist updates.",
    setup_guide: {
      title: "Connect your Steam profile",
      summary: "Follow these steps to find your SteamID64 and optional Web API key.",
      steps: [
        {
          title: "Find your SteamID64",
          description: "Open your Steam Account details page and copy the 17-digit Steam ID.",
          url: "https://store.steampowered.com/account/",
          link_label: "Open Steam Account",
        },
        {
          title: "Create an optional Web API key",
          description: "Register a key if you want private library sync.",
          url: "https://steamcommunity.com/dev/apikey",
        },
        {
          title: "Blocked unsafe HTTP link",
          description: "Insecure URLs must not render as clickable anchors.",
          url: "http://insecure.example.com/key",
          link_label: "Should Not Render",
        },
        {
          title: "Blocked javascript link",
          description: "Script URLs must never render.",
          url: "javascript:alert(1)",
          link_label: "Blocked Script",
        },
      ],
    },
  };

  it("opens and closes Setup Guide Dialog in IntegrationDetail (v2) and filters non-https links", async () => {
    extensions.steam_guide = structuredClone(GUIDE_EXTENSION);

    act(() => {
      root.render(<IntegrationDetail target={{ kind: "extension", id: "steam_guide", manager: "assistant" }} />);
    });
    await flush();

    const trigger = host.querySelector<HTMLButtonElement>('[data-testid="extension-setup-guide-trigger"]')!;
    expect(trigger).not.toBeNull();
    expect(trigger.textContent).toContain(t("settings-extensions.setup_guide_button"));

    act(() => trigger.click());
    await flush();

    const dialog = document.body.querySelector('[role="dialog"]')!;
    expect(dialog).not.toBeNull();
    expect(dialog.textContent).toContain("Connect your Steam profile");
    expect(dialog.textContent).toContain("Follow these steps to find your SteamID64");
    expect(dialog.querySelectorAll("[data-setup-guide-step]")).toHaveLength(4);

    const links = [...dialog.querySelectorAll<HTMLAnchorElement>("a[href]")];
    expect(links).toHaveLength(2);
    expect(links[0].getAttribute("href")).toBe("https://store.steampowered.com/account/");
    expect(links[0].getAttribute("target")).toBe("_blank");
    expect(links[0].getAttribute("rel")).toBe("noopener noreferrer");
    expect(links[0].textContent).toContain("Open Steam Account");

    expect(links[1].getAttribute("href")).toBe("https://steamcommunity.com/dev/apikey");
    expect(links[1].getAttribute("target")).toBe("_blank");
    expect(links[1].getAttribute("rel")).toBe("noopener noreferrer");
    expect(links[1].textContent).toContain(t("settings-extensions.setup_guide_open_link"));

    // Unsafe links are completely omitted as anchors while plain-text step copy still renders safely.
    expect(dialog.textContent).toContain("Blocked unsafe HTTP link");
    expect(dialog.textContent).not.toContain("Should Not Render");
    expect(dialog.textContent).not.toContain("Blocked Script");

    const closeBtn = [...dialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("common.close"))!;
    act(() => closeBtn.click());
    await flush();
    expect(document.body.querySelector('[role="dialog"][aria-modal="true"]')).toBeNull();
  });
});
