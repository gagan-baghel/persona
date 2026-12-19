// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { setToken } from "../../lib/api";
import { resetManagerChoice } from "../../lib/manager-choice";
import { setRoster } from "../../lib/managers";
import { getState } from "../../lib/store";
import { MarketItem } from "./ExtensionMarket";

const roster = {
  default: "assistant",
  managers: [
    { id: "assistant", name: "Personal", online: true, builtin: true },
    { id: "work", name: "Work", online: true },
  ],
};
const pack = { id: "starter", name: "Starter pack", version: "1.0.0" };
const expiresAt = new Date(Date.now() + 600_000).toISOString();
const preview = {
  preview_id: "starter-preview", permissions: [], permissions_digest: "digest",
  expires_at: expiresAt,
  manifest: {
    ...pack,
    extension_pack: [{ id: "shared" }, { id: "unnamed" }, { id: "constructor" }, { id: "notes", market: "official" }],
  },
  bundle: [{
    preview_id: "notes-preview", permissions: [], permissions_digest: "notes-digest", expires_at: expiresAt,
    manifest: { id: "notes", name: "Bundle Notes", version: "1.0.0" },
  }],
};

let host: HTMLDivElement;
let root: Root;
let features: ReturnType<typeof getState>["features"];
const pending = new Map<string, (response: Response) => void>();
const replies = () => document.querySelector('[role="dialog"]')?.textContent;
const render = async (manager: string) => {
  await act(async () => root.render(<MarketItem market="official" id={pack.id} manager={manager} onInstalled={() => {}} />));
};
const showPreview = async () => {
  const install = [...host.querySelectorAll("button")].find((button) => button.textContent === t("settings-extensionmarket.install"));
  expect(install).toBeDefined();
  await act(async () => install!.click());
  expect(replies()).toContain(pack.name);
};
const finishList = async (manager: string, name: string) => {
  const resolve = pending.get(manager);
  expect(resolve, `installed list requested for ${manager}`).toBeDefined();
  pending.delete(manager);
  await act(async () => resolve!(Response.json({ extensions: [{ id: "shared", name }, { id: "unnamed", name: "" }] })));
};

beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  window.matchMedia ??= ((media: string) => ({ matches: false, media, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia;
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  features = getState().features;
  getState().features = ["extensions"];
  setToken("synthetic-pack-market");
  resetManagerChoice();
  setRoster(roster);
  pending.clear();
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const path = new URL(url, "http://hub.test").pathname;
    const manager = new Headers(init?.headers).get("X-Persona-Manager") ?? "assistant";
    if (path.endsWith("/managers")) return Response.json(roster);
    if (path.endsWith("/catalog")) return Response.json({ extensions: [{ ...pack, market: "official" }] });
    if (path.endsWith("/catalog/preview")) return Response.json(preview);
    if (path === "/api/v1/extensions") return new Promise<Response>((resolve) => pending.set(manager, resolve));
    throw new Error(`Unexpected request ${path}`);
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setToken("");
  setRoster(null);
  getState().features = features;
  vi.unstubAllGlobals();
});

it("uses each assistant's name for the same installed ID and a member ID when no name is known", async () => {
  await render("assistant");
  await showPreview();
  await finishList("assistant", "Personal Notes");
  expect(replies()).toContain("Personal Notesshared");

  await render("work");
  expect(replies()).not.toContain("Personal Notes");
  expect(replies()).toContain("shared");
  await finishList("work", "Work Notes");
  expect(replies()).toContain("Work Notesshared");
  expect(replies()).toContain("Bundle Notesnotes · official");
  expect(replies()).toContain("unnamed");
  expect(replies()).not.toContain("unnamedunnamed");
  const labels = [...document.querySelectorAll('[role="dialog"] [data-row-label]')].map((row) => row.textContent);
  expect(labels).toContain("constructor");
});

it("keeps the new assistant's names when the previous lookup resolves last", async () => {
  await render("assistant");
  await showPreview();
  await render("work");
  await finishList("work", "Work Notes");
  await finishList("assistant", "Personal Notes");
  expect(replies()).toContain("Work Notesshared");
  expect(replies()).not.toContain("Personal Notes");
});
