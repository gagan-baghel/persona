// @vitest-environment jsdom
import { beforeAll, describe, expect, it } from "vitest";
import { initI18n } from "../../../i18n";
import { getWorkbenchRegion, type WorkbenchManagementLink } from "../interface-layout-catalog";
import type { LayoutHistoryEntry } from "../interface-layout-history";
import {
  formatClients,
  formatHistoryRelativeTime,
  formatHistorySummary,
  formatLimitTextFor,
  formatManagementLinkText,
  formatManagementLinkTitle,
  historyReasonLabel,
  visibilityLabelFor,
  visibilityModesFor,
} from "./workbenchFormatters";

beforeAll(async () => {
  await initI18n("en");
});

describe("workbenchFormatters", () => {
  it("resolves visibility modes and labels for ordered_with_more, ordered_pinned, and mobile-tab-bar", () => {
    const header = getWorkbenchRegion("core/conversation.header")!;
    const chrome = getWorkbenchRegion("core/conversation.chrome")!;
    const mobileTabs = getWorkbenchRegion("core/navigation.mobile-tab-bar")!;

    expect(visibilityModesFor(header)).toEqual(["pinned", "more", "hidden"]);
    expect(visibilityModesFor(chrome)).toEqual(["pinned", "hidden"]);
    expect(visibilityModesFor(mobileTabs)).toEqual(["pinned", "hidden"]);

    expect(visibilityLabelFor(header, "pinned")).toBeTruthy();
    expect(visibilityLabelFor(header, "more")).toBeTruthy();
    expect(visibilityLabelFor(mobileTabs, "pinned")).not.toBe(visibilityLabelFor(mobileTabs, "hidden"));
  });

  it("formats display limits distinctly for sidebar conversations vs generic unlimited regions", () => {
    const header = getWorkbenchRegion("core/conversation.header")!;
    const sidebarConv = getWorkbenchRegion("core/navigation.sidebar-conversations")!;

    expect(formatLimitTextFor(header, 0)).not.toBe(formatLimitTextFor(sidebarConv, 0));
    expect(formatLimitTextFor(header, 4)).toContain("4");
  });

  it("formats history relative times, reasons, and multi-source summaries", () => {
    const now = 1_700_000_000_000;
    expect(formatHistoryRelativeTime(now - 20_000, now)).toBeTruthy();
    expect(formatHistoryRelativeTime(now - 5 * 60_000, now)).toContain("5");
    expect(formatHistoryRelativeTime(now - 2 * 3_600_000, now)).toContain("2");
    expect(formatHistoryRelativeTime(now - 3 * 86_400_000, now)).toContain("3");

    expect(historyReasonLabel("pre_edit")).toBeTruthy();
    expect(historyReasonLabel("settled")).toBeTruthy();
    expect(historyReasonLabel("before_restore")).toBeTruthy();
    expect(historyReasonLabel("before_rollback")).toBeTruthy();

    const baseEntry: LayoutHistoryEntry = {
      id: "h1",
      scope: "web:regular",
      createdAt: now,
      reason: "settled",
      fingerprint: "fp1",
      payload: {
        publicOverrides: [],
      },
      summary: {
        publicRegions: 0,
        publicOverrides: 0,
        regionIds: [],
        hasPrivateOverrides: false,
        hasSidebarCustom: false,
        hasOverviewCustom: false,
      },
    };
    const defaultSummary = formatHistorySummary(baseEntry);
    expect(defaultSummary).toBeTruthy();

    const richSummary = formatHistorySummary({
      ...baseEntry,
      summary: {
        publicRegions: 2,
        publicOverrides: 5,
        regionIds: ["core/conversation.header", "core/composer.actions"],
        hasPrivateOverrides: true,
        hasSidebarCustom: true,
        hasOverviewCustom: true,
      },
    });
    expect(richSummary).not.toBe(defaultSummary);
    expect(richSummary.split(" · ").length).toBeGreaterThanOrEqual(5);
  });

  it("formats platform lists and assistant-scoped management links", () => {
    expect(formatClients(["web", "ios"])).toContain(" · ");

    const link: WorkbenchManagementLink = {
      labelKey: "settings-ui-layout.item_saved_prompts",
      targetNameKey: "settings-ui-layout.item_saved_prompts",
      route: { category: "skills", anchor: "saved-prompts" },
      assistantScoped: true,
    };
    expect(formatManagementLinkTitle(link, "Nova")).toContain("Nova");
    expect(formatManagementLinkText(link, "Nova", false)).toContain("Nova");
    expect(formatManagementLinkText(link, "Nova", true)).not.toContain("Nova");
  });
});
