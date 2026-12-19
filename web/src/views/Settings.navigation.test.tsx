// @vitest-environment jsdom
// Settings category navigation keeps the existing URLs and phone history while moving beside the content.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

const viewport = vi.hoisted(() => ({
  phone: false, tasksKernel: false, inboxSources: false,
  selected: undefined as string | undefined,
  extraFeatures: [] as string[],
}));
const profileReads = vi.hoisted(() => vi.fn((manager: string) => ({
  manager,
  tasks_kernel: viewport.tasksKernel,
})));
const webShellReads = vi.hoisted(() => vi.fn());
const apiReads = vi.hoisted(() => vi.fn());
vi.hoisted(() => {
  // a phone matches the narrow queries; a wide screen the wide ones (the list beside an item, from 900 px)
  window.matchMedia = ((query: string) => ({ get matches() { return /min-width/.test(query) ? !viewport.phone : viewport.phone; }, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
vi.mock("../lib/store", async (original) => {
  const store = await original<typeof import("../lib/store")>();
  const read = () => ({
    ...store.getState(),
    features: ["channels", "connectors", "extension_manager", ...(viewport.inboxSources ? ["inbox_sources"] : []), ...viewport.extraFeatures],
    conn: "online",
    loaded: true,
    assistant: { manager: viewport.selected, tasks_kernel: viewport.tasksKernel },
  });
  return {
    ...store,
    getState: read,
    useStore: (select: (state: ReturnType<typeof read>) => unknown) => select(read()),
  };
});
vi.mock("./settings/ShortcutSettings", () => ({ ShortcutSettings: () => <div data-page="shortcuts" /> }));
vi.mock("./settings/HubSettings", () => ({ HubSettings: () => <div data-page="hub" /> }));
vi.mock("./settings/RecoverySettings", () => ({ RecoverySettings: () => <div data-page="recovery" /> }));
vi.mock("./settings/ModelConfiguration", () => ({
  ModelConfiguration: ({ open, onOpen }: { open: string | null; onOpen: (id: string | null) => void }) => (
    <div data-page="model-config" data-open={open}>
      <button type="button" data-purpose="open" onClick={() => onOpen("agent.triage")} />
      <button type="button" data-purpose="close" onClick={() => onOpen(null)} />
    </div>
  ),
}));
vi.mock("./settings/KnowledgeSelection", () => ({
  KnowledgeSelection: () => (
    <div data-page="knowledge-selection">
      <section data-settings-group="knowledge-items"><div /></section>
    </div>
  ),
}));
vi.mock("./settings/TranslationSettings", () => ({ TranslationSettings: () => <div data-page="translation" /> }));
vi.mock("./settings/Labs", () => ({
  LabsSettings: () => (
    <div data-page="labs">
      <div data-settings-row="configuration-assistant-timeline-highlights-timeline_highlights" />
    </div>
  ),
}));
vi.mock("./settings/SidebarPages", () => ({ SidebarPagesGroup: () => <div data-page="sidebar-pages" /> }));
vi.mock("./settings/StartPage", () => ({ StartPageGroup: () => <div data-page="start-page" /> }));
vi.mock("../lib/pwa", async (original) => ({ ...(await original<typeof import("../lib/pwa")>()), useInstall: () => "installed" }));
vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  api: (path: string, options?: RequestInit) => {
    const manager = new Headers(options?.headers).get("X-Persona-Manager");
    apiReads(path, manager);
    if (path.endsWith("/-/web-shells")) webShellReads();
    return Promise.resolve(path === "/assistant" && manager ? profileReads(manager) : { accounts: [] });
  },
}));
vi.mock("./settings/AgentSettings", () => ({ AgentSettings: ({ agent }: { agent: string }) => <div data-page="agent" data-agent={agent} /> }));
vi.mock("./settings/Integrations", () => ({
  Integrations: ({ route, onOpen, parentView, onBack, onSettings, headerBack, prefill }: IntegrationsProps) => (
    <div data-page="integrations" data-open={new URL(integrationHref(route.view, integrationManager(route.scope), route.filter), location.origin).searchParams.get("integration") ?? ""}
      data-manager={integrationManager(route.scope)} data-prefill={JSON.stringify(prefill)} data-parent={parentView?.kind ?? ""} data-view={route.view.kind}>
      <button type="button" data-related-connector onClick={() => onOpen({ ...route, view: { kind: "connector", id: "larkcli" } })} />
      <button type="button" data-related-sources onClick={() => onOpen({ ...route, view: { kind: "source", state: "scoped" } })} />
      {route.view.kind === "list" && <button type="button" data-item="open" onClick={() => onOpen({ ...route, view: { kind: "extension", id: "example" } })} />}
      {!headerBack && route.view.kind !== "list" && <button type="button" data-back-parent onClick={onBack} />}
      <button type="button" data-integrations-sources onClick={() => onOpen({ ...route, view: { kind: "data-flow" } })} />
      <button type="button" data-integrations-repos onClick={() => onSettings?.("settings/persona#repositories", integrationManager(route.scope))} />
      <button type="button" data-integrations-kb onClick={() => onSettings?.("settings/knowledge#knowledge-items", integrationManager(route.scope))} />
      <button type="button" data-integrations-connector onClick={() => onSettings?.("settings/connectors/github", viewport.selected)} />
      <button type="button" data-settings-conflict onClick={() => onSettings?.("settings/connectors/github@home?manager=home#github", "work")} />
      <button type="button" data-settings-owned-link onClick={() => onSettings?.("settings/connectors/github@work?filter=data#github", "work")} />
    </div>
  ),
}));
import { initI18n, t } from "../i18n";
import { chosenManager, resetManagerChoice } from "../lib/manager-choice";
import { writeSettingsScrollMode } from "../lib/settings/scroll-mode";
import type { IntegrationsProps } from "./settings/Integrations";
import { integrationHref, integrationManager } from "../lib/settings-href";
import { loadPages } from "../lib/lazy-page";
import { SettingsV2Shell } from "./settings-v2/SettingsV2Shell";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;
// Load the lazy Settings pages before mounting them.
beforeAll(() => loadPages());

beforeEach(() => {
  viewport.phone = false;
  viewport.tasksKernel = false;
  viewport.inboxSources = false;
  viewport.selected = undefined;
  viewport.extraFeatures = [];
  profileReads.mockClear();
  webShellReads.mockClear();
  localStorage.clear();
  resetManagerChoice();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});
const mount = async (url: string) => {
  history.replaceState(null, "", url);
  await act(async () => root.render(<SettingsV2Shell key={url} onToggleSidebar={() => {}} />));
};
/** Runs `go`, then waits for the Back it causes (history.back() is asynchronous). */
const popped = (go: () => void) => act(async () => {
  const pop = new Promise<void>((done, fail) => {
    const timer = setTimeout(() => fail(new Error("no Back happened")), 1_000);
    addEventListener("popstate", () => (clearTimeout(timer), done()), { once: true });
  });
  go();
  await pop;
});

describe("Settings v2 integration ownership", () => {
  const renderV2 = () => root.render(<SettingsV2Shell onToggleSidebar={() => {}} />);
  const currentHref = () => location.pathname + location.search + location.hash;
  const conflict = () => host.querySelector("[data-integrations-unavailable]");

  beforeEach(() => {
    viewport.extraFeatures = ["extensions"];
    apiReads.mockClear();
  });

  it("rejects conflicting bookmarks before any reads, even in continuous scroll mode", async () => {
    const url = "/settings?tab=integrations&manager=home&manager=work&integration=ext:example&filter=tools&safe_ui=1#account";
    history.replaceState(null, "", url);
    writeSettingsScrollMode(true);
    await act(async () => renderV2());

    expect(conflict()?.textContent).toContain(t("settings-integrations.link_conflict"));
    expect(host.querySelector('[data-page="integrations"], [data-settings-scope-bar], [data-settings-v2-stream]')).toBeNull();
    expect(currentHref()).toBe(url);
    expect(apiReads).not.toHaveBeenCalled();
  });

  it("keeps both owners across an action, a cold mount, and browser Back and Forward", async () => {
    const origin = "/settings?tab=integrations&manager=work&integration=ext:example&filter=tools&safe_ui=1#account";
    history.replaceState(null, "", origin);
    await act(async () => renderV2());
    expect(host.querySelector('[data-page="integrations"][data-manager="work"]')).not.toBeNull();
    apiReads.mockClear();

    await act(async () => host.querySelector<HTMLButtonElement>("[data-settings-conflict]")!.click());
    const target = "/settings/connectors/github@home?manager=home&manager=work&safe_ui=1#github";
    expect(currentHref()).toBe(target);
    expect(conflict()).not.toBeNull();
    expect(host.querySelector('[data-page="integrations"]')).toBeNull();
    expect(apiReads).not.toHaveBeenCalled();

    await act(async () => root.render(null));
    await act(async () => renderV2());
    expect(conflict()).not.toBeNull();
    expect(currentHref()).toBe(target);
    expect(apiReads).not.toHaveBeenCalled();

    await popped(() => history.back());
    expect(currentHref()).toBe(origin);
    expect(host.querySelector('[data-page="integrations"][data-manager="work"]')).not.toBeNull();
    apiReads.mockClear();
    await popped(() => history.forward());
    expect(currentHref()).toBe(target);
    expect(conflict()).not.toBeNull();
    expect(apiReads).not.toHaveBeenCalled();
  });

  it.each([
    { action: "data-integrations-connector", filter: "tools", anchor: "" },
    { action: "data-settings-owned-link", filter: "data", anchor: "#github" },
  ])("keeps the linked assistant and $filter filter on an integration shortcut", async ({ action, filter, anchor }) => {
    history.replaceState(null, "", "/settings?tab=integrations&manager=work&integration=ext:example&filter=tools&safe_ui=1");
    await act(async () => renderV2());
    await act(async () => host.querySelector<HTMLButtonElement>(`[${action}]`)!.click());
    expect(location.search + location.hash).toBe(`?tab=integrations&manager=work&integration=connector%3Agithub%40work&filter=${filter}&safe_ui=1${anchor}`);
    expect(host.querySelector('[data-page="integrations"][data-manager="work"]')?.getAttribute("data-open")).toBe("connector:github@work");
    expect(chosenManager()).toBeNull();
  });
});

describe("Settings category navigation", () => {
  it("shows a neutral source link at the foot of General in every language and viewport, without touching old prompt data", async () => {
    const legacy = JSON.stringify({ launches: 20, welcomed: false, done: false });
    localStorage.setItem("persona.starPrompt", legacy);
    try {
      for (const phone of [false, true]) {
        viewport.phone = phone;
        for (const lang of ["en", "zh-Hans", "ja"]) {
          await initI18n(lang);
          await mount("/settings?tab=general");
          expect(host.querySelectorAll('[data-settings-group="about-persona"]')).toHaveLength(1);
          const about = host.querySelector('[data-settings-group="about-persona"]')!;
          expect(about.querySelector("h2")?.textContent).toBe(t("settings.about_persona"));
          expect(about.textContent).toContain(t("settings.source_code"));
          const link = about.querySelector("a")!;
          expect(link.textContent?.trim()).toBe("github.com/nwverse/persona");
          expect(link.href).toBe("https://github.com/nwverse/persona");
          expect(link.target).toBe("_blank");
          expect(link.rel).toBe("noopener noreferrer");
          expect(about.nextElementSibling).toBeNull();
          link.focus();
          expect(document.activeElement).toBe(link);
          link.addEventListener("click", (e) => e.preventDefault(), { once: true });
          act(() => link.click());
          expect(localStorage.getItem("persona.starPrompt")).toBe(legacy);
        }
      }
    } finally {
      await initI18n("zh-Hans");
    }
  });

  it.each([
    "/settings?tab=system#about-persona",
    "/settings?tab=hub&safe_ui=1#about-persona",
    "/settings/hub#about-persona",
  ])("opens the sole About Persona card in General from %s", async (url) => {
    await mount(url);
    expect(location.pathname + location.search + location.hash).toBe(url);
    expect(host.querySelector('[data-settings-v2-tab="general"]')?.getAttribute("aria-current")).toBe("page");
    expect(host.querySelectorAll('[data-settings-group="about-persona"]')).toHaveLength(1);
    expect(host.querySelector('[data-settings-v2-page="hub"]')).toBeNull();
  });

  it.each([
    ["/settings?tab=codex", "agents", "settings-codex"],
    ["/settings?tab=translate", "general", "settings-translation"],
    ["/settings?tab=labs&safe_ui=1#configuration-assistant-timeline-highlights-timeline_highlights", "labs", "configuration-assistant-timeline-highlights-timeline_highlights"],
  ])("opens %s at its current category and anchor", async (url, category, anchor) => {
    await mount(url);
    expect(host.querySelector(`[data-settings-v2-tab="${category}"]`)?.getAttribute("aria-current")).toBe("page");
    expect(host.querySelector(`[data-settings-group="${anchor}"], [data-settings-row="${anchor}"], [id="${anchor}"]`)).not.toBeNull();
    expect(location.pathname + location.search + location.hash).toBe(url);
  });

  it("opens the phone category list when Back is pressed from an old device bookmark", async () => {
    viewport.phone = true;
    await mount("/settings?tab=general&safe_ui=1#this-browser");
    expect(host.querySelector('[data-settings-v2-page="devices"]')).not.toBeNull();
    await act(async () => host.querySelector<HTMLButtonElement>(`header button[aria-label="${t("settings.back")}"]`)!.click());
    expect(location.pathname + location.search).toBe("/settings?safe_ui=1");
    expect(host.querySelector("[data-settings-v2-mobile-list]")).not.toBeNull();
  });
});
