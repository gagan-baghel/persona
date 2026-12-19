// The four independent dimensions(four-dimension picker, lib/route-axes.ts): gateways and managed launchers never become engines,
// one gateway serving several runtimes is one channel, and choices that don't fit grey out with a reason instead of
// disappearing.
import { describe, expect, it } from "vitest";
import { t } from "../i18n";
import { axisChoices, effortChoicesFor, NATIVE_CHANNEL, pairSource, routeAxes, routeWords, runtimeName, sourceFor, sourceRuntime, type AxisSource } from "./route-axes";

// What a typical computer's launcher list looks like: native runtimes mixed with gateway launchers.
const sources: AxisSource[] = [
  { id: "claude", name: "Claude Code", engine: "claude" },
  { id: "codex", name: "Codex", engine: "codex" },
  { id: "agy", name: "Antigravity CLI", engine: "agy" },
  { id: "relaygate", name: "relaygate", engine: "claude" },
  { id: "relaygate_api", name: "relaygate_api", engine: "claude" },
  { id: "relaygate-codex", name: "RelayGate Codex", engine: "codex" },
  { id: "relaygate-agy", name: "Antigravity (RelayGate)", engine: "agy" },
];

const GATEWAY_NAMES = ["relaygate", "relaygate_api", "RelayGate Codex", "Antigravity (RelayGate)"];

describe("routeAxes", () => {
  it("lists only real runtimes as engines, never a gateway or launcher name", () => {
    const axes = routeAxes(sources);
    expect(axes.runtimes.map((r) => r.id)).toEqual(["claude", "codex", "agy"]);
    for (const r of axes.runtimes) {
      for (const g of GATEWAY_NAMES) expect(r.label.toLowerCase()).not.toBe(g.toLowerCase());
      expect(r.label.toLowerCase()).not.toContain("relaygate");
    }
  });

  it("puts every gateway in the channel column, one RelayGate for all its runtimes", () => {
    const axes = routeAxes(sources);
    const labels = axes.channels.map((c) => c.label);
    expect(labels[0]).toBe("原生登录");
    const aster = axes.channels.find((c) => c.label.toLowerCase() === "relaygate");
    expect(aster?.runtimes.sort()).toEqual(["agy", "claude", "codex"]);
    // a direct API launcher is its own channel, labelled as one, never a second "relaygate"
    expect(labels).toContain("RelayGate（直接 API）");
    const native = axes.channels.find((c) => c.id === NATIVE_CHANNEL);
    expect(native?.runtimes).toEqual(["claude", "codex", "agy"]);
  });

  it("uses a hub-declared route's runtime and folds its channel name to the gateway", () => {
    const axes = routeAxes([{ id: "execution:relaygate:codex", name: "RelayGate · Codex", runtime: "codex", channel: "relaygate" }]);
    expect(axes.runtimes.map((r) => r.id)).toEqual(["codex"]);
    expect(axes.channels.map((c) => c.label)).toEqual(["RelayGate"]);
  });

  it("never offers an external tool that isn't in the hub's (opted-in) list", () => {
    const axes = routeAxes(sources);
    expect(axes.runtimes.map((r) => r.id)).not.toContain("dsh");
    expect(axes.runtimes.map((r) => r.id)).not.toContain("pi");
    // once the hub lists an opted-in runtime it is an engine of its own, not a channel
    const opted = routeAxes([...sources, { id: "dsh", name: "dsh", engine: "dsh" }]);
    expect(opted.runtimes.map((r) => r.id)).toContain("dsh");
  });
});

describe("axisChoices", () => {
  it("greys a channel the chosen engine has no route on, with which engines it serves", () => {
    const axes = routeAxes(sources);
    const { channels } = axisChoices(axes, { runtime: "codex", channel: NATIVE_CHANNEL });
    const api = channels.find((c) => c.label === "RelayGate（直接 API）");
    expect(api?.disabled).toBe(true);
    expect(api?.reason).toContain("当前引擎不支持此渠道");
    expect(api?.reason).toContain("Claude Code");
    expect(channels.find((c) => c.id === NATIVE_CHANNEL)?.disabled).toBeFalsy();
  });

  it("keeps engines selectable but says when the current channel doesn't serve them", () => {
    const axes = routeAxes(sources);
    const api = axes.entries.find((e) => e.id === "relaygate_api")!;
    const { runtimes } = axisChoices(axes, { runtime: "claude", channel: api.channel });
    const codex = runtimes.find((r) => r.id === "codex");
    expect(codex?.disabled).toBeFalsy();
    expect(codex?.reason).toBeTruthy();
  });

  it("greys an engine or channel whose every route can't start here, with that reason", () => {
    const axes = routeAxes([{ id: "claude", name: "Claude Code", engine: "claude" }, { id: "codex", name: "Codex", engine: "codex", unavailable: "未登录" }]);
    const { runtimes } = axisChoices(axes, {});
    expect(runtimes.find((r) => r.id === "codex")).toMatchObject({ muted: true, reason: "未登录" });
  });
});

describe("linkage", () => {
  it("an engine moves to its route on the current channel, else its native sign-in", () => {
    const axes = routeAxes(sources);
    const aster = axes.entries.find((e) => e.id === "relaygate")!.channel;
    expect(sourceFor(axes, "codex", aster)).toBe("relaygate-codex");
    expect(sourceFor(axes, "codex", "gw:nowhere")).toBe("codex");
    expect(routeWords(axes, "relaygate-codex")).toBe("Codex · RelayGate");
  });

  it("greys efforts the model does not take", () => {
    const out = effortChoicesFor(["low", "medium", "high", "xhigh"], ["low", "high"]);
    expect(out.filter((e) => e.disabled).map((e) => e.id)).toEqual(["medium", "xhigh"]);
    expect(out.find((e) => e.id === "medium")?.reason).toBe("此模型不支持该强度");
  });
});

// The shape a Hub contract response uses (synthetic names): each runtime's own sign-in, one gateway's CLI launchers, its direct API
// launcher under the same display name, and the execution catalog's `execution:<channel>:<runtime>` routes for the same
// gateway, Oh My Pi among them.
const live: AxisSource[] = [
  { id: "claude", name: "Claude Code", engine: "claude" },
  { id: "codex", name: "Codex", engine: "codex" },
  { id: "agy", name: "Antigravity", engine: "agy" },
  { id: "omp", name: "Oh My Pi", engine: "omp" },
  { id: "relaygate", name: "RelayGate", engine: "claude" },
  { id: "relaygate_api", name: "RelayGate", engine: "claude" },
  { id: "relaygate-codex", name: "RelayGate Codex", engine: "codex" },
  { id: "execution:relaygate:claude", name: "RelayGate · Claude Code", engine: "claude", runtime: "claude", channel: "relaygate" },
  { id: "execution:relaygate:codex", name: "RelayGate · Codex", engine: "codex", runtime: "codex", channel: "relaygate" },
  { id: "execution:relaygate:agy", name: "RelayGate · Antigravity", engine: "agy", runtime: "agy", channel: "relaygate" },
  { id: "execution:relaygate:omp", name: "RelayGate · Oh My Pi", engine: "omp", runtime: "omp", channel: "relaygate" },
];

describe("live data: launchers, hub routes and a direct API together", () => {
  it("keeps three channels: the native sign-in, the gateway and its direct API, never one per route", () => {
    const axes = routeAxes(live);
    expect(axes.channels.map((c) => c.label)).toEqual(["原生登录", "RelayGate", "RelayGate（直接 API）"]);
    expect(axes.channels.some((c) => c.id.startsWith("gw:execution"))).toBe(false);
    expect(axes.channels.some((c) => /Claude Code|Codex|Antigravity|Oh My Pi/.test(c.label))).toBe(false);
    expect(axes.channels.find((c) => c.label === "RelayGate")?.runtimes.sort()).toEqual(["agy", "claude", "codex", "omp"]);
    expect(axes.runtimes.map((r) => r.id)).toEqual(["claude", "codex", "agy", "omp"]);
  });

  it("chooses the launcher over the hub's route for the same engine and channel, and the route where no launcher is", () => {
    const axes = routeAxes(live);
    const gw = axes.entries.find((e) => e.id === "relaygate")!.channel;
    expect(axes.entries.find((e) => e.id === "execution:relaygate:claude")).toMatchObject({ channel: gw, alias: true });
    expect(sourceFor(axes, "claude", gw)).toBe("relaygate");
    expect(sourceFor(axes, "codex", gw)).toBe("relaygate-codex");
    expect(pairSource(axes, "codex", gw)).toBe("relaygate-codex");
    expect(sourceFor(axes, "omp", gw)).toBe("execution:relaygate:omp");
    expect(sourceFor(axes, "agy", gw)).toBe("execution:relaygate:agy");
    // the route stays a valid side: it maps to the same options
    expect(routeWords(axes, "execution:relaygate:claude")).toBe("Claude Code · RelayGate");
  });

  it("keeps the launcher even when the route comes first, and the route when the launcher can't start", () => {
    const first = routeAxes([live[7], live[4]]);
    expect(sourceFor(first, "claude", first.entries[0].channel)).toBe("relaygate");
    const off = routeAxes([{ ...live[4], unavailable: "未登录" }, live[7]]);
    expect(sourceFor(off, "claude", off.entries[0].channel)).toBe("execution:relaygate:claude");
  });

  it("strips Oh My Pi from a gateway's name like every other runtime", () => {
    const axes = routeAxes([{ id: "relaygate-omp", name: "RelayGate Oh My Pi", engine: "omp" }, { id: "relaygate-codex", name: "RelayGate Codex", engine: "codex" }]);
    expect(axes.channels.map((c) => c.label)).toEqual(["RelayGate"]);
    expect(axes.channels.map((c) => c.id)).toEqual(["gw:relaygate"]);
    expect(routeAxes([{ id: "relay-for-omp", name: "OMP (RelayGate)", engine: "omp" }]).channels.map((c) => c.id)).toEqual(["gw:relaygate"]);
    // Oh My Pi's launcher named runtime first and the hub's route named gateway first are one channel, not two
    const both = routeAxes([
      { id: "relaygate-pi", name: "Oh My Pi · RelayGate", engine: "omp" },
      { id: "execution:relaygate:omp", name: "RelayGate · Oh My Pi", engine: "omp", runtime: "omp", channel: "relaygate" },
    ]);
    expect(both.channels.map((c) => [c.id, c.label])).toEqual([["gw:relaygate", "RelayGate"]]);
    expect(sourceFor(both, "omp", "gw:relaygate")).toBe("relaygate-pi");
  });

  it("marks a declared direct API without the naming convention, and tells same-named launchers apart", () => {
    const axes = routeAxes([
      { id: "relaygate", name: "RelayGate", engine: "claude" },
      { id: "gateway-direct", name: "RelayGate", engine: "claude", direct: true },
      { id: "relaygate-2", name: "RelayGate", engine: "claude" },
    ]);
    const labels = axes.channels.map((c) => c.label);
    expect(labels).toEqual(["RelayGate", "RelayGate（直接 API）", "RelayGate (relaygate-2)"]);
    expect(new Set(labels.map((l) => l.toLowerCase())).size).toBe(labels.length);
  });

  it("keeps direct API sources on their own 'api' runtime with localized label and direct-API channel", () => {
    expect(sourceRuntime({ id: "opencode-direct", name: "opencode", engine: "api", direct: true })).toBe("api");
    expect(sourceRuntime({ id: "opencode-direct", name: "opencode", engine: "", direct: true })).toBe("api");
    expect(runtimeName("api")).toBe(t("ui-modelpanel.direct_api"));

    const axes = routeAxes([
      { id: "claude", name: "Claude Code", engine: "claude" },
      { id: "opencode", name: "OpenCode", engine: "opencode" },
      { id: "opencode-direct", name: "opencode", engine: "api", direct: true, unavailable: "Chat Completions only" },
      { id: "api", name: "api", engine: "api", direct: true, unavailable: "Responses only" },
    ]);
    expect(axes.runtimes).toEqual([
      { id: "claude", label: "Claude Code" },
      { id: "opencode", label: t("agent-mark.opencode") },
      { id: "api", label: t("ui-modelpanel.direct_api") },
    ]);
    // A direct API named "api" or "opencode" never becomes Native sign-in and stays labeled as Direct API.
    expect(axes.entries.find((e) => e.id === "api")?.channel).not.toBe(NATIVE_CHANNEL);
    expect(axes.channels.map((c) => c.label)).toContain(t("ui-modelpanel.axis_direct_api", { name: "opencode" }));
    expect(axes.channels.map((c) => c.label)).toContain(t("ui-modelpanel.axis_direct_api", { name: "api" }));
  });
});
