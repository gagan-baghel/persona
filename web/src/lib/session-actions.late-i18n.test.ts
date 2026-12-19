import { describe, expect, it, vi } from "vitest";
import type { Session } from "./types";

// The normal test setup loads zh-Hans before importing test modules. This file deliberately starts a fresh module
// graph with no catalog, as a feature entry evaluated before its strings arrive would be.
describe("session action text with a late catalog", () => {
  it("builds menu labels and details when they are read, not when the module loads", async () => {
    vi.resetModules();
    const actions = await import("./session-actions");
    const header = await import("./header-mode");
    const routines = await import("./routines");
    const { initI18n, t } = await import("../i18n");

    // t() returns the key before the catalog is there; the menu must not keep that snapshot.
    expect(actions.modeTitle("default")).toBe("lib-session-actions.mode_default");

    await initI18n("en");

    expect(t("lib-session-actions.mode_default")).toBe("Default permissions");
    expect(actions.modeTitle("default")).toBe("Default permissions");
    expect(actions.effortTitle("high")).toBe("High");
    expect(actions.effortTitle("auto")).toBe("Default");
    expect(actions.listedModeOption("default")).toMatchObject({
      title: "Launcher default",
      detail: "Its own approval settings decide what it asks, and may already allow everything",
    });
    expect(actions.bypassWarning()).toBe("Full access: edits files and runs commands without asking");
    expect(routines.modeLabel("plan")).toBe("Plan mode");
    expect(routines.effortLabel("high")).toBe("High");

    const assistantBypass = actions.switchableModes(true).find((mode) => mode.id === actions.BYPASS_MODE)!;
    expect(assistantBypass.title).toBe("Full access");
    expect(assistantBypass.detail).toBe(t("lib-session-actions.mode_bypass_permissions_assistant_detail"));

    const session = {
      machine_id: "m",
      session_id: "s",
      permission_mode: "default",
    } as Session;
    const rows = header.modeMenuItems(session, () => {});
    expect(rows[0]).toMatchObject({
      key: "default",
      label: "Default permissions",
      detail: "Asks before editing files or running commands",
    });
    expect(rows.some((row) => row.label.startsWith("lib-session-actions."))).toBe(false);
  });
});
