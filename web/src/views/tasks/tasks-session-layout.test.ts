// @vitest-environment jsdom
// The Tasks page's detail and session panes (#30043): what is drawn for the owner's choices and the room there, and how
// the choices are kept in this browser.
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  clearShownTaskAgents,
  commitTaskSessionWidth,
  resetTaskPanesForTest,
  resetTaskSessionWidth,
  resolveTaskPanes,
  setTaskDetailFolded,
  setTaskSessionFolded,
  setTaskSessionWidth,
  showTaskAgent,
  shownTaskAgentRef,
  taskPanePrefs,
  TASKS_DETAIL_FOLDED_KEY,
  TASKS_DETAIL_MIN,
  TASKS_SESSION_DEFAULT,
  TASKS_SESSION_FOLDED_KEY,
  TASKS_SESSION_MIN,
  TASKS_SESSION_WIDTH_KEY,
  type TaskPanePrefs,
} from "./tasks-session-layout";

const open: TaskPanePrefs = { detailFolded: false, sessionFolded: false, sessionWidth: TASKS_SESSION_DEFAULT };
const wide = 1200;

beforeEach(() => {
  localStorage.clear();
  resetTaskPanesForTest();
});

afterEach(() => {
  localStorage.clear();
  resetTaskPanesForTest();
});

describe("resolveTaskPanes", () => {
  it("opens both panes by default when there is room for them", () => {
    const layout = resolveTaskPanes({ narrow: false, room: wide, prefs: open });
    expect(layout).toMatchObject({ available: true, detail: true, session: true, detailAutoFolded: false, sessionWidth: TASKS_SESSION_DEFAULT });
  });

  it("folds the detail first when both do not fit, without calling it the owner's choice", () => {
    const room = TASKS_DETAIL_MIN + TASKS_SESSION_MIN - 1;
    const layout = resolveTaskPanes({ narrow: false, room, prefs: open });
    expect(layout).toMatchObject({ available: true, detail: false, session: true, detailAutoFolded: true });
    // nothing stored: a wider window brings three panes back
    expect(localStorage.getItem(TASKS_DETAIL_FOLDED_KEY)).toBeNull();
    expect(resolveTaskPanes({ narrow: false, room: wide, prefs: open }).detail).toBe(true);
  });

  it("keeps the detail alone on phones and rooms too small for a session", () => {
    expect(resolveTaskPanes({ narrow: true, room: wide, prefs: open })).toMatchObject({ available: false, detail: true, session: false });
    expect(resolveTaskPanes({ narrow: false, room: TASKS_SESSION_MIN - 1, prefs: open })).toMatchObject({ available: false, detail: true, session: false });
  });

  it("follows what the owner folded, and never folds both", () => {
    expect(resolveTaskPanes({ narrow: false, room: wide, prefs: { ...open, sessionFolded: true } })).toMatchObject({ detail: true, session: false });
    expect(resolveTaskPanes({ narrow: false, room: wide, prefs: { ...open, detailFolded: true } })).toMatchObject({ detail: false, session: true });
    // a stored pair of folds (an older tab) still leaves the detail
    expect(resolveTaskPanes({ narrow: false, room: wide, prefs: { ...open, detailFolded: true, sessionFolded: true } })).toMatchObject({ detail: true, session: false });
    // the session folded by hand in a narrow room: the detail, not nothing
    const room = TASKS_DETAIL_MIN + TASKS_SESSION_MIN - 1;
    expect(resolveTaskPanes({ narrow: false, room, prefs: { ...open, sessionFolded: true } })).toMatchObject({ detail: true, session: false, detailAutoFolded: false });
  });

  it("caps the session's width so the detail keeps its least", () => {
    const layout = resolveTaskPanes({ narrow: false, room: 1000, prefs: { ...open, sessionWidth: 900 } });
    expect(layout.sessionWidth).toBe(1000 - TASKS_DETAIL_MIN);
    expect(layout.sessionMax).toBe(1000 - TASKS_DETAIL_MIN);
    expect(resolveTaskPanes({ narrow: false, room: wide, prefs: { ...open, sessionWidth: 100 } }).sessionWidth).toBe(TASKS_SESSION_MIN);
  });
});

describe("the stored choices", () => {
  it("keeps the folds in this browser, one pane always open", () => {
    setTaskDetailFolded(true);
    expect(localStorage.getItem(TASKS_DETAIL_FOLDED_KEY)).toBe("1");
    expect(taskPanePrefs()).toMatchObject({ detailFolded: true, sessionFolded: false });
    // folding the session brings the detail back rather than leaving nothing
    setTaskSessionFolded(true);
    expect(taskPanePrefs()).toMatchObject({ detailFolded: false, sessionFolded: true });
    expect(localStorage.getItem(TASKS_SESSION_FOLDED_KEY)).toBe("1");
    expect(localStorage.getItem(TASKS_DETAIL_FOLDED_KEY)).toBeNull();
    setTaskSessionFolded(false);
    expect(localStorage.getItem(TASKS_SESSION_FOLDED_KEY)).toBeNull();
  });

  it("reads the folds and the width back on the next visit", () => {
    localStorage.setItem(TASKS_SESSION_FOLDED_KEY, "1");
    localStorage.setItem(TASKS_SESSION_WIDTH_KEY, "560");
    resetTaskPanesForTest();
    expect(taskPanePrefs()).toEqual({ detailFolded: false, sessionFolded: true, sessionWidth: 560 });
  });

  it("keeps a drag's width only once it ends, and forgets it on reset", () => {
    setTaskSessionWidth(600);
    expect(taskPanePrefs().sessionWidth).toBe(600);
    expect(localStorage.getItem(TASKS_SESSION_WIDTH_KEY)).toBeNull();
    commitTaskSessionWidth(620);
    expect(localStorage.getItem(TASKS_SESSION_WIDTH_KEY)).toBe("620");
    resetTaskSessionWidth();
    expect(localStorage.getItem(TASKS_SESSION_WIDTH_KEY)).toBeNull();
    expect(taskPanePrefs().sessionWidth).toBe(TASKS_SESSION_DEFAULT);
  });

  it("follows another tab's change", () => {
    localStorage.setItem(TASKS_DETAIL_FOLDED_KEY, "1");
    window.dispatchEvent(new StorageEvent("storage", { key: TASKS_DETAIL_FOLDED_KEY }));
    expect(taskPanePrefs().detailFolded).toBe(true);
  });

  it("ignores bad values stored in localStorage", () => {
    for (const bad of ["abc", "-100", "0", "Infinity", ""]) {
      localStorage.setItem(TASKS_SESSION_WIDTH_KEY, bad);
      localStorage.setItem(TASKS_DETAIL_FOLDED_KEY, "true");
      localStorage.setItem(TASKS_SESSION_FOLDED_KEY, "yes");
      resetTaskPanesForTest();
      expect(taskPanePrefs()).toEqual({ detailFolded: false, sessionFolded: false, sessionWidth: TASKS_SESSION_DEFAULT });
    }
    localStorage.setItem(TASKS_SESSION_WIDTH_KEY, "120");
    resetTaskPanesForTest();
    expect(taskPanePrefs().sessionWidth).toBe(TASKS_SESSION_MIN);
  });
});

describe("the Agent picked for a task", () => {
  it("is kept per task until the page forgets them", () => {
    showTaskAgent("assistant\u0000t1", "m1/s2");
    expect(shownTaskAgentRef("assistant\u0000t1")).toBe("m1/s2");
    expect(shownTaskAgentRef("assistant\u0000t2")).toBeUndefined();
    clearShownTaskAgents();
    expect(shownTaskAgentRef("assistant\u0000t1")).toBeUndefined();
  });
});
