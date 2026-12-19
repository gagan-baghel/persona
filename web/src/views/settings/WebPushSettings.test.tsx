// @vitest-environment jsdom
// Settings › Notifications › Browser notifications (#18024): the status-only Web Push rows have no second switch.
// They explain local-only fallbacks, show delivery health and retain Send Test for an existing subscription (#7459).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { WebPushState, WebPushSupport } from "../../lib/web-push";

const sendTest = vi.fn();
vi.mock("../../lib/web-push", async (orig) => ({
  ...(await orig<typeof import("../../lib/web-push")>()),
  sendTestPush: () => sendTest(),
}));
const toast = vi.fn();
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast: (...a: unknown[]) => toast(...a) }));

const { WebPushSettings } = await import("./WebPushSettings");

let support: WebPushSupport;
let state: WebPushState;
let active: boolean;
let permission: NotificationPermission | "unsupported";
let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  support = "ok";
  state = { loaded: true, working: false, status: { subscribed: false } };
  active = true;
  permission = "granted";
  sendTest.mockReset();
  toast.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const render = () => act(async () => root.render(<WebPushSettings active={active} support={support} state={state} permission={permission} />));
const text = () => host.textContent ?? "";
const button = (label: string) => [...host.querySelectorAll("button")].find((b) => b.textContent === label);

describe("unified browser notification details", () => {
  it("has no switch and stays hidden while the unified setting is off", async () => {
    active = false;
    await render();
    expect(host.childNodes).toHaveLength(0);
    active = true;
    await render();
    expect(text()).toContain("Persona 关闭时");
    expect(host.querySelector('[role="switch"]')).toBeNull();
    expect(button("发送测试")).toBeUndefined();
  });

  it("shows the push service and last delivery, and keeps Send Test", async () => {
    state = { loaded: true, working: false, status: { subscribed: true, service: "FCM", current: true, last_ok_at: "2026-11-14T06:00:00Z" } };
    await render();
    expect(text()).toContain("已开启，通过 FCM 推送。上次送达于 ");
    sendTest.mockResolvedValue(undefined);
    await act(async () => button("发送测试")!.click());
    expect(sendTest).toHaveBeenCalledTimes(1);
    expect(toast).toHaveBeenCalledWith("测试通知已发送，稍后将会显示。");
  });

  it("keeps the delivery failure and test error visible without adding a technical switch", async () => {
    state = { loaded: true, working: false, status: { subscribed: true, service: "Apple", current: true, failed_at: "2026-11-14T06:00:00Z", status: 403, error: "403 BadJwtToken" } };
    await render();
    expect(text()).toContain("上一条通知发送失败：403 BadJwtToken");
    expect(text()).toContain("未送达");
    expect(host.querySelector('[role="switch"]')).toBeNull();
    sendTest.mockRejectedValue(new Error("推送服务没有接收这条通知：410"));
    await act(async () => button("发送测试")!.click());
    expect(toast).toHaveBeenCalledWith("测试通知发送失败：推送服务没有接收这条通知：410", "error");
  });

  it.each([
    ["home-screen", "先将 Persona 添加到主屏幕"],
    ["insecure", "需要 HTTPS"],
    ["subpath", "子路径"],
    ["desktop-app", "桌面应用会自行发送通知"],
    ["unsupported", "当前浏览器不支持在 Persona 关闭后接收通知"],
  ] as [WebPushSupport, string][])("explains the local-only fallback for %s", async (why, words) => {
    support = why;
    await render();
    expect(text()).toContain(words);
    expect(host.querySelector('[role="switch"]')).toBeNull();
  });

  it("shows subscription setup failures without turning local notifications off", async () => {
    state = { loaded: true, working: false, status: { subscribed: false }, error: "VAPID is not configured" };
    await render();
    expect(text()).toContain("Persona 打开时的通知已开启");
    expect(text()).toContain("VAPID is not configured");
  });

  it("explains an older hub and denied permission", async () => {
    state = { loaded: true, working: false, hubMissing: true };
    await render();
    expect(text()).toContain(t("settings-notifications.webpush_old_hub"));
    state = { loaded: true, working: false, status: { subscribed: false } };
    permission = "denied";
    await render();
    expect(text()).toContain("当前浏览器已阻止本站的通知权限");
  });

  it("ignores rapid double clicks while sendTestPush is in flight and suppresses post-unmount toast", async () => {
    state = { loaded: true, working: false, status: { subscribed: true, service: "FCM", current: true } };
    await render();

    let resolveFirst!: () => void;
    sendTest.mockImplementationOnce(() => new Promise<void>((r) => { resolveFirst = r; }));
    await act(async () => {
      button("发送测试")!.click();
      button("发送测试")!.click();
    });
    expect(sendTest).toHaveBeenCalledTimes(1);
    expect(button("发送测试")!.disabled).toBe(true);
    await act(async () => {
      resolveFirst();
      await Promise.resolve();
    });
    expect(toast).toHaveBeenCalledTimes(1);
    expect(button("发送测试")!.disabled).toBe(false);

    toast.mockClear();
    let resolveSecond!: () => void;
    sendTest.mockImplementationOnce(() => new Promise<void>((r) => { resolveSecond = r; }));
    await act(async () => { button("发送测试")!.click(); });
    act(() => root.unmount());
    await act(async () => {
      resolveSecond();
      await Promise.resolve();
    });
    expect(toast).not.toHaveBeenCalled();
  });
});
