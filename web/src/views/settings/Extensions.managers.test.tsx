// @vitest-environment jsdom
// Scoped integration and connector settings follow the current assistant or the owner in the address.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return { ...real, useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T => select({ ...real.getState(), features: ["channels", "extension_manager", "extension_markets"] }) };
});
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { t } from "../../i18n";
import { readExternalDirections, readExternalPolicy } from "../../features/external-sources/api";
import { chooseManager, managerHeaderFor, resetManagerChoice } from "../../lib/manager-choice";
import { setRoster, type ManagerList } from "../../lib/managers";
import type { ExtensionTrust } from "../../lib/tracks";
import { decodeIntegrationsRoute } from "./integrations/compat/legacy-routes";
import { integrationManager, integrationScope } from "../../lib/settings-href";
import { IntegrationDetail } from "../../test/legacy-integration-detail";
import { Integrations } from "./Integrations";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ROSTER = {
  default: "assistant",
  managers: [
    { id: "assistant", name: "助手", online: true, builtin: true },
    { id: "m-1", name: "工作", online: true },
  ],
};
const DETAIL = {
  id: "example-wechat", name: "示例微信", kind: "process", status: "running", source: "installed", origin: "market:official/example-wechat", enabled: true,
  contributes: { channel: ["wechat"], connectors: ["wechat"] },
  auto_upgrade: false, upgrade: { market: "official", id: "example-wechat", from: "1.0.0", to: "1.1.0", state: "off" },
};
// the merged list: each manager's built-in copy, and the default's install from a market (a source with no word for it)
const LIST = [
  { id: "example-wechat", name: "示例微信", kind: "process", status: "running", source: "builtin", enabled: true, manager: "assistant" },
  { id: "example-gateway", name: "Example Gateway", kind: "quota", status: "running", source: "market", enabled: true, manager: "assistant" },
  { id: "example-wechat", name: "示例微信", kind: "process", status: "running", source: "builtin", enabled: true, manager: "m-1" },
];
const CHANNEL = { id: "wechat", name: "微信", kind: "im", source: "plugin", installed: true, enabled: true, state: "ready" };

let host: HTMLDivElement;
let root: Root;
let calls: { url: string; method: string; header: string | null; body?: string }[] = [];
let roster: (() => void) | null = null; // set: the roster's answer waits until it is called
let servedRoster: ManagerList;
let detail: Record<string, unknown> = DETAIL;
let grants: Record<string, ExtensionTrust>;

const reply = (body: unknown, status = 200) => ({ ok: status < 400, status, text: async () => JSON.stringify(body), headers: new Headers() });
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  calls = [];
  roster = null;
  servedRoster = ROSTER;
  detail = DETAIL;
  grants = {
    assistant: { extension: DETAIL.id, trust: "third_party", categories: ["finance"] },
    "m-1": { extension: DETAIL.id, trust: "owner", categories: [] },
  };
  resetManagerChoice();
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const header = new Headers(init?.headers).get("X-Persona-Manager");
    calls.push({ url, method: init?.method ?? "GET", header, body: init?.body as string | undefined });
    if (url.endsWith("/managers")) {
      if (roster === null) return reply(servedRoster);
      return new Promise((done) => (roster = () => done(reply(servedRoster))));
    }
    if (/\/(plugins|extensions)\/example-wechat\/-\/\?entry_lists=1(&object_lists=1)?$/.test(url)) return reply(detail);
    if (url.endsWith("/assistant/extension-trust")) return reply({ items: [grants[header ?? "assistant"]] });
    if (url.endsWith(`/assistant/extension-trust/${DETAIL.id}`) && init?.method === "PUT") {
      const grant = { extension: DETAIL.id, ...JSON.parse(String(init.body)) };
      grants[header ?? "assistant"] = grant;
      return reply(grant);
    }
    if (url.endsWith("/auth/tokens")) return reply({ current: "", tokens: [] });
    if (url.endsWith("/connectors")) {
      // the merged list: each manager's copy of the connector, stamped
      return reply({ connectors: [
        { id: "wechat", name: "微信", status: "ok", account: "home@example.com", inbox: false, manager: "assistant" },
        { id: "wechat", name: "微信", status: "ok", account: "work@example.com", inbox: true, manager: "m-1" },
      ] });
    }
    if (/\/(plugins|extensions)$/.test(url)) return reply({ extensions: LIST });
    if (url.includes("/connectors/wechat/settings")) return reply({ id: "wechat", name: "微信", status: "ok", inbox: false });
    if (url.endsWith("/channels")) return reply({ channels: header === "m-1" ? [CHANNEL] : [] });
    if (url.endsWith("/channels/wechat")) return reply({ ...CHANNEL, capabilities: {}, bind: "none", waiting: { answers: 0, asks: 0 } });
    if (url.includes("/-/catalog")) return reply({ markets: [{ id: "official", name: "官方", official: true }], extensions: [{ id: "example-wechat", name: "示例微信", market: "official", version: "1.1.0", installed: "1.0.0" }] });
    return reply({ error: "not found" }, 404);
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  setRoster(null);
  resetManagerChoice();
});


describe("another manager's extension page", () => {
  it("upgrades that manager's copy: the market page names it on its requests and on the consent", async () => {
    setRoster(ROSTER);
    const onUpgrade = vi.fn();
    await act(async () => root.render(<IntegrationDetail target={{ kind: "extension", id: DETAIL.id, manager: "m-1" }} onUpgrade={onUpgrade} />));
    await flush();
    const upgrade = [...host.querySelectorAll<HTMLButtonElement>('button')].find((button) => button.textContent === t("lib-extensions.action_upgrade"));
    expect(upgrade).toBeDefined();
    await act(async () => upgrade!.click());
    expect(onUpgrade).toHaveBeenCalledWith("official", DETAIL.id, "m-1");

    const onBack = vi.fn();
    await act(async () => root.render(<Integrations route={{ scope: integrationScope("m-1"), view: { kind: "item", market: "official", id: DETAIL.id }, filter: "all" }} onOpen={() => {}} onBack={onBack} />));
    await act(async () => vi.dynamicImportSettled());
    await flush();
    expect(calls.filter((c) => c.url.includes("/-/catalog")).map((c) => c.header)).toEqual(["m-1"]);
    expect(host.querySelector("[data-for-manager]")?.textContent).toContain("工作");
    const back = [...host.querySelectorAll("button")].find((button) => button.textContent === t("settings-extensionmarket.market_title"));
    await act(async () => back!.click());
    expect(onBack).toHaveBeenCalledOnce();
  });

  it("names the default on all scoped reads and stamps its external source bindings with the default owner", async () => {
    setRoster(ROSTER);
    await import("../../features/external-sources/ExternalSourceSettings");
    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: DETAIL.id, manager: "assistant" }} />));
    await flush();
    await readExternalPolicy("assistant", { provider: "wechat" }).catch(() => {});
    await readExternalDirections("assistant").catch(() => {});
    await act(async () => { await vi.dynamicImportSettled(); });
    const sw = host.querySelector<HTMLButtonElement>('[role="switch"][aria-label="加入收件箱"]')!;
    expect(sw.getAttribute("aria-checked")).toBe("false");
    expect(calls.some((c) => c.url.includes("/external-source-bindings/summary") && c.header === "assistant")).toBe(true);
    expect(calls.some((c) => c.url.includes("/assistant/external-source-policies") && c.header === "assistant")).toBe(true);
    expect(calls.some((c) => c.url.endsWith("/assistant/leaders") && c.header === "assistant")).toBe(true);
    expect(calls.filter((c) => c.url.endsWith("/assistant/extension-trust")).map((c) => c.header)).toEqual(["assistant"]);
    const detail = calls.find((c) => /example-wechat\/-\/\?entry_lists=1(&object_lists=1)?$/.test(c.url));
    expect(detail?.header).toBe("assistant");
    expect(calls.find((c) => c.url.endsWith("/connectors"))?.header).toBe("assistant");
  });

  it("targets the default assistant on external-source reads even when another assistant is chosen", async () => {
    setRoster(ROSTER);
    act(() => chooseManager("m-1"));
    await import("../../features/external-sources/ExternalSourceSettings");
    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: DETAIL.id, manager: "assistant" }} />));
    await flush();
    await readExternalPolicy("assistant", { provider: "wechat" }).catch(() => {});
    await readExternalDirections("assistant").catch(() => {});
    expect(calls.find((c) => c.url.includes("/external-source-bindings/summary"))?.header).toBe("assistant");
    expect(calls.find((c) => c.url.includes("/assistant/external-source-policies"))?.header).toBe("assistant");
    expect(calls.find((c) => c.url.endsWith("/assistant/leaders"))?.header).toBe("assistant");
  });

  it("edits the named assistant's grants in the integration detail while the sidebar stays on the default", async () => {
    servedRoster = { ...ROSTER, managers: ROSTER.managers.map((m) => ({ ...m, extension_info_access_scoped: m.id === "m-1" })) };
    setRoster(servedRoster);
    await act(async () => root.render(<IntegrationDetail target={{ kind: "extension", id: DETAIL.id, manager: "m-1" }} />));
    const owner = host.querySelector<HTMLButtonElement>("[data-extension-info-access] [role=switch]")!;
    expect(owner?.getAttribute("aria-checked")).toBe("true");
    await act(async () => owner.click());
    expect(calls.filter(({ url }) => url.includes("/assistant/extension-trust")).map(({ method, header }) => [method, header]))
      .toEqual([["GET", "m-1"], ["PUT", "m-1"], ["GET", "m-1"]]);
    expect(grants["m-1"].trust).toBe("third_party");
    expect(grants.assistant.categories).toEqual(["finance"]);
  });

  it.each([undefined, false])("keeps trust default-only when the other assistant advertises %s", async (capability) => {
    servedRoster = { ...ROSTER, managers: ROSTER.managers.map((m) => ({ ...m, extension_info_access_scoped: capability })) };
    setRoster(servedRoster);
    chooseManager("m-1");
    await act(async () => root.render(<IntegrationDetail target={{ kind: "extension", id: DETAIL.id, manager: "m-1" }} />));
    expect(host.querySelector("[data-extension-info-access]")).toBeNull();
    expect(calls.some(({ url }) => url.includes("/assistant/extension-trust"))).toBe(false);

    await act(async () => root.render(<IntegrationDetail target={{ kind: "extension", id: DETAIL.id, manager: "assistant" }} />));
    const owner = host.querySelector<HTMLButtonElement>("[data-extension-info-access] [role=switch]")!;
    expect(owner?.getAttribute("aria-checked")).toBe("false");
    await act(async () => owner.click());
    expect(calls.filter(({ url }) => url.includes("/assistant/extension-trust")).map(({ method, header }) => [method, header]))
      .toEqual([["GET", "assistant"], ["PUT", "assistant"], ["GET", "assistant"]]);
  });

  it("shows what the default's extension may read, with live switches", async () => {
    setRoster(ROSTER);
    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: DETAIL.id, manager: "assistant" }} />));
    await flush();
    const group = host.querySelector("[data-extension-info-access]")!;
    expect(group).not.toBeNull();
    const switches = [...group.querySelectorAll<HTMLButtonElement>('[role="switch"]')];
    expect(switches.length).toBeGreaterThan(0);
    expect(switches.every((sw) => !sw.disabled)).toBe(true);
  });

  it("a read-only extension's page shows what it may read without live switches", async () => {
    setRoster(ROSTER);
    detail = { ...DETAIL, source: "hub.json", read_only: true };
    act(() => root.render(<IntegrationDetail target={{ kind: "extension", id: DETAIL.id, manager: "assistant" }} />));
    await flush();
    const switches = [...host.querySelectorAll<HTMLButtonElement>('[data-extension-info-access] [role="switch"]')];
    expect(switches.length).toBeGreaterThan(0);
    expect(switches.every((sw) => sw.disabled)).toBe(true);
  });

  it("installs from the market for the current assistant", async () => {
    setRoster(ROSTER);
    act(() => chooseManager("m-1"));
    await act(async () => root.render(<Integrations route={{ scope: integrationScope(), view: { kind: "item", market: "official", id: DETAIL.id }, filter: "all" }} onOpen={() => {}} onBack={() => {}} />));
    await act(async () => vi.dynamicImportSettled());
    await flush();
    const catalog = calls.filter((c) => c.url.includes("/-/catalog"));
    expect(catalog.length).toBeGreaterThan(0);
    expect(catalog.every((c) => c.header === "m-1")).toBe(true);
  });
});

const drawLegacyIntegrationLink = async (tab: "connectors" | "channels", sub: string) => {
  const route = decodeIntegrationsRoute(tab, sub);
  await act(async () => root.render(<Integrations route={route} onOpen={() => {}} onBack={() => {}} />));
  await act(async () => vi.dynamicImportSettled());
  await flush();
};

describe("another manager's connector and channel details", () => {
  it("shows that manager's copy of the connector, and names it on the page's requests while open", async () => {
    setRoster(ROSTER);
    await drawLegacyIntegrationLink("connectors", "wechat@m-1");
    expect(host.textContent).toContain("work@example.com");
    expect(host.textContent).not.toContain("home@example.com");
    expect(calls.some((c) => c.url.endsWith("/connectors") && c.header === "m-1")).toBe(true);
    expect(managerHeaderFor("/connectors/wechat/settings")).toBeUndefined();
    await drawLegacyIntegrationLink("connectors", "wechat");
    expect(host.textContent).toContain("home@example.com");
    expect(managerHeaderFor("/connectors/wechat/settings")).toBeUndefined();
  });

  it("reads another manager's channel with its name", async () => {
    setRoster(ROSTER);
    await drawLegacyIntegrationLink("channels", "wechat@m-1");
    expect(calls.find((c) => c.url.endsWith("/channels/wechat"))?.header).toBe("m-1");
  });
});

describe("a page opened by an address that names no assistant, or another one", () => {
  it("opens a connector and a channel without `@` as the current assistant's", async () => {
    setRoster(ROSTER);
    act(() => chooseManager("m-1"));
    await drawLegacyIntegrationLink("connectors", "wechat");
    expect(host.textContent).toContain("work@example.com");
    expect(host.textContent).not.toContain("home@example.com");
    expect(calls.some((c) => c.url.endsWith("/connectors") && c.header === "m-1")).toBe(true);
    expect(managerHeaderFor("/connectors/wechat/settings")).toBeUndefined();
    await drawLegacyIntegrationLink("channels", "wechat");
    expect(calls.find((c) => c.url.endsWith("/channels/wechat"))?.header).toBe("m-1");
  });

  it("names whose it is beside the title when it is another assistant's than the current one's, and nowhere else", async () => {
    setRoster(ROSTER);
    await drawLegacyIntegrationLink("connectors", "wechat@m-1");
    expect(host.querySelector("[data-owner-mark=m-1]")?.textContent).toContain("工作");
    act(() => chooseManager("m-1"));
    await flush();
    expect(host.querySelector("[data-owner-mark]")).toBeNull();
  });
});

describe("Settings › Integrations extension rows", () => {
  it("says the current assistant is offline rather than that nothing is installed", async () => {
    servedRoster = { ...ROSTER, managers: [...ROSTER.managers, { id: "m-2", name: "家里", online: false }] };
    setRoster(servedRoster);
    act(() => chooseManager("m-2"));
    act(() => root.render(<Integrations route={{ scope: integrationScope(), view: { kind: "list" }, filter: "all" }} onOpen={() => {}} onBack={() => {}} />));
    await flush();
    // the page's own reason is plain words: in the red line, nothing folded (DESIGN_SYSTEM.md 3.10.1, #24539)
    expect(host.querySelector('[role="alert"]')?.textContent).toBe(t("settings-integrations.projection_load_error", { error: t("settings-integrations.projection_temporarily_unavailable") }));
    expect([...host.querySelectorAll("button[aria-expanded]")].some((b) => b.textContent?.includes(t("ui-disclosure.raw")))).toBe(false);
    expect(host.querySelector("[data-integrations-empty]")).toBeNull();
    act(() => chooseManager("m-1"));
    await flush();
    expect(host.querySelector('[data-integration-id="example-wechat"]')).not.toBeNull();
  });

  it("lists the current assistant's copies and keeps their origin on the matching row", async () => {
    setRoster(ROSTER);
    const onOpen = vi.fn();
    await act(async () => root.render(<Integrations route={{ scope: integrationScope(), view: { kind: "list" }, filter: "all" }} onOpen={onOpen} onBack={() => {}} />));
    const rows = () => [...host.querySelectorAll<HTMLButtonElement>('[data-integration-kind="extension"]')];
    expect(rows().map((r) => r.dataset.integrationId).sort()).toEqual(["example-gateway", "example-wechat"]);
    const wechat = () => rows().find((r) => r.dataset.integrationId === DETAIL.id)!;
    expect(wechat().dataset.integrationSource).toBe("builtin");
    act(() => wechat().click());
    expect(onOpen).toHaveBeenLastCalledWith(expect.objectContaining({ view: { kind: "extension", id: DETAIL.id } }), "push");

    await act(async () => chooseManager("m-1"));
    expect(rows().map((r) => r.dataset.integrationId)).toEqual([DETAIL.id]);
    act(() => wechat().click());
    expect(integrationManager(onOpen.mock.lastCall![0].scope)).toBeUndefined();
  });
});

it.each(["assistant", "m-1"])("keeps an explicit list owner only when it differs from the current assistant (%s)", async (manager) => {
  setRoster(ROSTER);
  chooseManager("m-1");
  const openExtension = vi.fn();
  await act(async () => root.render(<Integrations route={{ scope: integrationScope(manager), view: { kind: "list" }, filter: "all" }} onOpen={openExtension} onBack={() => {}} />));
  await flush();
  const suffix = manager === "m-1" ? "" : "@assistant";
  await act(async () => {
    host.querySelector<HTMLButtonElement>('[data-integration-id="example-wechat"]')!.click();
  });
  expect(openExtension.mock.lastCall?.[0].view).toEqual({ kind: "extension", id: DETAIL.id });
  expect(integrationManager(openExtension.mock.lastCall![0].scope)).toBe(suffix ? "assistant" : undefined);
});
