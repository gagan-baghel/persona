// @vitest-environment jsdom
// The Resources page's load overview (#29570): the computers side by side in the hub's placement order with its
// figures, the hub's placement suggestions as they are, and a hub without the route (rows from the page's samples, no
// suggestions).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Machine, MachineMetrics } from "../../lib/types";

const hub = vi.hoisted(() => ({ answer: null as unknown, status: 200 }));
vi.mock("../../lib/api", async (orig) => {
  const real = await orig<typeof import("../../lib/api")>();
  return {
    ...real,
    api: () => (hub.status === 200 ? Promise.resolve(hub.answer) : Promise.reject(new real.ApiError(hub.status, "not found", {}))),
  };
});
import { FleetOverview } from "./FleetOverview";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const GB = 2 ** 30;
let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  hub.status = 200;
  hub.answer = null;
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const machine = (id: string, name: string, online = true): Machine => ({ id, name, online, system: { cores: 8, memory: 16 * GB } }) as Machine;
const resource = (id: string, name: string, cpu: number | null, free: number, agents: number, online = true) => ({
  id, name, state: online ? "online" : "offline", online, cores: 8, cpu_busy_percent: cpu, load_1m: cpu === null ? null : (cpu / 100) * 8,
  memory_available_bytes: free * GB, memory_total_bytes: 16 * GB, working_agents: online ? agents : null, is_hub: id === "a",
});
const machines = [machine("a", "Server"), machine("b", "Studio"), machine("c", "Lab", false)];

async function show(onMachine: (id: string) => void = () => {}, metrics: MachineMetrics[] | null = null) {
  await act(async () => root.render(<FleetOverview machines={machines} metrics={metrics} onMachine={onMachine} />));
  await act(async () => {});
}

describe("the load overview", () => {
  it("lists the computers in the hub's placement order with its figures, shaded by the cards' levels", async () => {
    hub.answer = {
      machines: [resource("a", "Server", 96, 1, 2), resource("b", "Studio", 20, 12, 5), resource("c", "Lab", null, 0, 0, false), resource("x", "Elsewhere", 5, 14, 0)],
      recommendations: [
        { machine_id: "x", name: "Elsewhere", eligible: true, rank: 1, summary: "another assistant's" },
        { machine_id: "b", name: "Studio", eligible: true, rank: 2, summary: "12 GB free, load 0.2 per core, 5 working" },
        { machine_id: "a", name: "Server", eligible: false, summary: "busy", exclusions: [{ key: "load_per_core", reason: "Load too high" }, { key: "min_memory", reason: "1 GB free" }] },
        { machine_id: "c", name: "Lab", eligible: false, summary: "offline", exclusions: [{ key: "offline", reason: "Offline" }] },
      ],
    };
    const opened: string[] = [];
    await show((id) => opened.push(id));
    const rows = [...host.querySelectorAll<HTMLElement>("[data-fleet-row]")];
    // the hub's order, this page's computers only (another assistant's is not drawn)
    expect(rows.map((r) => r.dataset.fleetRow)).toEqual(["b", "a", "c"]);
    expect(rows[0].textContent).toContain("20%");
    expect(rows[1].textContent).toContain("96%");
    expect(rows[1].querySelector(".fl-cpu .fl-value")?.getAttribute("style")).toContain("var(--red)"); // ≥ 90 %
    expect(rows[1].textContent).toContain("94%"); // memory: 15 of 16 GB used
    expect(rows[2].dataset.offline).toBe("true");
    act(() => rows[0].click());
    expect(opened).toEqual(["b"]);
  });

  it("shows where to put new work first, the others that would do, and why not the rest, in the hub's words", async () => {
    hub.answer = {
      machines: [resource("a", "Server", 96, 1, 2), resource("b", "Studio", 20, 12, 5), resource("c", "Lab", null, 0, 0, false)],
      recommendations: [
        { machine_id: "b", name: "Studio", eligible: true, rank: 1, summary: "12 GB free, load 0.2 per core, 5 working" },
        { machine_id: "a", name: "Server", eligible: false, summary: "busy", exclusions: [{ key: "load_per_core", reason: "Load too high" }, { key: "min_memory", reason: "1 GB free" }] },
        { machine_id: "c", name: "Lab", eligible: false, summary: "offline", exclusions: [{ key: "offline", reason: "Offline" }] },
      ],
    };
    await show();
    const box = host.querySelector("[data-fleet-suggest]")!;
    expect(box.querySelector("[data-fleet-first]")?.getAttribute("data-fleet-first")).toBe("b");
    expect(box.querySelector("[data-fleet-first]")?.textContent).toContain("12 GB free, load 0.2 per core, 5 working");
    expect([...box.querySelectorAll("[data-fleet-not]")].map((e) => e.getAttribute("data-fleet-not"))).toEqual(["a", "c"]);
    expect([...box.querySelectorAll("[data-fleet-not=a] li")].map((e) => e.textContent)).toEqual(["Load too high", "1 GB free"]);
    // no computer can take work: said so instead of a first place
    act(() => root.unmount());
    root = createRoot(host);
    hub.answer = { machines: [], recommendations: [{ machine_id: "a", name: "Server", eligible: false, summary: "busy", exclusions: [{ key: "x", reason: "Load too high" }] }] };
    await show();
    expect(host.querySelector("[data-fleet-none]")).not.toBeNull();
  });

  it("draws the rows from the page's samples and no suggestions on a hub without the route", async () => {
    hub.status = 404;
    const metric = (id: string, cpu: number): MachineMetrics => ({ machine_id: id, online: true, points: [], latest: { t: 1, cpu, mem_used: 8 * GB, mem_total: 16 * GB, load: 4 } });
    await show(undefined, [metric("a", 40), metric("b", 10)]);
    expect([...host.querySelectorAll<HTMLElement>("[data-fleet-row]")].map((r) => r.dataset.fleetRow)).toEqual(["a", "b", "c"]);
    expect(host.querySelector("[data-fleet-row=a]")?.textContent).toContain("40%");
    expect(host.querySelector("[data-fleet-suggest]")).toBeNull();
  });
});
