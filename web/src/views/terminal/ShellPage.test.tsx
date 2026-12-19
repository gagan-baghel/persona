// @vitest-environment jsdom
// The Terminal page while no computer is chosen yet (docs/web/web.md "Terminal"): the computers' terminals are being
// read, so it says it is checking (never "Still opening…"), its Retry reads again every online computer not read yet,
// and the strip shows no "Opening…" since nothing is being opened.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import type { Listing } from "../../lib/terminal-panes";
import type { Machine } from "../../lib/types";
import { ShellPage } from "./ShellPage";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  window.matchMedia = ((query: string) => ({
    // a desktop: a fine pointer, the strip in the header
    matches: query.includes("pointer: fine") || query.includes("pointer:fine"),
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

const env = vi.hoisted(() => ({
  loaded: true,
  machines: [] as Machine[],
  listing: {} as Record<string, Listing>,
  reload: vi.fn(async (_ids: string[]) => {}),
  refresh: vi.fn(async () => {}),
}));
env.machines = [{ id: "a", name: "Server", online: true }, { id: "b", name: "Laptop", online: true }, { id: "c", name: "NAS", online: false }];

vi.mock("../../lib/current-assistant", async (original) => ({
  ...(await original<typeof import("../../lib/current-assistant")>()),
  useScopedMachines: () => env.machines,
}));
vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    useStore: <T,>(read: (s: ReturnType<typeof real.getState>) => T) =>
      read({ ...real.getState(), loaded: env.loaded, machines: env.machines, sessions: {}, features: ["terminal_panes", "pane_home_space"] }),
    refresh: env.refresh,
  };
});
vi.mock("../../lib/terminal-panes", () => ({
  usePanes: () => ({ listing: env.listing, busy: false, refresh: vi.fn(async () => {}), reload: env.reload }),
}));

const herdr = { kind: "herdr", stream: true, control: true, new_tab: true, abilities: { home_space: true }, workspaces: [], tabs: [], panes: [] };
let host: HTMLDivElement, root: Root;
const page = () => act(async () => root.render(<ShellPage route={{ name: "shell" }} onToggleSidebar={() => {}} />));
const wait = (ms: number) => act(async () => { vi.advanceTimersByTime(ms); });
const retry = () => [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("terminal-shellpage.retry"));

beforeEach(async () => {
  await initI18n("en");
  vi.useFakeTimers();
  localStorage.clear();
  history.replaceState(null, "", "/shell");
  env.loaded = true;
  // the server read, the laptop's listing still out, the NAS offline: no computer chosen yet
  env.listing = { a: { data: { hosts: [herdr] } } };
  env.reload.mockClear();
  env.refresh.mockClear();
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

it("says it is checking the computers, and its Retry reads again the online ones not read yet", async () => {
  await page();
  const strip = () => host.querySelector(`nav[aria-label="${t("lib-terminals.my_terminals")}"]`)!;
  expect(strip()).toBeTruthy();
  await wait(300);
  expect(host.textContent).toContain(t("terminal-shellpage.reason_reading"));
  expect(strip().querySelector('[role="status"]')).toBeNull(); // nothing is being opened
  expect(retry()).toBeUndefined();
  await wait(10_000);
  expect(host.textContent).toContain(t("terminal-shellpage.still_checking"));
  expect(host.textContent).toContain(t("terminal-shellpage.still_checking_detail"));
  expect(host.textContent).not.toContain(t("terminal-shellpage.still_opening"));
  expect(strip().querySelector('[role="status"]')).toBeNull();
  await act(async () => retry()!.click());
  expect(env.reload).toHaveBeenCalledWith(["b"]);
  expect(env.refresh).not.toHaveBeenCalled();
});

it("before the hub's lists came, its Retry asks for them again too", async () => {
  env.loaded = false;
  env.listing = {};
  await page();
  await wait(10_300);
  expect(host.textContent).toContain(t("terminal-shellpage.still_checking"));
  expect(host.textContent).not.toContain(t("terminal-shellpage.still_opening"));
  await act(async () => retry()!.click());
  expect(env.refresh).toHaveBeenCalledTimes(1);
  expect(env.reload).toHaveBeenCalledWith(["a", "b"]);
});
