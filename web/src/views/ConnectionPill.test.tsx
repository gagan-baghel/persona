// @vitest-environment jsdom
// The pill over the page once the socket dropped (#2970): its words follow the phase, a click opens the details (why,
// the next try, since when), "Retry now" tries now, and Escape or a click elsewhere closes them.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import type { ClientCompatRefusal } from "../lib/api";
import { NO_LINK, type ConnLink } from "../lib/connection";
import type { Conn } from "../lib/store";

const fake = vi.hoisted(() => ({
  conn: "offline" as string,
  link: null as unknown,
  compatIssue: null as ClientCompatRefusal | null,
  reconnect: () => {},
  reloadClearingShell: vi.fn(),
  navigate: vi.fn(),
}));
vi.mock("../lib/store", () => ({
  useStore: <T,>(sel: (s: { conn: string; link: unknown; compatIssue: ClientCompatRefusal | null }) => T) =>
    sel({ conn: fake.conn, link: fake.link, compatIssue: fake.compatIssue }),
  reconnectNow: () => fake.reconnect(),
  onAppSocket: () => () => {},
  onHubEvent: () => () => {},
  onUIPlacementMessage: () => () => {},
}));
vi.mock("../lib/chunk-recovery", () => ({
  reloadClearingShell: () => fake.reloadClearingShell(),
}));
vi.mock("../lib/router", () => ({
  navigate: (to: string) => fake.navigate(to),
}));

import { ConnectionDetails, ConnectionPill } from "./ConnectionPill";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const now = 1_000_000;
let host: HTMLDivElement;
let root: Root;
const pill = () => host.querySelector<HTMLButtonElement>("[data-connection-pill]")!;
const details = () => host.querySelector("[data-connection-details]");

beforeEach(async () => {
  await initI18n("zh-Hans");
  fake.conn = "offline";
  fake.link = { ...NO_LINK, nextTry: Date.now() + 4_200, lastOnline: Date.now() - 75_000 } satisfies ConnLink;
  fake.compatIssue = null;
  fake.reloadClearingShell.mockReset();
  fake.navigate.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("ConnectionPill", () => {
  it("says the phase; a click opens the details with the facts, a second click closes them", () => {
    act(() => root.render(<ConnectionPill />));
    expect(pill().textContent).toBe("无法连接 Persona 服务器，正在重试…");
    expect(pill().getAttribute("aria-expanded")).toBe("false");
    expect(details()).toBeNull();
    act(() => pill().click());
    expect(pill().getAttribute("aria-expanded")).toBe("true");
    expect(details()?.textContent).toContain("秒后重试");
    expect(details()?.textContent).toContain("上次连接：1 分钟前");
    act(() => pill().click());
    expect(details()).toBeNull();
  });

  it("Escape and a pointerdown outside close the details; one inside does not", () => {
    act(() => root.render(<ConnectionPill />));
    act(() => pill().click());
    act(() => details()!.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true })));
    expect(details()).not.toBeNull();
    act(() => document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true })));
    expect(details()).toBeNull();
    act(() => pill().click());
    act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
    expect(details()).toBeNull();
  });

  it("a restarting hub has its own words and a breathing dot", () => {
    fake.conn = "offline";
    fake.link = { ...NO_LINK, restarting: true };
    act(() => root.render(<ConnectionPill />));
    expect(pill().textContent).toBe("Persona 服务器正在更新…");
    const dot = pill().querySelector("span[aria-hidden]") as HTMLElement;
    expect(dot.className).toContain("bg-orange");
    expect(dot.style.animation).toContain("breathe");
  });

  it("renders a persistent clickable reload pill on app_too_old and invokes reloadClearingShell()", () => {
    fake.compatIssue = { code: "app_too_old", message: "Client protocol is too old" };
    act(() => root.render(<ConnectionPill />));
    const el = pill();
    expect(el).not.toBeNull();
    expect(el.getAttribute("data-compat-issue")).toBe("app_too_old");
    expect(el.textContent).toBe("需要刷新页面 · 点击重载");
    expect(el.title).toBe("Client protocol is too old");
    const dot = el.querySelector("span[aria-hidden]") as HTMLElement;
    expect(dot.className).toContain("bg-orange");
    act(() => el.click());
    expect(fake.reloadClearingShell).toHaveBeenCalledTimes(1);
    expect(fake.navigate).not.toHaveBeenCalled();
  });

  it("renders a persistent clickable update pill on hub_too_old and opens Hub update settings", () => {
    fake.compatIssue = { code: "hub_too_old", message: "Server protocol is too old" };
    act(() => root.render(<ConnectionPill />));
    const el = pill();
    expect(el).not.toBeNull();
    expect(el.getAttribute("data-compat-issue")).toBe("hub_too_old");
    expect(el.textContent).toBe("Persona 服务器版本过旧 · 去更新");
    expect(el.title).toBe("Server protocol is too old");
    const dot = el.querySelector("span[aria-hidden]") as HTMLElement;
    expect(dot.className).toContain("bg-red");
    act(() => el.click());
    expect(fake.navigate).toHaveBeenCalledWith("/settings?tab=hub");
    expect(fake.reloadClearingShell).not.toHaveBeenCalled();
  });

  it("localizes compatibility recovery pills cleanly in en, zh-Hans, and ja", async () => {
    for (const [lang, appLabel, hubLabel] of [
      ["en", "Refresh required · Reload", "Persona server is too old · Update"],
      ["zh-Hans", "需要刷新页面 · 点击重载", "Persona 服务器版本过旧 · 去更新"],
      ["ja", "ページが古くなっています · 再読み込み", "Persona サーバーが古すぎます · 更新"],
    ] as const) {
      await initI18n(lang);
      const reload = vi.fn();
      const openSettings = vi.fn();
      act(() => root.render(
        <ConnectionPill deps={{ compatIssue: { code: "app_too_old", message: "" }, reloadClearingShell: reload, openHubSettings: openSettings }} />,
      ));
      expect(pill().textContent).toBe(appLabel);
      expect(pill().textContent).not.toContain("lib-connection.");
      act(() => pill().click());
      expect(reload).toHaveBeenCalledTimes(1);

      act(() => root.render(
        <ConnectionPill deps={{ compatIssue: { code: "hub_too_old", message: "" }, reloadClearingShell: reload, openHubSettings: openSettings }} />,
      ));
      expect(pill().textContent).toBe(hubLabel);
      expect(pill().textContent).not.toContain("lib-connection.");
      act(() => pill().click());
      expect(openSettings).toHaveBeenCalledTimes(1);
    }
  });
});

describe("ConnectionDetails", () => {
  const render = (conn: Conn, link: ConnLink) => act(() => root.render(<ConnectionDetails conn={conn} link={link} now={now} />));

  it("立即重试 tries now and shows that it is trying", () => {
    const reconnect = vi.fn();
    fake.reconnect = reconnect;
    render("offline", { ...NO_LINK, nextTry: now + 4_200, lastOnline: now - 12_000 });
    expect(details()?.textContent).toContain("5 秒后重试");
    expect(details()?.textContent).toContain("上次连接：12 秒前");
    const button = details()!.querySelector("button")!;
    expect(button.textContent).toContain("立即重试");
    act(() => button.click());
    expect(reconnect).toHaveBeenCalledTimes(1);
    expect(button.disabled).toBe(true); // busy: a spinner while it tries
  });

  it("online: no facts and no 立即重试", () => {
    render("online", { ...NO_LINK, nextTry: now + 1_000 });
    expect(details()?.querySelector("button")).toBeNull();
    expect(details()?.querySelector("ul")).toBeNull();
  });
});
