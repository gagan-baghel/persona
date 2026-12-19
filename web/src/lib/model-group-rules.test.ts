// @vitest-environment jsdom
// The user's own model groups (lib/model-group-rules.ts): a pattern with `*` that must fit the whole of a model's ID,
// that ID without its vendor path, what it resolves to or its name, in any case, the first rule winning; a model listed
// once per thinking level by its ID without the level; a bounded number of steps whatever the pattern; what a list may
// hold. And where this browser keeps them for this hub (ui/model-panel/store.ts).
import { afterEach, describe, expect, it } from "vitest";
import { cleanModelGroupRule, cleanModelGroupRules, fits, MODEL_GROUP_RULES_MAX, ruleGroup } from "./model-group-rules";
import { modelGroupRules, modelGroupRulesKey, saveModelGroupRules } from "../ui/model-panel/store";

afterEach(() => localStorage.clear());

describe("ruleGroup", () => {
  it("tries the ID, the ID without its vendor path and the name, in any case; the first rule wins", () => {
    const rules = [
      { match: "deepseek-flash", group: "Bare ID" },
      { match: "*DeepSeek*", group: "Budget" },
      { match: "house *", group: "By name" },
      { match: "*", group: "Everything else" },
    ];
    expect(ruleGroup(rules, { id: "deepseek/deepseek-flash" })).toBe("Bare ID");
    expect(ruleGroup(rules, { id: "compat/deepseek-v4.1-flash" })).toBe("Budget");
    expect(ruleGroup(rules, { id: "house-special", name: "House special" })).toBe("By name");
    expect(ruleGroup(rules, { id: "claude-opus-5-5", name: "Opus 5.5" })).toBe("Everything else");
  });

  it("tries what an alias resolves to, with and without its vendor path, as the built-in series do", () => {
    const rules = [{ match: "claude-opus*", group: "Opus" }];
    expect(ruleGroup(rules, { id: "opus", name: "Opus 5.5", resolved: "claude-opus-5-5" })).toBe("Opus");
    expect(ruleGroup(rules, { id: "best", resolved: "anthropic/claude-opus-5-5" })).toBe("Opus");
    expect(ruleGroup(rules, { id: "opus", name: "Opus 5.5" })).toBeUndefined();
  });

  it("tries a model listed once per thinking level by its ID without the level alone, whichever level it stands for", () => {
    const rules = [{ match: "*-high", group: "High" }, { match: "gemini-4-neon", group: "Neon" }];
    for (const id of ["gemini-4-neon-low", "gemini-4-neon-high"]) {
      expect(ruleGroup(rules, { id, name: "Gemini 4 Neon", variants: { base: "gemini-4-neon" } })).toBe("Neon");
    }
    expect(ruleGroup(rules, { id: "x-high", resolved: "y", name: "X", variants: { base: "vendor/gemini-4-neon" } })).toBe("Neon");
    // the same ID as a model of its own
    expect(ruleGroup(rules, { id: "gemini-4-neon-high" })).toBe("High");
  });

  it("matches the whole text, every character but * as itself", () => {
    expect(ruleGroup([{ match: "ds41*", group: "DeepSeek" }], { id: "ds41-flash-x" })).toBe("DeepSeek");
    expect(ruleGroup([{ match: "ds41", group: "DeepSeek" }], { id: "ds41-flash-x" })).toBeUndefined();
    expect(ruleGroup([{ match: "gpt-5.5", group: "x" }], { id: "gpt-5x5" })).toBeUndefined();
    expect(ruleGroup([{ match: "*[1m]", group: "Long" }], { id: "claude-opus-5-5[1m]" })).toBe("Long");
    expect(ruleGroup([{ match: "*a*b*c", group: "x" }], { id: "zzaYYbXXc" })).toBe("x");
    expect(ruleGroup([{ match: "*a*b*c", group: "x" }], { id: "zzaYYbXXcd" })).toBeUndefined();
  });

  it("takes at most (pattern + 1) × (text + 1) steps, even on a pattern a regular expression would backtrack on", () => {
    for (const [pattern, text] of [
      [`${"*a".repeat(40)}*b`, "a".repeat(200)],
      ["*a*a*a*a*a*a*a*a*a*a*b", "a".repeat(120)],
      ["*ab*ab*ab*c", "ab".repeat(60)],
      ["**************x", "y".repeat(120)],
    ]) {
      const count = { steps: 0 };
      expect(fits(pattern, text, count)).toBe(false);
      expect(count.steps).toBeGreaterThan(0);
      expect(count.steps).toBeLessThanOrEqual((pattern.length + 1) * (text.length + 1));
    }
    const count = { steps: 0 };
    expect(fits(`${"*a".repeat(40)}*`, "a".repeat(200), count)).toBe(true);
    expect(count.steps).toBeLessThanOrEqual(82 * 201);
  });

  it("names no group without rules", () => {
    expect(ruleGroup(undefined, { id: "claude-opus-5-5" })).toBeUndefined();
    expect(ruleGroup([], { id: "claude-opus-5-5" })).toBeUndefined();
  });
});

describe("the rules this browser keeps", () => {
  it("keeps trimmed rules with both fields within the limits, and no more than the most", () => {
    expect(cleanModelGroupRules([
      { match: "  *flash*  ", group: " Fast " },
      { match: "", group: "Empty" },
      { match: "x", group: "" },
      { match: "x".repeat(121), group: "Too long" },
      { match: "x", group: "y".repeat(41) },
      { match: "a\u0007b", group: "Bell" },
      { match: 1, group: "Number" },
      "text",
      null,
    ])).toEqual([{ match: "*flash*", group: "Fast" }]);
    expect(cleanModelGroupRules({ rules: [] })).toEqual([]);
    const many = Array.from({ length: MODEL_GROUP_RULES_MAX + 5 }, (_, i) => ({ match: `m${i}`, group: "g" }));
    expect(cleanModelGroupRules(many)).toHaveLength(MODEL_GROUP_RULES_MAX);
    expect(cleanModelGroupRule({ match: " a* ", group: " A " })).toEqual({ match: "a*", group: "A" });
    expect(cleanModelGroupRule({ match: " ", group: "A" })).toBeUndefined();
  });

  it("are kept for this hub, read back as saved, and leave nothing stored when emptied", () => {
    expect(modelGroupRules()).toEqual([]);
    saveModelGroupRules([{ match: "ds41*", group: "DeepSeek" }]);
    expect(JSON.parse(localStorage.getItem(modelGroupRulesKey())!)).toEqual([{ match: "ds41*", group: "DeepSeek" }]);
    expect(modelGroupRules()).toEqual([{ match: "ds41*", group: "DeepSeek" }]);
    // the same list until it changes: a snapshot for useSyncExternalStore
    expect(modelGroupRules()).toBe(modelGroupRules());
    saveModelGroupRules([]);
    expect(localStorage.getItem(modelGroupRulesKey())).toBeNull();
    expect(modelGroupRules()).toEqual([]);
    expect(modelGroupRulesKey("/hub-b")).toBe("persona.modelPanel./hub-b.groups");
  });

  it("read what is not a list of rules as none", () => {
    localStorage.setItem(modelGroupRulesKey(), "not json");
    expect(modelGroupRules()).toEqual([]);
    localStorage.setItem(modelGroupRulesKey(), JSON.stringify({ match: "x", group: "y" }));
    expect(modelGroupRules()).toEqual([]);
  });
});
