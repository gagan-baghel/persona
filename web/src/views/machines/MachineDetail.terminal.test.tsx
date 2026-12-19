// @vitest-environment jsdom
// A computer's page and the Terminal page (docs/web/web.md "Terminal"): its Terminal button opens /shell/<computer> only
// once that computer's listing says a host there keeps My terminals; on an older node, with only other terminal apps, or
// before the listing is read it is the Shells button as before, which never leads to a page that cannot open a shell.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import type { PanesResponse } from "../../lib/terminals";
import type { Machine } from "../../lib/types";
import { MachineDetail } from "./MachineDetail";

vi.hoisted(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
});
const machines: Machine[] = [{ id: "b", name: "Computer B", online: true }];
const env = vi.hoisted(() => ({ features: [] as string[] }));
vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return { ...real, useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T) => select({ ...real.getState(), loaded: true, machines, features: env.features }) };
});
vi.mock("../../lib/sessions", async (original) => ({ ...await original<typeof import("../../lib/sessions")>(), useFullAgentSessions: () => ({ sessions: [], loaded: true }) }));
vi.mock("../../lib/current-assistant", async (original) => ({ ...await original<typeof import("../../lib/current-assistant")>(), useScopedMachines: () => machines }));
vi.mock("../../lib/workspace-catalog", async (original) => ({ ...await original<typeof import("../../lib/workspace-catalog")>(), useWorkspaceCatalog: () => ({
  workspaces: [], manager: "", owner: "", failedMachines: [],
}) }));

const herdr = { kind: "herdr", stream: true, control: true, new_tab: true, workspaces: [], tabs: [], panes: [] };
/** What the computer's listing answers (`pending`: not yet). */
const listing = { now: undefined as PanesResponse | "pending" | undefined };
const reads: string[] = [];

let host: HTMLDivElement, root: Root;
const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
const detail = () => act(async () => root.render(<MachineDetail mid="b" onToggleSidebar={() => {}} />));
const button = (name: string) => [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === name);

beforeEach(async () => {
  await initI18n("en");
  history.replaceState(null, "", "/machines/b");
  reads.length = 0;
  env.features = ["terminal_panes", "pane_home_space"];
  listing.now = { hosts: [{ ...herdr, abilities: { home_space: true } }] };
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), location.origin).pathname;
    if (path.endsWith("/metrics")) return json({ metrics: { machine_id: "b", online: true, points: [] } });
    if (path.endsWith("/panes")) {
      reads.push(path);
      if (listing.now === "pending") return new Promise<Response>(() => {});
      return json(listing.now);
    }
    return json({});
  }));
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

it("opens the Terminal page on a computer that keeps My terminals", async () => {
  await detail();
  expect(reads).toEqual(["/api/v1/machines/b/panes"]);
  expect(button(t("sidebar.nav_terminal"))).toBeUndefined();
  await act(async () => button(t("sidebar.nav_shell"))!.click());
  expect(location.pathname).toBe("/shell/b");
});

it("keeps the Shells button on a computer whose node is older or whose terminal apps cannot keep them", async () => {
  for (const hosts of [[herdr], [{ ...herdr, kind: "orca", abilities: { rename: true } }]]) {
    listing.now = { hosts };
    history.replaceState(null, "", "/machines/b");
    await detail();
    expect(button(t("sidebar.nav_shell"))).toBeUndefined();
    await act(async () => button(t("sidebar.nav_terminal"))!.click());
    expect(location.pathname + location.search).toBe("/terminal?view=terminals");
    act(() => root.unmount());
    root = createRoot(host);
  }
});

it("shows the Shells button until the listing is read, and on a hub that opens no My terminals", async () => {
  listing.now = "pending";
  await detail();
  expect(button(t("sidebar.nav_terminal"))).toBeTruthy();
  expect(button(t("sidebar.nav_shell"))).toBeUndefined();
  act(() => root.unmount());
  root = createRoot(host);
  env.features = ["terminal_panes"];
  listing.now = { hosts: [{ ...herdr, abilities: { home_space: true } }] };
  reads.length = 0;
  await detail();
  expect(button(t("sidebar.nav_terminal"))).toBeTruthy();
  expect(reads).toEqual([]); // nothing to decide: not read
});
