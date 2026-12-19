// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

const managerState = vi.hoisted(() => ({ current: "assistant" }));
vi.mock("./ConfigurationManager", () => ({
  ConfigurationManager: ({ children }: { children: (id: string) => unknown }) => children(managerState.current),
}));
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { initI18n } from "../../i18n";
import type { LauncherHealthRecord } from "../../lib/machine-alerts";
import { resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import type { ModelConfigurationBody, ModelProvider, ModelPurpose } from "../../lib/model-config";
import type { ModelProfile } from "../../lib/model-profiles";
import { getState, reset } from "../../lib/store";
import { AgentsPage } from "../settings-v2/AgentsPage";
import { AgentSettings } from "./AgentSettings";
import { DefaultLauncherHealthBanner } from "../DefaultLauncherHealthBanner";
import { ModelConfiguration } from "./ModelConfiguration";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const tenMachines = () => Array.from({ length: 10 }, (_, i) => ({ id: `m${i + 1}`, name: `Box ${i + 1}`, online: true }));

const providers: ModelProvider[] = [
  { id: "launcher.l1", name: "Claude Relay", kind: "launcher", agent: "claude", machines: tenMachines().map((m) => m.id) },
  { id: "launcher.l2", name: "Codex Direct", kind: "launcher", agent: "codex", machines: tenMachines().map((m) => m.id) },
  { id: "launcher.l3", name: "Backup Fast", kind: "launcher", agent: "claude", machines: tenMachines().map((m) => m.id) },
];

const makeCodingPurpose = (provider: string, revision = 3): ModelPurpose => ({
  id: "agent.new",
  category_id: "agent.new",
  name: "Agents",
  group: "Agents",
  kind: "launcher",
  launch: "engine",
  revision,
  override: { provider, model: "m-old", effort: "high", permission_mode: "acceptEdits" },
  effective: { provider, model: "m-old", effort: "high", permission_mode: "acceptEdits" },
  fields: ["provider", "model", "effort"],
  provider_ids: providers.map((p) => p.id),
});

const makeMainPurpose = (): ModelPurpose => ({
  id: "assistant",
  category_id: "assistant",
  name: "Main chat",
  group: "Default models",
  kind: "launcher",
  launch: "headless",
  revision: 1,
  override: { provider: "launcher.l2" },
  effective: { provider: "launcher.l2" },
  fields: ["provider", "model", "effort"],
  provider_ids: providers.map((p) => p.id),
});

const profilesFixture: ModelProfile[] = [
  {
    id: "p1",
    name: "Relay Preset",
    description: "Uses l1 only",
    changes: [],
    tiers: { dev: { launcher: "l1", candidates: [{ launcher: "l1" }] } },
  },
  {
    id: "p2",
    name: "Healthy Preset",
    description: "Uses l2",
    changes: [],
    tiers: { dev: { launcher: "l2", candidates: [{ launcher: "l2" }] } },
  },
];

const json = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

let host: HTMLDivElement;
let root: Root;
const flush = async (n = 10) => {
  for (let i = 0; i < n; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(async () => {
  await initI18n("en");
  managerState.current = "assistant";
  localStorage.clear();
  resetManagerChoice();
  reset();
  Object.assign(getState(), { loaded: true, features: [], machines: tenMachines(), sessions: {}, assistant: null });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  localStorage.clear();
  resetManagerChoice();
  reset();
  await initI18n("zh-Hans");
});

describe("Default launcher fleet health in ModelConfiguration and ModelProfiles", () => {
  it("shows 10/10 all-blocked alert, flags blocked profiles/presets, and switches default launcher in one click", async () => {
    const fresh = new Date().toISOString();
    let coding = makeCodingPurpose("launcher.l1", 4);
    const patches: { path: string; body: Record<string, unknown> }[] = [];
    const records: LauncherHealthRecord[] = [
      ...tenMachines().map((m) => ({
        machine: m.id,
        launcher: "l1",
        state: "blocked",
        kind: "timeout",
        error: "dial tcp timeout",
        checked_at: fresh,
      })),
      ...tenMachines().map((m) => ({
        machine: m.id,
        launcher: "l2",
        state: "ok",
        checked_at: fresh,
      })),
    ];

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      if (init?.method === "PATCH" && path.endsWith("/model-config/purposes/agent.new")) {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>;
        patches.push({ path, body });
        const nextProvider = String(body.provider ?? "");
        coding = {
          ...coding,
          revision: coding.revision + 1,
          override: { provider: nextProvider, permission_mode: coding.override.permission_mode },
          effective: { provider: nextProvider, permission_mode: coding.effective.permission_mode },
        };
        return json({ purpose: coding, providers });
      }
      if (path.endsWith("/model-config")) return json({ purposes: [makeMainPurpose(), coding], providers });
      if (path.endsWith("/launchers/health")) return json({ records });
      if (path.endsWith("/model-profiles")) return json({ revision: 1, profiles: profilesFixture });
      if (path.endsWith("/purposes/assistant.supervise")) return json({ error: "not found" }, 404);
      return json({});
    }));

    function Harness() {
      const [open, onOpen] = useState<string | null>(null);
      return <ModelConfiguration open={open} onOpen={onOpen} onProviders={() => {}} />;
    }

    await act(async () => root.render(<Harness />));
    await flush();

    // 1. All-blocked alert banner is visible with 10/10 count, timeout reason, and switch button to l2.
    const note = host.querySelector<HTMLElement>('[data-testid="default-launcher-health-note"]');
    expect(note).not.toBeNull();
    expect(note!.dataset.launcherHealthState).toBe("all_blocked");
    expect(note!.textContent).toContain("Claude Relay");
    expect(note!.textContent).toContain("10/10");
    expect(note!.textContent).toContain("Timeout");
    expect(note!.textContent).toContain("dial tcp timeout");

    // 2. ModelProfiles marks the all-blocked profile and leaves the healthy profile clean.
    const blockedBadges = host.querySelectorAll('[data-profile-health="blocked"]');
    expect(blockedBadges).toHaveLength(1);
    const p1Row = [...host.querySelectorAll<HTMLButtonElement>("button[data-row]")].find((b) => b.textContent?.includes("Relay Preset"))!;
    expect(p1Row.querySelector('[data-profile-health="blocked"]')).not.toBeNull();
    const p2Row = [...host.querySelectorAll<HTMLButtonElement>("button[data-row]")].find((b) => b.textContent?.includes("Healthy Preset"))!;
    expect(p2Row.querySelector('[data-profile-health]')).toBeNull();

    // Opening p1 dialog also tags its blocked preset tier.
    await act(async () => p1Row.click());
    await flush();
    expect(document.querySelector('[data-testid="model-profile-tiers"] [data-tier-health="blocked"]')).not.toBeNull();
    await act(async () => {
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    await flush();

    // 3. One-click switch writes real PATCH /model-config/purposes/agent.new and clears the alert.
    const switchBtn = host.querySelector<HTMLButtonElement>('[data-testid="switch-default-launcher-btn"]')!;
    expect(switchBtn.textContent).toContain("Codex Direct");
    await act(async () => switchBtn.click());
    await flush();

    expect(patches).toEqual([
      {
        path: "/api/v1/model-config/purposes/agent.new",
        body: {
          revision: 4,
          provider: "launcher.l2",
          model: null,
          effort: null,
          permission_mode: "acceptEdits",
        },
      },
    ]);
    expect(host.querySelector('[data-testid="default-launcher-health-note"]')).toBeNull();
  });

  it("prevents duplicate switches and shows a failed write without hiding the alert", async () => {
    const fresh = new Date().toISOString();
    const coding = makeCodingPurpose("launcher.l1", 4);
    let rejectPatch!: (error: Error) => void;
    const pendingPatch = new Promise<Response>((_, reject) => { rejectPatch = reject; });
    let patchCount = 0;
    const records: LauncherHealthRecord[] = [
      ...tenMachines().map((m) => ({ machine: m.id, launcher: "l1", state: "blocked", kind: "timeout", checked_at: fresh })),
      ...tenMachines().map((m) => ({ machine: m.id, launcher: "l2", state: "ok", checked_at: fresh })),
    ];

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      if (init?.method === "PATCH" && path.endsWith("/model-config/purposes/agent.new")) {
        patchCount++;
        return pendingPatch;
      }
      if (path.endsWith("/model-config")) return json({ purposes: [makeMainPurpose(), coding], providers });
      if (path.endsWith("/launchers/health")) return json({ records });
      if (path.endsWith("/model-profiles")) return json({ revision: 1, profiles: [] });
      if (path.endsWith("/purposes/assistant.supervise")) return json({ error: "not found" }, 404);
      return json({});
    }));

    await act(async () => root.render(<ModelConfiguration open={null} onOpen={() => {}} onProviders={() => {}} />));
    await flush();
    const button = host.querySelector<HTMLButtonElement>('[data-testid="switch-default-launcher-btn"]')!;
    await act(async () => {
      button.click();
      button.click();
      await Promise.resolve();
    });
    expect(patchCount).toBe(1);
    expect(button.disabled).toBe(true);

    await act(async () => rejectPatch(new Error("save failed")));
    await flush();
    expect(host.querySelector('[data-testid="default-launcher-switch-error"]')?.textContent).toContain("save failed");
    expect(host.querySelector('[data-testid="default-launcher-health-note"]')).not.toBeNull();
    expect(host.querySelector<HTMLButtonElement>('[data-testid="switch-default-launcher-btn"]')?.disabled).toBe(false);
  });

  it("treats failing and repairing launchers as unavailable and rejects an unhealthy fallback", async () => {
    const fresh = new Date().toISOString();
    const coding = makeCodingPurpose("launcher.l1", 2);
    const records: LauncherHealthRecord[] = [
      ...tenMachines().map((m, i) => ({
        machine: m.id,
        launcher: "l1",
        state: i % 2 === 0 ? "failing" : "repairing",
        kind: "usage_limit",
        checked_at: fresh,
      })),
      ...tenMachines().map((m) => ({ machine: m.id, launcher: "l2", state: "ok", checked_at: fresh })),
      ...tenMachines().map((m) => ({ machine: m.id, launcher: "l3", state: "failing", kind: "usage_limit", checked_at: fresh })),
    ];

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input).split("?")[0];
      if (path.endsWith("/model-config")) {
        return json({ purposes: [makeMainPurpose(), coding], providers, recommended_fallback: "l3" });
      }
      if (path.endsWith("/launchers/health")) return json({ records });
      if (path.endsWith("/model-profiles")) return json({ revision: 1, profiles: profilesFixture });
      if (path.endsWith("/purposes/assistant.supervise")) return json({ error: "not found" }, 404);
      return json({});
    }));

    await act(async () => root.render(<ModelConfiguration open={null} onOpen={() => {}} onProviders={() => {}} />));
    await flush();

    const note = host.querySelector<HTMLElement>('[data-testid="default-launcher-health-note"]')!;
    expect(note.dataset.launcherHealthState).toBe("all_blocked");
    expect(note.textContent).toContain("10/10 unavailable");
    expect(host.querySelector<HTMLButtonElement>('[data-testid="switch-default-launcher-btn"]')?.textContent).toContain("Codex Direct");
    expect(host.querySelectorAll('[data-profile-health="blocked"]')).toHaveLength(1);
  });

  it.each(["configuration", "banner"] as const)("keeps default-manager health out of a non-default %s", async (view) => {
    const fresh = new Date().toISOString();
    managerState.current = "mgr-a";
    Object.assign(getState(), {
      machines: [
        { id: "d1", name: "Default", online: true },
        { id: "a1", name: "A", online: true, manager: "mgr-a" },
        { id: "b1", name: "B", online: true, manager: "mgr-b" },
      ],
    });
    const records: LauncherHealthRecord[] = [
      { machine: "d1", launcher: "l1", state: "blocked", kind: "auth", checked_at: fresh },
      { machine: "a1", launcher: "l1", state: "ok", checked_at: fresh },
      { machine: "b1", launcher: "l1", state: "blocked", kind: "auth", checked_at: fresh },
    ];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input).split("?")[0];
      if (path.endsWith("/model-config")) {
        return json({ purposes: [makeMainPurpose(), makeCodingPurpose("launcher.l1")], providers });
      }
      if (path.endsWith("/launchers/health")) return json({ records });
      if (path.endsWith("/model-profiles")) return json({ revision: 1, profiles: [] });
      if (path.endsWith("/purposes/assistant.supervise")) return json({ error: "not found" }, 404);
      return json({});
    }));

    await act(async () => root.render(view === "configuration"
      ? <ModelConfiguration open={null} onOpen={() => {}} onProviders={() => {}} />
      : <DefaultLauncherHealthBanner manager="mgr-a" />));
    await flush();

    expect(host.querySelector('[data-testid="default-launcher-health-note"]')).toBeNull();
  });

  it("recomputes banner machine scope when the roster default changes", async () => {
    const fresh = new Date().toISOString();
    Object.assign(getState(), {
      machines: [
        { id: "d1", name: "Default", online: true },
        { id: "a1", name: "A", online: true, manager: "mgr-a" },
      ],
    });
    const records: LauncherHealthRecord[] = [
      { machine: "d1", launcher: "l1", state: "blocked", kind: "auth", checked_at: fresh },
      { machine: "a1", launcher: "l1", state: "ok", checked_at: fresh },
    ];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input).split("?")[0];
      if (path.endsWith("/model-config")) {
        return json({ purposes: [makeMainPurpose(), makeCodingPurpose("launcher.l1")], providers });
      }
      if (path.endsWith("/launchers/health")) return json({ records });
      return json({});
    }));

    await act(async () => root.render(<DefaultLauncherHealthBanner manager="mgr-a" />));
    await flush();
    expect(host.querySelector('[data-testid="default-launcher-health-note"]')).toBeNull();

    await act(async () => setRosterDefault("mgr-a"));
    await flush();

    const note = host.querySelector<HTMLElement>('[data-testid="default-launcher-health-note"]');
    expect(note?.dataset.launcherHealthState).toBe("partial_blocked");
    expect(note?.textContent).toContain("1/2");
  });

  it("shows restrained orange notice for partial blocked machines and zero noise when all healthy", async () => {
    const fresh = new Date().toISOString();
    let records: LauncherHealthRecord[] = [
      { machine: "m1", launcher: "l1", state: "blocked", kind: "auth", checked_at: fresh },
      { machine: "m2", launcher: "l1", state: "blocked", kind: "auth", checked_at: fresh },
      { machine: "m3", launcher: "l1", state: "blocked", kind: "auth", checked_at: fresh },
    ];
    const coding = makeCodingPurpose("launcher.l1", 2);

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input).split("?")[0];
      if (path.endsWith("/model-config")) return json({ purposes: [makeMainPurpose(), coding], providers });
      if (path.endsWith("/launchers/health")) return json({ records });
      if (path.endsWith("/model-profiles")) return json({ revision: 1, profiles: [] });
      if (path.endsWith("/purposes/assistant.supervise")) return json({ error: "not found" }, 404);
      return json({});
    }));

    await act(async () => root.render(<ModelConfiguration open={null} onOpen={() => {}} onProviders={() => {}} />));
    await flush();

    const note = host.querySelector<HTMLElement>('[data-testid="default-launcher-health-note"]')!;
    expect(note).not.toBeNull();
    expect(note.dataset.launcherHealthState).toBe("partial_blocked");
    expect(note.textContent).toContain("3/10");

    // Remount with all-healthy fleet -> zero alert noise.
    act(() => root.unmount());
    root = createRoot(host);
    records = tenMachines().map((m) => ({ machine: m.id, launcher: "l1", state: "ok", checked_at: fresh }));
    await act(async () => root.render(<ModelConfiguration open={null} onOpen={() => {}} onProviders={() => {}} />));
    await flush();
    expect(host.querySelector('[data-testid="default-launcher-health-note"]')).toBeNull();
  });

  it("honors forward-compatible K1 summary fields (default_agent_launcher_healthy, blocked_launchers, recommended_fallback)", async () => {
    let coding = makeCodingPurpose("launcher.l1", 6);
    const patches: Record<string, unknown>[] = [];

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      if (init?.method === "PATCH") {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>;
        patches.push(body);
        coding = { ...coding, revision: coding.revision + 1, override: { provider: String(body.provider) }, effective: { provider: String(body.provider) } };
        return json({ purpose: coding, providers });
      }
      if (path.endsWith("/model-config")) {
        const isStillL1 = coding.effective.provider === "launcher.l1";
        const body: ModelConfigurationBody = {
          purposes: [makeMainPurpose(), coding],
          providers,
          ...(isStillL1 ? {
            default_agent_launcher_healthy: false,
            blocked_launchers: ["l1"],
            recommended_fallback: "l3",
          } : {
            default_agent_launcher_healthy: true,
            blocked_launchers: ["l1"],
          }),
        };
        return json(body);
      }
      if (path.endsWith("/launchers/health")) return json({ records: [] });
      if (path.endsWith("/model-profiles")) return json({ revision: 1, profiles: [] });
      if (path.endsWith("/purposes/assistant.supervise")) return json({ error: "not found" }, 404);
      return json({});
    }));

    await act(async () => root.render(<ModelConfiguration open={null} onOpen={() => {}} onProviders={() => {}} />));
    await flush();

    const note = host.querySelector<HTMLElement>('[data-testid="default-launcher-health-note"]')!;
    expect(note).not.toBeNull();
    expect(note.dataset.launcherHealthState).toBe("all_blocked");
    const btn = host.querySelector<HTMLButtonElement>('[data-testid="switch-default-launcher-btn"]')!;
    expect(btn.textContent).toContain("Backup Fast");
    await act(async () => btn.click());
    await flush();
    expect(patches[0]?.provider).toBe("launcher.l3");
    expect(host.querySelector('[data-testid="default-launcher-health-note"]')).toBeNull();
  });

  it("drops stale health responses across manager switches (ABA safety)", async () => {
    const fresh = new Date().toISOString();
    Object.assign(getState(), {
      machines: [
        { id: "a1", name: "A", online: true, manager: "mgr-a" },
        { id: "b1", name: "B", online: true, manager: "mgr-b" },
      ],
    });
    const healthRequests: string[] = [];
    let resolveOldHealth!: (resp: Response) => void;
    const oldHealthPromise = new Promise<Response>((resolve) => { resolveOldHealth = resolve; });

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      const headers = new Headers(init?.headers);
      const mgr = headers.get("X-Persona-Manager") ?? "";
      if (path.endsWith("/model-config")) {
        return json({ purposes: [makeMainPurpose(), makeCodingPurpose("launcher.l1", 1)], providers });
      }
      if (path.endsWith("/launchers/health")) {
        healthRequests.push(mgr);
        if (mgr === "mgr-a") return oldHealthPromise;
        return json({ records: [{ machine: "b1", launcher: "l1", state: "ok", checked_at: fresh }] });
      }
      if (path.endsWith("/model-profiles")) return json({ revision: 1, profiles: [] });
      if (path.endsWith("/purposes/assistant.supervise")) return json({ error: "not found" }, 404);
      return json({});
    }));

    managerState.current = "mgr-a";
    await act(async () => root.render(<ModelConfiguration open={null} onOpen={() => {}} onProviders={() => {}} />));
    await flush(4);

    // Switch to mgr-b (healthy) before mgr-a's blocked health response resolves.
    managerState.current = "mgr-b";
    await act(async () => root.render(<ModelConfiguration open={null} onOpen={() => {}} onProviders={() => {}} />));
    await flush();
    expect(healthRequests).toEqual(["mgr-a", "mgr-b"]);
    expect(host.querySelector('[data-testid="default-launcher-health-note"]')).toBeNull();

    // Now resolve stale mgr-a response as blocked; mgr-b must stay clean!
    resolveOldHealth(json({
      records: [{ machine: "a1", launcher: "l1", state: "blocked", kind: "timeout", checked_at: fresh }],
    }));
    await flush();
    expect(host.querySelector('[data-testid="default-launcher-health-note"]')).toBeNull();
  });
});

describe("Default launcher switch ownership", () => {
  it("keeps a new manager's switch independent when an older write finishes", async () => {
    const fresh = new Date().toISOString();
    Object.assign(getState(), {
      machines: [
        { id: "a1", name: "A", online: true, manager: "mgr-a" },
        { id: "b1", name: "B", online: true, manager: "mgr-b" },
      ],
    });
    let codingA = makeCodingPurpose("launcher.l1", 3);
    let codingB = makeCodingPurpose("launcher.l1", 7);
    const resolvers = new Map<string, (response: Response) => void>();
    const patchManagers: string[] = [];
    const recordsFor = (machine: string): LauncherHealthRecord[] => [
      { machine, launcher: "l1", state: "blocked", kind: "timeout", checked_at: fresh },
      { machine, launcher: "l2", state: "ok", checked_at: fresh },
    ];

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      const manager = new Headers(init?.headers).get("X-Persona-Manager") ?? "";
      if (init?.method === "PATCH" && path.endsWith("/model-config/purposes/agent.new")) {
        patchManagers.push(manager);
        return new Promise<Response>((resolve) => resolvers.set(manager, resolve));
      }
      if (path.endsWith("/model-config")) {
        return json({ purposes: [manager === "mgr-a" ? codingA : codingB], providers });
      }
      if (path.endsWith("/launchers/health")) {
        return json({ records: recordsFor(manager === "mgr-a" ? "a1" : "b1") });
      }
      return json({});
    }));

    await act(async () => root.render(<DefaultLauncherHealthBanner manager="mgr-a" />));
    await flush();
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="switch-default-launcher-btn"]')!.click();
      await Promise.resolve();
    });
    expect(patchManagers).toEqual(["mgr-a"]);

    await act(async () => root.render(<DefaultLauncherHealthBanner manager="mgr-b" />));
    await flush();
    const buttonB = host.querySelector<HTMLButtonElement>('[data-testid="switch-default-launcher-btn"]')!;
    expect(buttonB.disabled).toBe(false);
    await act(async () => {
      buttonB.click();
      await Promise.resolve();
    });
    expect(patchManagers).toEqual(["mgr-a", "mgr-b"]);
    expect(buttonB.disabled).toBe(true);

    await act(async () => resolvers.get("mgr-a")!(json({ purpose: codingA, providers })));
    await flush();
    expect(buttonB.disabled).toBe(true);

    codingB = { ...codingB, revision: 8, override: { provider: "launcher.l2" }, effective: { provider: "launcher.l2" } };
    await act(async () => resolvers.get("mgr-b")!(json({ purpose: codingB, providers })));
    await flush();
    expect(host.querySelector('[data-testid="default-launcher-health-note"]')).toBeNull();
  });
});

describe("Default launcher fleet health in AgentsPage and AgentSettings", () => {
  it("shows the all-blocked alert and supports one-click switch in AgentsPage and standalone AgentSettings", async () => {
    const fresh = new Date().toISOString();
    let coding = makeCodingPurpose("launcher.l1", 5);
    const records: LauncherHealthRecord[] = [
      ...tenMachines().map((m) => ({ machine: m.id, launcher: "l1", state: "blocked", kind: "timeout", checked_at: fresh })),
      ...tenMachines().map((m) => ({ machine: m.id, launcher: "l2", state: "ok", checked_at: fresh })),
    ];

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      if (init?.method === "PATCH" && path.endsWith("/model-config/purposes/agent.new")) {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>;
        coding = { ...coding, revision: coding.revision + 1, override: { provider: String(body.provider) }, effective: { provider: String(body.provider) } };
        return json({ purpose: coding, providers });
      }
      if (path.endsWith("/model-config")) return json({ purposes: [makeMainPurpose(), coding], providers });
      if (path.endsWith("/launchers/health")) return json({ records });
      if (path.includes("-settings")) return json({ settings: [{ key: "model", title: "Model", detail: "", type: "string", value: "m1" }] });
      if (path.endsWith("/claude-live-replies")) return json({ on: true });
      if (path.endsWith("/claude-dirs") || path.endsWith("/agent-dirs/hidden")) return json({ dirs: [], rules: [], blocked: [], live: true, home: "/home/u" });
      if (path.endsWith("/herdr/sessions")) return json({ sessions: [], blocked: [], live: true });
      if (path.endsWith("/workspace-board")) return json({ enabled: false, can_write: true });
      if (path.endsWith("/agents-display")) return json({ sort_by_activity: true, use_herdr_tab_name: false });
      if (path.endsWith("/turn-changes-shown")) return json({ shown: true, can_write: true });
      return json({});
    }));

    // 1. Standalone AgentSettings shows the alert for its matching agent default launcher.
    await act(async () => root.render(<AgentSettings agent="claude" />));
    await flush();
    expect(host.querySelectorAll('[data-testid="default-launcher-health-note"]')).toHaveLength(1);

    // 2. AgentsPage shows exactly one alert banner at top (not duplicated inside AgentSettings) and switches cleanly.
    act(() => root.unmount());
    root = createRoot(host);
    await act(async () => root.render(<AgentsPage section="claude" />));
    await flush();
    expect(host.querySelectorAll('[data-testid="default-launcher-health-note"]')).toHaveLength(1);
    const btn = host.querySelector<HTMLButtonElement>('[data-testid="switch-default-launcher-btn"]')!;
    await act(async () => btn.click());
    await flush();
    expect(host.querySelector('[data-testid="default-launcher-health-note"]')).toBeNull();
  });
});
