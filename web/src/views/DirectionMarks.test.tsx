// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { initI18n } from "../i18n";
import { DirectionCountsText, DirectionStateText } from "./DirectionMarks";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("zh-Hans");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  await initI18n("zh-Hans");
});

describe("DirectionStateText", () => {
  it("renders waiting tasks in calm neutral ink across zh-Hans, en, and ja without orange Working styling", async () => {
    const cases = [
      { locale: "zh-Hans" as const, pr: "等 PR 合并", reviewMerge: "等评审合并", external: "等外部进展", prereq: "等前置结果", generic: "待唤醒", working: "进行中" },
      { locale: "en" as const, pr: "Waiting for PR merge", reviewMerge: "Waiting for review or merge", external: "Waiting on external update", prereq: "Waiting on", generic: "Waiting", working: "Working" },
      { locale: "ja" as const, pr: "PR のマージ待ち", reviewMerge: "レビュー・マージ待ち", external: "外部の進展待ち", prereq: "結果待ち", generic: "待機中", working: "作業中" },
    ];
    for (const tc of cases) {
      await initI18n(tc.locale);
      act(() => root.render(
        <div key={tc.locale}>
          <DirectionStateText state="working" />
          <DirectionStateText state="waiting" waitKind="pr_merge" />
          <DirectionStateText state="waiting" waitKind="merge_review" />
          <DirectionStateText state="waiting" waitKind="external_event" />
          <DirectionStateText state="waiting" waitKind="todo_handoff" />
          <DirectionStateText state="waiting" />
        </div>,
      ));
      const spans = [...host.querySelectorAll<HTMLElement>("[data-task-state]")];
      expect(spans).toHaveLength(6);
      expect(spans[0]!.textContent).toBe(tc.working);
      expect(spans[0]!.className).toContain("text-orange");

      const waitingSpans = spans.slice(1);
      expect(waitingSpans.map((el) => el.textContent)).toEqual([tc.pr, tc.reviewMerge, tc.external, tc.prereq, tc.generic]);
      for (const el of waitingSpans) {
        expect(el.dataset.taskState).toBe("waiting");
        expect(el.className).toContain("text-ink-2");
        expect(el.className).not.toContain("text-orange");
      }
    }
  });
  it("applies right-aligned locale-sized flex-basis slots only when aligned is set", async () => {
    const cases = [
      { locale: "zh-Hans" as const, basis: "basis-[3.75rem]", label: "等外部进展" },
      { locale: "en" as const, basis: "basis-[5.25rem]", label: "Waiting on external update" },
      { locale: "ja" as const, basis: "basis-[4.75rem]", label: "外部の進展待ち" },
    ];
    for (const tc of cases) {
      await initI18n(tc.locale);
      act(() => root.render(
        <div key={tc.locale}>
          <DirectionStateText state="waiting" waitKind="external_event" />
          <DirectionStateText state="waiting" waitKind="external_event" aligned />
        </div>,
      ));
      const [plain, aligned] = [...host.querySelectorAll<HTMLElement>("[data-task-state]")];
      expect(plain!.className.split(/\s+/)).toContain("shrink-0");
      expect(plain!.className).not.toContain("text-right");
      expect(plain!.getAttribute("title")).toBeNull();

      const alignedClasses = aligned!.className.split(/\s+/);
      expect(alignedClasses).toContain("text-right");
      expect(alignedClasses).toContain("min-w-0");
      expect(alignedClasses).toContain("shrink");
      expect(alignedClasses).toContain("truncate");
      expect(alignedClasses).toContain(tc.basis);
      expect(alignedClasses).not.toContain("shrink-0");
      expect(aligned!.getAttribute("title")).toBe(tc.label);
    }
  });
});

describe("DirectionCountsText", () => {
  it("shows no running arc when a direction only has idle waiting tasks", () => {
    act(() => root.render(
      <DirectionCountsText direction={{ counts: { working: 0, waiting: 2, needs_you: 0, stuck: 0, review: 0 }, running: false }} />,
    ));
    expect(host.textContent).toBe("");
    expect(host.querySelector('[data-state="working"]')).toBeNull();
  });
});
