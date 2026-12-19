import { expect, it } from "vitest";
import { launcherSupervisionPolicy, routeSupervisionPolicy } from "./launcher-supervision";
it("does not inherit ordinary Assistant capability as a supervision channel", () => {
  expect(launcherSupervisionPolicy({ name: "opencode", source: "opencode", assistant: true })).toBe(false);
  expect(launcherSupervisionPolicy({ name: "opencode", source: "opencode", assistant: true, supervision_policy: true })).toBe(true);
  expect(launcherSupervisionPolicy({ name: "ordinary", source: "opencode", supervision_policy: true })).toBe(false);
  expect(launcherSupervisionPolicy({ name: "grok", source: "grok", assistant: true })).toBe(false);
  expect(launcherSupervisionPolicy({ name: "codex", source: "path", agent: "codex" })).toBe(true);
});
it("a synthetic execution route attests supervision only on the runtimes the node attests (claude, codex)", () => {
  // the node's assistant.segment.check: `policy := agent == "claude" || agent == "codex"` for a managed route's alias
  for (const runtime of ["claude", "codex", " Claude "]) expect(routeSupervisionPolicy(runtime)).toBe(true);
  for (const runtime of ["agy", "opencode", "pi", "grok", "", undefined]) expect(routeSupervisionPolicy(runtime)).toBe(false);
});
