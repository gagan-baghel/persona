import { describe, expect, it } from "vitest";
import { agyModels, claudeModels, codexDefaultModels, codexModels, neon } from "./launcher-model-binding.fixture";
import { exactModelMatch, foldLauncherModels, launcherBindingState } from "./launcher-model-binding";
import { modelRows } from "./launcher-models";

describe("launcher model and effort bindings", () => {
  it("finds the exact concrete default ID even when the follow-default row also matches", () => {
    const options = foldLauncherModels(codexDefaultModels().models);
    const id = "gpt-6.2-sol";
    const { showDefault, rows } = modelRows(options, id);
    expect(showDefault).toBe(true);
    expect(exactModelMatch(rows, id)?.id).toBe(id);
  });

  it("keeps a binding pinned to the concrete default when the launcher default changes", () => {
    const list = codexDefaultModels();
    const follow = launcherBindingState(list, {}).pickModel("");
    const pin = launcherBindingState(list, {}).pickModel("gpt-6.2-sol");
    expect(follow).toEqual({ model: "" });
    expect(pin).toEqual({ model: "gpt-6.2-sol" });
    expect(launcherBindingState(list, follow).effectiveModel).toBe("gpt-6.2-sol");

    const updated = codexDefaultModels("gpt-6.2-astra");
    expect(launcherBindingState(updated, follow).effectiveModel).toBe("gpt-6.2-astra");
    expect(launcherBindingState(updated, pin).effectiveModel).toBe("gpt-6.2-sol");
  });

  it("chooses the listed Medium variant by default and preserves a compatible user's choice", () => {
    const [row] = foldLauncherModels(agyModels.models);
    expect(row).toMatchObject({ name: "Gemini 4 Neon", id: `${neon}-medium`, resolved: neon });
    expect(launcherBindingState(agyModels, {}).pickModel(row.id)).toEqual({ model: `${neon}-medium`, effort: "" });
    expect(launcherBindingState(agyModels, { effort: "high" }).pickModel(row.id)).toEqual({ model: `${neon}-high`, effort: "" });
    expect(launcherBindingState(agyModels, { effort: "max" }).pickModel(row.id)).toEqual({ model: `${neon}-medium`, effort: "" });
    const withoutMedium = agyModels.models.filter((m) => m.default_effort !== "medium");
    expect(foldLauncherModels(withoutMedium)[0].id).toBe(`${neon}-low`);
  });

  it("uses the saved variant's tier and shows exactly the levels with siblings", () => {
    const list = { ...agyModels, models: agyModels.models.filter((m) => m.default_effort !== "high").reverse() };
    const state = launcherBindingState(list, { model: `${neon}-xhigh` });
    expect(state.value).toBe("xhigh");
    expect(state.choices).toEqual(["low", "medium", "xhigh"]);
    expect(state.pickEffort("")).toEqual({ model: `${neon}-medium`, effort: "" });
    expect(state.pickEffort("low")).toEqual({ model: `${neon}-low`, effort: "" });
    expect(state.pickEffort("max")).toEqual({ model: `${neon}-xhigh`, effort: "" });
  });

  it.each(["high", "medium", "max"])("clears the saved standalone %s after resolving the variant", (effort) => {
    const level = effort === "max" ? "medium" : effort;
    const state = launcherBindingState(agyModels, { model: `${neon}-medium`, effort });
    expect(state.value).toBe(level);
    expect(state.model).toBe(`${neon}-${level}`);
    expect(state.legacy).toEqual({ model: `${neon}-${level}`, effort: "" });
  });

  it("keeps inherited variants dynamic until an effort level is explicitly chosen", () => {
    const followed = { model: `${neon}-medium` };
    const state = launcherBindingState(agyModels, {}, followed);
    expect(state.value).toBe("");
    expect(state.defaultEffort).toBe("medium");
    expect(state.pickEffort("")).toEqual({ effort: "" });
    expect(state.pickEffort("high")).toEqual({ model: `${neon}-high`, effort: "" });
    expect(launcherBindingState(agyModels, { effort: "high" }, followed).legacy).toEqual({ model: `${neon}-high`, effort: "" });
  });

  it("leaves singleton variants, nonmatching suffixes and remembered custom IDs separate", () => {
    const models = [
      { id: `${neon}-low`, name: "Gemini 4 Neon (Low)", default_effort: "low", efforts: ["low"] },
      { id: `${neon}-medium`, name: "Custom medium", default_effort: "medium", custom: true },
      { id: `${neon}-high`, name: "Other model", default_effort: "low" },
    ];
    const list = { agent: "agy", models };
    expect(foldLauncherModels(models)).toEqual(models);
    const state = launcherBindingState(list, { model: `${neon}-low`, effort: "low" });
    expect(state.legacy).toBeUndefined();
    expect(state.pickEffort("low")).toEqual({ effort: "low" });
    expect(state.pickModel("provider/custom-id")).toEqual({ model: "provider/custom-id" });
    expect(launcherBindingState(list, { model: "provider/custom-id" }).choices).toContain("high");
  });

  it.each([claudeModels, codexModels])("keeps $agent model and effort independent", (list) => {
    const model = list.models[0].id;
    const state = launcherBindingState(list, { model, effort: "high" });
    expect(state.legacy).toBeUndefined();
    expect(state.pickModel(model)).toEqual({ model });
    expect(state.pickEffort("medium")).toEqual({ effort: "medium" });
  });

  describe("purpose effort fields", () => {
    const preserveEmpty = { keepEffortField: true, preserveEmptyEffort: true } as const;

    it("does not rewrite a consistent variant whose saved effort matches its suffix", () => {
      const state = launcherBindingState(agyModels, { model: `${neon}-medium`, effort: "medium" }, {}, { keepEffortField: true });
      expect(state.legacy).toBeUndefined();
      expect(state.value).toBe("medium");
    });

    it("canonicalizes a conflicting legacy effort while keeping the concrete level field", () => {
      const state = launcherBindingState(agyModels, { model: `${neon}-medium`, effort: "high" }, {}, { keepEffortField: true });
      expect(state.legacy).toEqual({ model: `${neon}-high`, effort: "high" });
      expect(state.model).toBe(`${neon}-high`);
    });

    it("keeps an empty effort untouched instead of materializing the variant recommended level", () => {
      const state = launcherBindingState(agyModels, { model: `${neon}-medium`, effort: "" }, {}, preserveEmpty);
      expect(state.legacy).toBeUndefined();
      expect(state.value).toBe("");
      expect(state.defaultEffort).toBeUndefined();
      // The model id still follows the existing sibling rule (the saved suffix level is medium),
      // but the effort stays empty instead of becoming the picked sibling's default.
      expect(state.pickModel(`${neon}-high`)).toEqual({ model: `${neon}-medium`, effort: "" });
    });

    it.each(["off", "none"])("preserves the explicit %s token through display and model picks", (token) => {
      const state = launcherBindingState(agyModels, { model: `${neon}-medium`, effort: token }, {}, preserveEmpty);
      expect(state.legacy).toBeUndefined();
      expect(state.value).toBe(token);
      expect(state.defaultEffort).toBeUndefined();
      expect(state.pickModel(`${neon}-high`)).toMatchObject({ effort: token });
    });

    it("materializes the level only when the user explicitly chooses one", () => {
      const state = launcherBindingState(agyModels, { model: `${neon}-medium`, effort: "medium" }, {}, { keepEffortField: true });
      expect(state.pickEffort("low")).toEqual({ model: `${neon}-low`, effort: "low" });
      const high = launcherBindingState(agyModels, { model: `${neon}-medium`, effort: "high" }, {}, { keepEffortField: true });
      expect(high.pickModel(`${neon}-high`)).toEqual({ model: `${neon}-high`, effort: "high" });
    });

    it("clears the carried level when switching from a variant to a plain model", () => {
      const state = launcherBindingState(agyModels, { model: `${neon}-medium`, effort: "medium" }, {}, { keepEffortField: true });
      expect(state.pickModel("gemini-4-flash")).toEqual({ model: "gemini-4-flash", effort: "" });
    });

    it("does not switch model or fill a default when an allow-off effort is cleared", () => {
      const state = launcherBindingState(agyModels, { model: `${neon}-high`, effort: "high" }, {}, preserveEmpty);
      expect(state.pickEffort("")).toEqual({ effort: "" });
      expect(state.pickEffort("off")).toEqual({ effort: "off" });
    });

    it("keeps the recommended level when a non-allow-off purpose clears effort on an explicit variant", () => {
      const state = launcherBindingState(agyModels, { model: `${neon}-medium`, effort: "high" }, {}, { keepEffortField: true });
      expect(state.pickEffort("")).toEqual({ model: `${neon}-medium`, effort: "medium" });
    });

    it("keeps the suffix-only patch shape when the new options are absent", () => {
      const state = launcherBindingState(agyModels, { model: `${neon}-medium`, effort: "high" });
      expect(state.legacy).toEqual({ model: `${neon}-high`, effort: "" });
      expect(state.pickModel("gemini-4-flash")).toEqual({ model: "gemini-4-flash" });
      expect(state.pickEffort("low")).toEqual({ model: `${neon}-low`, effort: "" });
    });
  });
});
