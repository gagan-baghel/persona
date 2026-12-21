// @vitest-environment jsdom
// Settings › Models shows how a purpose's calls fail (#20353): the 7-day failure rate toned by how bad it is, failures
// in the live circuit window apart from past ones, the hub's kind and line for the last failure with a hint to lower
// the effort, and no "unverified" status on a purpose that calls a model API directly or whose calls went through.
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
vi.mock("./ConfigurationManager", () => ({ ConfigurationManager: ({ children }: { children: (id: string) => unknown }) => children("assistant") }));
vi.mock("./ModelProfiles", () => ({ ModelProfiles: () => null }));
vi.mock("../../lib/store", () => ({ useStore: (select: (s: { machines: []; features: [] }) => unknown) => select({ machines: [], features: [] }), onHubEvent: () => () => {} }));
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { initI18n } from "../../i18n";
import type { ModelProvider, ModelPurpose, ModelUsage, PurposeModelHealth } from "../../lib/model-config";
import { ModelConfiguration } from "./ModelConfiguration";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const UNVERIFIED = "未验证"; // i18n-ignore: the hub's status sentinel, compared by the page
const providers: ModelProvider[] = [
  { id: "api.direct", name: "Direct connection", kind: "api", api: "messages", model: "m" },
  { id: "launcher.gateway", name: "Managed gateway", kind: "launcher", source: "persona", api: "messages" },
  { id: "launcher.cli", name: "Local CLI", kind: "launcher", source: "path" },
];
const usage = (calls: number, failures: number): ModelUsage => ({ calls, failures, input_tokens: 1000, output_tokens: 1000, cache_read_input_tokens: 0, cache_creation_input_tokens: 0 });
const circuit = (over: Partial<PurposeModelHealth> = {}): PurposeModelHealth => ({
  purpose: "x", provider: "api.direct", state: "closed", window_calls: 6, window_failures: 0, failure_rate: 0, total_calls: 6, total_failures: 0, ...over,
});
const api = (id: string, over: Partial<ModelPurpose> = {}): ModelPurpose => ({
  id, name: id, group: "Background", kind: "api", revision: 1, override: {}, status: UNVERIFIED,
  effective: { provider: "api.direct", model: "m" }, fields: ["provider", "model", "effort"], ...over,
});

let purposes: ModelPurpose[];
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
const hub = async (input: RequestInfo | URL): Promise<Response> => {
  const path = String(input).split("?")[0];
  if (path.endsWith("/model-config")) return json({ purposes, providers });
  const one = purposes.find((p) => path.endsWith(`/purposes/${p.id}`));
  if (one) return json({ purpose: { ...one, usage: undefined }, providers }); // the hub sends usage with the list only
  return json({ error: "unavailable" }, 404);
};
let host: HTMLDivElement;
let root: Root;
const flush = async () => { for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); }); };
const row = (id: string) => host.querySelector<HTMLElement>(`[data-model-purpose="${id}"]`)!;
const part = (id: string, testid: string) => row(id).querySelector<HTMLElement>(`[data-testid="${testid}"]`);
/** The fine-grained uses are a fold (Advanced overrides) whose rows mount when it opens: render() opens it. */
async function openOverrides() {
  const header = document.querySelector<HTMLButtonElement>('[data-testid="model-config-advanced-overrides"] > button[aria-expanded="false"]');
  if (header) await act(async () => header.click());
}
async function render() {
  function Harness() {
    const [open, onOpen] = useState<string | null>(null);
    return <ModelConfiguration open={open} onOpen={onOpen} onProviders={() => {}} />;
  }
  await act(async () => root.render(<Harness />));
  await flush();
  await openOverrides();
}
beforeEach(async () => {
  await initI18n("en");
  vi.stubGlobal("fetch", vi.fn(hub));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  await initI18n("zh-Hans");
});

describe("a purpose's failure rate (#20353)", () => {
  it("shows the rate beside the count, toned by how bad it is", async () => {
    purposes = [api("p.red", { usage: usage(6183, 773) }), api("p.warn", { usage: usage(17840, 1045) }), api("p.noise", { usage: usage(1234, 12) })];
    await render();
    const red = part("p.red", "purpose-usage-failures")!;
    expect(red.textContent).toBe(" · 12.5% failed (773)");
    expect(red.className).toBe("text-red");
    const warn = part("p.warn", "purpose-usage-failures")!;
    expect(warn.textContent).toBe(" · 5.9% failed (1,045)");
    expect(warn.className).toBe("text-orange");
    const noise = part("p.noise", "purpose-usage-failures")!;
    expect(noise.textContent).toBe(" · 1% failed (12)");
    expect(noise.className).toBe("");
  });

  it("says past failures are past when the live window is clean, and tells failures in it apart", async () => {
    purposes = [
      api("p.past", { usage: usage(6183, 773), circuit: circuit() }),
      api("p.now", { usage: usage(6183, 773), circuit: circuit({ window_failures: 2, total_failures: 2 }) }),
    ];
    await render();
    const past = part("p.past", "purpose-usage-failures")!;
    expect(past.className).toBe("");
    expect(past.textContent).toBe(" · 12.5% failed (773) · the last 6 went through");
    expect(part("p.past", "purpose-recent-health")).toBeNull();
    const now = part("p.now", "purpose-recent-health")!;
    expect(now.textContent).toBe("Recent: 2 of 6 failed");
    expect(now.className).toBe("text-red");
    expect(part("p.now", "purpose-usage-recent-clean")).toBeNull();
    expect(part("p.now", "purpose-usage-failures")!.className).toBe("text-red");
  });

  it("tones a tripped circuit's status", async () => {
    purposes = [
      api("p.open", { status: "Paused after 5 of 10 calls failed", circuit: circuit({ state: "open", window_calls: 10, window_failures: 5 }) }),
      api("p.half", { status: "Trying again", circuit: circuit({ state: "half_open", window_calls: 10, window_failures: 3 }) }),
    ];
    await render();
    const status = (id: string, text: string) => [...row(id).querySelectorAll("span")].find((s) => s.textContent === text)!;
    expect(status("p.open", "Paused after 5 of 10 calls failed").className).toBe("text-red");
    expect(status("p.half", "Trying again").className).toBe("text-orange");
    expect(part("p.open", "purpose-recent-health")).toBeNull(); // the hub's status says it already
  });
});

describe("the hub's unverified status (#20353)", () => {
  it("is left out for a direct API connection, a managed gateway and a purpose whose calls went through", async () => {
    purposes = [
      api("p.direct"),
      api("p.gateway", { effective: { provider: "launcher.gateway" } }),
      api("p.cli.used", { effective: { provider: "launcher.cli" }, usage: usage(5, 1) }),
      api("p.cli.new", { effective: { provider: "launcher.cli" } }),
      api("p.cli.failing", { effective: { provider: "launcher.cli" }, usage: usage(3, 3) }),
    ];
    await render();
    expect(row("p.direct").textContent).not.toContain(UNVERIFIED);
    expect(row("p.gateway").textContent).not.toContain(UNVERIFIED);
    expect(row("p.cli.used").textContent).not.toContain(UNVERIFIED);
    expect(row("p.cli.new").textContent).toContain(UNVERIFIED);
    expect(row("p.cli.failing").textContent).toContain(UNVERIFIED);
  });
});

describe("a purpose's last failure (#20353)", () => {
  const failing = () => api("p.slow", {
    effective: { provider: "api.direct", model: "m", effort: "max" }, usage: usage(40, 4),
    circuit: circuit({ window_failures: 4, total_failures: 4, last_failure: "Post \"<endpoint>\": context deadline exceeded", last_failure_kind: "timeout" }),
  });

  it("is in the row's help: what it ran into, the hub's line and a lower effort", async () => {
    purposes = [failing(), api("p.clean", { usage: usage(9, 0), circuit: circuit() })];
    await render();
    const help = (id: string) => row(id).querySelector<HTMLButtonElement>('button[aria-expanded]')!;
    await act(async () => help("p.slow").click());
    const failure = part("p.slow", "purpose-last-failure")!;
    expect(failure.textContent).toContain("Last failure");
    expect(part("p.slow", "purpose-last-failure-kind")!.textContent).toBe("The call ran out of time.");
    expect(failure.textContent).toContain("context deadline exceeded");
    expect(part("p.slow", "purpose-last-failure-hint")!.textContent).toContain("lower effort");
    await act(async () => help("p.clean").click());
    expect(row("p.clean").querySelector('[role="region"]')).not.toBeNull();
    expect(part("p.clean", "purpose-last-failure")).toBeNull();
  });

  it("is in the editor; from a hub that sends no kind, only as the hub's line", async () => {
    const older = failing();
    purposes = [{ ...older, circuit: { ...older.circuit!, last_failure_kind: undefined } }];
    await render();
    await act(async () => [...row("p.slow").querySelectorAll("button")].find((b) => b.textContent?.includes("p.slow"))!.click());
    await flush();
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!;
    const failure = dialog.querySelector<HTMLElement>('[data-testid="purpose-last-failure"]')!;
    expect(failure.textContent).toContain("context deadline exceeded");
    expect(dialog.querySelector('[data-testid="purpose-last-failure-kind"]')).toBeNull();
    expect(dialog.querySelector('[data-testid="purpose-last-failure-hint"]')).toBeNull();
    expect(dialog.textContent).not.toContain(UNVERIFIED);
  });
});
