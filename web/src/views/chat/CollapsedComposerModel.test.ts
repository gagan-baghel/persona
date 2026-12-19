import { describe, expect, it } from "vitest";
import { realAssistantCatalogLauncher } from "./CollapsedComposerModel";

// #26168 P2 follow-up: the collapsed Assistant summary must exclude synthetic passthrough execution-route ids with
// the correct `execution:` prefix (the merged #26168 used a wrong `exec:` prefix that never matched).
describe("realAssistantCatalogLauncher", () => {
  it("keeps a real launcher name", () => {
    expect(realAssistantCatalogLauncher("claude-code")).toBe("claude-code");
    expect(realAssistantCatalogLauncher("Antigravity")).toBe("Antigravity");
  });

  it("excludes the synthetic execution-route id with the execution: prefix", () => {
    expect(realAssistantCatalogLauncher("execution:gemini:agy")).toBe("");
    expect(realAssistantCatalogLauncher("execution:claude-code:claude")).toBe("");
  });

  it("does not mistake a name that merely starts with exec for an execution route", () => {
    // The old buggy `startsWith("exec:")` would only match a literal "exec:" prefix; a real launcher named e.g.
    // "executor" has no colon and must be kept.
    expect(realAssistantCatalogLauncher("executor")).toBe("executor");
  });

  it("treats empty/undefined as no catalog", () => {
    expect(realAssistantCatalogLauncher("")).toBe("");
    expect(realAssistantCatalogLauncher(undefined)).toBe("");
  });
});
