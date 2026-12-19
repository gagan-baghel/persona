// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { setToken } from "../lib/api";
import { loadPages } from "../lib/lazy-page";
import { chooseManager, MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../lib/manager-choice";
import { getState, refreshAssistant, reset } from "../lib/store";
import { SettingsV2Shell as Settings } from "./settings-v2/SettingsV2Shell";
import type { IntegrationsRoute } from "../lib/settings-href";

vi.hoisted(() => {
  window.matchMedia = (media) => ({
    media, matches: false, onchange: null, addListener() {}, removeListener() {},
    addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
  });
});
vi.mock("./settings/Integrations", async () => {
  const { integrationQuery } = await import("../lib/settings-href");
  return {
    Integrations: ({ route }: { route: IntegrationsRoute }) => <div data-integration={integrationQuery(route).get("integration") ?? ""} />,
  };
});

const detail = "?tab=integrations&integration=builtin%3Amail";
const profile = (manager: string | undefined, enabled: boolean | undefined) => Response.json({
  machine_id: "example", manager, conversations: [], integrations_v2: enabled, labs_seen: [],
});
let read: (manager: string | null) => Promise<Response>;
let root: Root;
let host: HTMLDivElement;
const mount = async (query: string) => {
  history.replaceState(null, "", "/settings" + query);
  await act(async () => root.render(<Settings onToggleSidebar={() => {}} />));
};

beforeAll(async () => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  await loadPages();
});
beforeEach(() => {
  setToken("example-browser");
  setRosterDefault("home");
  read = async () => profile("home", false);
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url.endsWith("/api/v1/assistant")) return read(new Headers(init?.headers).get(MANAGER_HEADER));
    return Response.json(url.endsWith("/managers") ? { default: "home", managers: [] } : {});
  });
  host = document.createElement("div");
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  resetManagerChoice();
  reset();
  setToken("");
  localStorage.clear();
  vi.unstubAllGlobals();
});

it.each([detail, `${detail}%40work`, "?tab=integrations&manager=work", "?tab=integrations&filter=tools"])(
  "resets %s on assistant switch before the new profile arrives", async (address) => {
    read = async (manager) => profile(manager ?? "home", true);
    await refreshAssistant();
    await mount(address);
    await vi.waitFor(() => expect(host.querySelector("[data-integration]")).not.toBeNull());
    expect(new URLSearchParams(location.search).get("tab")).toBe("integrations");

    let reply!: (response: Response) => void;
    read = () => new Promise((resolve) => { reply = resolve; });
    await act(async () => chooseManager("research"));
    expect(location.search).toBe("?tab=integrations");
    expect(host.querySelector("[data-integration]")?.getAttribute("data-integration")).toBe("");

    await act(async () => reply(profile("research", undefined)));
    expect(host.querySelector("[data-integration]")?.getAttribute("data-integration")).toBe("");
  },
);

it.each(["home", "work"])("opens the unified detail when the linked assistant (%s) has no routing flag", async (manager) => {
  read = async (target) => target === "work" ? profile("work", undefined) : profile("home", manager === "work" ? true : undefined);
  await refreshAssistant();
  expect(getState().assistant?.manager).toBe("home");
  await mount(`?tab=integrations&manager=${manager}&integration=ext%3Aexample%40${manager}`);
  expect(new URLSearchParams(location.search).get("tab")).toBe("integrations");
  expect(host.querySelector("[data-integration]")?.getAttribute("data-integration")).toBe(`ext:example@${manager}`);
});
