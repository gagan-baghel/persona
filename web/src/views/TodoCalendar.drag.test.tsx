// @vitest-environment jsdom
// Dragging a to-do on the calendar (#2045, views/TodoCalendar.tsx): a mouse drag on the axis shows where it would land
// and saves due_at there; a click without a move still opens it; Escape puts it back; it is drawn at the new time while
// saving, and back where it was when saving fails; the All day row and a day of the month take it as a whole; a touch
// that moves before it is held is the page's swipe; held over a band of empty hours, it opens them (#27121). jsdom has no
// layout: the column and the block say where they are, and the axis is where planAxis lays it out (as the page does).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from "vitest";
import { axisY, calendarEntries, planAxis, type DuePatch } from "../lib/todo-calendar";
import type { Todo } from "../lib/todos";
import { TodoCalendar, type CalendarSlot } from "./TodoCalendar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const day = new Date(2026, 10, 12).getTime();
const at = (hour: number, minute = 0, d = 12) => new Date(2026, 10, d, hour, minute).getTime();
const todo = (id: string, extra: Partial<Todo>): Todo => ({ id, title: id, agents: [], ...extra }) as Todo;
/** The day's axis as the page lays it out for these to-dos now (#27121): where a time is, where a to-do's line is. */
const planFor = (todos: Todo[]) => planAxis([day], calendarEntries(todos, { showDone: false, from: day, to: day + 86_400_000, now: Date.now() }), Date.now());
const yOf = (todos: Todo[], minutes: number) => axisY(planFor(todos), minutes);
const lineOf = (todos: Todo[], id: string) => planFor(todos).columns[0].lines.find((l) => l.entry.todoId === id)!.top;

let host: HTMLDivElement;
let root: Root;
let onMove: Mock<(id: string, patch: DuePatch) => Promise<unknown>>;
let onOpen: Mock<(id: string) => void>;
let onAdd: Mock<(slot: CalendarSlot) => void>;
/** What document.elementFromPoint answers: the drop target under the pointer. */
let under: Element | null = null;

function draw(todos: Todo[], mode: "day" | "month" = "day") {
  act(() =>
    root.render(
      <TodoCalendar
        todos={todos}
        lookup={() => undefined}
        mode={mode}
        anchor={day}
        showDone={false}
        onMode={() => {}}
        onAnchor={() => {}}
        onShowDone={() => {}}
        onOpen={onOpen}
        onAdd={onAdd}
        onShowList={() => {}}
        onMove={onMove}
      />,
    ),
  );
}

const entry = (id: string) => host.querySelector<HTMLElement>(`[data-testid="todo-calendar-entry"][data-todo-id="${id}"]`)!;
const ghost = () => host.querySelector<HTMLElement>('[data-testid="todo-calendar-drop"]');
const blockTop = (id: string) => parseFloat((entry(id).parentElement as HTMLElement).style.top);
function place(el: Element, top: number) {
  el.getBoundingClientRect = () => ({ top, bottom: top + 2000, left: 0, right: 400, width: 400, height: 2000, x: 0, y: top, toJSON() {} }) as DOMRect;
}
function pointer(target: EventTarget, type: string, clientY: number, extra: PointerEventInit = {}) {
  const e = new PointerEvent(type, { clientX: 100, clientY, pointerId: 1, button: 0, pointerType: "mouse", bubbles: true, cancelable: true, ...extra });
  act(() => void target.dispatchEvent(e));
}
const click = (el: Element) => act(() => void el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })));

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  vi.setSystemTime(at(9));
  window.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;
  document.elementFromPoint = () => under;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  onMove = vi.fn(async () => {});
  onOpen = vi.fn<(id: string) => void>();
  onAdd = vi.fn<(slot: CalendarSlot) => void>();
});

afterEach(() => {
  act(() => void vi.runOnlyPendingTimers()); // the end of a drag stops listening for its click in a timer
  act(() => root.unmount());
  host.remove();
  under = null;
  vi.useRealTimers();
});

/** Picks a to-do's line up 10 px below its top edge and moves the pointer to clientY (the column starts at 0). */
function dragTo(todos: Todo[], id: string, clientY: number) {
  const column = host.querySelector('[data-testid="todo-calendar-column"]')!;
  const top = lineOf(todos, id);
  place(column, 0);
  place(entry(id), top);
  under = entry(id);
  pointer(entry(id), "pointerdown", top + 10);
  pointer(window, "pointermove", top + 14); // under the slop: not a drag yet
  expect(ghost()).toBeNull();
  under = column;
  pointer(window, "pointermove", clientY);
}

describe("dragging a to-do on the calendar (#2045)", () => {
  it("on the axis: where it would land, at the quarter hour, saved there when let go", async () => {
    const todos = [todo("a", { due_at: new Date(at(10)).toISOString() })];
    draw(todos);
    dragTo(todos, "a", yOf(todos, 9 * 60 + 21) + 10); // its top edge at 9:21, in the moment's hour
    expect(ghost()).not.toBeNull();
    expect(parseFloat(ghost()!.style.top)).toBe(yOf(todos, 9 * 60 + 15));
    expect(host.querySelector('[data-testid="todo-calendar"]')!.hasAttribute("data-dragging")).toBe(true);
    pointer(window, "pointerup", yOf(todos, 9 * 60 + 21) + 10);
    click(entry("a")); // the click the drag ends with
    expect(onOpen).not.toHaveBeenCalled();
    expect(onAdd).not.toHaveBeenCalled();
    expect(onMove).toHaveBeenCalledWith("a", { due_at: new Date(at(9, 15)).toISOString() });
    expect(ghost()).toBeNull();
    await act(async () => {});
  });

  it("over a band of empty hours: the time there, and held there the band opens into its hours", async () => {
    const todos = [todo("a", { due_at: new Date(at(10)).toISOString() })];
    draw(todos);
    const bands = () => [...host.querySelectorAll<HTMLElement>('[data-testid="todo-calendar-band"]')].map((b) => b.dataset.from);
    expect(bands()).toEqual(["0", "11"]);
    dragTo(todos, "a", yOf(todos, 14 * 60 + 15) + 10);
    expect(parseFloat(ghost()!.style.top)).toBe(yOf(todos, 14 * 60 + 15));
    act(() => void vi.advanceTimersByTime(500));
    expect(bands()).toEqual(["0"]);
    pointer(window, "pointerup", yOf(todos, 14 * 60 + 15) + 10);
    expect(onMove).toHaveBeenCalledWith("a", { due_at: new Date(at(14, 15)).toISOString() });
    await act(async () => {});
  });

  it("drawn at the new time while it saves, and back where it was if saving fails", async () => {
    let settle!: () => void;
    onMove.mockImplementation(() => new Promise<void>((r) => (settle = r)));
    const todos = [todo("a", { due_at: new Date(at(10)).toISOString() })];
    draw(todos);
    dragTo(todos, "a", yOf(todos, 16 * 60) + 10);
    pointer(window, "pointerup", yOf(todos, 16 * 60) + 10);
    expect(blockTop("a")).toBe(lineOf([todo("a", { due_at: new Date(at(16)).toISOString() })], "a"));
    await act(async () => settle()); // the page said why; the hub still has 10:00
    expect(blockTop("a")).toBe(lineOf(todos, "a"));
  });

  it("a click without a move opens it; let go where it was picked up, it keeps its time", () => {
    // 10:10 is the second line of its hour, where 10:00 lines start: the place under it says another time
    const todos = [todo("a", { due_at: new Date(at(10)).toISOString() }), todo("b", { due_at: new Date(at(10, 10)).toISOString() })];
    draw(todos);
    pointer(entry("a"), "pointerdown", lineOf(todos, "a") + 10);
    pointer(window, "pointerup", lineOf(todos, "a") + 10);
    click(entry("a"));
    expect(onOpen).toHaveBeenCalledWith("a");
    const home = lineOf(todos, "b") + 10;
    dragTo(todos, "b", home + 120);
    pointer(window, "pointermove", home); // back to its own place
    pointer(window, "pointerup", home);
    expect(onMove).not.toHaveBeenCalled();
  });

  it("Escape puts it back: nothing saved, nothing opened", () => {
    const todos = [todo("a", { due_at: new Date(at(10)).toISOString() })];
    draw(todos);
    dragTo(todos, "a", yOf(todos, 15 * 60));
    act(() => void window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    expect(ghost()).toBeNull();
    pointer(window, "pointerup", yOf(todos, 15 * 60));
    click(entry("a"));
    expect(onMove).not.toHaveBeenCalled();
    expect(onOpen).not.toHaveBeenCalled();
  });

  it("the All day row takes it as a whole: due that day", () => {
    const todos = [todo("a", { due_at: new Date(at(10)).toISOString() })];
    draw(todos);
    dragTo(todos, "a", yOf(todos, 15 * 60));
    under = host.querySelector('[data-testid="todo-calendar-all-day"]');
    pointer(window, "pointermove", 20);
    expect(under!.querySelector('[data-testid="todo-calendar-drop"]')).not.toBeNull();
    pointer(window, "pointerup", 20);
    expect(onMove).toHaveBeenCalledWith("a", { due_date: "2026-11-12" });
  });

  it("a day of the month takes it at the same time; an all-day one stays all day", () => {
    draw([todo("a", { due_at: new Date(at(18, 30)).toISOString() }), todo("b", { due_date: "2026-11-12" })], "month");
    const cell = (d: number) => [...host.querySelectorAll<HTMLElement>('[data-testid="todo-calendar-month-day"]')].find((c) => Number(c.dataset.day) === at(0, 0, d))!;
    for (const [id, patch] of [
      ["a", { due_at: new Date(at(18, 30, 19)).toISOString() }],
      ["b", { due_date: "2026-11-19" }],
    ] as const) {
      under = entry(id);
      pointer(entry(id), "pointerdown", 100);
      under = cell(19);
      pointer(window, "pointermove", 160);
      expect(cell(19).querySelector('[data-testid="todo-calendar-drop"]')).not.toBeNull();
      pointer(window, "pointerup", 160);
      expect(onMove).toHaveBeenLastCalledWith(id, patch);
    }
  });

  it("a touch drags once held still; one that moves first is the page's swipe", () => {
    const todos = [todo("a", { due_at: new Date(at(10)).toISOString() })];
    draw(todos);
    const column = host.querySelector('[data-testid="todo-calendar-column"]')!;
    const top = lineOf(todos, "a");
    place(column, 0);
    place(entry("a"), top);
    pointer(entry("a"), "pointerdown", top + 10, { pointerType: "touch" });
    under = column;
    pointer(window, "pointermove", top + 60, { pointerType: "touch" });
    act(() => void vi.advanceTimersByTime(1000));
    expect(ghost()).toBeNull();
    pointer(window, "pointerup", top + 60, { pointerType: "touch" });
    expect(onMove).not.toHaveBeenCalled();

    pointer(entry("a"), "pointerdown", top + 10, { pointerType: "touch" });
    act(() => void vi.advanceTimersByTime(400)); // held
    pointer(window, "pointermove", yOf(todos, 9 * 60 + 30) + 10, { pointerType: "touch" });
    expect(ghost()).not.toBeNull();
    pointer(window, "pointerup", yOf(todos, 9 * 60 + 30) + 10, { pointerType: "touch" });
    expect(onMove).toHaveBeenCalledWith("a", { due_at: new Date(at(9, 30)).toISOString() });
  });
});
