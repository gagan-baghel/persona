// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import type { CombinationVerdict } from "./execution";
import { modelFirstView, type ModelFirstRecommendation } from "./model-first";
import type { PanelProvider, PanelState } from "./model-panel";

const rec = (model: string, effort: string, launcher: string, runtime: string, channel = `native:${runtime}`): ModelFirstRecommendation => ({
  model,
  effort,
  launcher,
  spec: { runtime, channel, model, effort },
  verdict: {
    spec: { runtime, channel, model, effort },
    level: "allowed",
    tier: "native",
    recommended: true,
  },
});

describe("modelFirstView", () => {
  const codex: PanelProvider = {
    id: "codex",
    name: "Codex",
    engine: "codex",
    isDefault: true,
    models: [
      { id: "gpt-6.2-sol", name: "GPT-6.2 Sol", efforts: ["low", "medium", "high", "ultra"], defaultEffort: "low" },
      { id: "gpt-6.1-sol", name: "GPT-6.1 Sol", efforts: ["low", "high"], defaultEffort: "high" },
      { id: "gpt-6.1-terra", name: "GPT-6.1 Terra", efforts: ["low", "high"], defaultEffort: "high" },
      { id: "gpt-6-luna", name: "GPT-6 Luna", efforts: ["low", "high"], defaultEffort: "low" },
      { id: "claude-sonnet-4-6", name: "Claude Sonnet 4.6", efforts: ["low", "high"], defaultEffort: "high" },
    ],
  };
  const claude: PanelProvider = {
    id: "claude",
    name: "Claude Code",
    engine: "claude",
    models: [
      { id: "claude-opus-4-6", name: "Claude Opus 4.6", efforts: ["low", "high", "max"], defaultEffort: "high" },
      { id: "claude-sonnet-4-6", name: "Claude Sonnet 4.6", efforts: ["low", "high"], defaultEffort: "high" },
      { id: "claude-haiku-4-5", name: "Claude Haiku 4.5", efforts: [] },
    ],
  };
  const relay: PanelProvider = {
    id: "relay",
    name: "Team Relay",
    engine: "claude",
    models: [
      { id: "default", name: "默认模型", resolved: "claude-sonnet-4-6", efforts: ["low", "high"] },
      { id: "claude-sonnet-4-6", name: "Claude Sonnet 4.6", efforts: ["low", "high"] },
    ],
  };
  const agyUnavailable: PanelProvider = {
    id: "agy",
    name: "Antigravity CLI",
    engine: "agy",
    models: null,
    unavailable: "Antigravity companion is not connected on this computer.",
  };

  it("retains the hub recommended runtime and channel without launcher aliases", () => {
    const recommendation = rec("gpt-6.2-sol", "low", "codex", "codex", "gateway");
    delete recommendation.launcher;
    const res = modelFirstView({ providers: [codex], state: { current: null, recommended: [] }, query: "gpt-6.2-sol", favorites: [], recent: [], overrides: {}, openFamilies: new Set(), recommended: [recommendation] });
    expect(res.rows[0].setup).toMatchObject({ runtime: "codex", channel: "gateway", model: "gpt-6.2-sol" });
  });

  it.each([
    ["opus", "claude-opus-5-5"],
    ["sonnet", "claude-sonnet-5-5"],
    ["haiku", "claude-haiku-5-5"],
    ["fable", "claude-fable-5-2"],
  ])("uses the whole recommendation when %s resolves to its model", (alias, model) => {
    const recommendation = rec(model, "high", "", "claude", "relay");
    const native = { ...claude, models: [{ id: alias, resolved: model, name: model, efforts: ["low", "high"] }] };
    const input = { state: { current: null, recommended: [] }, query: "", favorites: [], recent: [], overrides: {}, openFamilies: new Set<string>(), recommended: [recommendation] };
    expect(modelFirstView({ ...input, providers: [native] }).rows[0].setup).toEqual({ provider: "claude", ...recommendation.spec });

    const explicitNative = { ...native, runtime: "claude", channel: "native:claude" };
    expect(modelFirstView({ ...input, providers: [explicitNative] }).rows[0].setup).toMatchObject({ channel: "native:claude", model: alias });
    const current = { provider: "claude", model: alias, effort: "low", runtime: "claude", channel: "native:claude" };
    expect(modelFirstView({ ...input, providers: [native], state: { current, recommended: [] } }).rows[0].setup).toEqual(current);
  });

  it("keeps the follow-default and plan aliases when their target has a recommendation", () => {
    const model = "claude-opus-5-5";
    const provider = { ...claude, models: ["default", "opusplan"].map((id) => ({ id, resolved: model, name: id, efforts: ["high"] })) };
    const res = modelFirstView({ providers: [provider], state: { current: null, recommended: [] }, query: "", favorites: [], recent: [], overrides: {}, openFamilies: new Set(), recommended: [rec(model, "high", "", "claude", "relay")] });
    expect(res.rows[0].setup).toEqual({ provider: "claude", model: "opusplan" });
  });

  it("filters out unavailable providers, deduplicates shared models by route priority, and merges families", () => {
    const state: PanelState = {
      current: { provider: "codex", model: "gpt-6.2-sol", effort: "low" },
      recommended: ["codex"],
    };
    const recommended: ModelFirstRecommendation[] = [
      rec("gpt-6.2-sol", "low", "codex", "codex"),
      rec("claude-sonnet-4-6", "high", "claude", "claude"),
      {
        model: "claude-opus-4-6",
        effort: "high",
        launcher: "relay",
        spec: { runtime: "claude", channel: "relay", model: "claude-opus-4-6", effort: "high" },
        verdict: {
          spec: { runtime: "claude", channel: "relay", model: "claude-opus-4-6", effort: "high" },
          level: "notice",
          tier: "bridged_experimental",
          recommended: false,
        } satisfies CombinationVerdict,
      },
    ];

    const res = modelFirstView({
      providers: [codex, claude, relay, agyUnavailable],
      state,
      query: "",
      favorites: [],
      recent: [],
      overrides: {},
      openFamilies: new Set(),
      recommended,
    });

    // Unavailable provider models are excluded and synthetic "default" rows are omitted when concrete rows exist.
    expect(res.rows.some((r) => r.provider.id === "agy")).toBe(false);
    expect(res.rows.some((r) => r.model.id === "default")).toBe(false);

    // Claude Sonnet 4.6 exists on codex, claude, and relay: recommended + native `claude` wins over codex/relay.
    const sonnetRows = res.rows.filter((r) => r.model.id === "claude-sonnet-4-6");
    expect(sonnetRows).toHaveLength(1);
    expect(sonnetRows[0].provider.id).toBe("claude");

    // Current GPT-6.2 Sol stays bound to codex and carries full efforts + Latest badge.
    const sol = res.rows.find((r) => r.model.id === "gpt-6.2-sol")!;
    expect(sol.current).toBe(true);
    expect(sol.latest).toBe(true);
    expect(sol.model.efforts).toEqual(["low", "medium", "high", "ultra"]);

    // GPT and Claude series merge cleanly across providers.
    expect(res.blocks.map((b) => b.family?.label)).toEqual(["GPT", "Claude"]);
    expect(res.multiProvider).toBe(true);
  });

  it("filters quick picks to pickable providers and searches across model names and providers", () => {
    const state: PanelState = {
      current: { provider: "codex", model: "gpt-6.2-sol", effort: "low" },
      recommended: ["codex"],
    };
    const res = modelFirstView({
      providers: [codex, claude, agyUnavailable],
      state,
      query: "",
      favorites: [
        { uid: "f1", provider: "agy", model: "gemini-4-neon" },
        { uid: "f2", provider: "claude", model: "claude-opus-4-6", effort: "max" },
      ],
      recent: [{ provider: "codex", model: "gpt-6.1-terra", effort: "high" }],
      overrides: {},
      openFamilies: new Set(),
    });
    expect(res.quick.map((q) => `${q.provider.id}:${q.model.id}`)).toEqual([
      "claude:claude-opus-4-6",
      "codex:gpt-6.1-terra",
    ]);

    const searched = modelFirstView({
      providers: [codex, claude, agyUnavailable],
      state,
      query: "haiku",
      favorites: [],
      recent: [],
      overrides: {},
      openFamilies: new Set(),
    });
    expect(searched.blocks).toEqual([]);
    expect(searched.rows.map((r) => r.model.id)).toEqual(["claude-haiku-4-5"]);
  });

  it("groups across providers by the user's own rules first", () => {
    const gateway: PanelProvider = {
      id: "gateway",
      name: "Gateway",
      engine: "claude",
      models: [
        { id: "compat/deepseek-v4.1-flash", name: "compat/deepseek-v4.1-flash", efforts: [] },
        { id: "ds41-flash-x", name: "ds41-flash-x", efforts: [] },
      ],
    };
    const view = (groupRules?: { match: string; group: string }[]) =>
      modelFirstView({
        providers: [claude, gateway],
        state: { current: null, recommended: [] },
        query: "",
        favorites: [],
        recent: [],
        overrides: {},
        openFamilies: new Set(),
        groupRules,
      }).blocks.map((b) => `${b.family?.label ?? (b.other ? "Other" : "-")}: ${b.rows.map((r) => r.model.id).join(", ")}`);
    expect(view()).toEqual([
      "Claude: claude-opus-4-6, claude-sonnet-4-6, claude-haiku-4-5",
      "DeepSeek: compat/deepseek-v4.1-flash",
      "Other: ds41-flash-x",
    ]);
    expect(view([{ match: "ds41*", group: "DeepSeek" }])).toEqual([
      "Claude: claude-opus-4-6, claude-sonnet-4-6, claude-haiku-4-5",
      "DeepSeek: compat/deepseek-v4.1-flash, ds41-flash-x",
    ]);
  });

  it("preserves single-series headers and unfolds older versions when requested", () => {
    const soloCodex: PanelProvider = {
      id: "codex",
      name: "Codex",
      engine: "codex",
      isDefault: true,
      models: [
        { id: "gpt-6.2-sol", name: "GPT-6.2 Sol", efforts: ["low", "high", "ultra"], defaultEffort: "low" },
        { id: "gpt-6.1-sol", name: "GPT-6.1 Sol", efforts: ["low", "high"] },
        { id: "gpt-6-sol", name: "GPT-6 Sol", efforts: ["low", "high"] },
      ],
    };
    const state: PanelState = {
      current: { provider: "codex", model: "gpt-6.2-sol", effort: "low" },
      recommended: ["codex"],
    };
    const folded = modelFirstView({
      providers: [soloCodex],
      state,
      query: "",
      favorites: [],
      recent: [],
      overrides: {},
      openFamilies: new Set(),
    });
    expect(folded.blocks).toHaveLength(1);
    expect(folded.blocks[0].family?.label).toBe("GPT");
    expect(folded.blocks[0].older).toBe(2);
    expect(folded.rows.map((r) => r.model.id)).toEqual(["gpt-6.2-sol"]);

    const expanded = modelFirstView({
      providers: [soloCodex],
      state,
      query: "",
      favorites: [],
      recent: [],
      overrides: {},
      openFamilies: new Set([folded.blocks[0].key]),
    });
    expect(expanded.blocks[0].open).toBe(true);
    expect(expanded.blocks[0].older).toBe(2);
    expect(expanded.rows.map((r) => r.model.id)).toEqual(["gpt-6.2-sol", "gpt-6.1-sol", "gpt-6-sol"]);
  });
});
