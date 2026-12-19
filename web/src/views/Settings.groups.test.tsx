// @vitest-environment jsdom
// Settings navigation, assistant scope, and retained connector bookmarks.
import { installedMailbox, preloadMailbox } from "../test/installed-mailbox";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

const viewport = vi.hoisted(() => ({ phone: false, lark: false }));
vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({ get matches() { return viewport.phone; }, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
vi.mock("../lib/store", async (original) => ({
  ...(await original<typeof import("../lib/store")>()),
  useStore: (select: (state: Record<string, unknown>) => unknown) => select({ features: ["channels", "extension_manager", "connectors", ...(viewport.lark ? ["lark"] : [])], machines: [], sessions: {}, todos: [], interactions: [], answered: {}, mutes: { spaces: [], sessions: [] }, conn: "online", link: { networkUp: true, restarting: false }, hubName: "", mesh: [], loaded: true }),
}));
vi.mock("./settings/ShortcutSettings", () => ({ ShortcutSettings: () => <div data-page="shortcuts" /> }));
vi.mock("./settings/ModelConfiguration", () => ({ ModelConfiguration: () => <div data-page="model-config" /> }));
vi.mock("../lib/pwa", async (original) => ({ ...(await original<typeof import("../lib/pwa")>()), useInstall: () => "installed" }));
vi.mock("./settings/AgentSettings", () => ({ AgentSettings: ({ agent }: { agent: string }) => <div data-page="agent" data-agent={agent} /> }));
vi.mock("./settings/IntegrationDetail", async (original) => {
  const real = await original<typeof import("./settings/IntegrationDetail")>();
  return {
    ...real,
    IntegrationDetail: (props: Parameters<typeof real.IntegrationDetail>[0]) => props.target.kind === "extension"
      ? <div data-page="extension" data-open={props.target.id} data-prefill={JSON.stringify(props.prefill)} />
      : <real.IntegrationDetail {...props} />,
  };
});
vi.mock("./settings/SentSettings", () => ({ SentSettings: () => <div data-page="sent" /> }));
vi.mock("./settings/HubSettings", () => ({ HubSettings: () => <div data-page="hub" /> }));
vi.mock("./settings/AgentGroup", () => ({ AgentGroup: () => <div data-page="agent-group" /> }));

import { t } from "../i18n";
import { chooseManager, resetManagerChoice } from "../lib/manager-choice";
import { resetRoster, setRoster, type ManagerList } from "../lib/managers";
import { SettingsV2Shell as Settings } from "./settings-v2/SettingsV2Shell";
import { loadPages } from "../lib/lazy-page";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ROSTER: ManagerList = {
  default: "assistant",
  managers: [
    { id: "assistant", name: "助手", online: true, builtin: true },
    { id: "m-1", name: "工作", online: true },
    { id: "m-2", name: "家里", online: false },
  ],
};

let host: HTMLDivElement;
let root: Root;
let calls: { path: string; manager: string | null }[];
// what the hub answers GET /managers (the roster is read again when the page subscribes to it)
let roster: ManagerList | null;
// the current assistant has no route for the chat connector: its manager answers 404
const larkAbsent = { on: false };
const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
// Load the lazy Settings pages before mounting them.
beforeAll(() => loadPages());

beforeEach(() => {
  viewport.phone = false;
  viewport.lark = false;
  localStorage.clear();
  resetManagerChoice();
  resetRoster();
  calls = [];
  roster = ROSTER;
  vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init: RequestInit = {}) => {
    const path = new URL(String(input), "http://hub.example.com").pathname;
    calls.push({ path, manager: new Headers(init.headers).get("X-Persona-Manager") });
    if (path === "/api/v1/agents/triage") return Promise.resolve(json({ triage: true }));
    if (path === "/api/v1/lark/status" && larkAbsent.on) return Promise.resolve(new Response(JSON.stringify({ error: "not found" }), { status: 404, headers: { "Content-Type": "application/json" } }));
    if (path === "/api/v1/lark/status") return Promise.resolve(json({ configured: true, connected: true }));
    if (path === "/api/v1/lark/message-display") return Promise.resolve(json({ anti_recall: false, show_edit_history: false, account_id: "a1" }));
    if (path === "/api/v1/mail/accounts") return Promise.resolve(json({ accounts: [] }));
    if (path === "/api/v1/auth/tokens") return Promise.resolve(json({ current: "", tokens: [] }));
    if (path === "/api/v1/managers") return Promise.resolve(roster ? json(roster) : new Response("{}", { status: 404 }));
    return Promise.resolve(json({ accounts: [], connectors: [], channels: [], extensions: [] }));
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetManagerChoice();
  resetRoster();
  vi.unstubAllGlobals();
});
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const mount = async (url: string) => {
  history.replaceState(null, "", url);
  await act(async () => root.render(<Settings onToggleSidebar={() => {}} />));
  await flush();
};
const switchTo = async (id: string | null) => {
  await act(async () => chooseManager(id));
  await flush();
};
const navGroups = () => [...host.querySelectorAll<HTMLElement>("[data-settings-nav-group]")];
const asked = (path: string) => calls.filter((c) => c.path === path).map((c) => c.manager);

describe("Settings categories", () => {
  it("groups desktop categories in Preferences, Intelligence, Capabilities, and System", async () => {
    await mount("/settings?tab=shortcuts");
    expect(navGroups().map((g) => g.dataset.settingsNavGroup)).toEqual(["preferences", "intelligence", "capabilities", "system"]);
    expect(navGroups()[1].querySelector('[data-settings-v2-tab="assistant"]')).not.toBeNull();
    expect(navGroups()[3].querySelector('[data-settings-v2-tab="labs"]')).not.toBeNull();
  });

  it("shows the same groups on the phone's first page", async () => {
    viewport.phone = true;
    await mount("/settings");
    const sections = [...host.querySelectorAll<HTMLElement>("[data-settings-group^='nav-']")];
    expect(sections.map((s) => s.dataset.settingsGroup)).toEqual(["nav-preferences", "nav-intelligence", "nav-capabilities", "nav-system"]);
    expect(sections[3].textContent).toContain(t("settings-v2.cat_labs"));
  });

  it.each([false, true])("opens device-local confirmation from its old address at phone=%s", async (phone) => {
    viewport.phone = phone;
    setRoster(ROSTER);
    await mount("/settings?tab=advanced#outward-confirmation");
    expect(location.search + location.hash).toBe("?tab=advanced#outward-confirmation");
    expect(host.querySelector('[data-settings-group="outward-confirmation"]')?.textContent).toContain(t("settings-meta.device"));
  });

  it("selects the assistant in scope for an automation page", async () => {
    setRoster(ROSTER);
    await mount("/settings?tab=automation");
    const radios = [...host.querySelectorAll<HTMLButtonElement>('[data-settings-scope-bar] [role="radio"]')];
    expect(radios).toHaveLength(3);
    expect(radios[0].getAttribute("aria-checked")).toBe("true");
    await act(async () => radios[1].click());
    await flush();
    const selected = host.querySelector('[data-settings-scope-bar] [role="radio"][aria-checked="true"]');
    expect(selected?.textContent).toContain(ROSTER.managers[1].name);
    expect(location.search).toBe("?tab=automation");
  });
});

describe("the current assistant's pages", () => {
  it("ask its manager for session triage, and ask again for another assistant made current", async () => {
    setRoster(ROSTER);
    await mount("/settings?tab=persona#triage");
    expect(asked("/api/v1/agents/triage")).toEqual([null]);
    await switchTo("m-1");
    expect(asked("/api/v1/agents/triage")).toEqual([null, "m-1"]);
    await switchTo(null);
    expect(asked("/api/v1/agents/triage")).toEqual([null, "m-1", null]);
  });

  it("ask the current assistant for its mail accounts on Connectors, and leave other pages' requests alone", async () => {
    await preloadMailbox("Settings");
    setRoster(ROSTER);
    await switchTo("m-1");
    await mount("/settings?tab=connectors");
    expect(asked("/api/v1/mail/accounts")).toEqual(installedMailbox ? ["m-1"] : []);
    // a page outside the group: nothing pinned
    await act(async () => root.render(null));
    calls = [];
    await mount("/settings?tab=general");
    expect(calls.every((c) => c.manager === null)).toBe(true);
  });

  it("ask the current assistant for every route of the chat connector, message display included", async () => {
    viewport.lark = true;
    setRoster(ROSTER);
    await switchTo("m-1");
    await mount("/settings?tab=connectors#lark");
    expect(new Set(asked("/api/v1/lark/status"))).toEqual(new Set(["m-1"]));
    expect(asked("/api/v1/lark/accounts")).toEqual(["m-1"]);
    expect(asked("/api/v1/lark/message-display").length).toBeGreaterThan(0);
    expect(asked("/api/v1/lark/message-display").every((m) => m === "m-1")).toBe(true);
  });

  it("show the chat connector's group as not set up, with no display switches, for an assistant without it", async () => {
    viewport.lark = true;
    larkAbsent.on = true;
    try {
      setRoster(ROSTER);
      await switchTo("m-1");
      await mount("/settings?tab=connectors#lark");
      const group = host.querySelector('[data-integration-detail="lark"]')!;
      expect(group.textContent).toContain(t("settings-connectors.not_configured"));
      expect(host.textContent).not.toContain(t("settings-connectors.lark_status_failed", { error: "" }).slice(0, 4));
      expect(host.textContent).not.toContain(t("settings-larkdisplay.title"));
    } finally {
      larkAbsent.on = false;
    }
  });

  it("go back to the list when an item is open and another assistant becomes current", async () => {
    setRoster(ROSTER);
    await mount("/settings?tab=extensions&extension=example");
    expect(host.querySelector('[data-page="extension"]')?.getAttribute("data-open")).toBe("example");
    await switchTo("m-1");
    expect(host.querySelector('[data-page="extension"]')).toBeNull();
    expect(host.querySelector("[data-integrations-list]")).not.toBeNull();
    expect(location.search).toBe("?tab=integrations");
  });

  it("passes an extension settings link's proposed values to the page", async () => {
    setRoster(ROSTER);
    await mount(`/settings?tab=extensions&extension=example&set=${encodeURIComponent(JSON.stringify({ machine: "studio" }))}`);
    const page = host.querySelector('[data-page="extension"]');
    expect(page?.getAttribute("data-open")).toBe("example");
    expect(JSON.parse(page?.getAttribute("data-prefill") ?? "null")).toEqual({ machine: "studio" });
  });

  it("keep a page of this device's as it is when the pick changes", async () => {
    setRoster(ROSTER);
    await mount("/settings?tab=shortcuts");
    const page = host.querySelector('[data-page="shortcuts"]');
    await switchTo("m-1");
    expect(host.querySelector('[data-page="shortcuts"]')).toBe(page);
  });
});
