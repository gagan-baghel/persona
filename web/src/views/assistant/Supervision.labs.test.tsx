// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it } from "vitest";
import { t } from "../../i18n";
import { writeReviewReportLab } from "../../lib/labs";
import type { Todo } from "../../lib/todos";
import { LatestReport } from "./Supervision";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const todo: Todo = {
  id: "demo", title: "Update the guide", created_at: "2026-12-06T08:00:00Z", updated_at: "2026-12-06T08:00:00Z",
  supervision: { supervisor: "main", progress: {
    kind: "done",
    text: "The **guide** is ready.",
    line: "**The guide** is ready to share.",
    detail: "## Notes\n\n- Full report with `test output`.",
  } },
};

afterEach(() => { writeReviewReportLab(false); });

it("folds only the opted-in banner, previews plain text, and shows the original on request", () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const button = () => host.querySelector("button")!;
  try {
    act(() => root.render(<LatestReport todo={todo} banner />));
    expect(button().getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector("code")?.textContent).toBe("test output");
    act(() => { writeReviewReportLab(true); });
    expect(button().getAttribute("aria-expanded")).toBe("false");
    expect(button().textContent).toBe(t("assistant-tasks.report_show_full"));
    expect(host.textContent).toContain("The guide is ready to share.");
    expect(host.textContent).not.toContain("**");
    expect(host.textContent).not.toContain("test output");
    act(() => button().click());
    expect(button().getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector("code")?.textContent).toBe("test output");
    act(() => button().click());
    expect(button().getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector("code")).toBeNull();

    act(() => root.render(<LatestReport todo={todo} />));
    expect(host.querySelector("code")?.textContent).toBe("test output");
    expect(host.querySelector("button")).toBeNull();

    const progress = { ...todo.supervision!.progress!, line: undefined };
    act(() => root.render(<LatestReport todo={{ ...todo, supervision: { supervisor: "main", progress } }} banner />));
    expect(host.textContent).toContain("The guide is ready.");
    act(() => { writeReviewReportLab(false); });
    expect(button().getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector("code")?.textContent).toBe("test output");
  } finally {
    act(() => root.unmount());
  }
});
