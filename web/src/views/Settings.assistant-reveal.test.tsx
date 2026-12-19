// @vitest-environment jsdom
// Search results and shared Persona bookmarks reach their current rows in Automation.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

const world = vi.hoisted(() => ({
  phone: false,
  integrationsV2: false,
  stored: {} as Record<string, unknown>,
}));
vi.hoisted(() => {
  // a phone matches the narrow queries; a wide screen the wide ones (the list beside an item, from 900 px)
  window.matchMedia = ((query: string) => ({
    get matches() { return /min-width/.test(query) ? !world.phone : world.phone; },
    media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});
vi.mock("../lib/store", async (original) => {
  const real = await original<typeof import("../lib/store")>();
  // The Appearance page now mounts SidebarNavVisibilityGroup, whose useNavPages reaches useAgentSessions. Start from
  // the store's own initial state so the required collections it reads (sessions, sessionSummaries, launches,
  // interactions, mutes, todos, ...) have their real empty values instead of undefined.
  const state = () => ({
    ...real.getState(),
    features: ["channels", "connectors", "extension_manager"],
    machines: [], conn: "online", link: { networkUp: true, restarting: false },
    hubName: "", mesh: [], loaded: true,
    assistant: { manager: "assistant", integrations_v2: world.integrationsV2 },
  });
  return {
    ...real,
    getState: state,
    useStore: (select: (s: ReturnType<typeof state>) => unknown) => select(state()),
    refreshAssistant: vi.fn(),
  };
});
vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  api: (path: string) => {
    const p = String(path).split("?")[0];
    if (p.endsWith("/assistant")) return Promise.resolve(world.stored);
    if (p.endsWith("/assistant/tasks")) return Promise.resolve({ tasks: [] });
    if (p.endsWith("/assistant/memory")) return Promise.resolve({ files: [] });
    if (p.endsWith("/agents/triage")) return Promise.resolve({ enabled: false, auto_continue: false, wake: false, decide: false });
    return Promise.resolve({ accounts: [] });
  },
}));
vi.mock("../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("./assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("./settings/Skills", () => ({ SkillsGroup: () => null }));
// the profile's links into other pages (their own sessions and pages are not this test's subject)
vi.mock("./settings/StartPage", () => ({ StartPageGroup: () => null }));
vi.mock("./settings/SidebarPages", () => ({ SidebarPagesGroup: () => null }));
vi.mock("./settings/SidebarNavVisibility", () => ({ SidebarNavVisibilityGroup: () => null }));
vi.mock("../lib/pwa", async (original) => ({ ...(await original<typeof import("../lib/pwa")>()), useInstall: () => "installed" }));

import { initI18n, t } from "../i18n";
import { resetManagerChoice, setRosterDefault } from "../lib/manager-choice";
// The settings search's index reads t() when it loads (search.ts): load the page in English, as search.test.ts does.
let Settings: typeof import("./settings-v2/SettingsV2Shell")["SettingsV2Shell"];
beforeAll(async () => {
  await initI18n("en");
  ({ SettingsV2Shell: Settings } = await import("./settings-v2/SettingsV2Shell"));
  // Each Settings category is a chunk of its own (settings-v2/category-pages.ts): load them so a render draws the page.
  await (await import("../lib/lazy-page")).loadPages();
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;
const flush = async () => { for (let i = 0; i < 12; i++) await act(async () => { await Promise.resolve(); }); };
const box = () => host.querySelector<HTMLInputElement>(`input[aria-label="${t("settings.search_settings")}"]`)!;
const type = async (value: string) => {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(box(), value);
    box().dispatchEvent(new Event("input", { bubbles: true }));
  });
  await flush();
};
// the in-page result for a setting: the category › the row's group › the row
const result = (text: string) => [...host.querySelectorAll<HTMLButtonElement>("nav button")]
  .find((b) => b.textContent?.includes(text) && b.textContent.includes("›"))!;
const pickResult = async (text: string) => {
  await type(text);
  await act(async () => result(text).click());
  await flush();
};
const row = (anchor: string) => host.querySelector<HTMLElement>(`[data-settings-row="${anchor}"]`);

beforeEach(async () => {
  await initI18n("en");
  world.phone = false;
  world.integrationsV2 = false;
  world.stored = {
    manager: "assistant", notes: "", agent_tasks: false,
    main_supervises_own_tasks: false, auto_supervision_mode: "all", auto_supervision_messages: true,
    supervision_triage: false, delivery_gate: "merged", orchestration_policy: "guided", claude_interactive: false,
  };
  localStorage.clear();
  resetManagerChoice(); setRosterDefault("assistant");
  history.replaceState(null, "", "/settings?tab=appearance");
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  await act(async () => root.render(<Settings onToggleSidebar={() => {}} />));
  await flush();
});

afterEach(() => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

describe("Settings › search › Advanced automation rows", () => {
  it("opens Automation and highlights the searched row at its shareable address", async () => {
    await pickResult(t("settings-assistantsettings.delivery_gate"));
    expect(location.search + location.hash).toBe("?tab=automation#delivery-gate");
    const target = row("delivery-gate");
    expect(target?.textContent).toContain(t("settings-assistantsettings.delivery_gate"));
    expect(target?.style.boxShadow).toContain("var(--accent)");
  });

  it("still opens the row from a legacy Persona bookmark", async () => {
    await act(async () => root.unmount());
    history.replaceState(null, "", "/settings?tab=persona#delivery-gate");
    root = createRoot(host);
    await act(async () => root.render(<Settings onToggleSidebar={() => {}} />));
    await flush();
    expect(row("delivery-gate")?.style.boxShadow).toContain("var(--accent)");
  });
});
