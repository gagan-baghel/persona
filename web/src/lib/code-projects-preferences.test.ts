// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  CODE_PROJECTS_VIEW_KEY,
  codeProjectsEnabled,
  readCodeProjectsView,
  setCodeProjectsView,
  subscribeCodeProjects,
  writeCodeProjectsEnabled,
} from "./code-projects-preferences";

beforeEach(() => localStorage.clear());
afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("Code projects local availability and view", () => {
  it("is off by default and treats unknown stored values as off", () => {
    expect(codeProjectsEnabled()).toBe(false);
    expect(readCodeProjectsView()).toBe(false);
    localStorage.setItem("persona.labs.code_projects", "yes");
    localStorage.setItem(CODE_PROJECTS_VIEW_KEY, "1");
    expect(codeProjectsEnabled()).toBe(false);
    expect(readCodeProjectsView()).toBe(true);
  });

  it("stores only an explicit enabled value and removes it when disabled", () => {
    const listener = vi.fn();
    const unsubscribe = subscribeCodeProjects(listener);
    expect(writeCodeProjectsEnabled(true)).toBe(true);
    expect(localStorage.getItem("persona.labs.code_projects")).toBe("1");
    expect(codeProjectsEnabled()).toBe(true);
    expect(writeCodeProjectsEnabled(false)).toBe(true);
    expect(localStorage.getItem("persona.labs.code_projects")).toBeNull();
    expect(codeProjectsEnabled()).toBe(false);
    expect(listener).toHaveBeenCalledTimes(2);
    unsubscribe();
  });

  it("clears the active experimental view when the lab is switched off", () => {
    setCodeProjectsView(true);
    expect(readCodeProjectsView()).toBe(true);
    writeCodeProjectsEnabled(false);
    expect(readCodeProjectsView()).toBe(false);
    expect(localStorage.getItem(CODE_PROJECTS_VIEW_KEY)).toBeNull();
  });

  it("keeps the active view independent of the ordinary Agent grouping preference", () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    setCodeProjectsView(true);
    expect(localStorage.getItem("persona.agentGrouping")).toBe("machine");
    setCodeProjectsView(false);
    expect(localStorage.getItem("persona.agentGrouping")).toBe("machine");
  });

  it("reports blocked storage without throwing", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("blocked", "SecurityError"); });
    expect(writeCodeProjectsEnabled(true)).toBe(false);
    expect(() => setCodeProjectsView(true)).not.toThrow();
    expect(readCodeProjectsView()).toBe(false);
  });
});
