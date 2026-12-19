// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { beforeEach, expect, it, vi } from "vitest";
import early from "../../i18n/early-namespaces.json";
import startup from "../../i18n/startup-namespaces.json";
import { startupMatcher } from "../../i18n/startup-keys";
import messages from "../../i18n/locales/en/whats-new.json";
import { idleImports } from "../../startup-preload";
import type { Changelog } from "./hub-changelog";
import { checkForWhatsNew, openLatestWhatsNew, startWhatsNew, type ChangelogOpening } from "./open-whats-new";

const mock = vi.hoisted(() => ({
  load: vi.fn(),
  show: vi.fn<(request: ChangelogOpening) => void>(),
  preference: { enabled: true },
  hub: { features: ["hub_changelog"], readOnlySession: false },
  ready: true,
  onSocket: vi.fn<(check: (connected: boolean) => void) => void>(),
  whenFirstMessages: vi.fn<(run: () => void) => void>(),
}));
vi.mock("../../i18n", () => ({ currentLanguage: () => "ja", i18nRest: () => undefined }));
vi.mock("../../lib/store", () => ({
  appSocketReady: () => mock.ready,
  getState: () => mock.hub,
  onAppSocket: mock.onSocket,
}));
vi.mock("../../lib/first-screen-gate", () => ({ whenFirstMessages: mock.whenFirstMessages }));
vi.mock("./hub-changelog", () => ({
  HUB_CHANGELOG_FEATURE: "hub_changelog",
  loadChangelog: mock.load,
  autoPopupPreference: () => mock.preference,
}));
vi.mock("./WhatsNewOverlay", () => ({ showWhatsNew: mock.show }));

const key = "persona.whats-new.seen:";
const previous = "a".repeat(40);
const head = "b".repeat(40);
const changelog: Changelog = {
  head_sha: head, since_sha: previous, locale: "ja", has_user_facing_changes: true,
  summary_status: "fallback", summary_pending: false, truncated: false,
  changes: [{ kind: "feature", title: "Search chats" }], highlights: [], auto_popup_enabled: true,
};
const seed = () => localStorage.setItem(key, JSON.stringify({ head: previous }));
const probe = (signal = new AbortController().signal) => checkForWhatsNew(signal);

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  mock.hub.features = ["hub_changelog"];
  mock.hub.readOnlySession = false;
  mock.ready = true;
  mock.preference.enabled = true;
  mock.load.mockReset().mockResolvedValue(changelog);
  mock.whenFirstMessages.mockImplementation((run) => run());
});

it("keeps the dialog and all its words out of the first screen, early catalog and idle preloads", () => {
  const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");
  expect(read("./WhatsNewOverlay.tsx")).toContain('lazy(() => import("./WhatsNewDialog"))');
  expect(read("./open-whats-new.ts")).toContain('import("./WhatsNewOverlay")');
  expect(idleImports(read("./WhatsNewOverlay.tsx"))).toEqual([]);
  expect(read("../../App.tsx")).not.toContain("whats-new");
  for (const word of Object.keys(messages)) {
    expect(startupMatcher(startup)(`whats-new.${word}`)).toBe(false);
    expect(startupMatcher(early)(`whats-new.${word}`)).toBe(false);
  }
});

it("seeds a fresh browser quietly even when the Hub has changes and auto-popup is on", async () => {
  await probe();
  expect(mock.load).toHaveBeenCalledWith(undefined, "ja", expect.any(AbortSignal), true);
  expect(mock.show).not.toHaveBeenCalled();
  expect(JSON.parse(localStorage.getItem(key)!)).toEqual({ head });
});

it("opens for an upgrade and records the head on dismissal, preserving its window for manual viewing", async () => {
  seed();
  await probe();
  expect(mock.load).toHaveBeenCalledWith(previous, "ja", expect.any(AbortSignal), true);
  expect(mock.show).toHaveBeenCalledTimes(1);
  const request = mock.show.mock.lastCall![0];
  expect(request).toMatchObject({ since: previous, lang: "ja", initial: changelog });
  expect(JSON.parse(localStorage.getItem(key)!).head).toBe(previous);
  request.onDismiss(changelog);
  expect(JSON.parse(localStorage.getItem(key)!)).toEqual({ head, since: previous });
  await probe();
  expect(mock.show).toHaveBeenCalledTimes(1);
  mock.preference.enabled = false;
  await openLatestWhatsNew();
  expect(mock.show.mock.lastCall![0]).toMatchObject({ since: previous, lang: "ja" });
  expect(mock.show.mock.lastCall![0].initial).toBeUndefined();
});

it.each([{ auto_popup_enabled: false }, { has_user_facing_changes: false }])(
  "silently records a new head when the Hub says to skip it (%j)",
  async (override) => {
    seed();
    mock.load.mockResolvedValue({ ...changelog, ...override });
    await probe();
    expect(mock.show).not.toHaveBeenCalled();
    expect(JSON.parse(localStorage.getItem(key)!).head).toBe(head);
  },
);

it("respects an opt-out saved while the changelog read is in flight", async () => {
  seed();
  mock.load.mockImplementationOnce(async () => {
    mock.preference.enabled = false;
    return changelog;
  });
  await probe();
  expect(mock.show).not.toHaveBeenCalled();
});

it.each([new Error("offline"), { status: 404 }])("keeps the seen head after an unavailable Hub (%j)", async (error) => {
  seed();
  mock.load.mockRejectedValue(error);
  await expect(probe()).resolves.toBeUndefined();
  expect(mock.show).not.toHaveBeenCalled();
  expect(JSON.parse(localStorage.getItem(key)!).head).toBe(previous);
});

it("ignores an unstamped build and a response from a superseded connection", async () => {
  seed();
  mock.load.mockResolvedValueOnce({ ...changelog, head_sha: "" });
  await probe();
  const controller = new AbortController();
  mock.load.mockImplementationOnce(async () => { controller.abort(); return changelog; });
  await probe(controller.signal);
  expect(mock.show).not.toHaveBeenCalled();
  expect(JSON.parse(localStorage.getItem(key)!).head).toBe(previous);
});

it("waits for the first-screen work and an authenticated hello that supports changelog", async () => {
  mock.ready = false;
  mock.hub.features = [];
  mock.whenFirstMessages.mockImplementation(() => {});
  startWhatsNew();
  const connected = mock.onSocket.mock.lastCall![0];
  connected(true);
  mock.hub.features = ["hub_changelog"];
  mock.hub.readOnlySession = true;
  connected(true);
  expect(mock.whenFirstMessages).not.toHaveBeenCalled();
  mock.hub.readOnlySession = false;
  connected(true);
  expect(mock.load).not.toHaveBeenCalled();
  mock.whenFirstMessages.mock.lastCall![0]();
  await vi.waitFor(() => expect(mock.load).toHaveBeenCalledTimes(1));
});
