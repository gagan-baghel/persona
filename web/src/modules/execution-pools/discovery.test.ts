import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../lib/api";
import type { ExecutionCatalog } from "../../lib/execution";

const launcherModelsMock = vi.hoisted(() => vi.fn());
vi.mock("../../lib/launcher-models", async (orig) => ({
  ...(await orig<typeof import("../../lib/launcher-models")>()),
  launcherModels: launcherModelsMock,
}));

import {
  ALL_MACHINES_SCOPE,
  clampPullMachineScope,
  classifyPoolModelFetchError,
  defaultPullMachineForTool,
  discoverNativeModels,
  effortsForRoute,
  foldChannelModels,
  localModelsCacheKey,
  nativeMachinesForTool,
  resolveConcreteModelForEffort,
  resolveRouteModelCatalog,
  splitNativeModelsList,
} from "./discovery";

beforeEach(() => {
  launcherModelsMock.mockReset();
});

describe("execution-pools discovery helpers", () => {
  it("folds effort-suffixed variants into one base option and resolves concrete IDs by effort", () => {
    const folded = foldChannelModels([
      { canonical: "gemini-4-neon-low", name: "Gemini 4 Neon (low)" },
      { canonical: "gemini-4-neon-medium", name: "Gemini 4 Neon (medium)" },
      { canonical: "gemini-4-neon-high", name: "Gemini 4 Neon (high)" },
      { canonical: "gemini-4-neon-xhigh", name: "Gemini 4 Neon (xhigh)" },
      { canonical: "claude-opus-5-5", name: "Claude Opus 5.5", efforts: ["low", "high"] },
    ]);

    expect(folded).toHaveLength(2);
    const neon = folded[0]!;
    expect(neon.id).toBe("gemini-4-neon");
    expect(neon.efforts).toEqual(["low", "medium", "high", "xhigh"]);
    expect(neon.variants).toEqual({
      low: "gemini-4-neon-low",
      medium: "gemini-4-neon-medium",
      high: "gemini-4-neon-high",
      xhigh: "gemini-4-neon-xhigh",
    });

    expect(resolveConcreteModelForEffort(neon, "xhigh")).toBe("gemini-4-neon-xhigh");
    expect(resolveConcreteModelForEffort(neon, "max")).toBe("gemini-4-neon-xhigh");
    expect(resolveConcreteModelForEffort(neon, "")).toBe("gemini-4-neon-medium");
    expect(effortsForRoute("gemini-4-neon-high", folded, "agy")).toEqual(["", "low", "medium", "high", "xhigh"]);
  });

  it("isolates slash-namespaced CLI gateway aliases from native models", () => {
    const split = splitNativeModelsList([
      { canonical: "claude-sonnet-4-5", name: "Claude Sonnet 4.5" },
      { canonical: "super-relay/claude-opus-4", name: "Claude Opus · Super Relay" },
      { canonical: "group/fast", name: "Fast" },
    ]);
    expect(split.native.map((m) => m.canonical)).toEqual(["claude-sonnet-4-5"]);
    expect(split.gateway.map((m) => m.canonical)).toEqual(["super-relay/claude-opus-4", "group/fast"]);
  });

  it("scopes per-machine native models strictly to the selected machine and preserves machine groups", () => {
    const catalog = resolveRouteModelCatalog(
      { mode: "local", runtime: "agy", channel: "native:agy" },
      {
        runtimes: [{ runtime: "agy" }],
        channels: [
          {
            name: "native:agy",
            kind: "native",
            runtime: "agy",
            models: [{ canonical: "stale-merged-model" }],
          },
        ],
        machines: [],
        aliases: [],
      } as unknown as ExecutionCatalog,
      {
        [localModelsCacheKey("agy", "m1")]: {
          models: [{ canonical: "gemini-4-neon-low" }, { canonical: "gemini-4-neon-high" }],
          gatewayModels: [{ canonical: "relay/custom" }],
          machines: ["m1"],
          machineGroups: [
            {
              machine_id: "m1",
              machine_name: "Office Mac",
              launcher: "agy",
              source: "native+cli_gateway",
              models: [{ canonical: "gemini-4-neon-low" }, { canonical: "gemini-4-neon-high" }],
              gateway_models: [{ canonical: "relay/custom" }],
            },
          ],
        },
      },
      {},
      "m1",
    );

    expect(catalog.live).toBe(true);
    expect(catalog.models).toEqual(["gemini-4-neon-low", "gemini-4-neon-high"]);
    expect(catalog.options.map((o) => o.id)).toEqual(["gemini-4-neon"]);
    expect(catalog.gatewayOptions.map((o) => o.id)).toEqual(["relay/custom"]);
    expect(catalog.machineGroups).toHaveLength(1);
    expect(catalog.machineGroups[0]!.machineName).toBe("Office Mac");

    // Unfetched single machine must not fall back to the merged catalog.
    const unfetched = resolveRouteModelCatalog(
      { mode: "local", runtime: "agy", channel: "native:agy" },
      {
        runtimes: [{ runtime: "agy" }],
        channels: [{ name: "native:agy", kind: "native", runtime: "agy", models: [{ canonical: "stale-merged-model" }] }],
        machines: [],
        aliases: [],
      } as unknown as ExecutionCatalog,
      {},
      {},
      "m2",
    );
    expect(unfetched.live).toBe(false);
    expect(unfetched.models).toEqual([]);

    // All-machines scope falls back to catalog when not yet refreshed.
    const allScope = resolveRouteModelCatalog(
      { mode: "local", runtime: "agy", channel: "native:agy" },
      {
        runtimes: [{ runtime: "agy" }],
        channels: [{ name: "native:agy", kind: "native", runtime: "agy", models: [{ canonical: "cached-model" }] }],
        machines: [],
        aliases: [],
      } as unknown as ExecutionCatalog,
      {},
      {},
      ALL_MACHINES_SCOPE,
    );
    expect(allScope.live).toBe(true);
    expect(allScope.models).toEqual(["cached-model"]);
  });

  it("picks the hub-local machine by kind by default for native pull when online", () => {
    const execCatalog = {
      runtimes: [],
      channels: [],
      machines: [
        { machine: "m2", name: "Remote Box", online: true, channels: ["native:claude"] },
        { machine: "hub-mac", name: "This Mac", online: true, channels: ["native:claude"] },
        { machine: "m3", name: "Offline Box", online: false, channels: ["native:claude"] },
      ],
      aliases: [],
    } as unknown as ExecutionCatalog;

    const storeMachines = [
      { id: "m2", name: "Remote Box", online: true, kind: "remote" },
      { id: "hub-mac", name: "This Mac", online: true, kind: "local" },
      { id: "m3", name: "Offline Box", online: false, kind: "remote" },
    ];

    const opts = nativeMachinesForTool(execCatalog, storeMachines, "claude");
    expect(opts.map((m) => m.id)).toEqual(["m2", "hub-mac"]);
    expect(opts.find((m) => m.id === "hub-mac")?.kind).toBe("local");
    expect(defaultPullMachineForTool(execCatalog, storeMachines, "claude")).toBe("hub-mac");

    // Stale machine scope re-clamps to the default eligible machine instead of targeting an ineligible id.
    expect(clampPullMachineScope("m3", opts, "hub-mac")).toBe("hub-mac");
    expect(clampPullMachineScope("m2", opts, "hub-mac")).toBe("m2");
    expect(clampPullMachineScope(ALL_MACHINES_SCOPE, opts, "hub-mac")).toBe(ALL_MACHINES_SCOPE);
    expect(clampPullMachineScope(ALL_MACHINES_SCOPE, [{ id: "hub-mac" }], "hub-mac")).toBe("hub-mac");
  });

  it("classifies quota, offline, auth, and gateway fetch errors", () => {
    expect(classifyPoolModelFetchError(new ApiError(429, "rate limit exceeded", { code: "quota_exhausted" })).kind).toBe("quota_exhausted");
    expect(classifyPoolModelFetchError(new ApiError(503, "all computers offline", { code: "node_offline" })).kind).toBe("node_offline");
    expect(classifyPoolModelFetchError(new ApiError(401, "login required", { code: "not_logged_in" })).kind).toBe("native_auth_or_empty");
    expect(classifyPoolModelFetchError(new ApiError(502, "upstream timeout", { code: "upstream_error" })).kind).toBe("gateway_error");
  });

  it("stops discoverNativeModels immediately on AbortSignal without querying later machines or returning partial results", async () => {
    const preAborted = new AbortController();
    preAborted.abort(new DOMException("aborted", "AbortError"));
    await expect(
      discoverNativeModels("claude", {
        machines: [{ id: "m1" }, { id: "m2" }],
        signal: preAborted.signal,
      }),
    ).rejects.toThrow();
    expect(launcherModelsMock).not.toHaveBeenCalled();

    const ac = new AbortController();
    launcherModelsMock.mockImplementation(async (machineId: string) => {
      if (machineId === "m1") return { models: [{ id: "claude-opus-4" }] };
      if (machineId === "m2") {
        ac.abort(new DOMException("aborted", "AbortError"));
        throw new DOMException("aborted", "AbortError");
      }
      return { models: [{ id: "claude-sonnet-4" }] };
    });

    await expect(
      discoverNativeModels("claude", {
        machines: [{ id: "m1" }, { id: "m2" }, { id: "m3" }],
        signal: ac.signal,
      }),
    ).rejects.toThrow();

    expect(launcherModelsMock.mock.calls.map(([id]) => id)).toEqual(["m1", "m2"]);
  });
});
