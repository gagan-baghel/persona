// @vitest-environment jsdom
// The execution-pools module (#19426, docs/assistant/execution-pools.md):
// - Gated on `module.execution-pools` and the browser visibility preference in the integration detail.
// - With the module off (a new hub without `module.execution-pools`, or switched off): Settings › Models shows
//   only core pages (no Pools, no Computer groups), New Agent offers no pool choice, Settings search omits pools/zones,
//   and neither the module's chunk, its catalog, nor /execution/pools is requested.
// - With it on: Settings › Models opens on Pools, Computers renders Computer groups, New Agent offers the node pool
//   choice and merges pool/stickyMachine/launcher overrides into the launch patch.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { connectModuleHub, MODULES_FEATURE, registerModule, resetModulesForTest, type ModuleDescriptor, type NewAgentLaunchPatch } from "../../core/module-host";
import { forgetModuleSwitches, setModuleSwitchedOff } from "../../core/module-switch";
import { useNewAgentSlots } from "../../core/NewAgentSlots";
import { initI18n, t } from "../../i18n";
import { clearExecutionCatalogCache } from "../../lib/execution";
import { getState, reset, subscribe } from "../../lib/store";
import { ModelsSettings } from "../../views/settings/ModelsSettings";
import { modelsPageOfAnchor } from "../../views/settings/models-pages";
import { settingsAt } from "../../views/settings/nav";
import { searchSettings } from "../../views/settings/search";
import { executionPools } from "./module";

vi.mock("../../views/settings/ModelConfiguration", () => ({
  ModelConfiguration: () => <div data-card="model-config" />,
}));
vi.mock("../../views/settings/ExecutionChannelsCard", () => ({
  ExecutionChannelsCard: () => <div data-card="channels" />,
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const chunk = vi.fn();
const catalog = vi.fn();
function counted(over: Partial<ModuleDescriptor> = {}): ModuleDescriptor {
  const locales = Object.fromEntries(Object.entries(executionPools.locales!).map(([lang, load]) => [lang, () => (catalog(lang), load())]));
  return { ...executionPools, locales, load: () => (chunk(), executionPools.load()), ...over };
}

const json = (body: unknown, code = 200) => new Response(JSON.stringify(body), { status: code, headers: { "content-type": "application/json" } });
const flush = async () => {
  for (let i = 0; i < 12; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};

let host: HTMLDivElement;
let root: Root;
let requests: string[];
let poolsStatus: number;
let catalogStatus: number;
let poolsData: unknown[];

const setState = (patch: Partial<ReturnType<typeof getState>>) => Object.assign(getState(), patch);
const segments = () => [...host.querySelectorAll<HTMLButtonElement>('[role="radiogroup"] [role="radio"]')];
const labels = () => segments().map((b) => b.textContent);

let latestPatch: NewAgentLaunchPatch = {};
function NewAgentSlotHarness({ open, machineId }: { open: boolean; machineId: string }) {
  const { patch, slot } = useNewAgentSlots(open, machineId);
  latestPatch = patch;
  return <div data-slot-host>{slot}</div>;
}

beforeEach(async () => {
  clearExecutionCatalogCache();
  await initI18n("en");
  localStorage.clear();
  forgetModuleSwitches();
  reset();
  connectModuleHub(getState, subscribe);
  resetModulesForTest();
  chunk.mockClear();
  catalog.mockClear();
  requests = [];
  poolsStatus = 200;
  catalogStatus = 200;
  latestPatch = {};
  poolsData = [
    { id: "coding", name: "Coding Pool", kind: "node", spec: { runtime: "codex", channel: "gw" }, source: "explicit", ready_machines: ["m1"], active_tasks: 0, available_slots: -1 },
    { id: "direct-api", name: "API Only", kind: "api", spec: { channel: "gw" }, source: "explicit", ready_machines: [], active_tasks: 0, available_slots: -1 },
  ];
  setState({ loaded: true, features: [MODULES_FEATURE], machines: [{ id: "m1", name: "Office Mac", online: true }] as ReturnType<typeof getState>["machines"] });
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input);
    requests.push(url);
    if (url.endsWith("/execution/pools")) {
      return poolsStatus === 200 ? json({ revision: 1, pools: poolsData, rollbacks: [] }) : json({ error: "not found" }, poolsStatus);
    }
    if (url.includes("/execution/catalog")) {
      return catalogStatus === 200 ? json({ runtimes: [{ runtime: "codex" }], channels: [], machines: [] }) : json({ error: "not found" }, catalogStatus);
    }
    if (url.endsWith("/execution/topology")) {
      return json({ revision: 1, zones: [{ id: "office", name: "Office", machines: ["m1"] }], project_routes: [] });
    }
    return json({ error: "not found" }, 404);
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetModulesForTest();
  localStorage.clear();
  forgetModuleSwitches();
  vi.unstubAllGlobals();
});

describe("the execution-pools module", () => {
  it("declares its hub flag, Models page, Computers row, New Agent slot, and module namespace", () => {
    expect(executionPools.id).toBe("execution-pools");
    expect(executionPools.feature).toBe("module.execution-pools");
    expect(executionPools.modelsPages?.map((p) => p.key)).toEqual(["pools"]);
    expect(executionPools.settingsRows).toEqual(["models.computers"]);
    expect(executionPools.newAgentSlots).toEqual(["advanced.options"]);
    expect(executionPools.i18nNamespaces).toEqual(["execution-pools"]);
  });

  it("hides Pools, Computer groups, New Agent pool choice, and search entries when module.execution-pools is absent", async () => {
    registerModule(counted());
    catalogStatus = 404; // a new hub without catalog shows Connections and By use only
    await act(async () => {
      root.render(<ModelsSettings requested={null} onPage={() => {}} providers={<div data-card="providers" />} purpose={null} onPurpose={() => {}} onProviders={() => {}} />);
    });
    await flush();

    expect(labels()).toEqual([t("execution.models_page_connections"), t("execution.models_page_uses")]);
    expect(host.querySelector("[data-models-page]")?.getAttribute("data-models-page")).toBe("connections");
    expect(document.getElementById("settings-execution-pools")).toBeNull();
    expect(modelsPageOfAnchor("settings-execution-pools")).toBeNull();
    expect(modelsPageOfAnchor("settings-execution-zones")).toBeNull();
    expect(settingsAt("?tab=models", "#settings-execution-pools").section).toBeNull();
    expect(searchSettings("Execution pools").groups.some((g) => g.anchor === "settings-execution-pools")).toBe(false);
    expect(searchSettings("Computer groups").groups.some((g) => g.anchor === "settings-execution-zones")).toBe(false);

    await act(async () => {
      root.render(<NewAgentSlotHarness open machineId="m1" />);
    });
    await flush();
    expect(host.querySelector('[data-testid="new-agent-execution-pool"]')).toBeNull();
    expect(latestPatch).toEqual({});
    expect(requests.some((u) => u.endsWith("/execution/pools"))).toBe(false);
    expect(requests.some((u) => u.endsWith("/execution/topology"))).toBe(false);
    expect(chunk).not.toHaveBeenCalled();
    expect(catalog).not.toHaveBeenCalled();
  });

  it("respects the browser Optional features switch even when the hub announces module.execution-pools", async () => {
    setModuleSwitchedOff("execution-pools", true);
    setState({ features: [MODULES_FEATURE, "module.execution-pools"], loaded: true });
    registerModule(counted());

    await act(async () => {
      root.render(<ModelsSettings requested="computers" onPage={() => {}} providers={<div data-card="providers" />} purpose={null} onPurpose={() => {}} onProviders={() => {}} />);
    });
    await flush();
    expect(labels()).not.toContain(t("settings-features.module_execution_pools_page"));
    expect(document.getElementById("settings-execution-zones")).toBeNull();
    expect(chunk).not.toHaveBeenCalled();
    expect(catalog).not.toHaveBeenCalled();
  });

  it("renders Pools tab, Computer groups, and search entries when module.execution-pools is enabled", async () => {
    setState({ features: [MODULES_FEATURE, "module.execution-pools"], loaded: true });
    registerModule(counted());
    const onPage = vi.fn();

    await act(async () => {
      root.render(<ModelsSettings requested={null} onPage={onPage} providers={<div data-card="providers" />} purpose={null} onPurpose={() => {}} onProviders={() => {}} />);
    });
    await vi.waitFor(async () => {
      await flush();
      expect(document.getElementById("settings-execution-pools")).not.toBeNull();
      expect(host.querySelector('[data-settings-group="execution-pools"]')).not.toBeNull();
      expect(host.textContent).toContain("Coding Pool");
    }, { timeout: 10_000 });

    expect(labels()).toEqual([
      t("settings-features.module_execution_pools_page"),
      t("execution.models_page_connections"),
      t("execution.models_page_computers"),
      t("execution.models_page_uses"),
    ]);
    expect(host.querySelector("[data-models-page]")?.getAttribute("data-models-page")).toBe("pools");
    expect(requests.some((u) => u.endsWith("/execution/topology"))).toBe(false);
    expect(chunk).toHaveBeenCalledTimes(1);
    expect(catalog).toHaveBeenCalledTimes(1);

    // Anchors and Settings search resolve cleanly while enabled
    expect(modelsPageOfAnchor("settings-execution-pools")).toBe("pools");
    expect(modelsPageOfAnchor("settings-execution-zones")).toBe("computers");
    expect(settingsAt("?tab=models", "#settings-execution-pools").section).toBe("execution-pools");
    expect(settingsAt("?tab=models", "#settings-execution-zones").section).toBe("execution-zones");
    expect(searchSettings("Execution pools").groups.some((g) => g.tab === "models" && g.anchor === "settings-execution-pools")).toBe(true);
    expect(searchSettings("Computer groups").groups.some((g) => g.tab === "models" && g.anchor === "settings-execution-zones")).toBe(true);

    // Opening Computers mounts Computer groups (TopologyZonesCard)
    await act(async () => {
      root.render(<ModelsSettings requested="computers" onPage={onPage} providers={<div data-card="providers" />} purpose={null} onPurpose={() => {}} onProviders={() => {}} />);
    });
    await vi.waitFor(async () => {
      await flush();
      expect(document.getElementById("settings-execution-zones")?.querySelector('[data-settings-group="execution-zones"]')).not.toBeNull();
      expect(host.textContent).toContain("Office Mac");
    }, { timeout: 10_000 });
  });

  it("drops the Pools tab cleanly when /execution/pools returns 404 on an older manager", async () => {
    poolsStatus = 404;
    setState({ features: [MODULES_FEATURE, "module.execution-pools"], loaded: true });
    registerModule(counted());

    await act(async () => {
      root.render(<ModelsSettings requested={null} onPage={() => {}} providers={<div data-card="providers" />} purpose={null} onPurpose={() => {}} onProviders={() => {}} />);
    });
    await vi.waitFor(async () => {
      await flush();
      expect(host.querySelector("[data-models-page]")?.getAttribute("data-models-page")).toBe("connections");
    }, { timeout: 10_000 });

    expect(labels()).not.toContain(t("settings-features.module_execution_pools_page"));
  });

  it("renders the New Agent pool choice when enabled and offers pool launch overrides", async () => {
    setState({ features: [MODULES_FEATURE, "module.execution-pools"], loaded: true });
    registerModule(counted());

    // Closed sheet loads nothing
    await act(async () => {
      root.render(<NewAgentSlotHarness open={false} machineId="m1" />);
    });
    await flush();
    expect(chunk).not.toHaveBeenCalled();
    expect(latestPatch).toEqual({});

    // Opening loads the module, fetches node pools only, and renders the select
    await act(async () => {
      root.render(<NewAgentSlotHarness open machineId="m1" />);
    });
    await vi.waitFor(async () => {
      await flush();
      expect(host.querySelector('[data-testid="new-agent-execution-pool"]')).not.toBeNull();
    }, { timeout: 10_000 });
    const select = host.querySelector<HTMLSelectElement>('[data-testid="new-agent-execution-pool"]');
    expect(select).not.toBeNull();
    const optionValues = [...select!.options].map((o) => o.value);
    expect(optionValues).toEqual(["", "coding"]);
    expect(select!.options[1]!.textContent).toContain("Coding Pool");
    expect(latestPatch).toEqual({});

    // Selecting a pool offers pool + stickyMachine + launcher: ""
    await act(async () => {
      select!.value = "coding";
      select!.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();
    expect(latestPatch).toEqual({ pool: "coding", stickyMachine: "m1", launcher: "" });

    // Closing resets the selection and clears the patch
    await act(async () => {
      root.render(<NewAgentSlotHarness open={false} machineId="m1" />);
    });
    await flush();
    expect(latestPatch).toEqual({});
  });
});
