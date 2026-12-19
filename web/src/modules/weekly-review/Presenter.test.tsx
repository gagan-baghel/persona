// @vitest-environment jsdom
// The weekly review presenter (docs/assistant/weekly-review.md) on the shared samples (spec/fixtures/weekly-review): it
// draws every page kind as the hub sent it, turns with the keys and the dots, and keeps a page of a newer kind readable.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { formatLocale, t } from "../../i18n";
import type { WeeklyReview } from "../../lib/weekly-review-wire";
import { Presenter } from "./Presenter";
import samples from "../../../../spec/fixtures/weekly-review/cases.json";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const cases = samples as { cases: { name: string; expected: { definition: string; value: unknown } }[] };
const ready = cases.cases.find((c) => c.expected.definition === "WeeklyReview" && (c.expected.value as WeeklyReview).state === "ready")!.expected.value as WeeklyReview;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const kind = () => host.querySelector("[data-kind]")?.getAttribute("data-kind");
const press = (key: string) => act(() => { window.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true })); });

describe("the presenter", () => {
  it("draws each page as the hub sent it and turns with the keys", () => {
    act(() => root.render(<Presenter review={ready} />));
    expect(host.querySelector("h1")?.textContent).toBe(ready.title);
    expect(kind()).toBe("summary");
    // the summary's numbers, as sent
    expect(host.textContent).toContain("12");
    expect(host.textContent).toContain(ready.pages![0]!.lead!);
    expect(host.textContent).toContain(t("weekly-review.page_of", { n: 1, total: 8 }));

    press("ArrowRight");
    // what Persona read of the week: rows as the hub wrote them
    expect(kind()).toBe("highlights");
    expect(host.textContent).toContain("The sign-in redesign shipped");

    press("ArrowRight");
    expect(kind()).toBe("done");
    expect(host.textContent).toContain("Ship the sign-in redesign");
    expect(host.textContent).toContain(t("weekly-review.more", { count: 10 }));

    press("ArrowRight");
    press("ArrowRight");
    expect(kind()).toBe("effort");
    // bars against the largest, with the unit worded here
    const bars = [...host.querySelectorAll<HTMLElement>("[data-bar]")].map((b) => b.style.width);
    expect(bars).toEqual(["100%", `${(3 / 7) * 100}%`, `${(2 / 7) * 100}%`]);
    expect(host.textContent).toContain(t("weekly-review.unit_todos", { count: 7 }));

    press("ArrowRight");
    expect(kind()).toBe("rhythm");
    // one row per day, 24 cells each, a cell with messages titled with its count
    const grid = host.querySelector("[role=img]")!;
    expect(grid.querySelectorAll("[title]").length).toBe(48);
    // the first day's 10:00 had 5 messages, the week's busiest hour: full strength; its 09:00 had 3
    const row = grid.children[0]!;
    expect((row.children[1 + 10] as HTMLElement).style.opacity).toBe("1");
    expect((row.children[1 + 9] as HTMLElement).getAttribute("title")).toContain("09:00");
    expect((row.children[1 + 9] as HTMLElement).style.opacity).toBe("0.7");
    expect((grid.children[1]!.children[1 + 9] as HTMLElement).style.opacity).toBe("");

    press("End");
    expect(kind()).toBe("sources");
    press("ArrowRight"); // the last page stays
    expect(kind()).toBe("sources");
    press("Home");
    expect(kind()).toBe("summary");
    press("ArrowLeft"); // and the first
    expect(kind()).toBe("summary");
  });

  it("shows the window as seven dates, the last inclusive", () => {
    const day = new Intl.DateTimeFormat(formatLocale(), { month: "short", day: "numeric" });
    const from = new Date(2026, 10, 28, 0, 0, 0);
    const lastDay = new Date(2026, 11, 4, 12, 0, 0);
    const fridayAfternoon = new Date(2026, 11, 4, 17, 0, 0);
    const saturdayMidnight = new Date(2026, 11, 5, 0, 0, 0);
    const seven = t("weekly-review.window", { from: day.format(from), to: day.format(lastDay) });
    // ends Friday 17:00: Saturday to Friday
    act(() => root.render(<Presenter review={{ ...ready, from: from.toISOString(), to: fridayAfternoon.toISOString() }} />));
    expect(host.querySelector("header p")?.textContent).toBe(seven);
    // ends at midnight: the day before is the last
    act(() => root.render(<Presenter review={{ ...ready, from: from.toISOString(), to: saturdayMidnight.toISOString() }} />));
    expect(host.querySelector("header p")?.textContent).toBe(seven);
  });

  it("turns with the dots and the buttons", () => {
    act(() => root.render(<Presenter review={ready} />));
    const dots = host.querySelectorAll<HTMLButtonElement>("[role=tab]");
    expect(dots.length).toBe(8);
    act(() => dots[3]!.click());
    expect(kind()).toBe("stuck");
    expect(dots[3]!.getAttribute("aria-selected")).toBe("true");
    act(() => host.querySelector<HTMLButtonElement>(`[aria-label="${t("weekly-review.previous")}"]`)!.click());
    expect(kind()).toBe("done");
  });

  it("leaves the keys alone while a field has focus", () => {
    act(() => root.render(<><input data-testid="field" /><Presenter review={ready} /></>));
    const field = host.querySelector<HTMLInputElement>("[data-testid=field]")!;
    act(() => { field.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true })); });
    expect(kind()).toBe("summary");
  });

  it("draws a page of a kind it does not know from its items and measures", () => {
    const newer = {
      ...ready,
      pages: [{ kind: "next_week", title: "Next week", lead: "Three things first.", items: [{ text: "Finish the billing proposal" }],
        measures: [{ label: "Planned", value: 3, unit: "todos" }] }],
    } as unknown as WeeklyReview;
    act(() => root.render(<Presenter review={newer} />));
    expect(kind()).toBe("next_week");
    expect(host.textContent).toContain("Finish the billing proposal");
    expect(host.textContent).toContain(t("weekly-review.unit_todos", { count: 3 }));
    // one page: no dots, no buttons
    expect(host.querySelectorAll("[role=tab]").length).toBe(0);
  });
});
