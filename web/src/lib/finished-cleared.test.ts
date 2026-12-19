// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { clearFinished, isFinishedCleared, resetClearedFinishedCache, unclearFinished } from "./finished-cleared";
import { JUST_DONE_MS } from "./todo-triage";

const KEY = "persona.assistant.finishedCleared";
const stored = () => JSON.parse(localStorage.getItem(KEY) ?? "{}") as Record<string, number>;

afterEach(() => {
  localStorage.clear();
  resetClearedFinishedCache();
});

// The Finished tray's × (#20873): a mark of this browser that hides one completion of a to-do, undoable.
describe("finished-cleared", () => {
  const now = Date.parse("2026-11-10T09:00:00Z");
  const ended = Date.parse("2026-11-10T08:30:00Z");

  it("hides the completion it names and gives it back on Undo", () => {
    clearFinished("a", ended, now);
    expect(stored()).toEqual({ a: ended });
    resetClearedFinishedCache(); // read back from storage, as a reload does
    const cleared = new Map(Object.entries(stored()));
    expect(isFinishedCleared(cleared, "a", ended)).toBe(true);
    expect(isFinishedCleared(cleared, "b", ended)).toBe(false);
    unclearFinished("a");
    expect(stored()).toEqual({});
    expect(isFinishedCleared(undefined, "a", ended)).toBe(false);
  });

  it("does not hide a later completion of the same to-do", () => {
    const cleared = new Map([["a", ended]]);
    expect(isFinishedCleared(cleared, "a", ended + 60_000)).toBe(false);
  });

  it("drops marks older than the Finished window as one is written", () => {
    clearFinished("old", now - JUST_DONE_MS - 1, now - 1000);
    clearFinished("new", ended, now);
    expect(stored()).toEqual({ new: ended });
  });

  it("reads a broken value as none", () => {
    localStorage.setItem(KEY, "{not json");
    resetClearedFinishedCache();
    clearFinished("a", ended, now);
    expect(stored()).toEqual({ a: ended });
  });
});
