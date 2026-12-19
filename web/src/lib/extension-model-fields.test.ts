import { beforeAll, describe, expect, it } from "vitest";
import { initI18n } from "../i18n";
import { compact, isEntryList, isObjectList, keepEmptyArrayFields, objectListItems, type ExtensionField } from "./extensions";
import {
  cascadeAfterLauncherChange, cascadeAfterModelChange, effortFieldState, formatModelChoiceLabel,
  modelFieldState, referencedModelCatalogs,
} from "./extension-model-fields";
import type { LauncherModels } from "./launcher-models";

const fixedCatalog: LauncherModels = {
  agent: "claude",
  model_policy: "fixed",
  models: [
    { id: "default", name: "Default", resolved: "synth-alpha", default: true },
    { id: "synth-alpha", name: "Synth Alpha", efforts: ["low", "high"], default_effort: "high" },
    { id: "synth-beta", name: "Synth Beta", efforts: ["medium"] },
    { id: "synth-no-effort", name: "Synth Plain" },
  ],
};

const passthroughCatalog: LauncherModels = {
  agent: "claude",
  model_policy: "passthrough",
  models: [
    { id: "synth-rec", name: "Synth Rec", efforts: ["low", "medium", "high", "max"] },
  ],
};

const rowFields: ExtensionField[] = [
  { name: "prefix", type: "string", required: true },
  { name: "launcher", type: "string", format: "launcher" },
  { name: "model", type: "string", format: "model", launcher_field: "launcher", machine_field: "machine" },
  { name: "effort", type: "string", format: "effort", model_field: "model" },
  { name: "machine", type: "string", format: "machine" },
];

const aliasesField: ExtensionField = {
  name: "aliases",
  type: "array",
  max_items: 32,
  default: [{ prefix: "/alpha", launcher: "synth-fixed", model: "synth-alpha", effort: "high" }],
  items: { name: "items", type: "object", fields: rowFields },
};

beforeAll(async () => {
  await initI18n("en");
});

describe("plain object lists and compact empty-array preservation", () => {
  it("distinguishes plain object lists from secret entry lists", () => {
    expect(isObjectList(aliasesField)).toBe(true);
    expect(isEntryList(aliasesField)).toBe(false);
  });

  it("keeps explicit [] for object lists with non-empty defaults", () => {
    const keep = keepEmptyArrayFields([aliasesField]);
    expect(keep.has("aliases")).toBe(true);
    expect(compact({ aliases: [] }, keep)).toEqual({ aliases: [] });
    expect(compact({ aliases: [{ prefix: "/x", launcher: "synth-fixed", model: "" }] }, keep)).toEqual({
      aliases: [{ prefix: "/x", launcher: "synth-fixed" }],
    });
  });

  it("shows default items when unset and empty array when explicitly cleared", () => {
    expect(objectListItems({}, ["aliases"], aliasesField)).toEqual([
      { prefix: "/alpha", launcher: "synth-fixed", model: "synth-alpha", effort: "high" },
    ]);
    expect(objectListItems({ aliases: [] }, ["aliases"], aliasesField)).toEqual([]);
  });
});

describe("extension model and effort field helpers", () => {
  it("formats display name alongside canonical model ID", () => {
    expect(formatModelChoiceLabel({ id: "synth-alpha", name: "Synth Alpha" })).toBe("Synth Alpha (synth-alpha)");
    // an id named only by itself reads as people read it, the id beside it (#26534)
    expect(formatModelChoiceLabel({ id: "synth-alpha", name: "synth-alpha" })).toBe("Synth Alpha (synth-alpha)");
  });

  it("warns on fixed-channel unlisted models and missing launchers without dropping values", () => {
    const launchers = [{ name: "synth-fixed" }, { name: "synth-pass" }];
    const badFixed = modelFieldState({
      launcher: "synth-fixed",
      model: "synth-unlisted",
      launchers,
      entry: { catalog: fixedCatalog, loading: false },
    });
    expect(badFixed.policy).toBe("fixed");
    expect(badFixed.matched).toBeUndefined();
    expect(badFixed.warning).toContain("synth-unlisted");

    const okPass = modelFieldState({
      launcher: "synth-pass",
      model: "synth-custom-id",
      launchers,
      entry: { catalog: passthroughCatalog, loading: false },
    });
    expect(okPass.policy).toBe("passthrough");
    expect(okPass.warning).toBeNull();

    const missingLauncher = modelFieldState({
      launcher: "ghost-launcher",
      model: "synth-alpha",
      launchers,
      entry: undefined,
    });
    expect(missingLauncher.warning).toContain("ghost-launcher");
  });

  it("scopes efforts to the selected model and warns on unsupported saved efforts", () => {
    const ok = effortFieldState({
      launcher: "synth-fixed",
      model: "synth-beta",
      effort: "medium",
      entry: { catalog: fixedCatalog, loading: false },
    });
    expect(ok.supported).toEqual(["medium"]);
    expect(ok.warning).toBeNull();

    const unsupported = effortFieldState({
      launcher: "synth-fixed",
      model: "synth-beta",
      effort: "high",
      entry: { catalog: fixedCatalog, loading: false },
    });
    expect(unsupported.warning).toContain("High");

    const noLevels = effortFieldState({
      launcher: "synth-fixed",
      model: "synth-no-effort",
      effort: "low",
      entry: { catalog: fixedCatalog, loading: false },
    });
    expect(noLevels.supported).toEqual([]);
    expect(noLevels.warning).not.toBeNull();

    const defaultlessFixed: LauncherModels = {
      agent: "claude",
      model_policy: "fixed",
      models: [
        { id: "synth-a", name: "Synth A", efforts: ["high", "low"] },
        { id: "synth-b", name: "Synth B", efforts: ["medium"] },
      ],
    };
    const unionState = effortFieldState({
      launcher: "synth-fixed",
      model: "",
      effort: "max",
      entry: { catalog: defaultlessFixed, loading: false },
    });
    expect(unionState.supported).toEqual(["low", "medium", "high"]);
    expect(unionState.warning).not.toBeNull();
  });

  it("cascades clears on interactive launcher and model changes", () => {
    expect(
      cascadeAfterLauncherChange(
        rowFields,
        { prefix: "/a", launcher: "synth-pass", model: "synth-rec", effort: "max" },
        "launcher",
        "synth-fixed",
        fixedCatalog,
      ),
    ).toEqual({ model: undefined, effort: undefined });

    expect(
      cascadeAfterLauncherChange(
        rowFields,
        { prefix: "/a", launcher: "synth-fixed", model: "synth-alpha", effort: "high" },
        "launcher",
        "",
        null,
      ),
    ).toEqual({ model: undefined, effort: undefined });

    expect(
      cascadeAfterModelChange(
        rowFields,
        { prefix: "/a", launcher: "synth-fixed", model: "synth-alpha", effort: "high" },
        "model",
        "synth-fixed",
        "synth-beta",
        fixedCatalog,
      ),
    ).toEqual({ effort: undefined });
  });

  it("deduplicates referenced (launcher, machine) pairs across default and edited object-list rows", () => {
    const refs = referencedModelCatalogs([aliasesField], {});
    expect(refs).toEqual([{ key: "\0synth-fixed", launcher: "synth-fixed", machine: "" }]);
  });
});
