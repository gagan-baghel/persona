// A module the host refuses (#13434, docs/web/web.md "Modules"): the list registers at App.tsx's load, so in a
// production build one bad descriptor is logged and left out while the others register; in development and tests the
// refusal throws, so a bad module cannot land.
import { afterEach, describe, expect, it, vi } from "vitest";
import { loadModule, registeredModules, registerModule, resetModulesForTest, type ModuleDescriptor } from "../core/module-host";
import { MODULES, registerModules } from "./";

const module = (id: string, over: Partial<ModuleDescriptor> = {}): ModuleDescriptor => ({ id, title: () => id, description: () => id, load: async () => ({}), ...over });
// refused: its page would take a core address
const bad = module("garden", { routes: [{ base: "inbox", title: () => "x" }] });
const good = module("yard", { routes: [{ base: "yard", title: () => "Yard" }] });

afterEach(() => {
  resetModulesForTest();
  registerModules(); // back to the list as the app has it
});

describe("registering the list", () => {
  it("throws on a refused module in development and tests", () => {
    resetModulesForTest();
    expect(import.meta.env.PROD).toBe(false);
    expect(() => registerModules([bad, good])).toThrow(/core address/);
  });

  it("in production, logs a refused module and registers the rest", () => {
    resetModulesForTest();
    const report = vi.fn();
    registerModules([bad, good], false, report);
    expect(registeredModules().map((d) => d.id)).toEqual(["yard"]);
    expect(report).toHaveBeenCalledTimes(1);
    expect(report.mock.calls[0]![0]).toContain('module "garden"');
    expect(String(report.mock.calls[0]![1])).toMatch(/core address/);
  });

  it("requires a single owner and a renderer for a file preview", async () => {
    resetModulesForTest();
    registerModule(module("documents", { filePreviews: ["office"] }));
    expect(() => registerModule(module("other", { filePreviews: ["office"] }))).toThrow(/documents/);
    await expect(loadModule("documents")).rejects.toThrow(/does not draw/);
  });

  it("requires a single live mailbox provider with an implementation", async () => {
    resetModulesForTest();
    registerModule(module("messages", { mailbox: true }));
    expect(() => registerModule(module("other", { mailbox: true }))).toThrow(/mailbox/);
    await expect(loadModule("messages")).rejects.toThrow(/mailbox/);
  });

  it("validates modelsPages and newAgentSlots registrations and implementations", async () => {
    resetModulesForTest();
    expect(() => registerModule(module("bad-core-page", { modelsPages: [{ key: "connections", label: () => "x", hint: () => "y" }] }))).toThrow(/core page/);
    expect(() => registerModule(module("bad-slot", { newAgentSlots: ["unknown.slot" as never] }))).toThrow(/New Agent slot/);
    registerModule(module("first-pools", { modelsPages: [{ key: "pools", before: "connections", label: () => "Pools", hint: () => "h" }], newAgentSlots: ["advanced.options"] }));
    expect(() => registerModule(module("second-pools", { modelsPages: [{ key: "pools", label: () => "Pools", hint: () => "h" }] }))).toThrow(/first-pools/);
    await expect(loadModule("first-pools")).rejects.toThrow(/Models page "pools".*New Agent slot "advanced\.options"/);
  });

  it("includes execution-pools gated on module.execution-pools", () => {
    resetModulesForTest();
    registerModules();
    const ep = registeredModules().find((d) => d.id === "execution-pools");
    expect(ep).toBeDefined();
    expect(ep?.feature).toBe("module.execution-pools");
    expect(ep?.modelsPages?.map((p) => p.key)).toEqual(["pools"]);
    expect(ep?.settingsRows).toEqual(["models.computers"]);
    expect(ep?.newAgentSlots).toEqual(["advanced.options"]);
  });

  it("includes personal-todos gated on module.personal-todos", () => {
    resetModulesForTest();
    registerModules();
    const pt = registeredModules().find((d) => d.id === "personal-todos");
    expect(pt).toBeDefined();
    expect(pt?.feature).toBe("module.personal-todos");
    expect(pt?.routes?.map((r) => r.base)).toEqual(["personal-todos"]);
    expect(pt?.i18nNamespaces).toEqual(["personal-todos"]);
  });

  it("includes task-workspace gated on module.task-workspace with tasksSlots and settingsTabs", () => {
    resetModulesForTest();
    registerModules();
    const tw = registeredModules().find((d) => d.id === "task-workspace");
    expect(tw).toBeDefined();
    expect(tw?.feature).toBe("module.task-workspace");
    expect(tw?.tasksSlots).toEqual(["tasks.page", "tasks.detail"]);
    expect(tw?.settingsTabs?.map((s) => s.key)).toEqual(["task-workspace"]);
    expect(tw?.i18nNamespaces).toEqual(["task-workspace"]);
  });

  it("registers each module once, however often it runs", () => {
    resetModulesForTest();
    registerModules();
    registerModules();
    expect(registeredModules()).toEqual(MODULES);
    expect(() => registerModule(MODULES[0]!)).toThrow(/twice/);
  });
});
