import { afterEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => vi.fn());
vi.mock("./api", () => ({ api }));

import { forgetProviderNames, launcherTitle, loadProviderNames, namedLauncher, namesFromProviders, providerIdNote, providerLabel, providerTitle } from "./provider-names";
import { ingestLauncherDrivers, resetDriverStore } from "./driver-store";
import type { DriverDescriptorWire } from "./types";

describe("provider names", () => {
  it("leads with the display name and keeps the ID as the note", () => {
    const l = { name: "team-relay", display_name: "我的中转 站" };
    expect(providerTitle(l)).toBe("我的中转 站");
    expect(providerIdNote(l)).toBe("team-relay");
    expect(providerLabel(l)).toBe("我的中转 站 (team-relay)");
  });

  it("shows the ID alone without a display name, a blank one, or one equal to the ID", () => {
    for (const l of [{ name: "cc_glm" }, { name: "cc_glm", display_name: "  " }, { name: "cc_glm", display_name: "cc_glm" }]) {
      expect(providerTitle(l)).toBe("cc_glm");
      expect(providerIdNote(l)).toBe("");
      expect(providerLabel(l)).toBe("cc_glm");
    }
  });

  it("trims the display name", () => {
    expect(providerTitle({ name: "glm", display_name: " Zhipu GLM " })).toBe("Zhipu GLM");
  });

  it("uses readable product names for built-in launchers without repeating their ID as a note", () => {
    const cases: [string, string][] = [
      ["claude", "Claude Code"],
      ["codex", "Codex"],
      ["claude-desktop", "Claude Desktop"],
      ["codex-app", "Codex App"],
      ["agy", "Antigravity CLI"],
      ["omp", "Oh My Pi"],
      ["cursor", "Cursor"],
      ["gemini", "Gemini CLI"],
    ];
    for (const [name, title] of cases) {
      expect(providerTitle({ name })).toBe(title);
      expect(providerTitle({ name, display_name: name })).toBe(title);
      expect(providerTitle({ name, display_name: title })).toBe(title);
      expect(providerIdNote({ name })).toBe("");
      expect(providerIdNote({ name, display_name: title })).toBe("");
      expect(providerLabel({ name })).toBe(title);
    }
    // explicit custom display names still win and retain their startup ID note
    expect(providerTitle({ name: "agy", display_name: "Antigravity" })).toBe("Antigravity");
    expect(providerIdNote({ name: "agy", display_name: "Antigravity" })).toBe("agy");
    expect(providerLabel({ name: "agy", display_name: "Antigravity" })).toBe("Antigravity (agy)");
  });

  it("matches display names case-insensitively with IDs and built-in titles across providerTitle and providerIdNote", () => {
    for (const l of [
      { name: "claude", display_name: "CLAUDE" },
      { name: "claude", display_name: "claude code" },
      { name: "claude", display_name: "Claude Code" },
    ]) {
      expect(providerTitle(l)).toBe("Claude Code");
      expect(providerIdNote(l)).toBe("");
      expect(providerLabel(l)).toBe("Claude Code");
    }
    expect(providerTitle({ name: "codex", display_name: "CODEX" })).toBe("Codex");
    expect(providerIdNote({ name: "codex", display_name: "CODEX" })).toBe("");
    expect(providerLabel({ name: "codex", display_name: "CODEX" })).toBe("Codex");
    expect(providerTitle({ name: "cc_glm", display_name: "CC_GLM" })).toBe("CC_GLM");
    expect(providerIdNote({ name: "cc_glm", display_name: "CC_GLM" })).toBe("");
    expect(providerLabel({ name: "cc_glm", display_name: "CC_GLM" })).toBe("CC_GLM");
  });

  it("uses the TRAE CLI product name for the built-in launcher from older and current hubs", () => {
    for (const display_name of [undefined, "traex", "traecli", "TRAE CLI"]) {
      const launcher = { name: "traex", display_name };
      expect(providerLabel(launcher)).toBe("TRAE CLI");
      expect(namedLauncher("traex", [launcher])).toBe(launcher);
    }
    expect(providerLabel({ name: "traex", display_name: "Work relay" })).toBe("Work relay");
    expect(providerTitle({ name: "traecli" })).toBe("TRAE CLI");
    expect(providerTitle({ name: "traecli", display_name: "Work relay" })).toBe("Work relay");
  });

  it("looks a launcher up by its startup ID", () => {
    const list = [{ name: "glm", display_name: "Zhipu GLM" }, { name: "cc_kimi" }];
    expect(launcherTitle("glm", list)).toBe("Zhipu GLM");
    expect(launcherTitle("cc_kimi", list)).toBe("cc_kimi");
    expect(launcherTitle("gone", list)).toBe("gone");
    expect(launcherTitle("glm", undefined)).toBe("glm");
    expect(namedLauncher("glm", list)).toEqual({ name: "glm", display_name: "Zhipu GLM" });
  });
});

describe("descriptor identity gating", () => {
  const claudeDesc: DriverDescriptorWire = { family: "claude", display_name: "Claude Code", aliases: ["claude-code", "claudecode"] };
  const codexDesc: DriverDescriptorWire = { family: "codex", display_name: "Codex", aliases: ["codex-cli", "codexcli"] };
  const agyDesc: DriverDescriptorWire = { family: "agy", display_name: "Antigravity" };
  const traexDesc: DriverDescriptorWire = { family: "traex", display_name: "TRAE CLI" };

  afterEach(() => resetDriverStore());

  it("keeps a family-wrapping launcher's own ID when it has no display name (cc_glm, codex-work)", () => {
    for (const l of [
      { name: "cc_glm", driver: claudeDesc },
      { name: "codex-work", driver: codexDesc },
    ]) {
      expect(providerTitle(l)).toBe(l.name);
      expect(providerIdNote(l)).toBe("");
      expect(providerLabel(l)).toBe(l.name);
    }
  });

  it("keeps the wrapper ID even when the descriptor is reached through the driver store", () => {
    // ingestion indexes a launcher's own id/agent as resolution keys, so lookupDriver(cc_glm) can return the family
    // descriptor; the identity gate still refuses to title the wrapper with the family product name.
    ingestLauncherDrivers("m1", [{ name: "cc_glm", agent: "cc_glm", driver: claudeDesc }]);
    expect(providerTitle({ name: "cc_glm" })).toBe("cc_glm");
    expect(providerLabel({ name: "cc_glm" })).toBe("cc_glm");
  });

  it("still brands exact built-in IDs whose descriptor identity matches", () => {
    expect(providerTitle({ name: "claude", driver: claudeDesc })).toBe("Claude Code");
    expect(providerTitle({ name: "codex", driver: codexDesc })).toBe("Codex");
    expect(providerTitle({ name: "agy", driver: agyDesc })).toBe("Antigravity");
    expect(providerTitle({ name: "traex", driver: traexDesc })).toBe("TRAE CLI");
    expect(providerIdNote({ name: "claude", driver: claudeDesc })).toBe("");
    expect(providerIdNote({ name: "codex", driver: codexDesc })).toBe("");
  });

  it("accepts a descriptor declared alias after case and separator folding", () => {
    expect(providerTitle({ name: "claude-code", driver: claudeDesc })).toBe("Claude Code");
    expect(providerTitle({ name: "Codex_CLI", driver: codexDesc })).toBe("Codex");
  });

  it("keeps an explicit launcher display name on a wrapper and still notes its startup ID", () => {
    const l = { name: "cc_glm", display_name: "GLM 中转", driver: claudeDesc };
    expect(providerTitle(l)).toBe("GLM 中转");
    expect(providerIdNote(l)).toBe("cc_glm");
    expect(providerLabel(l)).toBe("GLM 中转 (cc_glm)");
  });
});

describe("names from the model configuration", () => {
  it("takes launcher providers, the hub's name as the display name", () => {
    const providers = [
      { id: "launcher.relay-example-com", name: "我的中转 站" },
      { id: "launcher.cc_glm", name: "cc_glm" },
      { id: "launcher.claude", name: "Claude Code default" },
      { id: "legacy.ai", name: "Processing" },
      { id: "plugin.voice", name: "Voice" },
    ];
    expect(namesFromProviders(providers)).toEqual([{ name: "relay-example-com", display_name: "我的中转 站" }, { name: "cc_glm" }]);
    expect(namesFromProviders(undefined)).toEqual([]);
  });
});

describe("loadProviderNames", () => {
  afterEach(() => {
    forgetProviderNames();
    api.mockReset();
  });

  it("reads each assistant's providers once, naming the assistant", async () => {
    api.mockImplementation((_path: string, init: { headers?: Record<string, string> }) =>
      Promise.resolve({ providers: [{ id: "launcher.relay", name: init.headers ? "Other relay" : "Team relay" }] }));
    expect(await loadProviderNames()).toEqual([{ name: "relay", display_name: "Team relay" }]);
    expect(await loadProviderNames("work")).toEqual([{ name: "relay", display_name: "Other relay" }]);
    await loadProviderNames();
    expect(api).toHaveBeenCalledTimes(2);
    expect(api).toHaveBeenNthCalledWith(1, "/model-config", { headers: undefined });
    expect(api).toHaveBeenNthCalledWith(2, "/model-config", { headers: { "X-Persona-Manager": "work" } });
  });

  it("gives no names when the hub can't answer, and asks again next time", async () => {
    api.mockRejectedValueOnce(new Error("404"));
    expect(await loadProviderNames()).toEqual([]);
    api.mockResolvedValueOnce({ providers: [{ id: "launcher.relay", name: "Team relay" }] });
    expect(await loadProviderNames()).toEqual([{ name: "relay", display_name: "Team relay" }]);
  });
});
