// @vitest-environment jsdom
// A parent's sidebar row whose Unread comes from a side session folded into it (#13299): the row holds Unread for the
// side's reply even when the parent itself was seen, and once the side is seen here the row's dot goes in the same
// update, with no frame of the hub's older rollup. A row with no unread side looks as before. An Agent's row is one line
// (the phone's Compact List): neither the parent's words nor the side's name stand under its title.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;
});
import { applyCompleteSessions, getState, markSeenLocally, reset } from "../lib/store";
import { foldRows } from "../lib/folded-rows";
import { setSideFold } from "../lib/side-fold";
import type { Route } from "../lib/router";
import type { Session } from "../lib/types";
import { SessionRow } from "./shell/navigation/Sidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const row = (id: string, extra: Partial<Session> = {}): Session => ({ machine_id: "mac", session_id: id, title: id, cwd: "/code", status: "idle", state: "idle", ...extra }) as Session;
// the parent was seen (its own last words are not new); two of its three sides have replies nobody has seen
const parent = (extra: Partial<Session> = {}) => row("review", { title: "Review PR 42", last_text: "Parent summary", seen_at: "2026-11-15T10:00:00Z", updated_at: "2026-11-15T09:59:00Z", children: { total: 3, sides: 3, sides_unread: 2 }, ...extra });
const side = (id: string, extra: Partial<Session> = {}) => row(id, { folded_under: "review", folded_as: "side", ...extra });
const newer = side("chat", { title: "Side chat", state: "unread", updated_at: "2026-11-15T10:09:00Z", seen_at: "2026-11-15T10:01:00Z" });
const older = side("btw", { title: "btw question", state: "unread", updated_at: "2026-11-15T10:05:00Z", seen_at: "2026-11-15T10:01:00Z" });
const seen = side("old", { title: "Seen side", updated_at: "2026-11-15T10:30:00Z" });

const to: Route = { name: "session", mid: "mac", sid: "review" };
let host: HTMLDivElement;
let root: Root;
let went: Route[];
const go = (r: Route) => (e: React.MouseEvent) => {
  e.preventDefault();
  went.push(r);
};
const props = { k: "s:mac/review", reg: () => () => {}, hover: () => {}, active: false, to, go };
// the row as the store's lists draw it (folded with the side rows the list holds)
const listed = () => foldRows(getState().sessions.mac ?? []).find((s) => s.session_id === "review")!;
function draw(s: Session) {
  act(() => root.render(<SessionRow {...props} s={s} />));
}
const mark = () => host.querySelector(".status-mark")?.getAttribute("data-state");
const link = () => host.querySelector<HTMLAnchorElement>("a")!;
const title = () => [...link().querySelectorAll("span")].find((span) => span.textContent === "Review PR 42" && !span.children.length);
// one line: the title, nothing under it, no side's name
const oneLine = () => {
  expect(host.querySelector("[data-row-line]")).toBeNull();
  expect(host.querySelector("[data-side-unread]")).toBeNull();
  expect(link().textContent).not.toContain("Side chat");
  expect(link().textContent).not.toContain("Parent summary");
};

beforeEach(() => {
  setSideFold(true);
  went = [];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  setSideFold(false);
});

describe("a parent row kept Unread by a side session (#13299)", () => {
  it("holds Unread for the sides' replies though the parent's own reply was seen, on one line", () => {
    act(() => applyCompleteSessions([parent(), older, newer, seen], [], { loaded: true }));
    draw(listed());
    expect(mark()).toBe("unread");
    expect(title()?.className).toContain("font-medium text-ink");
    oneLine();
  });

  it("is Unread on one line when both the parent and a side are unread", () => {
    act(() => applyCompleteSessions([parent({ state: "unread", updated_at: "2026-11-15T10:02:00Z" }), newer, seen], [], { loaded: true }));
    draw(listed());
    expect(mark()).toBe("unread");
    oneLine();
  });

  it("draws a row with no unread side as before", () => {
    act(() => applyCompleteSessions([parent({ children: { total: 1, sides: 1 } }), seen], [], { loaded: true }));
    draw(listed());
    expect(mark()).toBe("idle");
    expect(title()?.className).not.toContain("font-medium");
    oneLine();
    // nor a parent whose own reply is unread with only seen sides
    act(() => applyCompleteSessions([parent({ state: "unread", updated_at: "2026-11-15T10:02:00Z", children: { total: 1, sides: 1 } })]));
    draw(listed());
    expect(mark()).toBe("unread");
    oneLine();
  });

  it("opens the parent's page in one click, and clears the dot once the side is seen there", () => {
    act(() => applyCompleteSessions([parent({ children: { total: 2, sides: 2, sides_unread: 1 } }), newer, seen], [], { loaded: true }));
    // a paged list's row, as the hub sent it: the hub still counts the side unread until it records the look
    const hubRow = getState().sessions.mac!.find((s) => s.session_id === "review")!;
    draw(hubRow);
    expect(mark()).toBe("unread");
    act(() => link().click());
    expect(went).toEqual([to]);
    // the side's chat is shown (viewSession marks it): the row is Seen in the same update, the hub's row unchanged
    const marks: (string | null | undefined)[] = [];
    act(() => markSeenLocally("mac", "chat"));
    marks.push(mark());
    draw(hubRow);
    marks.push(mark());
    expect(marks).toEqual(["idle", "idle"]);
    oneLine();
  });

  it("opens the parent's page from the keyboard too", () => {
    act(() => applyCompleteSessions([parent({ children: { total: 1, sides: 1, sides_unread: 1 } }), newer], [], { loaded: true }));
    draw(listed());
    expect(mark()).toBe("unread");
    // a link: focusable, and Enter follows it as a click does
    act(() => link().focus());
    expect(document.activeElement).toBe(link());
    expect(link().getAttribute("href")).toBe("/s/mac/review");
    act(() => link().click());
    expect(went).toEqual([to]);
  });

  it("stays Unread when only the parent is seen here: its own mark does not clear a side's reply", () => {
    act(() => applyCompleteSessions([parent({ state: "unread", updated_at: "2026-11-15T10:02:00Z", children: { total: 1, sides: 1, sides_unread: 1 } }), newer], [], { loaded: true }));
    act(() => markSeenLocally("mac", "review"));
    draw(listed());
    expect(mark()).toBe("unread");
    oneLine();
  });

  it("is Unread for the hub's count of sides with new replies before their rows are read", () => {
    // the store has not read its rows yet: no held side rows, only the hub's rollup
    act(() => applyCompleteSessions([parent()]));
    draw(getState().sessions.mac![0]!);
    expect(mark()).toBe("unread");
    oneLine();
  });
});
