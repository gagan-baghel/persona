// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { ApiError } from "../../lib/api";
import { resetReadSettingForTest } from "../../lib/read-setting";
import { HubChangelogPreference } from "./HubChangelogSettings";
import {
  AUTO_POPUP_SETTING, autoPopupPreference, loadAutoPopupPreference, MANUAL_READ_SETTING, saveAutoPopupPreference,
  type Changelog, type Highlight,
} from "./hub-changelog";
import WhatsNewDialog from "./WhatsNewDialog";

const api = vi.hoisted(() => vi.fn());
vi.mock("../../lib/api", async (original) => ({
  ...await original<typeof import("../../lib/api")>(),
  api,
}));

const changes: Changelog["changes"] = [
  { kind: "feature", title: "Search for a conversation", pr_number: 42, pr_url: "https://github.com/nwverse/persona/pull/42" },
  { kind: "fix", title: "Keep drafts while reconnecting" },
  { kind: "performance", title: "Open results sooner" },
  { kind: "improvement", title: "Clearer status labels" },
];
const manualRead: Highlight = {
  title: "Read conversations on your terms",
  description: "Keep conversations unread until you mark them as read.",
  try_it: { action: "toggle", setting_key: MANUAL_READ_SETTING, settings_path: "/settings/hub#read-group", enabled: false },
};
const popup: Highlight = {
  title: "A reminder after upgrades",
  description: "See what changed the next time the Hub updates.",
  try_it: { action: "toggle", setting_key: AUTO_POPUP_SETTING, settings_path: "/settings/hub#hub-version", enabled: true },
};
const safety: Highlight = {
  title: "Choose how your assistant works",
  description: "Review the options for working without asking at each step.",
  try_it: { action: "open_settings", setting_key: "assistant.orchestration_policy", settings_path: "/settings/automation#orchestration-policy" },
};
const result: Changelog = {
  head_sha: "b".repeat(40), since_sha: "a".repeat(40), locale: "en", has_user_facing_changes: true,
  summary_status: "cached", summary_pending: false, truncated: false,
  highlights: [manualRead, popup, safety], changes, auto_popup_enabled: true,
};

let root: Root;
let host: HTMLDivElement;
let auto: boolean;
let manual: boolean;
const dismiss = vi.fn();
const dialog = () => document.querySelector('[role="dialog"]')!;
const text = () => dialog().textContent ?? "";
const button = (label: string) => [...dialog().querySelectorAll("button")].find((el) => el.textContent?.trim() === label);
const click = async (label: string) => act(async () => {
  const el = button(label);
  expect(el, label).toBeDefined();
  el!.click();
});
const reads = () => api.mock.calls.filter(([path]) => path === "/hub/changelog");
const writes = () => api.mock.calls.filter(([, options]) => options?.method === "PUT");

async function render(initial: Changelog | null = result, withSettings = false, open = true) {
  await act(async () => root.render(<>
    {withSettings && <HubChangelogPreference />}
    <WhatsNewDialog open={open} request={{ initial: initial ?? undefined, since: result.since_sha, lang: "en", onDismiss: dismiss }} onDismiss={dismiss} />
  </>));
}

beforeEach(async () => {
  vi.useRealTimers();
  await initI18n("en");
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  auto = true;
  manual = false;
  api.mockReset().mockImplementation(async (path, options) => {
    if (path === "/read-settings") {
      if (options?.method === "PUT") manual = options.json.manual;
      return { manual, can_write: true };
    }
    if (path === "/hub/changelog/settings") {
      if (options?.method === "PUT") auto = options.json.auto_popup_enabled;
      return { auto_popup_enabled: auto };
    }
    return result;
  });
  await loadAutoPopupPreference(new AbortController().signal);
  resetReadSettingForTest();
  dismiss.mockClear();
  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

it("puts the cached highlights first and exposes every change and its GitHub link in a disclosure", async () => {
  await render();
  expect(dialog().querySelector("h2")?.textContent).toBe(t("whats-new.title"));
  expect(dialog().querySelector("article")?.textContent).toContain(manualRead.description);
  expect(dialog().querySelector("details")).toBeNull();
  const fold = button("Show all 4")!;
  expect(fold.getAttribute("aria-expanded")).toBe("false");
  expect(dialog().querySelector("li")).toBeNull();
  await act(async () => fold.click());
  expect(fold.getAttribute("aria-expanded")).toBe("true");
  const list = document.getElementById(fold.getAttribute("aria-controls")!)!;
  expect([...list.querySelectorAll("li")].map((li) => li.querySelector("span")?.textContent)).toEqual(changes.map((change) => change.title));
  expect(list.querySelector("a")?.getAttribute("href")).toBe(changes[0].pr_url);
  expect(list.querySelector("a")?.getAttribute("rel")).toContain("noopener");
});

it("writes the exact manual-read setting and offers immediate undo only for the change made here", async () => {
  await render();
  expect(text()).toContain(t("whats-new.enabled"));
  expect(writes()).toHaveLength(0);
  await click(t("whats-new.try_it"));
  expect(writes()).toEqual([["/read-settings", expect.objectContaining({ method: "PUT", json: { manual: true } })]]);
  await click(t("whats-new.undo"));
  expect(writes().at(-1)).toEqual(["/read-settings", expect.objectContaining({ method: "PUT", json: { manual: false } })]);
  expect(button(t("whats-new.try_it"))).toBeDefined();
});

it("shows the explicit enabled state from the Hub without offering undo for an existing preference", async () => {
  const enabled = { ...manualRead, try_it: { ...manualRead.try_it!, action: "toggle" as const, enabled: true } };
  await render({ ...result, highlights: [enabled] });
  expect(text()).toContain(t("whats-new.enabled"));
  expect(button(t("whats-new.try_it"))).toBeUndefined();
  expect(button(t("whats-new.undo"))).toBeUndefined();
  expect(writes()).toHaveLength(0);
});

it("uses that same opt-in and undo for the changelog preference when it is off", async () => {
  auto = false;
  await loadAutoPopupPreference(new AbortController().signal);
  const popupOff = { ...popup, try_it: { ...popup.try_it!, action: "toggle" as const, enabled: false } };
  await render({ ...result, auto_popup_enabled: false, highlights: [popupOff] }, true);
  await click(t("whats-new.try_it"));
  expect(writes()[0]).toEqual(["/hub/changelog/settings", expect.objectContaining({ json: { auto_popup_enabled: true } })]);
  expect(host.querySelector('[role="switch"]')?.getAttribute("aria-checked")).toBe("true");
  await click(t("whats-new.undo"));
  expect(writes()[1]).toEqual(["/hub/changelog/settings", expect.objectContaining({ json: { auto_popup_enabled: false } })]);
  expect(host.querySelector('[role="switch"]')?.getAttribute("aria-checked")).toBe("false");
});

it("syncs the footer opt-out and the Settings switch in both directions and rolls back a refused write", async () => {
  await render(result, true);
  const hubSwitch = host.querySelector<HTMLButtonElement>('[role="switch"]')!;
  await click(t("whats-new.disable_auto"));
  expect(hubSwitch.getAttribute("aria-checked")).toBe("false");
  expect(button(t("whats-new.disable_auto"))).toBeUndefined();
  await act(async () => hubSwitch.click());
  expect(hubSwitch.getAttribute("aria-checked")).toBe("true");
  expect(button(t("whats-new.disable_auto"))).toBeDefined();
  api.mockRejectedValueOnce(new Error("offline"));
  await act(async () => hubSwitch.click());
  expect(hubSwitch.getAttribute("aria-checked")).toBe("true");
  expect(button(t("whats-new.disable_auto"))).toBeDefined();
});

it("ignores a preference read from before a newer write", async () => {
  let answer!: (value: { auto_popup_enabled: boolean }) => void;
  api.mockImplementationOnce(() => new Promise((resolve) => { answer = resolve; }));
  const read = loadAutoPopupPreference(new AbortController().signal);
  await saveAutoPopupPreference(false);
  answer({ auto_popup_enabled: true });
  await read;
  expect(autoPopupPreference()).toEqual({ enabled: false, saving: false });
});

it("closes and navigates to the exact settings anchor without a settings write", async () => {
  await render();
  await click(t("whats-new.open_settings"));
  expect(dismiss).toHaveBeenCalledWith(result);
  expect(location.pathname + location.hash).toBe("/settings/automation#orchestration-policy");
  expect(writes()).toHaveLength(0);
});

it("ignores unknown toggles, missing enabled state and unsafe destinations or PR links", async () => {
  await render({
    ...result,
    highlights: [
      { ...manualRead, try_it: { ...manualRead.try_it!, action: "toggle", setting_key: "assistant.agent_communication", enabled: false } },
      { ...manualRead, try_it: { ...manualRead.try_it!, action: "toggle", enabled: undefined as unknown as boolean } },
      { ...safety, try_it: { ...safety.try_it!, action: "open_settings", settings_path: "https://example.com/settings" }, pr_number: 42, pr_url: "javascript:void(0)" },
    ],
  });
  expect(button(t("whats-new.try_it"))).toBeUndefined();
  expect(button(t("whats-new.open_settings"))).toBeUndefined();
  expect(dialog().querySelectorAll("article a")).toHaveLength(0);
  expect(writes()).toHaveLength(0);
});

it("shows grouped changes immediately and replaces the preview when the summary arrives", async () => {
  vi.useFakeTimers();
  const pending = { ...result, summary_status: "fallback" as const, highlights: [], summary_pending: true };
  await render(pending);
  expect(dialog().querySelector('[role="status"]')?.textContent).toBe(t("whats-new.summary_pending"));
  for (const heading of ["features", "fixes", "performance", "improvements"]) expect(text()).toContain(t(`whats-new.${heading}`));
  expect(reads()).toHaveLength(0);
  await act(async () => vi.advanceTimersByTimeAsync(1_000));
  expect(reads()[0][1]).toMatchObject({ query: { since: result.since_sha, lang: "en" } });
  expect(text()).toContain(manualRead.title);
  expect(dialog().querySelector('[role="status"]')).toBeNull();
});

it("keeps the fallback, ends polling at the limit and cancels future requests when closed", async () => {
  vi.useFakeTimers();
  const pending = { ...result, summary_status: "fallback" as const, highlights: [], summary_pending: true };
  api.mockImplementation(async () => pending);
  await render(pending);
  await act(async () => vi.advanceTimersByTimeAsync(60_000));
  expect(reads()).toHaveLength(4);
  expect(text()).toContain(t("whats-new.features"));
  expect(dialog().querySelector('[role="status"]')).toBeNull();
  await render(pending, false, false);
  await render(pending, false, true);
  await render(pending, false, false);
  await act(async () => vi.advanceTimersByTimeAsync(60_000));
  expect(reads()).toHaveLength(4);
});

it("shows the fallback without polling if the summary generator is unavailable", async () => {
  await render({ ...result, summary_status: "fallback", highlights: [] });
  expect(text()).toContain(t("whats-new.performance"));
  expect(dialog().querySelector('[role="status"]')).toBeNull();
  expect(reads()).toHaveLength(0);
});

it("grows the fallback preview into the full list in place, with the fold as its last row", async () => {
  const many = [...changes, { kind: "feature" as const, title: "Pin a conversation" }, { kind: "feature" as const, title: "Share a reply" }];
  await render({ ...result, summary_status: "fallback", highlights: [], changes: many });
  const titles = () => [...dialog().querySelectorAll("li")].map((li) => li.querySelector("span")?.textContent);
  expect(titles()).not.toContain("Share a reply");
  expect(dialog().querySelector("a")).toBeNull();
  const fold = button(`Show all ${many.length}`)!;
  await act(async () => fold.click());
  expect(fold.getAttribute("aria-expanded")).toBe("true");
  expect(titles()).toHaveLength(many.length);
  expect(titles()).toContain("Share a reply");
  expect(dialog().querySelector("a")?.getAttribute("href")).toBe(changes[0].pr_url);
  const list = document.getElementById(fold.getAttribute("aria-controls")!)!;
  expect(list.compareDocumentPosition(fold) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

it("keeps the current preview if the Hub upgrades again while a summary is pending", async () => {
  vi.useFakeTimers();
  const pending = { ...result, summary_status: "fallback" as const, highlights: [], summary_pending: true };
  api.mockResolvedValueOnce({ ...result, head_sha: "c".repeat(40) });
  await render(pending);
  await act(async () => vi.advanceTimersByTimeAsync(60_000));
  expect(reads()).toHaveLength(1);
  expect(text()).toContain(t("whats-new.features"));
  expect(text()).not.toContain(manualRead.title);
});

it("opens manually while opted out, handles 404 quietly and offers retry for a failed manual read", async () => {
  auto = false;
  await loadAutoPopupPreference(new AbortController().signal);
  api.mockRejectedValueOnce(new Error("offline"));
  await render(null);
  expect(dialog().querySelector('[role="alert"]')?.textContent).toBe(t("whats-new.load_failed"));
  api.mockRejectedValueOnce(new ApiError(404, "Not found", {}));
  await click(t("whats-new.retry"));
  expect(text()).toContain(t("whats-new.empty"));
  expect(dialog().querySelector('[role="alert"]')).toBeNull();
});
