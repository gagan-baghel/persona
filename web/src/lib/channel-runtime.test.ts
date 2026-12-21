import { describe, expect, it } from "vitest";
import {
  addModel, filterModels, modelsChanged, parseWindow, removeModel, runtimeForm, runtimeFormProblem, runtimeForms,
  runtimePatch, runtimeSettingsPatch, runsClaude, toggleLevel,
} from "./channel-runtime";
import { writableChannel, type ChannelConfig } from "./execution";

const LEVELS = ["low", "medium", "high", "xhigh", "max"] as const;

describe("runtime settings", () => {
  const stored = { runtime: "claude", alias: "gw-claude", model: "m1", compact_window: 150000, subagent_force: true, args: ["--verbose"] };

  it("reads what the hub keeps as a form and sends nothing back for an untouched one", () => {
    const f = runtimeForm(stored);
    expect(f.text.model).toBe("m1");
    expect(f.text.opus_model).toBe("");
    expect(f.numbers.compact_window).toBe("150000");
    expect(f.flags.subagent_force).toBe(true);
    expect(f.args).toBe("--verbose");
    expect(runtimePatch(f, runtimeForm(stored))).toBeNull();
    expect(runtimeSettingsPatch([f], [runtimeForm(stored)])).toBeUndefined();
  });

  it("sends only the changed fields, an emptied one as a clear", () => {
    const before = runtimeForm(stored);
    const after = { ...before, text: { ...before.text, opus_model: " claude-opus-5-5 ", model: "" }, numbers: { ...before.numbers, compact_window: "" },
      flags: { ...before.flags, subagent_force: false }, args: "" };
    expect(runtimePatch(before, after)).toEqual({ runtime: "claude", opus_model: "claude-opus-5-5", model: "", compact_window: 0, subagent_force: false, args: [] });
  });

  it("names a direct API's slot by its API, and leaves out slots nobody touched", () => {
    const api = runtimeForm({ api: "messages", alias: "gw-api-messages" });
    const claude = runtimeForm(stored);
    const patch = runtimeSettingsPatch([claude, api], [claude, { ...api, text: { ...api.text, model: "m2" } }]);
    expect(patch).toEqual([{ api: "messages", model: "m2" }]);
  });

  it("reads windows as typed and catches what the hub would refuse", () => {
    expect(parseWindow(" 1,000,000 ")).toBe(1000000);
    expect(parseWindow("")).toBe(0);
    expect(parseWindow("12k")).toBeNaN();
    expect(parseWindow("-5")).toBeNaN();
    const f = runtimeForm(stored);
    expect(runtimeFormProblem(f)).toBeNull();
    expect(runtimeFormProblem({ ...f, numbers: { ...f.numbers, max_context: "1.5" } })).toBe("window");
    expect(runtimeFormProblem({ ...f, args: "--a b" })).toBe("args");
  });

  it("lists Claude Code first and knows when it runs", () => {
    const c: ChannelConfig = { name: "gw", base_url: "https://gw.example", endpoints: [], runtime_settings: [{ runtime: "codex" }, { api: "messages" }, { runtime: "claude" }] };
    expect(runtimeForms(c).map((f) => f.runtime ?? f.api)).toEqual(["claude", "codex", "messages"]);
    expect(runsClaude(runtimeForms(c))).toBe(true);
    expect(runsClaude(runtimeForms({ ...c, runtime_settings: undefined }))).toBe(false);
    expect(runtimeForms(null)).toEqual([]);
  });

  it("is written without the read-only alias, and left out when it names nothing", () => {
    const c: ChannelConfig = { name: "gw", base_url: "https://gw.example", endpoints: [], runtime_settings: [{ runtime: "claude", alias: "gw-claude", model: "m1" }],
      removed_models: [{ canonical: "old" }] };
    expect(writableChannel(c)).toEqual({ name: "gw", base_url: "https://gw.example", endpoints: [], runtime_settings: [{ runtime: "claude", model: "m1" }] });
    expect(writableChannel({ ...c, runtime_settings: [] })).not.toHaveProperty("runtime_settings");
  });
});

describe("the model list", () => {
  const models = [{ canonical: "a", efforts: ["low", "high"], default_effort: "high" }, { canonical: "vendor/b", name: "Bee" }];

  it("adds a model once, trimmed, and removes one", () => {
    expect(addModel(models, " c ").map((m) => m.canonical)).toEqual(["a", "vendor/b", "c"]);
    expect(addModel(models, "a")).toBe(models);
    expect(addModel(models, "  ")).toBe(models);
    expect(removeModel(models, "a").map((m) => m.canonical)).toEqual(["vendor/b"]);
  });

  it("turns levels on and off in order, and drops a default no longer listed", () => {
    expect(toggleLevel(models[0], "medium", LEVELS)).toEqual({ efforts: ["low", "medium", "high"], default_effort: "high" });
    expect(toggleLevel(models[0], "high", LEVELS)).toEqual({ efforts: ["low"], default_effort: undefined });
    expect(toggleLevel({ canonical: "x", efforts: ["ultra", "low"] }, "max", LEVELS)).toEqual({ efforts: ["low", "max", "ultra"], default_effort: undefined });
  });

  it("finds models by id or name, any case", () => {
    expect(filterModels(models, "BEE").map((m) => m.canonical)).toEqual(["vendor/b"]);
    expect(filterModels(models, "vendor").map((m) => m.canonical)).toEqual(["vendor/b"]);
    expect(filterModels(models, " ")).toBe(models);
  });

  it("tells an edited list from the one the hub sent", () => {
    expect(modelsChanged(models, models.map((m) => ({ ...m })))).toBe(false);
    expect(modelsChanged(undefined, [])).toBe(false);
    expect(modelsChanged(models, [])).toBe(true);
  });
});
