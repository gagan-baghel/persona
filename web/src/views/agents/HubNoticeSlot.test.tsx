// @vitest-environment jsdom
// The hub notice is empty without an update, so its body, view, lib/hub-update.ts and words load after the first screen.
import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import startup from "../../i18n/startup-namespaces.json";
import { startupMatcher } from "../../i18n/startup-keys";
import hubUpdateWords from "../../i18n/locales/en/lib-hub-update.json";

const hub = vi.hoisted(() => ({ read: vi.fn(), start: vi.fn() }));
vi.mock("../../lib/hub-update", async (original) => ({
  ...(await original<typeof import("../../lib/hub-update")>()),
  hubUpdate: hub.read,
  startHubUpdate: hub.start,
}));
vi.mock("../../lib/store", async (original) => ({
  ...(await original<typeof import("../../lib/store")>()),
  onHubEvent: () => () => {},
}));
vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
});
import { HubNoticeLine } from "./HubNoticeRow";

const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
const available = {
  version: "1.0.0", build: 1, channel: "release", can_update: true, busy: [], auto: false, auto_notice: false,
  confirmed: true, state: "idle", latest: { version: "1.1.0", build: 2, newer: true, bad: false },
};
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  vi.clearAllMocks();
  hub.read.mockResolvedValue(available);
  hub.start.mockResolvedValue({ ...available, state: "building" });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("the sidebar hub notice slot", () => {
  it("keeps its body, update library and words out of the first-screen imports", () => {
    // Match by module leaf, not the slot's own relative paths: the same guard reads Sidebar.tsx, whose depth differs,
    // and a side-effect import without `from` must not slip past it either.
    const staticImport = (leaf: string) =>
      new RegExp(`^import\\s+[^;\\n]*?["'][^"']*/${leaf.replaceAll(".", "\\.")}["']`, "m");
    for (const source of [read("./HubNoticeRow.tsx"), read("../shell/navigation/Sidebar.tsx")]) {
      expect(source).not.toMatch(staticImport("HubNoticeBody"));
      expect(source).not.toMatch(staticImport("hub-update"));
    }
    expect(read("./HubNoticeRow.tsx")).toMatch(
      /lazyPage\(\(\) => import\("\.\/HubNoticeBody"\)\.then\(\(m\) => m\.HubNoticeBody\)\)/,
    );
    const inStartup = startupMatcher(startup);
    expect(startup.some((entry) => entry.startsWith("lib-hub-update."))).toBe(false);
    for (const key of Object.keys(hubUpdateWords)) expect(inStartup(`lib-hub-update.${key}`), key).toBe(false);
  });

  it("renders the update and keeps its action working after the chunk arrives", async () => {
    await act(async () => root.render(<HubNoticeLine />));
    await act(() => vi.dynamicImportSettled());
    expect(hub.read).toHaveBeenCalledTimes(1);
    const update = host.querySelector<HTMLButtonElement>('[data-testid="hub-notice-update"]');
    expect(update).not.toBeNull();
    await act(async () => update!.click());
    expect(hub.start).toHaveBeenCalledWith(false);
    expect(host.querySelector('[data-testid="hub-notice"]')?.getAttribute("data-kind")).toBe("updating");
  });
});
