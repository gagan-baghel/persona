// @vitest-environment jsdom
// ⌘K global search integrates GET /api/v1/extensions/-/discover (#31301, PR 1A.2):
// debounced discovery, AbortController cancellation, keyboard navigation, action routing, and silent degradation.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { OfferNavigationTarget, TaskOffer } from "../lib/extension-discover";
import { NO_PINS } from "../lib/pins";
import type { Session } from "../lib/types";
import { Palette, type PaletteProps } from "./shell/overlays/Palette";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  (g.Element as { prototype: { scrollIntoView?: () => void } }).prototype.scrollIntoView = () => {};
});

const offer = (overrides: Partial<TaskOffer> = {}): TaskOffer => ({
  id: "weather",
  name: "Weather",
  description: "Forecasts and severe weather alerts",
  market_id: "official",
  market_name: "Official extensions",
  version: "1.4.0",
  provenance: "official_signed",
  install_state: "available",
  next_action: "install",
  client_tier: "web_bundle",
  zero_config: true,
  ...overrides,
});

const session = (id: string, title: string): Session =>
  ({
    machine_id: "mac",
    session_id: id,
    title,
    cwd: "/workspace/app",
    status: "idle",
    updated_at: "2026-12-13T10:00:00Z",
  }) as Session;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  vi.useRealTimers();
  vi.restoreAllMocks();
});

function baseProps(overrides: Partial<PaletteProps> = {}): PaletteProps {
  return {
    open: true,
    onClose: vi.fn(),
    onNewAgent: vi.fn(),
    query: "",
    onQueryChange: vi.fn(),
    sessions: [],
    assistant: null,
    machines: [],
    pins: NO_PINS,
    inboxItems: [],
    pages: [],
    recentChats: { entries: [], current: "" },
    bindings: {},
    files: { ctx: null, status: "off", rows: [] },
    savedSearches: {
      owner: "test",
      scope: '["test",""]',
      model: null,
      state: { document: null, loading: false, busy: false, error: "", readonly: false, unsupported: true, canUndo: false, conflict: false },
      module: null,
      failed: false,
      retry: vi.fn(),
    },
    runtimeSearch: {
      query: "",
      hits: [],
      loaded: false,
      loading: false,
      loadingMore: false,
      error: "",
      moreError: "",
      hasMore: false,
      total: 0,
      expired: false,
      supported: false,
      retryable: false,
      enabled: false,
      fallback: false,
      Notice: undefined,
      mergeHits: undefined,
      retry: vi.fn(),
      more: vi.fn(),
    },
    loadNodeCommands: false,
    ...overrides,
  };
}

async function flush(ms = 210) {
  await act(async () => {
    await vi.dynamicImportSettled();
  });
  await act(async () => {
    vi.advanceTimersByTime(ms);
  });
  await act(async () => {
    await vi.dynamicImportSettled();
  });
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

describe("Palette extension discovery", () => {
  it("debounces queries, aborts prior in-flight requests, and renders the Extensions section", async () => {
    const signals: AbortSignal[] = [];
    const calls: string[] = [];
    const discover = vi.fn(async (q: string, signal: AbortSignal) => {
      calls.push(q);
      signals.push(signal);
      return [
        offer({ id: "weather", name: "Weather", provenance: "official_signed", zero_config: true, client_tier: "web_bundle", next_action: "install" }),
        offer({ id: "notes", name: "Team Notes", provenance: "third_party_signed", zero_config: false, client_tier: "declarative", install_state: "installed_enabled", next_action: "open", contributes: { ui: ["home"] } }),
        offer({ id: "local-tool", name: "Local Sync", provenance: "unsigned", zero_config: false, client_tier: "headless", install_state: "installed_disabled", next_action: "configure" }),
      ];
    });

    act(() => root.render(<Palette {...baseProps({ query: "w", discoverExtensions: discover })} />));
    await act(async () => {
      vi.advanceTimersByTime(100);
    });
    expect(calls).toEqual([]);

    // Update query before debounce elapses -> only latest query runs
    act(() => root.render(<Palette {...baseProps({ query: "weather", discoverExtensions: discover })} />));
    await flush(210);
    expect(calls).toEqual(["weather"]);

    const rows = [...document.querySelectorAll<HTMLButtonElement>("[data-extension-offer]")];
    expect(rows).toHaveLength(3);
    expect(rows[0]?.getAttribute("data-extension-offer")).toBe("weather");
    expect(rows[0]?.querySelector('[data-offer-provenance="official"]')).not.toBeNull();
    expect(rows[0]?.querySelector('[data-offer-zero-config="true"]')).not.toBeNull();
    expect(rows[0]?.querySelector('[data-offer-tier="web_bundle"]')).not.toBeNull();
    expect(rows[0]?.getAttribute("data-offer-action")).toBe("install");

    expect(rows[1]?.querySelector('[data-offer-provenance="third_party"]')).not.toBeNull();
    expect(rows[1]?.querySelector('[data-offer-tier="declarative"]')).not.toBeNull();
    expect(rows[2]?.querySelector('[data-offer-provenance="unsigned"]')).not.toBeNull();

    // Changing query aborts the previous signal
    act(() => root.render(<Palette {...baseProps({ query: "weather alerts", discoverExtensions: discover })} />));
    expect(signals[0]?.aborted).toBe(true);
  });

  it("supports keyboard arrow navigation and Enter across sessions and extensions with accurate action routing", async () => {
    const onClose = vi.fn();
    const opened: Array<{ offer: TaskOffer; target: OfferNavigationTarget }> = [];
    const weatherOffer = offer({
      id: "weather",
      name: "Weather Radar",
      install_state: "available",
      next_action: "install",
      market_id: "official",
    });
    const calendarOffer = offer({
      id: "calendar",
      name: "Weather Calendar",
      install_state: "installed_enabled",
      next_action: "open",
      contributes: { ui: ["month"], web_bundle: ["month"] },
    });
    const configOffer = offer({
      id: "weather-alerts",
      name: "Weather Alerts",
      install_state: "installed_disabled",
      next_action: "configure",
      client_tier: "headless",
    });

    const discover = vi.fn(async () => [calendarOffer, configOffer, weatherOffer]);
    act(() =>
      root.render(
        <Palette
          {...baseProps({
            query: "weather",
            sessions: [session("s1", "Weather deploy chat")],
            discoverExtensions: discover,
            onClose,
            onOpenExtension: (item, target) => opened.push({ offer: item, target }),
          })}
        />,
      ),
    );
    await flush(210);

    const input = document.querySelector<HTMLInputElement>('input[role="combobox"]')!;
    // Active starts on session (index 0); ArrowDown moves into Extensions group
    const key = (k: string) =>
      act(() => {
        input.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true }));
      });

    // Move to index 1 (calendarOffer -> open)
    key("ArrowDown");
    key("Enter");
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(opened[0]?.offer.id).toBe("calendar");
    expect(opened[0]?.target).toEqual({ kind: "route", route: { name: "extension", extension: "calendar", ui: "month" } });

    // Move to index 2 (configOffer -> configure -> extension settings)
    key("ArrowDown");
    key("Enter");
    expect(opened[1]?.offer.id).toBe("weather-alerts");
    expect(opened[1]?.target).toEqual({
      kind: "path",
      path: "/settings?tab=integrations&integration=ext%3Aweather-alerts",
    });

    // Move to index 3 (weatherOffer -> install -> market preview with #install consent flow)
    key("ArrowDown");
    key("Enter");
    expect(opened[2]?.offer.id).toBe("weather");
    expect(opened[2]?.target).toEqual({
      kind: "path",
      path: "/settings?tab=integrations&integration=-market%2Fofficial%2Fweather#install",
    });
  });

  it("degrades silently when discovery fails, preserving local session search results", async () => {
    const discover = vi.fn(async () => {
      throw new Error("503 service unavailable");
    });

    act(() =>
      root.render(
        <Palette
          {...baseProps({
            query: "release",
            sessions: [session("s1", "Release checklist")],
            discoverExtensions: discover,
          })}
        />,
      ),
    );
    await flush(210);

    expect(discover).toHaveBeenCalledTimes(1);
    expect(document.body.textContent).toContain("Release checklist");
    expect(document.querySelector("[data-extension-offer]")).toBeNull();
    expect(document.querySelector('[role="alert"]')).toBeNull();
  });

  it("does not trigger extension discovery for empty queries or command mode", async () => {
    const discover = vi.fn(async () => [offer()]);

    act(() => root.render(<Palette {...baseProps({ query: "", discoverExtensions: discover })} />));
    await flush(250);
    expect(discover).not.toHaveBeenCalled();

    act(() => root.render(<Palette {...baseProps({ query: ">weather", discoverExtensions: discover })} />));
    await flush(250);
    expect(discover).not.toHaveBeenCalled();
  });
});
