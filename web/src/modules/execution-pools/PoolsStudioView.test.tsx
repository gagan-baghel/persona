// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { addCatalogs, initI18n } from "../../i18n";
import { executionPools as executionPoolsModule } from "./module";
import { PoolsStudioView } from "./PoolsStudioView";
import { resetPoolSlotsForTest } from "./pool-slots";

const toast = vi.hoisted(() => vi.fn());
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast }));
vi.mock("./ExecutionPoolsCard", () => ({
  ExecutionPoolsCard: () => <div data-testid="mock-execution-pools-card">Pools Card</div>,
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(async () => {
  await initI18n("en");
  await addCatalogs(executionPoolsModule.locales!);
  toast.mockClear();
  localStorage.clear();
  resetPoolSlotsForTest();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetPoolSlotsForTest();
  vi.unstubAllGlobals();
});

describe("PoolsStudioView", () => {
  it("switches between pool detail and the collapsible usage board, and saves core purpose pool slots", async () => {
    const calls: Array<{ url: string; method: string; body?: unknown }> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = (init?.method ?? "GET").toUpperCase();
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ url, method, body });
        if (url.endsWith("/execution/pools")) {
          return json({
            revision: 1,
            pools: [
              { id: "pool-node-1", name: "Primary Node Pool", kind: "node", ready_machines: ["m1"], active_tasks: 0, available_slots: -1 },
              { id: "pool-node-2", name: "Backup Node Pool", kind: "node", ready_machines: ["m2"], active_tasks: 0, available_slots: -1 },
              { id: "pool-api-1", name: "Fast API Pool", kind: "api", ready_machines: [], active_tasks: 0, available_slots: -1 },
            ],
            rollbacks: [],
          });
        }
        if (url.endsWith("/model-config")) {
          return json({
            purposes: [
              { id: "assistant.main", name: "Main chat", group: "", kind: "launcher", override: {}, effective: {}, revision: 2, pool: "pool-node-1" },
              { id: "agent.new", name: "Default Agent", group: "", kind: "launcher", override: {}, effective: {}, revision: 1 },
              { id: "assistant.supervise", name: "Supervision", group: "", kind: "launcher", override: {}, effective: {}, revision: 1 },
            ],
            providers: [],
          });
        }
        if (url.includes("/model-config/purposes/") && method === "PATCH") {
          return json({ ok: true });
        }
        return json({});
      }),
    );

    await act(async () => {
      root.render(<PoolsStudioView />);
    });
    await flush();

    // Left rail lists pools with quiet usage badge on pool-node-1 and right pane shows selected pool + UsedByLine.
    expect(host.querySelector('[data-testid="mock-execution-pools-card"]')).toBeTruthy();
    expect(host.querySelectorAll('[data-testid="pool-usage-badge"]')).toHaveLength(1);
    expect(host.querySelector('[data-testid="pool-used-by"]')?.textContent).toContain("Main chat");

    // Clicking "Where pools are used" opens the collapsible PoolSlotsBoard.
    const entry = host.querySelector<HTMLButtonElement>('[data-testid="pool-usage-entry"]')!;
    await act(async () => {
      entry.click();
    });
    await flush();
    expect(entry.getAttribute("aria-pressed")).toBe("true");
    expect(host.querySelector('[data-testid="pool-slots-board"]')).toBeTruthy();

    // Main chat (required, bound) lists only node pools (no API pool, no "no pool" option).
    const chatSelect = host.querySelector<HTMLSelectElement>('[data-pool-slot="chat"] select')!;
    expect(Array.from(chatSelect.options).map((o) => o.value)).toEqual(["pool:pool-node-1", "pool:pool-node-2"]);

    // Default Agent (inheriting) keeps the "" ("Follow main chat") option + node pools only.
    const agentSelect = host.querySelector<HTMLSelectElement>('[data-pool-slot="agent"] select')!;
    expect(Array.from(agentSelect.options).map((o) => o.value)).toEqual(["", "pool:pool-node-1", "pool:pool-node-2"]);

    // Switching Default Agent to pool-node-2 PATCHes /model-config/purposes/agent.new.
    await act(async () => {
      agentSelect.value = "pool:pool-node-2";
      agentSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();

    const patchCall = calls.find((c) => c.url.endsWith("/model-config/purposes/agent.new") && c.method === "PATCH");
    expect(patchCall?.body).toEqual({ revision: 1, pool: "pool-node-2" });
  });

  it("ignores stale out-of-order loadData responses and falls back when the selected pool is deleted", async () => {
    let poolCalls = 0;
    let resolveInitialPools!: (res: Response) => void;
    let currentPools = [
      { id: "pool-new-1", name: "Fresh Pool One", kind: "node", ready_machines: ["m1"], active_tasks: 0, available_slots: -1 },
      { id: "pool-new-2", name: "Fresh Pool Two", kind: "node", ready_machines: ["m2"], active_tasks: 0, available_slots: -1 },
    ];

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/execution/pools")) {
          poolCalls += 1;
          if (poolCalls === 1) {
            return new Promise<Response>((resolve) => {
              resolveInitialPools = resolve;
            });
          }
          return json({ revision: poolCalls, pools: currentPools, rollbacks: [] });
        }
        if (url.endsWith("/model-config")) {
          return json({ purposes: [], providers: [] });
        }
        return json({});
      }),
    );

    await act(async () => {
      root.render(<PoolsStudioView />);
    });
    await flush();

    // Trigger a fresher reload before the slow initial fetch resolves.
    await act(async () => {
      window.dispatchEvent(new Event("persona:execution-pools-changed"));
    });
    await flush();
    expect(host.textContent).toContain("Fresh Pool One");
    expect(host.textContent).toContain("Fresh Pool Two");

    // Slow initial fetch resolves late with stale pools: must be ignored.
    await act(async () => {
      resolveInitialPools(
        json({
          revision: 1,
          pools: [{ id: "pool-stale", name: "Stale Pool", kind: "node", ready_machines: [], active_tasks: 0, available_slots: -1 }],
          rollbacks: [],
        }),
      );
    });
    await flush();
    expect(host.textContent).toContain("Fresh Pool One");
    expect(host.textContent).not.toContain("Stale Pool");

    // Select the second pool, then delete it and reload: selection must fall back to the remaining pool.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="pool-list-item-pool-new-2"]')!.click();
    });
    expect(host.querySelector("h3")?.textContent).toBe("Fresh Pool Two");

    currentPools = [currentPools[0]];
    await act(async () => {
      window.dispatchEvent(new Event("persona:execution-pools-changed"));
    });
    await flush();

    expect(host.querySelector("h3")?.textContent).toBe("Fresh Pool One");
    expect(host.querySelector('[data-testid="pool-list-item-pool-new-1"]')?.getAttribute("aria-pressed")).toBe("true");
  });

  it("blocks concurrent slot writes and suppresses post-unmount toast/reload", async () => {
    let patchCalls = 0;
    let reloadCount = 0;
    let resolvePatch!: (res: Response) => void;

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const method = (init?.method ?? "GET").toUpperCase();
        if (url.endsWith("/execution/pools")) {
          reloadCount += 1;
          return json({
            revision: 1,
            pools: [
              { id: "pool-node-1", name: "Primary Node Pool", kind: "node", ready_machines: ["m1"], active_tasks: 0, available_slots: -1 },
              { id: "pool-node-2", name: "Backup Node Pool", kind: "node", ready_machines: ["m2"], active_tasks: 0, available_slots: -1 },
            ],
            rollbacks: [],
          });
        }
        if (url.endsWith("/model-config")) {
          return json({
            purposes: [
              { id: "assistant.main", name: "Main chat", group: "", kind: "launcher", override: {}, effective: {}, revision: 2, pool: "pool-node-1" },
              { id: "agent.new", name: "Default Agent", group: "", kind: "launcher", override: {}, effective: {}, revision: 1 },
            ],
            providers: [],
          });
        }
        if (url.includes("/model-config/purposes/") && method === "PATCH") {
          patchCalls += 1;
          return new Promise<Response>((resolve) => {
            resolvePatch = resolve;
          });
        }
        return json({});
      }),
    );

    await act(async () => {
      root.render(<PoolsStudioView />);
    });
    await flush();
    const loadsAfterMount = reloadCount;

    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="pool-usage-entry"]')!.click();
    });
    await flush();

    const agentSelect = host.querySelector<HTMLSelectElement>('[data-pool-slot="agent"] select')!;
    const chatSelect = host.querySelector<HTMLSelectElement>('[data-pool-slot="chat"] select')!;

    // Fire two slot changes synchronously in the same tick before React re-renders.
    await act(async () => {
      agentSelect.value = "pool:pool-node-2";
      agentSelect.dispatchEvent(new Event("change", { bubbles: true }));
      chatSelect.value = "pool:pool-node-2";
      chatSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(patchCalls).toBe(1);

    // Unmount while the PATCH is still in flight; resolving afterward must neither toast nor reload.
    act(() => root.unmount());
    await act(async () => {
      resolvePatch(json({ ok: true }));
    });
    await flush();

    expect(toast).not.toHaveBeenCalled();
    expect(reloadCount).toBe(loadsAfterMount);
  });
});
