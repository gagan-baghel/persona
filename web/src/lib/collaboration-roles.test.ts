import { describe, expect, it } from "vitest";
import { collaborationReceipt, fallbackDiversityIssue, resolveCollaborationRole, roleDelegationMode, roleFallbackPolicy, rolePipelineDefaults } from "./collaboration-roles";
import type { ModelRoles } from "./model-profiles";

const catalog: ModelRoles = {
  revision: 1,
  roles: { dev: { display_name: "Developer", launcher: "codex", runtime: "codex", aliases: ["build"] } },
  effective_default_role: "dev",
};

describe("collaboration role names", () => {
  it("prefers the display name and engine recorded when a plan dispatched the task", () => {
    const receipt = collaborationReceipt(JSON.stringify({
      tasks: [{ resolved: { preset: "dev", preset_display_name: "Build Engineer", agent: "claude" } }],
    }));
    expect(receipt).toBeDefined();
    expect(resolveCollaborationRole(receipt!.role, catalog)).toEqual({ handle: "dev", name: "Build Engineer", engine: "claude" });
  });

  it.each(["A worker started successfully.", "No worker was available."])("uses the same catalog for a plain-text result: %s", (result) => {
    expect(collaborationReceipt(result)).toBeUndefined();
    expect(resolveCollaborationRole({ handle: " @DEV " }, catalog)).toMatchObject({ name: "Developer", engine: "codex" });
  });

  it("resolves existing aliases and leaves an unbound handoff unnamed", () => {
    expect(resolveCollaborationRole({ handle: "@build" }, catalog).name).toBe("Developer");
    expect(resolveCollaborationRole({}, catalog).name).toBeUndefined();
  });

  it("uses the handle for a removed role after reading the role catalog", () => {
    expect(resolveCollaborationRole({ handle: "@retired" }).name).toBeUndefined();
    expect(resolveCollaborationRole({ handle: "@retired" }, catalog).name).toBe("@retired");
    expect(resolveCollaborationRole({ handle: "@retired" }, null).name).toBe("@retired");
  });
});

describe("collaboration role pipeline defaults", () => {
  it("mirrors the server's handle and read-only inference", () => {
    expect(rolePipelineDefaults("dev", {})).toEqual({ kind: "implement", readonly: false, worktree: true });
    expect(rolePipelineDefaults("codeinsight", {})).toEqual({ kind: "investigate", readonly: true, worktree: false });
    expect(rolePipelineDefaults("review", {})).toEqual({ kind: "review", readonly: true, worktree: false });
    expect(rolePipelineDefaults("qa", {})).toEqual({ kind: "verify", readonly: true, worktree: false });
    expect(rolePipelineDefaults("architect", {})).toEqual({ kind: "design", readonly: true, worktree: false });
    expect(rolePipelineDefaults("writer", { readonly: true })).toEqual({ kind: "investigate", readonly: true, worktree: false });
    expect(rolePipelineDefaults("solo", { pipeline_worktree: false })).toEqual({ kind: "implement", readonly: false, worktree: false });
    expect(rolePipelineDefaults("dev", { pipeline_kind: "review" })).toEqual({ kind: "review", readonly: false, worktree: false });
    expect(rolePipelineDefaults("review", { pipeline_kind: "implement", readonly: false })).toEqual({ kind: "implement", readonly: false, worktree: true });
  });
});

describe("collaboration role policy", () => {
  it("treats omitted values as the compatible defaults", () => {
    expect(roleDelegationMode(undefined)).toBe("prefer");
    expect(roleDelegationMode({})).toBe("prefer");
    expect(roleDelegationMode({ delegation_mode: "always" })).toBe("always");
    expect(roleFallbackPolicy(undefined)).toBe("pace");
    expect(roleFallbackPolicy({ candidate_policy: "ordered" })).toBe("ordered");
  });

  it("warns only when every fallback shares one point of failure", () => {
    expect(fallbackDiversityIssue([])).toBeUndefined();
    expect(fallbackDiversityIssue([{ launcher: "claude", model: "m1" }])).toBeUndefined();
    expect(fallbackDiversityIssue([
      { launcher: "claude", model: "m1" },
      { launcher: "claude", model: "m2" },
    ])).toBe("source");
    expect(fallbackDiversityIssue([
      { launcher: "claude", model: "m1" },
      { launcher: "codex", model: "m1" },
    ])).toBe("model");
    expect(fallbackDiversityIssue([
      { launcher: "claude", model: "m1" },
      { launcher: "codex" },
      { launcher: "codex", model: "m2" },
    ])).toBeUndefined();
  });
});
