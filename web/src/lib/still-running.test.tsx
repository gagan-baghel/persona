// @vitest-environment jsdom
// What a task's Agent still runs when the owner closed it (#25811): the hub's still_running worded per kind, said once
// the task closed with View (that Agent's background tasks) and Undo, and nothing without it.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Toasts } from "../ui/atoms";
import { machineID, sessionID } from "./ids-wire";
import { closePanel, getPanel } from "./panel";
import { sayStillRunning, stillRunningThings } from "./still-running";
import type { TodoStillRunning } from "./todo-view-wire";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const rows = () => [...document.body.querySelectorAll<HTMLElement>("[aria-live] > div")];
const buttons = (row: HTMLElement) => [...row.querySelectorAll<HTMLButtonElement>("button")].filter((b) => !b.getAttribute("aria-label"));
const sr = (over: Partial<TodoStillRunning> = {}): TodoStillRunning => ({ machine_id: machineID("mac"), session_id: sessionID("s1"), agent: "发布前回归", kinds: ["monitor"], ...over });

beforeEach(() => {
  vi.useFakeTimers();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root.render(<Toasts />));
});
afterEach(() => {
  act(() => void vi.advanceTimersByTime(20_000));
  act(() => root.unmount());
  host.remove();
  closePanel();
  vi.useRealTimers();
});

describe("still running after the owner's close", () => {
  it("words each kind the hub names, the wake with its time", () => {
    expect(stillRunningThings(sr({ kinds: ["monitor"] }))).toBe("监听");
    const wake = new Date(2026, 11, 8, 18, 30).toISOString();
    expect(stillRunningThings(sr({ kinds: ["loop", "background", "monitor", "wake"], wake_at: wake }))).toContain("18:30");
    expect(stillRunningThings(sr({ kinds: ["loop", "background", "monitor", "wake"] }))).toBe("跑循环、跑后台任务、监听和等定时唤醒");
    expect(stillRunningThings(sr({ kinds: ["loop", "background"] }))).toBe("跑循环和跑后台任务");
  });

  it("says nothing without still_running, so the caller shows its own Done", () => {
    expect(sayStillRunning(undefined, "把发布说明发到群里", false)).toBe(false);
    expect(sayStillRunning(sr({ kinds: [] }), "把发布说明发到群里", false)).toBe(false);
    expect(rows()).toHaveLength(0);
  });

  it("says what still runs with View and Undo; View opens that Agent's background tasks", () => {
    const undo = vi.fn();
    act(() => void sayStillRunning(sr(), "把发布说明发到群里", false, undo));
    const [row] = rows();
    expect(row.textContent).toContain("已完成「把发布说明发到群里」");
    expect(row.textContent).toContain("Agent「发布前回归」还在监听");
    expect(buttons(row).map((b) => b.textContent)).toEqual(["查看", "撤销"]);
    act(() => buttons(row)[0].click());
    expect(getPanel()).toEqual({ kind: "background", mid: "mac", sid: "s1" });
    expect(undo).not.toHaveBeenCalled();
  });

  it("Undo reopens; a Pass says passed", () => {
    const undo = vi.fn();
    act(() => void sayStillRunning(sr(), "补齐示例快照", true, undo));
    const [row] = rows();
    expect(row.textContent).toContain("已通过「补齐示例快照」");
    act(() => buttons(row)[1].click());
    expect(undo).toHaveBeenCalledOnce();
  });

  it("an Agent named after the task, or with no name, is \"its Agent\", not the name twice", () => {
    act(() => void sayStillRunning(sr({ agent: "补齐示例快照" }), "补齐示例快照", false));
    act(() => void sayStillRunning(sr({ agent: "" }), "把发布说明发到群里", true));
    const [same, unnamed] = rows();
    expect(same.textContent).toContain("已完成「补齐示例快照」· 它的 Agent 还在监听");
    expect(unnamed.textContent).toContain("已通过「把发布说明发到群里」· 它的 Agent 还在监听");
  });
});
