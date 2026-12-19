// @vitest-environment jsdom
// A launcher that is a managed channel's alias (GET /launchers says `channel`, docs/assistant/execution-spec.md
// "Launchers are aliases") is read-only in Settings › Models: its row says whose alias it is, and its details offer no
// Edit or Delete, only the way to the channel's editor, which is where its models and Claude Code settings are. A
// launcher of its own keeps both. The hub refuses either on an alias anyway (err_alias_read_only).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
vi.mock("../lib/store", async (original) => ({
  ...(await original<typeof import("../lib/store")>()),
  useStore: (select: (state: { features: string[]; machines: unknown[]; conn: string; link: { networkUp: boolean; restarting: boolean }; hubName: string; mesh: unknown[] }) => unknown) => select({ features: [], machines: [], conn: "online", link: { networkUp: true, restarting: false }, hubName: "", mesh: [] }),
}));
vi.mock("./settings/ModelConfiguration", () => ({ ModelConfiguration: () => null }));
vi.mock("./settings/ProviderImport", () => ({ ProviderImport: () => null }));
const wizard = vi.hoisted(() => ({ opened: [] as unknown[] }));
vi.mock("./settings/ProviderWizard", () => ({ ProviderWizard: ({ existing }: { existing: unknown }) => (existing ? (wizard.opened.push(existing), null) : null) }));
vi.mock("../lib/pwa", async (original) => ({ ...(await original<typeof import("../lib/pwa")>()), useInstall: () => "installed" }));
const opened = vi.hoisted(() => [] as string[]);
vi.mock("./settings/ExecutionChannelsCard", async (original) => ({
  ...(await original<typeof import("./settings/ExecutionChannelsCard")>()),
  openExecutionChannel: (name: string) => void opened.push(name),
}));
const ALIAS = { name: "gw-claude", display_name: "Claude Code · Team gateway", source: "persona", base_url: "https://gw.example.com", channel: "gw" };
const OWN = { name: "own", source: "persona", base_url: "https://own.example.com", model: "m1" };
vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  api: (path: string) => {
    if (path === "/launchers") return Promise.resolve({ launchers: [OWN, ALIAS] });
    if (path === "/launchers/gw-claude") return Promise.resolve({ launcher: ALIAS });
    if (path === "/launchers/own") return Promise.resolve({ launcher: OWN });
    return Promise.resolve({});
  },
}));

import { initI18n, t } from "../i18n";
import { LauncherDetailDialog } from "./settings/ModelProviders";
import { loadPages } from "../lib/lazy-page";
import { SettingsV2Shell as Settings } from "./settings-v2/SettingsV2Shell";

beforeAll(() => loadPages());

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;
const flush = async () => { for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); }); };
const dialogButtons = () => [...document.querySelectorAll('[role="dialog"] button')].map((b) => b.textContent?.trim() ?? "");
const show = async (name: string, onEdit: (l: unknown) => void = () => {}) => {
  act(() => root.render(<LauncherDetailDialog name={name} onClose={() => {}} onChanged={() => {}} onEdit={onEdit} />));
  await flush();
};

beforeEach(async () => {
  await initI18n("en");
  opened.length = 0;
  wizard.opened.length = 0;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
});

describe("a channel's alias in Settings › Models", () => {
  it("marks the alias row with its channel", async () => {
    history.replaceState(null, "", "/settings?tab=models");
    await act(async () => root.render(<Settings onToggleSidebar={() => {}} />));
    await flush();
    expect(document.querySelector('[data-channel-alias="gw"]')?.textContent).toBe(t("execution.alias_readonly", { channel: "gw" }));
    expect(document.querySelectorAll("[data-channel-alias]")).toHaveLength(1);
  });

  it("offers no Edit or Delete on an alias, only the way to its channel", async () => {
    await show("gw-claude");
    const buttons = dialogButtons();
    expect(buttons).not.toContain(t("settings.edit"));
    expect(buttons).not.toContain(t("settings.delete_provider"));
    expect(document.querySelector('[data-channel-alias-note="gw"]')).not.toBeNull();
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="alias-edit-in-channels"]')!.click());
    expect(opened).toEqual(["gw"]);
  });

  it("keeps Edit and Delete on a launcher of its own", async () => {
    const edited: unknown[] = [];
    await show("own", (l) => edited.push(l));
    const buttons = dialogButtons();
    expect(buttons).toContain(t("settings.edit"));
    expect(buttons).toContain(t("settings.delete_provider"));
    expect(document.querySelector("[data-channel-alias-note]")).toBeNull();
    act(() => [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')].find((b) => b.textContent?.trim() === t("settings.edit"))!.click());
    expect(edited).toHaveLength(1);
  });
});
