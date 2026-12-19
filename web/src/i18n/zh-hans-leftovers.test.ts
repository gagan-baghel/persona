// Simplified Chinese screens that still read English: the Agents filter's and New work session's "Harness", the rename
// dialog's "标签名（herdr tab）", and the command palette's "Workspace · …" headings, which node-palette.ts wrote by
// hand. (herdr is an engine's name, kept as is; Claude's "(Recommended)" suffix is lib/answered.ts's.)
import { describe, expect, it } from "vitest";
import { t } from "./index";

describe("zh-Hans words that were English", () => {
  it("uses plain Agent-tool wording in the filter and consistent kind names in session fields", () => {
    expect(t("lib-agent-filter.filter_harness")).toBe("Agent 工具");
    for (const key of ["work-session.harness", "work-session-browser.harness"]) expect(t(key), key).toBe("Agent 类型");
    expect(t("work-session-browser.unknown_harness")).toBe("未知 Agent 类型");
    expect(t("work-session.harness_changed")).not.toMatch(/harness/i);
  });

  it("names the rename dialog's single field and plain sync hints in Chinese without engine internals (G15)", () => {
    expect(t("chat-sessiondialogs.name")).toBe("名称");
    expect(t("chat-sessiondialogs.rename_hint_unified")).toBe("在支持的情况下，让 Agent 的标签名和会话名保持同步。");
    expect(t("chat-sessiondialogs.rename_hint_tab_only")).toBe("只修改标签名。");
    expect(t("chat-sessiondialogs.rename_hint_agent")).toBe("同时更新 Claude Code 的会话名称。");
    expect(t("chat-sessiondialogs.rename_hint_codex")).toBe("同时更新 Codex 的会话名称。");
    for (const key of ["rename_hint_unified", "rename_hint_tab_only", "rename_hint_agent", "rename_hint_codex"]) {
      expect(t(`chat-sessiondialogs.${key}`)).not.toMatch(/herdr|\/rename|--resume|CLI/);
    }
  });

  it("heads the palette's node commands in the menus' words", () => {
    expect(t("lib-node-palette.section_pane", { name: "整理发布说明" })).toBe("终端 · 整理发布说明");
    expect(t("lib-node-palette.section_tab", { name: "zsh" })).toBe("标签页 · zsh");
    expect(t("lib-node-palette.section_space", { name: "weather" })).toBe("空间 · weather");
  });
});
