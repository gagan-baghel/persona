// @vitest-environment jsdom
// Settings › Notifications (#2971): loading, a load that fails and "Retry", a save the hub refuses (the control goes back, a toast says
// why), the system switch when the browser has said no or has no notifications at all, and "Alert sound" on this page (#4057).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { WebPushState, WebPushSupport } from "../../lib/web-push";

type Pending = { method: string; json?: unknown; resolve: (v: unknown) => void; reject: (e: unknown) => void };
const pending: Pending[] = [];
// Urgent calls › Ring computers too reads the manager's settings on its own (#20818): kept apart too, never answered here
const urgentCall: Pending[] = [];
// The hub-wide push grading switch at the end of the page reads the legacy route (#8157, LowDistractionSettings.test.tsx):
// kept apart, so pending is this device's prefs as before.
const lnMode: Pending[] = [];
vi.mock("../../lib/api", async (original) => ({
  ...(await original<typeof import("../../lib/api")>()),
  api: (path: string, init?: { method?: string; json?: unknown }) =>
    new Promise((resolve, reject) => (path === "/push/ln-mode" ? lnMode : path === "/assistant/urgent-call" ? urgentCall : pending).push({ method: init?.method ?? "GET", json: init?.json, resolve, reject })),
  enc: encodeURIComponent,
  errorText: (e: unknown) => (e instanceof Error ? e.message : String(e)),
}));
const toast = vi.fn();
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast: (...a: unknown[]) => toast(...a) }));

let pushSupport: WebPushSupport = "dev";
let pushState: WebPushState = { loaded: true, working: false, status: { subscribed: false } };
const turnOnPush = vi.fn();
const turnOffPush = vi.fn();
const sendTestPush = vi.fn();
const loadPush = vi.fn();
vi.mock("../../lib/web-push", async (orig) => ({
  ...(await orig<typeof import("../../lib/web-push")>()),
  webPushSupport: () => pushSupport,
  useWebPush: () => pushState,
  loadWebPush: () => { loadPush(); return Promise.resolve(pushState); },
  turnOnWebPush: () => turnOnPush(),
  turnOffWebPush: () => turnOffPush(),
  sendTestPush: () => sendTestPush(),
}));

const { NotificationSettings } = await import("./NotificationSettings");
const { setToken } = await import("../../lib/api");

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  pending.length = 0;
  lnMode.length = 0;
  toast.mockClear();
  pushSupport = "dev";
  pushState = { loaded: true, working: false, status: { subscribed: false } };
  for (const f of [turnOnPush, turnOffPush, sendTestPush, loadPush]) f.mockReset();
  localStorage.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setToken("");
  vi.unstubAllGlobals();
});

const render = () => act(async () => root.render(<NotificationSettings />));
const switches = () => [...host.querySelectorAll<HTMLButtonElement>('[role="switch"]')];
const named = (label: string) => switches().find((b) => b.getAttribute("aria-label") === label);
const inputSwitch = () => named("需要你处理时")!;
const answer = async (i: number, v: unknown) => act(async () => pending[i].resolve(v));
const fail = async (i: number, e: Error) => act(async () => pending[i].reject(e));

describe("设置 › 通知", () => {
  it("先转圈，hub 答了再显示两项设置", async () => {
    vi.stubGlobal("Notification", { permission: "granted", requestPermission: async () => "granted" });
    await render();
    expect(named("需要你处理时")).toBeUndefined();
    await answer(0, { input: false, done: "always" });
    expect(named("需要你处理时")).toBeDefined();
    expect(inputSwitch().getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector('[role="radio"][aria-checked="true"]')?.textContent).toBe("每次都通知");
  });

  it("读不到时说为什么，点重试再读", async () => {
    await render();
    await fail(0, new Error("hub 没回答"));
    expect(host.textContent).toContain("无法加载通知设置");
    expect(host.textContent).toContain("hub 没回答");
    const retry = [...host.querySelectorAll("button")].find((b) => b.textContent === "重试")!;
    await act(async () => retry.click());
    expect(pending).toHaveLength(2);
    await answer(1, { input: true, done: "long" });
    expect(named("需要你处理时")).toBeDefined();
    expect(host.textContent).not.toContain("无法加载通知设置");
  });

  it("hub 不让保存：开关回到原来的样子，并提示保存失败", async () => {
    await render();
    await answer(0, { input: true, done: "long" });
    await act(async () => inputSwitch().click());
    expect(inputSwitch().getAttribute("aria-checked")).toBe("false"); // optimistic
    expect(pending[1].method).toBe("PUT");
    await fail(1, new Error("500"));
    expect(inputSwitch().getAttribute("aria-checked")).toBe("true");
    expect(toast).toHaveBeenCalledWith(expect.stringContaining("保存失败"), "error");
  });

  it("does not show a failed-save toast from a retired login", async () => {
    setToken("test-token-a");
    await render();
    await answer(0, { input: true, done: "long" });
    await act(async () => inputSwitch().click());
    await act(async () => setToken("test-token-b"));
    expect(toast).not.toHaveBeenCalled();
    expect(inputSwitch()).toBeUndefined();
    await answer(2, { input: true, done: "off" });
    await answer(1, { input: false, done: "long" });
    expect(toast).not.toHaveBeenCalled();
    expect(inputSwitch().getAttribute("aria-checked")).toBe("true");
  });

  it("浏览器拒绝了：开关关着、点不了，并说去哪改", async () => {
    vi.stubGlobal("Notification", { permission: "denied", requestPermission: async () => "denied" });
    localStorage.setItem("persona.systemNotify", "1");
    await render();
    const sys = named("浏览器通知")!;
    expect(sys.disabled).toBe(true);
    expect(sys.getAttribute("aria-checked")).toBe("false");
    expect(host.textContent).toContain("已拒绝");
    expect(host.textContent).toContain("网站设置");
  });

  it("浏览器不支持：开关点不了，并说明", async () => {
    vi.stubGlobal("Notification", undefined);
    await render();
    expect(named("浏览器通知")!.disabled).toBe(true);
    expect(host.textContent).toContain("当前浏览器不支持通知");
  });

  it("提示音在这一页：hub 还没答就能开关，存在这个浏览器，不发请求", async () => {
    await render();
    const sound = () => named("提示音")!;
    expect(sound().getAttribute("aria-checked")).toBe("false");
    await act(async () => sound().click());
    expect(sound().getAttribute("aria-checked")).toBe("true");
    expect(localStorage.getItem("persona.attentionSound")).toBe("1");
    expect(pending).toHaveLength(1); // only the prefs load: the sound is not the hub's
    await act(async () => sound().click());
    expect(localStorage.getItem("persona.attentionSound")).toBeNull();
  });

  it("读不到 hub 的设置时提示音照样能开关", async () => {
    localStorage.setItem("persona.attentionSound", "1");
    await render();
    await fail(0, new Error("hub 没回答"));
    expect(named("提示音")!.getAttribute("aria-checked")).toBe("true");
    await act(async () => named("提示音")!.click());
    expect(named("提示音")!.getAttribute("aria-checked")).toBe("false");
    expect(localStorage.getItem("persona.attentionSound")).toBeNull();
  });

  it("免打扰时段：打开后显示起止时间，存的时候带上这个浏览器的时区（#5806）", async () => {
    await render();
    await answer(0, { input: true, done: "long", quiet: { enabled: false, start: "", end: "" } });
    const quiet = () => named("免打扰时段")!;
    expect(quiet().getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector('input[type="time"]')).toBeNull();
    await act(async () => quiet().click());
    expect(quiet().getAttribute("aria-checked")).toBe("true");
    const sent = pending[1];
    expect(sent.method).toBe("PUT");
    expect(sent.json).toMatchObject({ quiet: { enabled: true, start: "23:00", end: "07:00", tz: Intl.DateTimeFormat().resolvedOptions().timeZone } });
    await answer(1, { input: true, done: "long", quiet: { enabled: true, start: "23:00", end: "07:00" } });
    const times = [...host.querySelectorAll<HTMLInputElement>('input[type="time"]')].map((i) => i.value);
    expect(times).toEqual(["23:00", "07:00"]);
    expect(host.textContent).toContain(`${new Intl.DateTimeFormat("zh-Hans", { timeStyle: "short" }).format(new Date(2000, 0, 1, 23, 0))} – `);
  });

  describe("Always show system notifications (#2451)", () => {
    const always = () => named("总是显示浏览器通知")!;

    it("is off and disabled until system notifications are on", async () => {
      vi.stubGlobal("Notification", { permission: "default", requestPermission: async () => "granted" });
      localStorage.setItem("persona.systemNotifyAlways", "1");
      await render();
      expect(always().disabled).toBe(true);
      expect(always().getAttribute("aria-checked")).toBe("false");
      expect(host.textContent).toContain("请先开启浏览器通知");
    });

    it("turns on and off once they are, kept in this browser, and the texts say so", async () => {
      vi.stubGlobal("Notification", { permission: "granted", requestPermission: async () => "granted" });
      localStorage.setItem("persona.systemNotify", "1");
      await render();
      expect(always().disabled).toBe(false);
      expect(host.textContent).toContain(t("settings-notifications.system_on"));
      await act(async () => always().click());
      expect(always().getAttribute("aria-checked")).toBe("true");
      expect(localStorage.getItem("persona.systemNotifyAlways")).toBe("1");
      expect(host.textContent).toContain("即使 Persona 标签页在前台也显示；支持时，关闭后也会送达");
      expect(host.textContent).toContain(t("settings-notifications.system_footer_always"));
      expect(pending).toHaveLength(1); // only the prefs load: this switch is not the hub's
      await act(async () => always().click());
      expect(localStorage.getItem("persona.systemNotifyAlways")).toBeNull();
    });

    it("turning system notifications off turns it off with them, and back on brings the choice back", async () => {
      vi.stubGlobal("Notification", { permission: "granted", requestPermission: async () => "granted" });
      localStorage.setItem("persona.systemNotify", "1");
      localStorage.setItem("persona.systemNotifyAlways", "1");
      await render();
      expect(always().getAttribute("aria-checked")).toBe("true");
      await act(async () => named("浏览器通知")!.click());
      expect(always().getAttribute("aria-checked")).toBe("false");
      expect(always().disabled).toBe(true);
      await act(async () => named("浏览器通知")!.click());
      expect(always().getAttribute("aria-checked")).toBe("true");
    });
  });
});

describe("unified browser notifications", () => {
  let notification: { permission: NotificationPermission; requestPermission: () => Promise<NotificationPermission> };
  const browser = () => named("浏览器通知")!;

  beforeEach(() => {
    pushSupport = "ok";
    pushState = { loaded: true, working: false, status: { subscribed: false } };
    notification = {
      permission: "default",
      requestPermission: vi.fn(async () => {
        notification.permission = "granted";
        return "granted" as NotificationPermission;
      }),
    };
    vi.stubGlobal("Notification", notification);
  });

  it("renders one primary switch and subscribes automatically after permission is granted", async () => {
    turnOnPush.mockImplementation(async () => {
      pushState = { loaded: true, working: false, status: { subscribed: true, service: "FCM", current: true } };
      return pushState.status;
    });
    await render();
    expect(switches().filter((b) => b.getAttribute("aria-label") === "浏览器通知")).toHaveLength(1);
    expect(named("向此浏览器推送通知")).toBeUndefined();
    await act(async () => browser().click());
    expect(notification.requestPermission).toHaveBeenCalledTimes(1);
    expect(turnOnPush).toHaveBeenCalledTimes(1);
    expect(localStorage.getItem("persona.systemNotify")).toBe("1");
    expect(browser().getAttribute("aria-checked")).toBe("true");
    expect(host.textContent).toContain("已开启，通过 FCM 推送");
  });

  it("keeps local notifications on and explains the fallback when Push is unsupported", async () => {
    pushSupport = "unsupported";
    await render();
    await act(async () => browser().click());
    expect(turnOnPush).not.toHaveBeenCalled();
    expect(browser().getAttribute("aria-checked")).toBe("true");
    expect(browser().disabled).toBe(false);
    expect(host.textContent).toContain("当前浏览器不支持在 Persona 关闭后接收通知");
  });

  it("keeps local notifications on when the hub has no Web Push support", async () => {
    pushState = { loaded: true, working: false, hubMissing: true };
    await render();
    await act(async () => browser().click());
    expect(turnOnPush).not.toHaveBeenCalled();
    expect(browser().getAttribute("aria-checked")).toBe("true");
    expect(host.textContent).toContain(t("settings-notifications.webpush_old_hub"));
  });

  it("keeps the switch usable and reports a failed automatic subscription without rolling back local notifications", async () => {
    turnOnPush.mockImplementation(async () => {
      pushState = { loaded: true, working: false, status: { subscribed: false }, error: "VAPID is not configured" };
      throw new Error("VAPID is not configured");
    });
    await render();
    await act(async () => browser().click());
    expect(browser().getAttribute("aria-checked")).toBe("true");
    expect(browser().disabled).toBe(false);
    expect(toast).toHaveBeenCalledWith(expect.stringContaining("无法开启关闭后的通知"), "error");
    expect(host.textContent).toContain("VAPID is not configured");
    expect(turnOnPush).toHaveBeenCalledTimes(1);
  });

  it("reports denied permission without subscribing or leaving the switch on", async () => {
    notification.requestPermission = vi.fn(async () => {
      notification.permission = "denied";
      return "denied" as NotificationPermission;
    });
    await render();
    await act(async () => browser().click());
    expect(turnOnPush).not.toHaveBeenCalled();
    expect(localStorage.getItem("persona.systemNotify")).toBeNull();
    expect(browser().getAttribute("aria-checked")).toBe("false");
    expect(browser().disabled).toBe(true);
    expect(toast).toHaveBeenCalledWith(expect.stringContaining("网站设置"), "error");
  });

  it("unsubscribes Push when the unified switch turns off", async () => {
    notification.permission = "granted";
    localStorage.setItem("persona.systemNotify", "1");
    localStorage.setItem("persona.webPush", "1");
    pushState = { loaded: true, working: false, status: { subscribed: true, service: "FCM", current: true } };
    turnOffPush.mockImplementation(async () => {
      localStorage.removeItem("persona.webPush");
      pushState = { loaded: true, working: false, status: { subscribed: false } };
    });
    await render();
    expect(browser().getAttribute("aria-checked")).toBe("true");
    await act(async () => browser().click());
    expect(turnOffPush).toHaveBeenCalledTimes(1);
    expect(localStorage.getItem("persona.systemNotify")).toBeNull();
    expect(localStorage.getItem("persona.webPush")).toBeNull();
    expect(browser().getAttribute("aria-checked")).toBe("false");
  });

  it("turns off a saved Push choice on an older hub", async () => {
    notification.permission = "granted";
    localStorage.setItem("persona.systemNotify", "1");
    localStorage.setItem("persona.webPush", "1");
    pushState = { loaded: true, working: false, hubMissing: true };
    turnOffPush.mockImplementation(async () => {
      localStorage.removeItem("persona.webPush");
      pushState = { loaded: true, working: false, status: { subscribed: false } };
    });
    await render();
    await act(async () => browser().click());
    expect(turnOffPush).toHaveBeenCalledTimes(1);
    expect(localStorage.getItem("persona.webPush")).toBeNull();
    expect(browser().getAttribute("aria-checked")).toBe("false");
  });

  it("best-effort cleans Push on off even without cached status or a saved flag", async () => {
    notification.permission = "granted";
    localStorage.setItem("persona.systemNotify", "1");
    pushState = { loaded: false, working: false, status: { subscribed: false } };
    turnOffPush.mockResolvedValue(undefined);
    await render();
    await act(async () => browser().click());
    expect(turnOffPush).toHaveBeenCalledTimes(1);
    expect(localStorage.getItem("persona.systemNotify")).toBeNull();
  });

  it("clears a saved Push opt-in when the cached subscription state is not loaded", async () => {
    notification.permission = "granted";
    localStorage.setItem("persona.systemNotify", "1");
    localStorage.setItem("persona.webPush", "1");
    pushState = { loaded: false, working: false, status: { subscribed: false } };
    turnOffPush.mockImplementation(async () => {
      localStorage.removeItem("persona.webPush");
      pushState = { loaded: true, working: false, status: { subscribed: false } };
    });
    await render();
    await act(async () => browser().click());
    expect(turnOffPush).toHaveBeenCalledTimes(1);
    expect(localStorage.getItem("persona.systemNotify")).toBeNull();
    expect(localStorage.getItem("persona.webPush")).toBeNull();
  });

  it("reconciles a legacy local-only choice by subscribing Push once loaded", async () => {
    notification.permission = "granted";
    localStorage.setItem("persona.systemNotify", "1");
    turnOnPush.mockImplementation(async () => {
      localStorage.setItem("persona.webPush", "1");
      pushState = { loaded: true, working: false, status: { subscribed: true, service: "FCM" } };
      return pushState.status;
    });
    await render();
    expect(turnOnPush).toHaveBeenCalledTimes(1);
    expect(localStorage.getItem("persona.systemNotify")).toBe("1");
    expect(localStorage.getItem("persona.webPush")).toBe("1");
    expect(browser().getAttribute("aria-checked")).toBe("true");
  });

  it("reconciles a legacy Push-only choice by enabling local notifications", async () => {
    notification.permission = "granted";
    localStorage.setItem("persona.webPush", "1");
    pushState = { loaded: true, working: false, status: { subscribed: true, service: "FCM" } };
    await render();
    expect(localStorage.getItem("persona.systemNotify")).toBe("1");
    expect(named("总是显示浏览器通知")!.disabled).toBe(false);
    expect(browser().getAttribute("aria-checked")).toBe("true");
    expect(turnOnPush).not.toHaveBeenCalled();
  });

  it("reconciles a saved Push-only choice even when Push is currently unsupported", async () => {
    notification.permission = "granted";
    pushSupport = "insecure";
    pushState = { loaded: false, working: false };
    localStorage.setItem("persona.webPush", "1");
    await render();
    expect(localStorage.getItem("persona.systemNotify")).toBe("1");
    expect(browser().getAttribute("aria-checked")).toBe("true");
    expect(turnOnPush).not.toHaveBeenCalled();
  });

  it("shows existing local and Push state under the same switch", async () => {
    notification.permission = "granted";
    localStorage.setItem("persona.systemNotify", "1");
    localStorage.setItem("persona.systemNotifyAlways", "1");
    pushState = { loaded: true, working: false, status: { subscribed: true, service: "FCM", current: true, last_ok_at: "2026-11-14T06:00:00Z" } };
    await render();
    expect(browser().getAttribute("aria-checked")).toBe("true");
    expect(named("总是显示浏览器通知")!.getAttribute("aria-checked")).toBe("true");
    expect(host.textContent).toContain("已开启，通过 FCM 推送。上次送达于 ");
    expect(turnOnPush).not.toHaveBeenCalled();
  });
});

describe("Settings › Notifications › Push grading", () => {
  const pushGrading = () => named(t("settings-notifications.low_distraction"));

  it("comes after the browser-only settings and reflects the hub's answer", async () => {
    await render();
    expect(pushGrading()).toBeUndefined();
    expect(lnMode).toHaveLength(1);
    expect(lnMode[0].method).toBe("GET");
    await act(async () => lnMode[0].resolve({ enabled: true }));
    expect(pushGrading()?.getAttribute("aria-checked")).toBe("true");
    const text = host.textContent ?? "";
    const deviceNote = text.indexOf(t("settings-notifications.device_note"));
    expect(deviceNote).toBeGreaterThan(-1);
    expect(text.indexOf(t("settings-notifications.low_distraction_footer"))).toBeGreaterThan(deviceNote);
  });

  it.each([404, 405])("explains unsupported push grading on an older hub (HTTP %s)", async (status) => {
    await render();
    await act(async () => lnMode[0].reject(Object.assign(new Error("not supported"), { status })));
    expect(pushGrading()).toBeUndefined();
    expect(host.textContent).toContain(t("settings-notifications.low_distraction_unsupported"));
  });
});
