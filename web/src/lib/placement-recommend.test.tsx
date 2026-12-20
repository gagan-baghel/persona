// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../i18n";
import {
  buildPlacementRecommendRequest,
  buildTaskRecommendRequest,
  formatCompactBytes,
  formatRecommendationSummary,
  isTaskMachineLocal,
  parsePlacementRecommendResponse,
  rankMachinesByRecommendation,
  resolveAutoMachineName,
  taskWorkspaceMode,
  usePlacementRecommend,
  usePlanPlacementRecommendations,
  type PlacementLoadState,
} from "./placement-recommend";
import type { PlacementRecommendRequest, PlacementRecommendResponse } from "./machine-resources";
import type { PlanTask, PlanTaskEdit } from "./feed";
import { setToken } from "./api";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

beforeAll(() => initI18n("en"));

describe("placement-recommend pure helpers", () => {
  it("builds strict PlacementRecommendRequest payloads without unknown or invalid fields", () => {
    const raw = {
      plan_id: " plan-1 ",
      task_index: 2,
      os: " darwin ",
      capabilities: [" gpu ", "gpu", "", ...Array.from({ length: 20 }, (_, i) => `cap-${i}`)],
      require_hub: true,
      candidate_machines: [" m1 ", "m1", ...Array.from({ length: 40 }, (_, i) => `c-${i}`)],
      required_clis: [" go>=1.24 ", "go>=1.24", "", ...Array.from({ length: 20 }, (_, i) => `cli-${i}`)],
      required_repo_origin: " github.com/nwverse/persona ",
      required_egress_class: " us-direct ",
      required_skill_fingerprint: " s1-abc123 ",
      launcher: " claude ",
      tier: " fast ",
      host: " computer-a ",
      pool: " pool-a ",
      cwd: " /work/app ",
      workspace_mode: "new",
      check_cwd: true,
      unknown_field: "must-not-leak",
    } as PlacementRecommendRequest & { unknown_field: string };

    const built = buildPlacementRecommendRequest(raw);
    expect(built).not.toHaveProperty("unknown_field");
    expect(built.plan_id).toBe("plan-1");
    expect(built.task_index).toBe(2);
    expect(built.os).toBe("darwin");
    expect(built.capabilities).toHaveLength(16);
    expect(built.capabilities?.[0]).toBe("gpu");
    expect(built.require_hub).toBe(true);
    expect(built.candidate_machines).toHaveLength(32);
    expect(built.required_clis).toHaveLength(16);
    expect(built.required_clis?.[0]).toBe("go>=1.24");
    expect(built.required_repo_origin).toBe("github.com/nwverse/persona");
    expect(built.required_egress_class).toBe("us-direct");
    expect(built.required_skill_fingerprint).toBe("s1-abc123");
    expect(built.launcher).toBe("claude");
    expect(built.tier).toBe("fast");
    expect(built.host).toBe("computer-a");
    expect(built.pool).toBe("pool-a");
    expect(built.cwd).toBe("/work/app");
    expect(built.workspace_mode).toBe("new");
    expect(built.check_cwd).toBe(true);

    const stripped = buildPlacementRecommendRequest({
      task_index: -1,
      workspace_mode: "bogus",
      cwd: "   ",
      check_cwd: true,
      require_hub: false,
      required_clis: ["", "   "],
      required_repo_origin: "   ",
      required_egress_class: "",
      required_skill_fingerprint: "  ",
    });
    expect(stripped).toEqual({});
  });

  it("extracts workspace modes and mirrors server MachineLocalWorkspace rules", () => {
    expect(taskWorkspaceMode("new")).toBe("new");
    expect(taskWorkspaceMode("none")).toBe("none");
    expect(taskWorkspaceMode("scratch")).toBe("scratch");
    expect(taskWorkspaceMode({ new: { branch: "feat/x" } })).toBe("new");
    expect(taskWorkspaceMode({ existing: "/work/a" })).toBe("existing");
    expect(taskWorkspaceMode({ backend: { operation_id: "op-1" } })).toBe("backend");
    expect(taskWorkspaceMode({ container: { operation_id: "op-2" } })).toBe("container");
    expect(taskWorkspaceMode({ mode: "space", space: "s1" })).toBe("space");
    expect(taskWorkspaceMode("unknown")).toBe("");

    expect(isTaskMachineLocal({ workspace: "new" })).toBe(false);
    expect(isTaskMachineLocal({ workspace: "none" })).toBe(false);
    expect(isTaskMachineLocal({ workspace: { existing: "/work/a" }, workspace_inferred: true })).toBe(false);
    expect(isTaskMachineLocal({ workspace: { existing: "/work/a" }, workspace_inferred: false })).toBe(true);
    expect(isTaskMachineLocal({ workspace: { backend: { operation_id: "op-1" } } as unknown as PlanTask["workspace"] })).toBe(true);
    expect(isTaskMachineLocal({ workspace: { container: { operation_id: "op-2" } } as unknown as PlanTask["workspace"] })).toBe(true);
    expect(isTaskMachineLocal({ workspace: { mode: "space", space: "sp" } as unknown as PlanTask["workspace"] })).toBe(true);
    expect(isTaskMachineLocal({ workspace_resolved: { machine: "m1", path: "/wt/1", created: true } })).toBe(true);
    expect(isTaskMachineLocal({ workspace_resolved: { machine: "m1", path: "/wt/1", reused: true } })).toBe(true);
  });

  it("builds task requests from PlanTask including placement constraints", () => {
    const req = buildTaskRecommendRequest("p-1", 0, {
      cwd: "/repo/app",
      launcher: "codex",
      tier: "pro",
      host: "computer-b",
      pool: "gpu",
      workspace: { existing: "/repo/app" },
      placement_constraints: {
        os: "linux",
        capabilities: ["docker"],
        require_hub: true,
        candidate_machines: ["m1", "m2"],
        required_clis: [" go>=1.24 ", "swift>=6.0", "go>=1.24"],
        required_repo_origin: " github.com/nwverse/persona ",
        required_egress_class: " us-direct ",
        required_skill_fingerprint: " s1-deadbeef ",
      },
    });
    expect(req).toEqual({
      plan_id: "p-1",
      task_index: 0,
      os: "linux",
      capabilities: ["docker"],
      require_hub: true,
      candidate_machines: ["m1", "m2"],
      required_clis: ["go>=1.24", "swift>=6.0"],
      required_repo_origin: "github.com/nwverse/persona",
      required_egress_class: "us-direct",
      required_skill_fingerprint: "s1-deadbeef",
      launcher: "codex",
      tier: "pro",
      host: "computer-b",
      pool: "gpu",
      cwd: "/repo/app",
      workspace_mode: "existing",
      check_cwd: true,
    });

    const withoutManifest = buildTaskRecommendRequest("p-2", 1, {
      cwd: "/repo/app",
      placement_constraints: {
        os: "linux",
        required_clis: [" "],
        required_repo_origin: "",
      },
    });
    expect(withoutManifest).not.toHaveProperty("required_clis");
    expect(withoutManifest).not.toHaveProperty("required_repo_origin");
    expect(withoutManifest).not.toHaveProperty("required_egress_class");
    expect(withoutManifest).not.toHaveProperty("required_skill_fingerprint");
  });

  it("validates recommendation and dispatch payloads and rejects unsupported older shapes", () => {
    expect(parsePlacementRecommendResponse({})).toBeNull();
    expect(parsePlacementRecommendResponse(null)).toBeNull();

    const parsedRec = parsePlacementRecommendResponse({
      auto_machine_id: "computer-c",
      auto_machine_name: "Computer C",
      auto_reason: "auto-selected: 24 GiB free RAM",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [
        { machine_id: "computer-c", name: "Computer C", eligible: true, rank: 1, summary: "24 GiB free RAM" },
      ],
    });
    expect(parsedRec?.auto_machine_id).toBe("computer-c");
    expect(parsedRec?.recommendations).toHaveLength(1);
  });

  it("ranks machines eligible-first by rank, then ineligible, then unlisted store machines", () => {
    const machines = [
      { id: "m-unlisted", name: "Unlisted" },
      { id: "m-bad", name: "Busy" },
      { id: "m-second", name: "Second" },
      { id: "m-first", name: "First" },
    ];
    const ranked = rankMachinesByRecommendation(machines, [
      { machine_id: "m-second", name: "Second", eligible: true, rank: 2, summary: "8 GiB free" },
      { machine_id: "m-bad", name: "Busy", eligible: false, summary: "low memory" },
      { machine_id: "m-first", name: "First", eligible: true, rank: 1, summary: "32 GiB free" },
    ]);
    expect(ranked.map((m) => m.id)).toEqual(["m-first", "m-second", "m-bad", "m-unlisted"]);
  });

  it("resolves auto machine name and formats compact headroom fallbacks", () => {
    expect(resolveAutoMachineName("m1", "FromAPI", [], [])).toBe("FromAPI");
    expect(resolveAutoMachineName("m1", "", [{ machine_id: "m1", name: "FromRec", eligible: true, summary: "" }], [])).toBe("FromRec");
    expect(resolveAutoMachineName("m1", "", [], [{ id: "m1", name: "FromStore" }])).toBe("FromStore");
    expect(resolveAutoMachineName("m1", "", [], [])).toBe("m1");

    expect(formatCompactBytes(24 * 1024 ** 3)).toBe("24 GiB");
    expect(formatCompactBytes(2.5 * 1024 ** 3)).toBe("2.5 GiB");
    expect(formatCompactBytes(512 * 1024 ** 2)).toBe("512 MiB");

    expect(formatRecommendationSummary({
      machine_id: "m1",
      name: "Box",
      eligible: true,
      summary: "",
      headroom: { memory_available_bytes: 16 * 1024 ** 3, working_agents: 1, in_flight_claims: 1, load_1m: 1.5, cores: 8 },
    })).toBe([
      t("assistant-tasks.placement_headroom_memory", { free: "16 GiB" }),
      t("assistant-tasks.placement_headroom_active", { count: 2 }),
      t("assistant-tasks.placement_headroom_load", { load: "1.5", cores: 8 }),
    ].join(t("assistant-tasks.list_separator")));

    expect(formatRecommendationSummary({
      machine_id: "m2",
      name: "Busy",
      eligible: false,
      summary: "",
      exclusions: [{ key: "low_mem", reason: "RAM below 4 GiB" }],
    })).toBe("RAM below 4 GiB");
  });
});

describe("usePlacementRecommend and usePlanPlacementRecommendations hooks", () => {
  let host: HTMLDivElement;
  let root: Root;

  const flush = async () => {
    for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
  };

  beforeEach(() => {
    localStorage.clear();
    setToken("owner-a");
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    host.remove();
    setToken("");
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("fences ABA out-of-order responses and aborts earlier requests on input change", async () => {
    const pending: { body: PlacementRecommendRequest; signal?: AbortSignal | null; resolve: (r: Response) => void }[] = [];
    vi.stubGlobal("fetch", vi.fn((_input: RequestInfo | URL, init?: RequestInit) =>
      new Promise<Response>((resolve) => {
        pending.push({ body: JSON.parse(String(init?.body ?? "{}")), signal: init?.signal, resolve });
      })));

    let latest!: PlacementLoadState<PlacementRecommendResponse>;
    function Harness({ cwd }: { cwd: string }) {
      latest = usePlacementRecommend({ plan_id: "p1", task_index: 0, cwd, check_cwd: true });
      return null;
    }

    await act(async () => root.render(<Harness cwd="/work/a" />));
    expect(latest.status).toBe("loading");
    expect(pending).toHaveLength(1);

    await act(async () => root.render(<Harness cwd="/work/b" />));
    expect(pending).toHaveLength(2);
    expect(pending[0].signal?.aborted).toBe(true);

    // Resolve newer request B first, then resolve stale request A last.
    await act(async () => pending[1].resolve(json({
      auto_machine_id: "computer-d",
      auto_machine_name: "Computer D",
      auto_reason: "B headroom",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [{ machine_id: "computer-d", name: "Computer D", eligible: true, rank: 1, summary: "B headroom" }],
    })));
    await flush();
    expect(latest.status).toBe("ready");
    expect(latest.data?.auto_machine_id).toBe("computer-d");

    await act(async () => pending[0].resolve(json({
      auto_machine_id: "stale-a",
      auto_machine_name: "Stale A",
      auto_reason: "A headroom",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [{ machine_id: "stale-a", name: "Stale A", eligible: true, rank: 1, summary: "A headroom" }],
    })));
    await flush();
    expect(latest.status).toBe("ready");
    expect(latest.data?.auto_machine_id).toBe("computer-d");
  });

  it("fences a late response across a credential switch", async () => {
    const pending: { signal?: AbortSignal | null; resolve: (r: Response) => void }[] = [];
    vi.stubGlobal("fetch", vi.fn((_input: RequestInfo | URL, init?: RequestInit) =>
      new Promise<Response>((resolve) => pending.push({ signal: init?.signal, resolve }))));
    let latest!: PlacementLoadState<PlacementRecommendResponse>;
    function Harness() {
      latest = usePlacementRecommend({ plan_id: "p1", task_index: 0 });
      return null;
    }
    const response = (id: string) => json({
      auto_machine_id: id,
      auto_machine_name: id,
      auto_reason: "",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [],
    });

    await act(async () => root.render(<Harness />));
    expect(pending).toHaveLength(1);
    await act(async () => setToken("owner-b"));
    expect(pending).toHaveLength(2);
    expect(pending[0].signal?.aborted).toBe(true);

    await act(async () => pending[0].resolve(response("stale")));
    await flush();
    expect(latest.status).toBe("loading");
    expect(latest.data).toBeNull();

    await act(async () => pending[1].resolve(response("fresh")));
    await flush();
    expect(latest.status).toBe("ready");
    expect(latest.data?.auto_machine_id).toBe("fresh");
  });

  it("clears a pending plan-editor debounce on unmount", async () => {
    vi.useFakeTimers();
    const calls: { cwd: string; signal?: AbortSignal | null }[] = [];
    vi.stubGlobal("fetch", vi.fn((_input: RequestInfo | URL, init?: RequestInit) => {
      const body = JSON.parse(String(init?.body ?? "{}"));
      calls.push({ cwd: body.cwd, signal: init?.signal });
      return Promise.resolve(json({
        auto_machine_id: "m1",
        auto_machine_name: "Machine",
        auto_reason: "",
        hub_fallback: false,
        pinned_local: false,
        pinned_reason: "",
        recommendations: [],
      }));
    }));
    const original: PlanTask[] = [{ title: "Task", prompt: "Work", machine: "", cwd: "/work/a" }];
    const edit = (cwd: string): PlanTaskEdit[] => [{ title: "Task", prompt: "Work", machine: "", cwd, model: "", permission: "default", ultracode: false }];
    let latest!: Record<number, PlacementLoadState<PlacementRecommendResponse>>;
    function Harness({ cwd }: { cwd: string }) {
      latest = usePlanPlacementRecommendations("p1", edit(cwd), original, { debounceMs: 200 });
      return null;
    }

    await act(async () => root.render(<Harness cwd="/work/a" />));
    await flush();
    expect(calls).toHaveLength(1);
    expect(latest[0].status).toBe("ready");

    await act(async () => root.render(<Harness cwd="/work/b" />));
    expect(latest[0].status).toBe("loading");
    expect(calls).toHaveLength(1);
    expect(calls[0].signal?.aborted).toBe(true);

    await act(async () => root.unmount());
    await act(async () => { vi.advanceTimersByTime(500); });
    expect(calls).toHaveLength(1);
  });

  it("forwards manifest placement constraints in plan-editor POST /placement/recommend requests and invalidates cache when they change", async () => {
    const pending: { body: PlacementRecommendRequest; resolve: (r: Response) => void }[] = [];
    vi.stubGlobal("fetch", vi.fn((_input: RequestInfo | URL, init?: RequestInit) => {
      const body = JSON.parse(String(init?.body ?? "{}")) as PlacementRecommendRequest;
      return new Promise<Response>((resolve) => pending.push({ body, resolve }));
    }));
    const mkResp = (id: string) => json({
      auto_machine_id: id,
      auto_machine_name: id,
      auto_reason: "",
      hub_fallback: false,
      pinned_local: false,
      pinned_reason: "",
      recommendations: [],
    });
    const edits: PlanTaskEdit[] = [{ title: "Build", prompt: "Build iOS", machine: "", cwd: "/work/app", model: "", permission: "default", ultracode: false }];
    let latest!: Record<number, PlacementLoadState<PlacementRecommendResponse>>;
    function Harness({ constraints }: { constraints: PlanTask["placement_constraints"] }) {
      const original: PlanTask[] = [{
        title: "Build",
        prompt: "Build iOS",
        machine: "",
        cwd: "/work/app",
        placement_constraints: constraints,
      }];
      latest = usePlanPlacementRecommendations("p-manifest", edits, original, { debounceMs: 0 });
      return null;
    }

    await act(async () => root.render(<Harness constraints={{
      required_clis: ["swift>=6.0"],
      required_repo_origin: "github.com/nwverse/persona",
      required_egress_class: "us-direct",
      required_skill_fingerprint: "s1-abc123",
    }} />));
    await flush();
    expect(pending).toHaveLength(1);
    expect(pending[0].body).toMatchObject({
      plan_id: "p-manifest",
      task_index: 0,
      cwd: "/work/app",
      required_clis: ["swift>=6.0"],
      required_repo_origin: "github.com/nwverse/persona",
      required_egress_class: "us-direct",
      required_skill_fingerprint: "s1-abc123",
    });

    await act(async () => pending[0].resolve(mkResp("mac-1")));
    await flush();
    expect(latest[0].status).toBe("ready");
    expect(latest[0].data?.auto_machine_id).toBe("mac-1");

    // Updating manifest constraints must invalidate cached recommendation, issue a 2nd POST,
    // and never display stale data while loading.
    await act(async () => root.render(<Harness constraints={{
      required_clis: ["go>=1.27"],
      required_repo_origin: "github.com/nwverse/persona-core",
      required_egress_class: "cn-office",
      required_skill_fingerprint: "s1-def456",
    }} />));
    expect(latest[0].status).toBe("loading");
    expect(latest[0].data).toBeNull();
    await flush();
    expect(pending).toHaveLength(2);
    expect(pending[1].body).toMatchObject({
      plan_id: "p-manifest",
      task_index: 0,
      cwd: "/work/app",
      required_clis: ["go>=1.27"],
      required_repo_origin: "github.com/nwverse/persona-core",
      required_egress_class: "cn-office",
      required_skill_fingerprint: "s1-def456",
    });

    await act(async () => pending[1].resolve(mkResp("linux-2")));
    await flush();
    expect(latest[0].status).toBe("ready");
    expect(latest[0].data?.auto_machine_id).toBe("linux-2");
  });
});
