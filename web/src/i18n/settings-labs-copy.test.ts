import { describe, expect, it } from "vitest";
import en from "./locales/en/settings-labs.json";
import ja from "./locales/ja/settings-labs.json";
import zhHans from "./locales/zh-Hans/settings-labs.json";
import enTodos from "./locales/en/todos.json";
import jaTodos from "./locales/ja/todos.json";
import zhTodos from "./locales/zh-Hans/todos.json";
import enLater from "./locales/en/assistant-task-actions.json";
import jaLater from "./locales/ja/assistant-task-actions.json";
import zhLater from "./locales/zh-Hans/assistant-task-actions.json";
import zhInbox from "./locales/zh-Hans/inbox-inboxdetail.json";

const locales = { en, ja, "zh-Hans": zhHans };

describe("Settings › Labs copy", () => {
  it.each(Object.entries(locales))("%s keeps tracking IDs and priority jargon out of user-facing copy", (_language, copy) => {
    const text = Object.values(copy).join("\n");
    expect(text).not.toMatch(/#\d{2,}|\bP0\b|tracked in|跟踪议题|追跡イシュー/);
  });

  it.each(Object.entries(locales))("%s drops the graduated Integrations, todos_v2, and tasks_kernel Labs card copy", (_language, copy) => {
    const keys = Object.keys(copy);
    expect(keys.some(key => key.startsWith("integrations_v2_"))).toBe(false);
    expect(keys.some(key => key.startsWith("tasks_kernel_"))).toBe(false);
    for (const retired of [
      "todos_v2_title", "todos_v2_hint", "todos_v2_scope", "todos_v2_activation",
      "todos_v2_rollback", "todos_v2_saved", "todos_v2_unsupported", "todos_v2_prefs_moved_hint",
      "personal_todos_requires_kernel_badge", "personal_todos_status_hidden", "personal_todos_restart_badge",
      "personal_todos_requires_kernel", "personal_todos_restart_note", "personal_todos_pending_restart",
      "personal_todos_open", "task_workspace_requires_kernel", "task_workspace_restart_note",
      "task_workspace_pending_restart", "task_workspace_open",
    ]) {
      expect(keys, retired).not.toContain(retired);
    }
  });

  it.each(Object.entries(locales))("%s explains what the Health layout changes and what rollback keeps", (_language, copy) => {
    expect(copy.health_workspace_title.trim()).not.toBe("");
    expect(copy.health_workspace_activation.trim()).not.toBe("");
    expect(copy.health_workspace_rollback.trim()).not.toBe("");
    expect(copy.health_workspace_requires_health).toContain("›");
    expect(copy.health_workspace_preview_today).not.toBe(copy.health_workspace_preview_chat);
  });

  it.each([
    [en, "Off by default", "default assistant", "keeps"],
    [zhHans, "默认关闭", "默认助手", "保留"],
    [ja, "初期設定ではオフ", "既定のアシスタント", "保持"],
  ] as const)("explains the strength trial's default, scope, activation, and rollback", (copy, off, scope, kept) => {
    expect(copy.health_strength_atlas_hint).toContain(off);
    expect(copy.health_strength_atlas_scope).toContain(scope);
    expect(copy.health_strength_atlas_activation).not.toBe("");
    expect(copy.health_strength_atlas_rollback).toContain(kept);
  });

  it("keeps settings-labs locale keys identical across en, ja, and zh-Hans", () => {
    const enKeys = Object.keys(en).sort();
    expect(Object.keys(ja).sort()).toEqual(enKeys);
    expect(Object.keys(zhHans).sort()).toEqual(enKeys);
  });

  it.each(Object.entries(locales))("%s counts only the supported switches in the workspace summary and shortcut", (_language, copy) => {
    expect(copy.collaboration_workspace_status).toContain("{count}");
    expect(copy.collaboration_workspace_status).toContain("{total}");
    expect(copy.collaboration_workspace_enable_all).not.toMatch(/three|3|三项|3つ/i);
  });

  it.each(Object.entries(locales))("%s drops the graduated Settings preview card copy", (_language, copy) => {
    expect(Object.keys(copy).some(key => key.startsWith("settings_v2_"))).toBe(false);
  });

  it("uses consistent terms in task views and attention settings (#18345)", () => {
    expect(jaTodos.v2_header_needs_you).toContain("要対応");
    expect(ja.todos_v2_pending_review_sla_hint).toContain("要対応");
    expect(ja.todos_v2_pending_review_sla_off).toContain("要対応");
    expect(ja.todos_v2_can_wait_sla_hint).toContain("要対応");
    expect(ja.todos_v2_fold_children_hint).toContain("要対応");

    expect(zhTodos.reorganize_part_of_label).toBe("父目标");
    expect(zhTodos.reorganize_part_of_keep).toContain("父目标");
    expect(zhHans.todos_v2_fold_children_label).toContain("父目标");
    expect(jaTodos.reorganize_part_of_label).toBe("親目標");
    expect(jaTodos.reorganize_part_of_keep).toContain("親目標");
    expect(ja.todos_v2_fold_children_label).toContain("親目標");
    expect(enTodos.reorganize_part_of_keep).toContain("Parent goal");
  });

  it.each([
    [enTodos, enLater, "Waiting", "Inactive", "Later"],
    [zhTodos, zhLater, "等待中", "暂无进展", "稍后处理"],
    [jaTodos, jaLater, "待機中", "動きなし", "あとで対応"],
  ] as const)("keeps external waits, quiet work and the Later action distinct", (todos, later, waiting, stale, action) => {
    expect(todos.section_parked).toBe(waiting);
    expect(todos.section_shelved).toBe(stale);
    expect(later.later).toBe(action);
    expect(later.later_until).toContain("{time}");
  });

  it("uses the same external-wait term in Simplified Chinese in the Inbox and To-dos", () => {
    expect(zhInbox.forward_reason_parked).toBe("任务等待中");
    expect([zhTodos.section_parked, zhTodos.section_shelved, zhInbox.forward_reason_parked].join(" ")).not.toContain("搁置");
  });
});
