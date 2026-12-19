// @vitest-environment jsdom
// Settings › Models › Computer groups: display names, whole-document writes with revision checking,
// conflict reloads, and no write controls until the topology has loaded.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { addCatalogs, initI18n, t } from "../../i18n";
import type { ExecutionTopologyView } from "./api";
import { executionPools } from "./module";
import { TopologyZonesCard } from "./TopologyZonesCard";

const toast = vi.hoisted(() => vi.fn());
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast }));
vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  const machines = [
    { id: "m1", name: "Office Mac", online: true },
    { id: "m2", name: "Home server", online: true },
  ];
  return { ...real, useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T => select({ ...real.getState(), machines } as ReturnType<typeof real.getState>) };
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type Call = { url: string; method: string; body?: Record<string, unknown> };
let calls: Call[];
let readStatus: number;
let writeStatus: number;
let topology: ExecutionTopologyView;
let host: HTMLDivElement;
let root: Root;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(async () => {
  await initI18n("en");
  await addCatalogs(executionPools.locales!);
  toast.mockClear();
  calls = [];
  readStatus = 200;
  writeStatus = 200;
  topology = {
    revision: 7,
    zones: [{ id: "zone", name: "Office", machines: ["m1", "unknown"] }],
    project_routes: [{ id: "route", match: "repo", zone: "zone" }],
  };
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const call: Call = { url, method: init?.method ?? "GET", body: init?.body ? JSON.parse(String(init.body)) : undefined };
    calls.push(call);
    if (call.method === "GET" && url.endsWith("/execution/topology")) {
      return readStatus === 200 ? json(topology) : json({ error: readStatus === 404 ? "not found" : "unavailable" }, readStatus);
    }
    if (call.method === "PUT" && url.endsWith("/execution/topology")) {
      if (writeStatus !== 200) return json({ error: "revision changed" }, writeStatus);
      return json({ ok: true, revision: 8, zones: call.body?.zones, project_routes: call.body?.project_routes });
    }
    return json({ ok: true });
  }));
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

const button = (label: string) => Array.from(host.querySelectorAll("button")).find((b) => b.textContent?.includes(label));
const nameInput = () => host.querySelector(`input[placeholder="${t("execution-pools.zones_name_placeholder")}"]`) as HTMLInputElement | null;

async function renderCard() {
  await act(async () => { root.render(<TopologyZonesCard />); });
  await flush();
}

describe("TopologyZonesCard", () => {
  it("lists each zone's computers by display name and falls back to an unknown id", async () => {
    await renderCard();

    expect(host.querySelector('[data-settings-group="execution-zones"]')).not.toBeNull();
    expect(host.textContent).toContain("Office Mac, unknown");
    expect(host.textContent).not.toContain("m1");
  });

  it("renders nothing on an older hub returning 404", async () => {
    readStatus = 404;
    await renderCard();

    expect(host.textContent).toBe("");
  });

  it("shows a load failure without Add or Delete controls", async () => {
    readStatus = 500;
    await renderCard();

    expect(host.textContent).toContain("unavailable");
    expect(button(t("execution-pools.zones_add"))).toBeUndefined();
    expect(button(t("execution-pools.pool_delete"))).toBeUndefined();
    expect(nameInput()).toBeNull();
    expect(calls.filter((c) => c.method === "PUT" && c.url.endsWith("/execution/topology"))).toHaveLength(0);
  });

  it("gives a new zone with a non-ASCII name an unused id without dropping topology", async () => {
    await renderCard();

    await act(async () => { button(t("execution-pools.zones_add"))!.click(); });
    const input = nameInput()!;
    expect(input).toBeTruthy();
    expect(button(t("common.cancel"))).toBeTruthy();
    expect(button(t("execution-pools.pool_remove"))).toBeUndefined();
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(input, "第二个区域");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => { button(t("execution.channel_save"))!.click(); });
    await flush();

    const putCall = calls.find((c) => c.method === "PUT" && c.url.endsWith("/execution/topology"));
    expect(putCall?.body).toEqual({
      revision: 7,
      zones: [
        { id: "zone", name: "Office", machines: ["m1", "unknown"] },
        { id: "zone-2", name: "第二个区域", machines: [] },
      ],
      project_routes: [{ id: "route", match: "repo", zone: "zone" }],
    });
    expect(toast).toHaveBeenCalledWith(t("execution-pools.pool_topology_saved"));
  });

  it("reloads and reports a revision conflict", async () => {
    writeStatus = 409;
    await renderCard();

    await act(async () => { button(t("execution-pools.pool_delete"))!.click(); });
    await flush();

    expect(toast).toHaveBeenCalledWith(t("execution-pools.pool_conflict"));
    expect(calls.filter((c) => c.method === "GET" && c.url.endsWith("/execution/topology"))).toHaveLength(2);
    expect(calls.find((c) => c.method === "PUT")?.body).toEqual({
      revision: 7,
      zones: [],
      project_routes: [{ id: "route", match: "repo", zone: "zone" }],
    });
  });

  it("blocks duplicate concurrent zone saves and suppresses post-unmount toast/reload", async () => {
    let resolvePut!: (res: Response) => void;
    let putCount = 0;
    let getCount = 0;

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? "GET").toUpperCase();
      if (method === "GET" && url.endsWith("/execution/topology")) {
        getCount += 1;
        return json(topology);
      }
      if (method === "PUT" && url.endsWith("/execution/topology")) {
        putCount += 1;
        return new Promise<Response>((resolve) => {
          resolvePut = resolve;
        });
      }
      return json({ ok: true });
    }));

    await renderCard();
    expect(getCount).toBe(1);

    // Open Add form, fill name, and trigger two clicks in the same tick before busy state re-renders.
    await act(async () => { button(t("execution-pools.zones_add"))!.click(); });
    const input = nameInput()!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(input, "Lab");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const saveBtn = button(t("execution.channel_save"))!;
    const deleteBtn = button(t("execution-pools.pool_delete"))!;
    await act(async () => {
      saveBtn.click();
      saveBtn.click();
      deleteBtn.click();
    });
    expect(putCount).toBe(1);

    // Unmount while PUT is in flight; resolving with 409 afterward must neither toast nor trigger a reload GET.
    act(() => root.unmount());
    await act(async () => {
      resolvePut(json({ error: "revision changed" }, 409));
    });
    await flush();

    expect(toast).not.toHaveBeenCalled();
    expect(getCount).toBe(1);
  });
});
