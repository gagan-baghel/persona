import { primaryWaitMatchesPR } from "../features/tasks/primary-wait";
import { todoBlockerID, type TodoPrimaryWait } from "./todo-wait-wire";
import { beforeAll, describe, expect, it } from "vitest";
import { initI18n, t } from "../i18n";
import { waitName } from "./state-labels";
import {
  selectSlimLine2Badges,
  slimSecondaryCue,
  slimWaitCue,
} from "./todo-slim-row";
import type { Todo } from "./todos";

beforeAll(async () => {
  await initI18n("zh-Hans");
});

const baseTodo = (patch: Partial<Todo> = {}): Todo => ({
  id: "todo_row_1",
  title: "Sample task",
  created_at: "2026-11-28T00:00:00Z",
  updated_at: "2026-11-28T01:00:00Z",
  ...patch,
});

describe("selectSlimLine2Badges (#17696)", () => {
  it("caps badges to 1 highest-signal item when a wait/decision cue is present", () => {
    const result = selectSlimLine2Badges(
      {
        parentGoal: true,
        goalBlocked: true,
        childWorking: true,
        mergeTrain: true,
        direction: true,
        project: true,
        repoGate: true,
        repoCount: true,
      },
      { hasCue: true },
    );
    expect(result.shown).toEqual(["goal_blocked"]);
    expect(result.omittedCount).toBe(7);
  });

  it("prioritizes repo_gate over mergetrain, parent_goal, direction, project, and repo_count when cue is present", () => {
    const result = selectSlimLine2Badges(
      {
        repoGate: true,
        mergeTrain: true,
        parentGoal: true,
        direction: true,
        project: true,
        repoCount: true,
      },
      { hasCue: true },
    );
    expect(result.shown).toEqual(["repo_gate"]);
    expect(result.omittedCount).toBe(5);
  });

  it("allows up to 2 highest-signal badges when no primary cue is present", () => {
    const result = selectSlimLine2Badges(
      {
        childNeedsYou: true,
        childWorking: true,
        direction: true,
        project: true,
        repoCount: true,
      },
      { hasCue: false },
    );
    expect(result.shown).toEqual(["child_needs_you", "child_working"]);
    expect(result.omittedCount).toBe(3);
  });

  it("reserves full space for cue when an inline action button is also shown", () => {
    const withCueAndAction = selectSlimLine2Badges(
      { direction: true, project: true, repoGate: true },
      { hasCue: true, hasAction: true },
    );
    expect(withCueAndAction.shown).toEqual([]);
    expect(withCueAndAction.omittedCount).toBe(3);

    const noCueWithAction = selectSlimLine2Badges(
      { direction: true, project: true },
      { hasCue: false, hasAction: true },
    );
    expect(noCueWithAction.shown).toEqual(["direction"]);
    expect(noCueWithAction.omittedCount).toBe(1);
  });
});

describe("slimWaitCue & slimSecondaryCue (#17938)", () => {
  const line1PrURL = "https://github.com/example/release/pull/1446";
  const target = { target_kind: "pull_request", repo_key: "github.com/example/release", pr_number: 1446 } as const;
  it("matches PR identity across URL forms and keeps the same number in a different repo distinct", () => {
    const wait: TodoPrimaryWait = { kind: "pr_merge", waiting_on: "Different caption", ...target };
    expect(primaryWaitMatchesPR(wait, line1PrURL + "/files?view=split")).toBe(true);
    expect(primaryWaitMatchesPR(wait, "https://github.com/example/other/pull/1446")).toBe(false);
    expect(primaryWaitMatchesPR(wait, line1PrURL + "7")).toBe(false);
    expect(primaryWaitMatchesPR(wait, "PR #1446")).toBe(false);
  });

  it("uses concise prerequisite wording without verbose 等待外部变化： prefix and resolves raw todo_... IDs", async () => {
    await initI18n("zh-Hans");
    const todosById = new Map<string, Pick<Todo, "id" | "title">>([
      ["todo_e8acf635da201b7a", { id: "todo_e8acf635da201b7a", title: "治理 Steam 扩展全链路" }],
    ]);

    // Prerequisite blocker with readable title
    const prereqTodo = baseTodo({
      active_blockers: [{ id: todoBlockerID("b1"), kind: "todo_done", target_ref: "todo_e8acf635da201b7a", state: "active" }],
      wait: { kind: "external_event", waiting_on: "治理 Steam 扩展全链路" },
    });
    const prereqCue = slimWaitCue(prereqTodo, prereqTodo.wait!, { todosById });
    expect(prereqCue.text).toBe("等前置：治理 Steam 扩展全链路");
    expect(prereqCue.text).not.toContain("等待外部变化");

    // Raw todo_... wait target resolves via todosById
    const rawTodoWait = baseTodo({
      wait: { kind: "external_event", waiting_on: "todo_e8acf635da201b7a" },
    });
    expect(slimWaitCue(rawTodoWait, rawTodoWait.wait!, { todosById }).text).toBe("等前置：治理 Steam 扩展全链路");

    // Unknown raw todo_... never leaks the raw ID
    const unknownRawWait = baseTodo({
      wait: { kind: "external_event", waiting_on: "todo_missing99999" },
    });
    const unknownText = slimWaitCue(unknownRawWait, unknownRawWait.wait!, { todosById }).text;
    expect(unknownText).not.toContain("todo_missing99999");
    expect(unknownText).toBe("等前置：前置任务");

    // Generic external wait uses concise "等：..." prefix
    const genericWait = baseTodo({
      wait: { kind: "external_event", waiting_on: "上游发布镜像" },
    });
    expect(slimWaitCue(genericWait, genericWait.wait!).text).toBe("等：上游发布镜像");
  });

  it("uses the shared external wait label when there is no target or reason", async () => {
    await initI18n("en");
    try {
      const wait = { kind: "external_event" } as const;
      expect(slimWaitCue(baseTodo({ wait }), wait).text).toBe(waitName("external"));
    } finally {
      await initI18n("zh-Hans");
    }
  });

  it("omits duplicate line-1 PR number on wait cues and maps PR blockers concisely across locales", async () => {
    await initI18n("zh-Hans");
    const dupExternal = baseTodo({
      pr_url: "https://github.com/nwverse/persona/pull/1446",
      primary_wait: { ...target, kind: "external_event", waiting_on: "PR #1446 (nwverse/persona)" },
    });
    const cue1 = slimSecondaryCue(
      dupExternal,
      { urgentLead: "", urgentText: "", orphaned: false },
      { failedOpen: false, held: null, overdue: false, line1PrURL },
    );
    expect(cue1?.text).toBe("待合入");
    expect(cue1?.text).not.toContain("1446");

    const dupReview = baseTodo({
      pr_url: "https://github.com/nwverse/persona/pull/1446",
      primary_wait: { ...target, kind: "merge_review", waiting_on: "PR #1446 (nwverse/persona)" },
    });
    expect(slimWaitCue(dupReview, dupReview.primary_wait!, { line1PrURL }).text).toBe("待审阅");

    const dupPrBlocker = baseTodo({
      pr_url: "https://github.com/nwverse/persona/pull/1446",
      primary_wait: { ...target, kind: "pr_merge", waiting_on: "PR #1446", pr_blockers: ["checks_failing"] },
    });
    const ciCue = slimWaitCue(dupPrBlocker, dupPrBlocker.primary_wait!, { line1PrURL });
    expect(ciCue.text).toBe("CI 失败");
    expect(ciCue.tone).toBe("red");

    // English and Japanese parity
    await initI18n("en");
    expect(slimWaitCue(dupReview, dupReview.primary_wait!, { line1PrURL }).text).toBe("Awaiting review");
    expect(slimWaitCue(dupPrBlocker, dupPrBlocker.primary_wait!, { line1PrURL }).text).toBe("CI failed");

    await initI18n("ja");
    expect(slimWaitCue(dupReview, dupReview.primary_wait!, { line1PrURL }).text).toBe("レビュー待ち");
    expect(slimWaitCue(dupPrBlocker, dupPrBlocker.primary_wait!, { line1PrURL }).text).toBe("CI 失敗");
    await initI18n("zh-Hans");
  });

  it("aligns PR blocker severity to ci > conflict > changes and shows working progress cue when unblocked (#18345)", async () => {
    await initI18n("en");
    const multiBlocker = baseTodo({
      pr_url: "https://github.com/nwverse/persona/pull/18409",
      wait: {
        kind: "pr_merge",
        url: "https://github.com/nwverse/persona/pull/18409",
        waiting_on: "PR #18409",
        pr_blockers: ["changes_requested", "conflicts", "checks_failing"],
      },
    });
    expect(slimWaitCue(multiBlocker, multiBlocker.wait!, { line1PrURL: multiBlocker.pr_url })).toMatchObject({
      tone: "red",
      text: "CI failed",
    });

    const conflictAndChanges = baseTodo({
      pr_url: "https://github.com/nwverse/persona/pull/18409",
      wait: {
        kind: "pr_merge",
        url: "https://github.com/nwverse/persona/pull/18409",
        waiting_on: "PR #18409",
        pr_blockers: ["changes_requested", "conflicts"],
      },
    });
    expect(slimWaitCue(conflictAndChanges, conflictAndChanges.wait!, { line1PrURL: multiBlocker.pr_url })).toMatchObject({
      tone: "red",
      text: "Conflicts",
    });

    // Unblocked working row shows concise progress cue on line 2
    const workingCue = slimSecondaryCue(
      baseTodo(),
      { urgentLead: "", urgentText: "Running vitest suite", orphaned: false },
      { effectiveSection: "working", failedOpen: false, held: null, overdue: false },
    );
    expect(workingCue).toEqual({
      tone: "muted",
      text: "Running vitest suite",
      testId: "todo-slim-cue",
    });

    // When overdue due date is already shown on line 1, line 2 does not duplicate it
    const noDupOverdue = slimSecondaryCue(
      baseTodo(),
      { urgentLead: "", urgentText: "", orphaned: false },
      { effectiveSection: "todo", failedOpen: false, held: null, due: "Nov 1", overdue: true, hideOverdueDue: true },
    );
    expect(noDupOverdue).toBeNull();
    await initI18n("zh-Hans");
  });
});

describe("slimSecondaryCue for owner attention", () => {
  it.each([
    ["en", "Completed, unread"],
    ["zh-Hans", "已完成，待查看"],
    ["ja", "完了・未読"],
  ] as const)("uses a neutral completion cue in %s and keeps real decisions prominent", async (locale, message) => {
    await initI18n(locale);
    const view = { urgentLead: "", urgentText: "", orphaned: false, owner: "owner_decides" } as const;
    const options = { effectiveSection: "waiting", failedOpen: false, held: null, overdue: false } as const;
    const summary = { phase: "needs_you", section: "needs_you", rank: 0 } as const;
    const finished = baseTodo({ view: { ...summary, reason: "finished_unseen" } });
    const decision = baseTodo({ view: { ...summary, reason: "owner_decides" } });
    expect(slimSecondaryCue(finished, view, options)).toMatchObject({ tone: "muted", text: message });
    expect(slimSecondaryCue(decision, view, options)).toMatchObject({
      tone: "attention",
      text: t("todos.owner_why_owner_decides"),
    });
  });
});
