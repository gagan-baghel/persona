// @vitest-environment jsdom
// When the sidebar's usage card shows (lib/sidebar-usage.ts, Settings › General › Basics & navigation): by default while a quota is
// below the alert level, never when off, whenever there is a reading when "always"; the alert level moves that line.
// The defaults store nothing.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../i18n";
import { closePanel } from "../lib/panel";
import { parseUsageAlert, SIDEBAR_USAGE_ALERT_KEY, SIDEBAR_USAGE_KEY, sidebarUsageMode, usageAlertAt } from "../lib/sidebar-usage";
import { setUsageAlertAt } from "../lib/sidebar-usage-settings";
import { remainingTone } from "../lib/usage-windows";
import type { UsageAccount } from "../lib/usage-windows";
import { SidePanel } from "./shell/overlays/SidePanel";
import { SidebarUsage } from "./UsageBars";
import { SidebarUsageRow } from "./settings/LookSettings";
import { UsageSettingsRow } from "./settings/UsageSettingsRow";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const baseAccount: UsageAccount = {
  id: "a",
  provider: "codex",
  name: "账号 a",
  sampled_at: new Date().toISOString(),
  windows: [{ label: "5h", window_minutes: 300, used_percent: 86, resets_at: new Date(Date.now() + 3600_000).toISOString() }],
};
let accounts: UsageAccount[] = [baseAccount];

vi.mock("../lib/usage-windows", async (orig) => ({ ...(await orig<typeof import("../lib/usage-windows")>()), useUsageWindows: () => accounts }));
vi.mock("./UsageUnconnected", async () => {
  const { useEffect } = await import("react");
  return {
    UsageUnconnected: ({ onChange }: { onChange: (next: readonly { id: string; title: string; agent: string }[]) => void }) => {
      useEffect(() => onChange([{ id: "claude", title: "Claude Code", agent: "claude" }]), [onChange]);
      return null;
    },
  };
});

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  accounts = [{ ...baseAccount, windows: baseAccount.windows.map((window) => ({ ...window, used_percent: 86 })) }];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  act(() => closePanel());
  act(() => root.unmount());
  await act(async () => { await vi.dynamicImportSettled(); });
  host.remove();
  await initI18n("zh-Hans");
});

describe("sidebar usage card setting", () => {
  it("is shown by default", async () => {
    await act(async () => root.render(<SidebarUsage />));
    expect(sidebarUsageMode()).toBe("attention");
    expect(host.querySelector("[data-usage-bars]")).not.toBeNull();
    expect(host.textContent).toContain("账号 a");
  });

  it("stays hidden well below the limit and appears near it", async () => {
    accounts = [{ ...accounts[0], windows: [{ ...accounts[0].windows[0], used_percent: 24 }] }];
    await act(async () => root.render(<SidebarUsage />));
    expect(host.querySelector("[data-usage-bars]")).toBeNull();

    accounts = [{ ...accounts[0], windows: [{ ...accounts[0].windows[0], used_percent: 86 }] }];
    await act(async () => root.render(<SidebarUsage />));
    expect(host.querySelector("[data-usage-bars]")).not.toBeNull();
  });

  it("keeps every window reachable from Settings while the sidebar card is hidden", async () => {
    accounts = [{ ...accounts[0], windows: [{ ...accounts[0].windows[0], used_percent: 24 }] }];
    await act(async () => root.render(<><UsageSettingsRow /><SidePanel /></>));
    expect(host.querySelector("[data-usage-bars]")).toBeNull();
    const view = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "查看用量")!;
    await act(async () => view.click());
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(document.body.querySelector("[data-usage-panel]")).not.toBeNull();
    expect(document.body.textContent).toContain("账号 a");
  });

  it("uses the sidebar's live-account filter in Settings and keeps unconnected setup", async () => {
    const now = Date.now();
    accounts = [
      { ...baseAccount, windows: [{ ...baseAccount.windows[0], used_percent: 86, resets_at: new Date(now + 3600_000).toISOString() }] },
      {
        id: "stale", provider: "codex", name: "四天前的账号",
        sampled_at: new Date(now - 4 * 86400_000).toISOString(),
        windows: [{ label: "5h", window_minutes: 300, used_percent: 99, resets_at: new Date(now + 3600_000).toISOString() }],
      },
      {
        id: "reset", provider: "codex", name: "已重置账号",
        sampled_at: new Date(now).toISOString(),
        windows: [{ label: "5h", window_minutes: 300, used_percent: 99, resets_at: new Date(now - 60_000).toISOString() }],
      },
      { id: "empty", provider: "codex", name: "空账号", sampled_at: new Date(now).toISOString(), windows: [] },
    ];
    await act(async () => root.render(<><SidebarUsage /><UsageSettingsRow /><SidePanel /></>));
    expect(host.textContent).toContain("账号 a");
    for (const name of ["四天前的账号", "已重置账号", "空账号"]) expect(host.textContent).not.toContain(name);

    const view = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "查看用量")!;
    await act(async () => view.click());
    await act(async () => { await vi.dynamicImportSettled(); });
    const panel = document.body.querySelector("[data-usage-panel]")!;
    expect(panel.textContent).toContain("账号 a");
    for (const name of ["四天前的账号", "已重置账号", "空账号"]) expect(panel.textContent).not.toContain(name);
    expect(panel.textContent).toContain("Claude Code");
    const toggle = panel.querySelector<HTMLButtonElement>("[data-usage-unconnected-toggle]")!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    await act(async () => toggle.click());
    expect(panel.textContent).toContain(t("usage.connect_action"));
  });

  it("keeps a historical-only Codex reading visible and actionable", async () => {
    const now = Date.now();
    accounts = [{
      id: "rollout", provider: "codex", name: "Local Codex", reading_source: "rollout", stale: true,
      local: true, machines: ["MacBook"], sampled_at: new Date(now - 3600_000).toISOString(),
      windows: [{ label: "7d", window_minutes: 10080, used_percent: 68, resets_at: new Date(now + 86400_000).toISOString() }],
    }];
    await act(async () => root.render(<><SidebarUsage /><UsageSettingsRow /><SidePanel /></>));
    expect(host.querySelector("[data-usage-bars]")).not.toBeNull();
    expect(host.textContent).toContain(t("usage.codex_local_reading"));

    const view = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "查看用量")!;
    await act(async () => view.click());
    await act(async () => { await vi.dynamicImportSettled(); });
    const panel = document.body.querySelector("[data-usage-panel]")!;
    expect(panel.textContent).toContain(t("usage.codex_local_reading"));
    expect(panel.textContent).toContain("Claude Code");
    await act(async () => panel.querySelector<HTMLButtonElement>("[data-usage-unconnected-toggle]")!.click());
    expect(panel.textContent).toContain(t("usage.connect_action"));
  });

  it("keeps mixed calm live and historical readings in Settings without forcing the sidebar open", async () => {
    const now = Date.now();
    accounts = [
      { ...baseAccount, windows: [{ ...baseAccount.windows[0], used_percent: 24 }] },
      {
        id: "rollout", provider: "codex", name: "Local Codex", reading_source: "rollout", stale: true,
        local: true, machines: ["MacBook"], sampled_at: new Date(now - 3600_000).toISOString(),
        windows: [{ label: "7d", window_minutes: 10080, used_percent: 68, resets_at: new Date(now + 86400_000).toISOString() }],
      },
    ];
    await act(async () => root.render(<><SidebarUsage /><UsageSettingsRow /><SidePanel /></>));
    expect(host.querySelector("[data-usage-bars]")).toBeNull();

    const view = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "查看用量")!;
    await act(async () => view.click());
    await act(async () => { await vi.dynamicImportSettled(); });
    const panel = document.body.querySelector("[data-usage-panel]")!;
    expect(panel.textContent).toContain("账号 a");
    expect(panel.textContent).toContain(t("usage.codex_local_reading"));
  });

  it("keeps a notice-only extension visible even when no quota bar earns the card", async () => {
    accounts = [{ id: "cool", provider: "claude", name: "冷却席位", sampled_at: new Date().toISOString(), windows: [], notice: "冷却中 · 20 分钟后恢复" }];
    await act(async () => root.render(<SidebarUsage />));
    expect(host.querySelector("[data-usage-bars]")).not.toBeNull();
    expect(host.querySelector('[data-usage-notice-strip="cool"]')).not.toBeNull();
    expect(host.textContent).toContain("冷却中 · 20 分钟后恢复");
  });

  it("shows the degraded account that opened the card instead of only calmer rows", async () => {
    const now = Date.now();
    accounts = [
      { ...baseAccount, id: "calm-a", name: "平静 A", windows: [{ ...baseAccount.windows[0], used_percent: 40 }] },
      { ...baseAccount, id: "calm-b", name: "平静 B", windows: [{ ...baseAccount.windows[0], used_percent: 60 }] },
      { ...baseAccount, id: "degraded", name: "不可达席位", sampled_at: new Date(now).toISOString(), problem: "unreachable", windows: [{ ...baseAccount.windows[0], used_percent: 10 }] },
    ];
    await act(async () => root.render(<SidebarUsage />));
    expect(host.querySelector("[data-usage-bars]")).not.toBeNull();
    expect(host.textContent).toContain("不可达席位");
    expect(host.textContent).not.toContain("平静 A");
    expect(host.textContent).not.toContain("平静 B");
  });

  it("keeps provider setup reachable from Settings with no quota accounts", async () => {
    accounts = [];
    await act(async () => root.render(<><UsageSettingsRow /><SidePanel /></>));
    const view = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "查看用量")!;
    await act(async () => view.click());
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(document.body.querySelector("[data-usage-panel]")).not.toBeNull();
    expect(document.body.textContent).toContain("Claude Code");
    expect(document.body.textContent).toContain(t("usage.connect_action"));
  });

  it("probes and shows unconnected providers when there is no quota account", async () => {
    accounts = [];
    await act(async () => root.render(<SidebarUsage />));
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(host.querySelector("[data-usage-bars]")).not.toBeNull();
    expect(host.querySelector('[data-usage-unconnected="claude"]')).not.toBeNull();
    // G13: one readable status line instead of a truncated provider name plus cryptic "+1".
    expect(host.textContent).toContain(t("usage.sidebar_unconnected"));
    const strip = host.querySelector<HTMLButtonElement>("[data-usage-bars] button")!;
    expect(strip.getAttribute("aria-label")).toContain("Claude Code");
    expect(strip.getAttribute("title")).toBe(t("usage.sidebar_unconnected_tip", { names: "Claude Code" }));
  });

  it("keeps unconnected providers in the sidebar-flush usage popover when quota accounts exist, without cluttering the sidebar strip", async () => {
    accounts = [{ ...baseAccount, windows: [{ ...baseAccount.windows[0], used_percent: 86 }] }];
    await act(async () => root.render(<SidebarUsage />));
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(host.querySelector("[data-usage-unconnected]")).toBeNull();
    const strip = host.querySelector<HTMLButtonElement>("[data-usage-bars] button")!;
    await act(async () => strip.click());
    await act(async () => { await vi.dynamicImportSettled(); });
    const popover = document.body.querySelector('[data-usage-popover="open"]')!;
    expect(popover.getAttribute("data-fit-anchor")).toBe("true");
    expect(popover.textContent).toContain("Claude Code");
    await act(async () => popover.querySelector<HTMLButtonElement>("[data-usage-unconnected-toggle]")!.click());
    expect(popover.textContent).toContain(t("usage.connect_action"));
  });

  it("is gone once the setting is off, and back when it is turned on", async () => {
    await act(async () => root.render(<><SidebarUsageRow /><SidebarUsage /></>));
    const radio = (name: string) => [...host.querySelectorAll<HTMLElement>("[role=radio]")].find((r) => r.textContent === name)!;
    expect(radio("额度紧张时").getAttribute("aria-checked")).toBe("true");
    await act(async () => radio("关闭").click());
    expect(localStorage.getItem(SIDEBAR_USAGE_KEY)).toBe("0");
    expect(host.querySelector("[data-usage-bars]")).toBeNull();
    expect(host.textContent).not.toContain("账号 a");
    await act(async () => radio("额度紧张时").click());
    expect(localStorage.getItem(SIDEBAR_USAGE_KEY)).toBeNull();
    expect(host.querySelector("[data-usage-bars]")).not.toBeNull();
  });

  it("shows a comfortable quota only when set to always", async () => {
    accounts = [{ ...baseAccount, windows: [{ ...baseAccount.windows[0], used_percent: 10 }] }];
    await act(async () => root.render(<><SidebarUsageRow /><SidebarUsage /></>));
    expect(host.querySelector("[data-usage-bars]")).toBeNull();
    const always = [...host.querySelectorAll<HTMLElement>("[role=radio]")].find((r) => r.textContent === "总是显示")!;
    await act(async () => always.click());
    expect(localStorage.getItem(SIDEBAR_USAGE_KEY)).toBe("always");
    expect(host.querySelector("[data-usage-bars]")?.textContent).toContain("账号 a");
    expect(host.querySelector("[data-usage-ring]")?.getAttribute("data-tone")).toBe("green");
  });

  it("moves the alert level: a quota with 40% left turns orange and shows from a level of 50", async () => {
    accounts = [{ ...baseAccount, windows: [{ ...baseAccount.windows[0], used_percent: 60 }] }];
    await act(async () => root.render(<><SidebarUsageRow /><SidebarUsage /></>));
    expect(host.querySelector("[data-usage-bars]")).toBeNull();
    const slider = () => host.querySelector<HTMLInputElement>("input[type=range]")!;
    expect(slider().value).toBe("20");
    expect(slider().getAttribute("aria-valuetext")).toBe("剩余低于 20% 时提醒");
    await act(async () => setUsageAlertAt(50));
    expect(localStorage.getItem(SIDEBAR_USAGE_ALERT_KEY)).toBe("50");
    expect(slider().value).toBe("50");
    expect(host.querySelector("[data-usage-ring]")?.getAttribute("data-tone")).toBe("orange");
    // The slider stores as it moves; its late commit (600 ms after a key) stores nothing, so it cannot undo a newer value
    // another tab wrote meanwhile.
    const set = vi.spyOn(Storage.prototype, "setItem");
    await act(async () => {
      slider().dispatchEvent(new KeyboardEvent("keydown", { bubbles: true }));
      slider().dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => new Promise((r) => setTimeout(r, 700)));
    expect(set.mock.calls.filter(([k]) => k === SIDEBAR_USAGE_ALERT_KEY)).toHaveLength(0);
    set.mockRestore();
    await act(async () => setUsageAlertAt(3)); // out of range: kept at the lowest level
    expect(localStorage.getItem(SIDEBAR_USAGE_ALERT_KEY)).toBe("10");
    await act(async () => setUsageAlertAt(20));
    expect(localStorage.getItem(SIDEBAR_USAGE_ALERT_KEY)).toBeNull();
    expect(host.querySelector("[data-usage-bars]")).toBeNull();
  });
});

describe("the stored settings", () => {
  it("reads the old switch's off, the new modes, and nothing as the default", () => {
    expect(sidebarUsageMode()).toBe("attention");
    localStorage.setItem(SIDEBAR_USAGE_KEY, "0");
    expect(sidebarUsageMode()).toBe("off");
    localStorage.setItem(SIDEBAR_USAGE_KEY, "always");
    expect(sidebarUsageMode()).toBe("always");
    localStorage.setItem(SIDEBAR_USAGE_KEY, "1");
    expect(sidebarUsageMode()).toBe("attention");
  });

  it("takes an alert level only as a whole number from 10 to 90, and drives the tones", () => {
    expect([null, "", "abc", "5", "95", "33.5", "10", "90", "45"].map(parseUsageAlert)).toEqual([20, 20, 20, 20, 20, 20, 10, 90, 45]);
    expect(remainingTone(30, 0)).toBe("green");
    localStorage.setItem(SIDEBAR_USAGE_ALERT_KEY, "40");
    expect(usageAlertAt()).toBe(40);
    expect([remainingTone(30, 0), remainingTone(4, 0), remainingTone(40, 0)]).toEqual(["orange", "red", "green"]);
    expect(remainingTone(30, 0, 20)).toBe("green");
  });
});
