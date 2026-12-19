// @vitest-environment jsdom
// Automatic runs (#13402) on an extension's detail page: the section draws the shared schedule fixture views with the
// server's rule and status words, adds the off/held state words, stays absent when the details answer has no
// `schedules` field (an older hub/manager), and the new contribution points get plain labels in the Contributions list.
//
// Round 3 (controller re-plan for PR #23142): the next-time words are the server-worded `next_text` (T13402-10b)
// shown verbatim; the client never derives the owner zone from the store or a manager-scoped `/assistant` read. Only
// an older hub that sends `next_run` without `next_text` falls back to formatting the UTC instant in the device zone
// with an explicit GMT offset label. The round-2 scoped-owner-zone resolver and its pending/rejection/mismatch paths
// were removed because the controller decided clients must not derive the owner zone at all; those scenarios can no
// longer mislabel a row.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import fixture from "../../../../spec/fixtures/extension-schedules/views.json";
import { formatDate, t } from "../../i18n";
import type { State } from "../../lib/store";
import type { HubExtensionDetail } from "../../lib/extensions";
import type { ExtensionScheduleView } from "../../lib/extension-schedules-wire";
import { scheduleGmtLabel } from "./IntegrationDetail";
import { IntegrationDetail } from "../../test/legacy-integration-detail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const hub = vi.hoisted(() => ({ detail: null as unknown as HubExtensionDetail, set: vi.fn() }));
// The store keeps the CURRENT/sidebar assistant's zone in the cross-assistant case (a `home` profile stays current
// while a `work` extension detail is open). The round-3 contract must ignore that zone for next-time words; the
// override lets a test put a misleading zone in the store and assert it never reaches the row.
const storeTimezone = vi.hoisted(() => ({ timezone: undefined as string | undefined }));

// The real store is a module-private external store with no test setter; delegate useStore to it but patch the
// assistant timezone so a test can reproduce the cross-assistant store state deterministically.
vi.mock("../../lib/extensions", async (original) => ({
  ...(await original<typeof import("../../lib/extensions")>()),
  extensionDetail: () => Promise.resolve(hub.detail),
  setContribution: (...args: unknown[]) => {
    hub.set(...args);
    return Promise.resolve(hub.detail);
  },
}));
vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: vi.fn(),
}));
vi.mock("../../lib/store", async (original) => {
  const actual = await original<typeof import("../../lib/store")>();
  return {
    ...actual,
    useStore: <T,>(select: (s: State) => T): T =>
      actual.useStore((s) => {
        if (!storeTimezone.timezone) return select(s);
        return select({ ...s, assistant: { ...(s.assistant ?? {}), timezone: storeTimezone.timezone } as State["assistant"] });
      }),
  };
});

const views = fixture.cases.map((c) => c.expected.view) as unknown as ExtensionScheduleView[];
const morning = views.find((v) => v.id === "morning-digest") as ExtensionScheduleView;
const ISO = "2026-12-07T07:00:00Z";
const DATE_OPTS = { month: "short" as const, day: "numeric" as const, hour: "2-digit" as const, minute: "2-digit" as const };

const newPointContributions: HubExtensionDetail["contributions"] = [
  { point: "schedules", id: "water-reminders", title: "Water job switch", enabled: true, can_disable: true },
  { point: "notification_categories", id: "medication", title: "Medication alert switch", enabled: true, can_disable: true },
];

const detail = (schedules?: ExtensionScheduleView[], contributions: HubExtensionDetail["contributions"] = newPointContributions): HubExtensionDetail => ({
  id: "schedule-sample",
  name: "Schedule sample",
  kind: "process",
  status: "running",
  source: "installed",
  enabled: true,
  contributions,
  ...(schedules ? { schedules } : {}),
});

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const renderDetail = async (manager = "assistant") => {
  await act(async () => root.render(<IntegrationDetail target={{ kind: "extension", id: "schedule-sample", manager }} />));
  await flush();
};
const text = () => host.textContent ?? "";
const rowFor = (needle: string): HTMLElement | undefined =>
  [...host.querySelectorAll("[data-row]")].find((row) => row.textContent?.includes(needle)) as HTMLElement | undefined;

beforeEach(() => {
  hub.set.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  storeTimezone.timezone = undefined;
});

describe("extension Automatic runs", () => {
  it("renders the section from every shared fixture view with rule, next and last words", async () => {
    hub.detail = detail(views);
    await renderDetail();

    const section = host.querySelector('[data-disclosure-row="schedules"]');
    expect(section).toBeTruthy();
    expect(section?.querySelector("button")?.textContent).toContain("自动运行");
    expect(text()).toContain("这些会在运行 Persona 服务器的电脑上自动运行");

    for (const view of views) expect(text(), `title ${view.id}`).toContain(view.title);
    // The server's rule words are drawn verbatim; the client never formats the rule.
    expect(text()).toContain("Every 30 minutes");
    expect(text()).toContain("Weekdays at 07:00");
    expect(text()).toContain("Daily at 02:30");

    // The fixture views predate next_text, so each on-row uses the labelled device-zone fallback. The next segment
    // starts with the localized "Next:" wrapper around the page formatter's device-zone time.
    const nextTime = formatDate(ISO, DATE_OPTS);
    expect(text()).toContain(`下次：${nextTime}`);
    expect(text()).toContain("上次：Done");
    expect(text()).toContain("上次：Interrupted");
    expect(text()).toContain("上次：Failed");
    expect(text()).toContain("上次：Skipped");

    // The fallback appends an explicit GMT offset label for the device zone at that instant.
    const morningRow = rowFor("Morning digest");
    const deviceLabel = scheduleGmtLabel(-new Date(ISO).getTimezoneOffset());
    expect(morningRow?.textContent).toContain(`GMT${deviceLabel.slice(3)}`);
    expect(morningRow?.textContent).toContain(`下次：${nextTime} ${deviceLabel}`);
    // The round-2 owner-zone note is no longer rendered.
    expect(host.querySelector("#schedules-zone-note")).toBeNull();
  });

  it("shows the off and held state words without computing state on the client", async () => {
    hub.detail = detail(views.filter((v) => v.id === "history-import" || v.id === "weekly-report"));
    await renderDetail();

    const offRow = rowFor("History import");
    expect(offRow?.textContent).toContain("Daily at 02:30");
    expect(offRow?.textContent).toContain("已关闭");
    expect(offRow?.textContent).toContain("上次：Failed");
    expect(offRow?.textContent).not.toContain("下次：");

    const heldRow = rowFor("Weekly report");
    expect(heldRow?.textContent).toContain("Mondays at 09:00");
    expect(heldRow?.textContent).toContain("等扩展可以运行时再开始");
    expect(heldRow?.textContent).toContain("上次：Skipped");
  });

  it("renders no Automatic runs section when the details answer omits schedules (older hub)", async () => {
    hub.detail = detail(undefined, [{ point: "skills", id: "schedule-sample", title: "Skills", enabled: true, can_disable: true }]);
    await renderDetail();
    expect(host.querySelector('[data-disclosure-row="schedules"]')).toBeNull();
    expect(text()).not.toContain("Every 30 minutes");
    expect(text()).not.toContain("自动运行");
  });

  it("labels the new contribution points as plain words in the Contributions list", async () => {
    hub.detail = detail(views.slice(0, 1));
    await renderDetail();
    // pointText maps the raw point keys to the catalog labels; the id stays in the hint.
    expect(text()).toContain("自动运行 · water-reminders");
    expect(text()).toContain("提醒 · medication");
  });
});

describe("schedule GMT offset label", () => {
  it("formats east-of-UTC minutes in the server next_text label shape", () => {
    expect(scheduleGmtLabel(480)).toBe("GMT+8");
    expect(scheduleGmtLabel(-300)).toBe("GMT-5");
    expect(scheduleGmtLabel(330)).toBe("GMT+5:30");
    expect(scheduleGmtLabel(-240)).toBe("GMT-4");
    expect(scheduleGmtLabel(0)).toBe("GMT+0");
  });
});

describe("next-time words follow the server next_text contract", () => {
  const savedTZ = process.env.TZ;
  beforeAll(() => {
    // A remote browser/device in Asia/Shanghai while the fixture cron is UTC and the server phrase below is GMT-5.
    process.env.TZ = "Asia/Shanghai";
  });
  afterAll(() => {
    if (savedTZ === undefined) delete process.env.TZ;
    else process.env.TZ = savedTZ;
  });

  it("renders next_text verbatim for a cross-assistant detail and ignores the store zone", async () => {
    // The global current profile is Home in Asia/Shanghai; the opened detail is the Work assistant. The server (T10b)
    // already worded this row for the Work owner in a GMT-5 zone and the zh request language.
    storeTimezone.timezone = "Asia/Shanghai";
    const serverPhrase = "下次：12月7日 周一 07:00 GMT-5";
    hub.detail = detail([{ ...morning, next_text: serverPhrase }]);
    await renderDetail("work");

    // The TZ switch must move the runtime formatter; otherwise the differing-zone assertions prove nothing.
    expect(Intl.DateTimeFormat().resolvedOptions().timeZone).toBe("Asia/Shanghai");
    const deviceWhen = formatDate(ISO, DATE_OPTS);
    expect(deviceWhen).not.toContain("07:00"); // 07:00Z is 15:00 in the Shanghai device zone

    const row = rowFor("Morning digest");
    expect(row).toBeTruthy();
    // The server's rule words and the complete server next phrase are drawn verbatim.
    expect(row?.textContent).toContain("Weekdays at 07:00");
    expect(row?.textContent).toContain(serverPhrase);
    // The client must not wrap/reformat next_run into the device or store (Shanghai) zone.
    const deviceLabel = scheduleGmtLabel(-new Date(ISO).getTimezoneOffset());
    expect(row?.textContent).not.toContain(t("settings-extensions.schedule_next", { time: `${deviceWhen} ${deviceLabel}` }));
    expect(row?.textContent).not.toContain("GMT+8");
    // The removed owner-zone note and its element are gone.
    expect(host.querySelector("#schedules-zone-note")).toBeNull();
  });

  it("does not double-wrap an English next_text that already carries its Next label", async () => {
    const serverPhrase = "Next: Mon, Dec 7, 07:00 GMT+8";
    hub.detail = detail([{ ...morning, next_text: serverPhrase }]);
    await renderDetail();

    const row = rowFor("Morning digest");
    expect(row?.textContent).toContain(serverPhrase);
    // The zh catalog wrapper must not be applied around the server's own English phrase.
    expect(row?.textContent).not.toContain(`下次：Next:`);
  });

  it("falls back to the DEVICE zone with an explicit label when next_text is absent (older hub)", async () => {
    // The store carries a different (New York) owner zone, but the round-3 fallback must not use it: an older hub
    // sends only the UTC instant and the client honestly formats it in the viewer's device zone and labels that offset.
    storeTimezone.timezone = "America/New_York";
    hub.detail = detail([morning]); // fixture view has next_run but no next_text
    await renderDetail("home");

    expect(Intl.DateTimeFormat().resolvedOptions().timeZone).toBe("Asia/Shanghai");
    const deviceWhen = formatDate(ISO, DATE_OPTS);
    const deviceLabel = scheduleGmtLabel(-new Date(ISO).getTimezoneOffset());
    expect(deviceLabel).toBe("GMT+8");

    const row = rowFor("Morning digest");
    expect(row).toBeTruthy();
    expect(row?.textContent).toContain("Weekdays at 07:00");
    // The fallback segment is the localized wrapper around the device-zone time plus the explicit GMT label.
    const expectedSegment = t("settings-extensions.schedule_next", { time: `${deviceWhen} ${deviceLabel}` });
    expect(row?.textContent).toContain(expectedSegment);
    expect(row?.textContent).toContain(`下次：${deviceWhen} GMT+8`);

    // Neither the fixture owner's UTC wall clock nor the misleading store (New York) zone is used for the fallback.
    const utcWhen = formatDate(ISO, { ...DATE_OPTS, timeZone: "UTC" });
    const nyWhen = formatDate(ISO, { ...DATE_OPTS, timeZone: "America/New_York" });
    expect(utcWhen).toContain("07:00");
    expect(nyWhen).not.toBe(deviceWhen);
    expect(row?.textContent).not.toContain(`下次：${utcWhen}`);
    expect(row?.textContent).not.toContain(`下次：${nyWhen}`);
    expect(host.querySelector("#schedules-zone-note")).toBeNull();
  });
});
