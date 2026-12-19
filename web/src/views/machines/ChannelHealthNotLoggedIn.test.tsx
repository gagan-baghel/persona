// @vitest-environment jsdom
// Native not_logged_in neutral state across machine alerts, launcher health helpers, AlertLauncher, and MachineDetail.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { isLauncherNotLoggedIn, launcherBlock } from "../../lib/launcher-health";
import { LAUNCHER_HEALTH_STALE_MS, launcherFailing, launcherNotLoggedIn, machineAlerts, type LauncherHealthRecord } from "../../lib/machine-alerts";
import type { Machine } from "../../lib/types";
import { LauncherSection } from "./AlertLauncher";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  const kept = new Map<string, string>();
  g.localStorage = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v), removeItem: (k: string) => void kept.delete(k) };
});

const fake = vi.hoisted(() => ({ machines: [] as Machine[] }));
vi.mock("../../lib/store", async (importOriginal) => {
  const real = await importOriginal<typeof import("../../lib/store")>();
  return { ...real, useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T) => select({ ...real.getState(), loaded: true, machines: fake.machines }) };
});

const { MachineDetail } = await import("./MachineDetail");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });

beforeEach(async () => {
  await initI18n("zh-Hans");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  vi.unstubAllGlobals();
});

describe("not_logged_in neutral state", () => {
  it("excludes not_logged_in from launcherFailing, machineAlerts, and launcherBlock", () => {
    const rec: LauncherHealthRecord = { machine: "worker", launcher: "claude", channel: "native:claude", channel_kind: "native", state: "not_logged_in", kind: "not_logged_in" };
    expect(launcherFailing(rec)).toBe(false);
    expect(launcherNotLoggedIn(rec)).toBe(true);
    expect(launcherFailing({ state: "failing" })).toBe(true);
    expect(launcherFailing({ state: "blocked" })).toBe(true);
    expect(launcherBlock({ health: { state: "not_logged_in", kind: "not_logged_in" } })).toBeNull();
    expect(isLauncherNotLoggedIn({ health: { state: "not_logged_in" } })).toBe(true);

    const m: Machine = { id: "worker", name: "Worker", online: true };
    const failingCount = [rec].filter(launcherFailing).length;
    expect(failingCount).toBe(0);
    expect(machineAlerts({ machine: m, launchers: failingCount })).toEqual([]);
  });

  it("renders not_logged_in neutrally in AlertLauncher without counting it as failing or healthy", async () => {
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => {
      if (String(input).includes("/machines/worker/launchers")) {
        return Promise.resolve(json({
          launchers: [
            { name: "claude", agent: "claude", health: { state: "not_logged_in", kind: "not_logged_in" } },
            { name: "relay", display_name: "Relay Gateway", agent: "claude", health: { state: "ok" } },
          ],
        }));
      }
      return Promise.resolve(json({ error: "not found" }, 404));
    }));
    const m: Machine = { id: "worker", name: "Worker", online: true };
    const records: LauncherHealthRecord[] = [
      { machine: "worker", launcher: "claude", channel: "native:claude", channel_kind: "native", state: "not_logged_in", kind: "not_logged_in" },
    ];
    act(() => root.render(<LauncherSection machine={m} records={records} onRecords={() => {}} />));
    await flush();

    expect(host.querySelectorAll('[data-testid="failing-launchers"] li')).toHaveLength(0);
    const neutral = host.querySelector('[data-testid="not-logged-in-channels"]')!;
    expect(neutral).not.toBeNull();
    expect(neutral.textContent).toContain(t("machines-alerts.launcher_not_logged_in"));
    expect(neutral.textContent).toContain(t("machines-alerts.launcher_not_logged_in_hint"));
    const healthyText = host.querySelector('[data-testid="healthy-launchers"]')?.textContent ?? "";
    expect(healthyText).toContain("Relay Gateway");
    expect(healthyText).not.toContain("claude");
  });

  it("renders per-channel health pills including neutral not_logged_in on MachineDetail", async () => {
    fake.machines = [{ id: "worker", name: "Worker", online: true, os: "linux" } as Machine];
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/machines/worker/launchers")) {
        return Promise.resolve(json({ launchers: [{ name: "relay", display_name: "Relay Gateway", agent: "claude" }] }));
      }
      if (url.includes("/execution/health")) {
        return Promise.resolve(json({
          records: [
            {
              machine: "worker",
              launcher: "relay",
              channel: "relay",
              channel_kind: "managed",
              state: "ok",
              endpoints: [
                { protocol: "anthropic_messages", runtime: "claude", launcher: "relay", state: "ok" },
                { protocol: "openai_responses", runtime: "codex", launcher: "relay-codex", state: "ok" },
              ],
            },
            {
              machine: "worker",
              launcher: "claude",
              channel: "native:claude",
              channel_kind: "native",
              state: "not_logged_in",
              kind: "not_logged_in",
            },
          ],
        }));
      }
      return Promise.resolve(json({ error: "not found" }, 404));
    }));
    act(() => root.render(<MachineDetail subview="management" mid="worker" onToggleSidebar={() => {}} />));
    await flush();

    const section = host.querySelector('[data-testid="machine-channel-health"]')!;
    expect(section).not.toBeNull();
    const okRow = section.querySelector('[data-channel-health="relay"]')!;
    expect(okRow.getAttribute("data-state")).toBe("ok");
    expect(okRow.textContent).toContain("anthropic_messages");
    expect(okRow.textContent).toContain("openai_responses");

    const nativeRow = section.querySelector('[data-channel-health="native:claude"]')!;
    expect(nativeRow.getAttribute("data-state")).toBe("not_logged_in");
    expect(nativeRow.textContent).toContain(t("machines-machinedetail.channel_not_logged_in"));
    expect(nativeRow.textContent).toContain(t("machines-machinedetail.channel_not_logged_in_hint"));
  });

  it("hides stale failing channel health records on MachineDetail", async () => {
    const staleAt = new Date(Date.now() - LAUNCHER_HEALTH_STALE_MS - 60_000).toISOString();
    fake.machines = [{ id: "worker", name: "Worker", online: true, os: "linux" } as Machine];
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/machines/worker/launchers")) {
        return Promise.resolve(json({ launchers: [] }));
      }
      if (url.includes("/execution/health")) {
        return Promise.resolve(json({
          records: [
            { machine: "worker", launcher: "claude", channel: "native:claude", channel_kind: "native", state: "blocked", kind: "not_in_terminal", error: "bash: claude: command not found", checked_at: staleAt },
            { machine: "worker", launcher: "agy", channel: "native:agy", channel_kind: "native", state: "not_logged_in", kind: "not_logged_in", checked_at: staleAt },
          ],
        }));
      }
      return Promise.resolve(json({ error: "not found" }, 404));
    }));
    act(() => root.render(<MachineDetail subview="management" mid="worker" onToggleSidebar={() => {}} />));
    await flush();

    const section = host.querySelector('[data-testid="machine-channel-health"]')!;
    expect(section.querySelector('[data-channel-health="native:claude"]')).toBeNull();
    expect(section.querySelector('[data-channel-health="native:agy"]')?.getAttribute("data-state")).toBe("not_logged_in");
  });
});
