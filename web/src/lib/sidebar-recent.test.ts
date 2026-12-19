// @vitest-environment jsdom
// The sidebar's Recent count (#5146) and its new default of 5 (#6228): an untouched browser gets 5, a value chosen in
// Settings still wins, and Show more's count is kept until Show less.
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { type AlwaysKind, planRecent, RECENT_COUNTS, RECENT_DEFAULT, recentCount, recentMore, recentRows, setRecentCount, setRecentMore } from "./sidebar-recent";

beforeEach(() => localStorage.clear());
afterEach(() => localStorage.clear());

describe("the Recent count", () => {
  it("defaults to 5, the same number iOS and Android list, with nothing stored", () => {
    expect(RECENT_DEFAULT).toBe(5);
    expect(RECENT_COUNTS).toContain(5);
    expect(recentCount()).toBe(5);
  });

  it("keeps a count chosen in Settings and treats a broken stored value as the default", () => {
    setRecentCount(10);
    expect(recentCount()).toBe(10);
    setRecentCount(RECENT_DEFAULT); // the default stores nothing
    expect(localStorage.getItem("persona.sidebar-recent")).toBeNull();
    expect(recentCount()).toBe(5);
    localStorage.setItem("persona.sidebar-recent", "99");
    expect(recentCount()).toBe(5);
  });

  it("remembers how often Show more was pressed, only while it is a positive integer", () => {
    expect(recentMore()).toBe(0);
    setRecentMore(2);
    expect(recentMore()).toBe(2);
    setRecentMore(0);
    expect(localStorage.getItem("persona.sidebar-recent.more")).toBeNull();
    expect(recentMore()).toBe(0);
  });
});

// #28535: Recent's working and unread chats are listed wherever they sit and take none of the count's places
describe("Recent's rows", () => {
  type Row = { id: string; unread?: boolean; working?: boolean };
  const always = (r: Row) => Boolean(r.unread || r.working);
  const ids = (rows: Row[]) => rows.map((r) => r.id);
  const list = (marks: Record<string, Omit<Row, "id">> = {}): Row[] =>
    Array.from({ length: 12 }, (_, i) => `r${i + 1}`).map((id) => ({ id, ...marks[id] }));

  it("are the first n, as before, while nothing works or is unread", () => {
    expect(ids(recentRows(list(), 5, always))).toEqual(["r1", "r2", "r3", "r4", "r5"]);
    expect(ids(recentRows(list().slice(0, 3), 5, always))).toEqual(["r1", "r2", "r3"]);
    expect(recentRows([], 5, always)).toEqual([]);
  });

  it("keep every working or unread one in its place, and the first n of the others", () => {
    const rows = list({ r2: { unread: true }, r7: { working: true }, r11: { unread: true } });
    expect(ids(recentRows(rows, 5, always))).toEqual(["r1", "r2", "r3", "r4", "r5", "r6", "r7", "r11"]);
  });

  it("keep them all when more work or are unread than n", () => {
    const rows = list(Object.fromEntries(["r5", "r6", "r7", "r8", "r9", "r10", "r11"].map((id) => [id, { working: true }])));
    expect(ids(recentRows(rows, 5, always))).toEqual(["r1", "r2", "r3", "r4", "r5", "r6", "r7", "r8", "r9", "r10", "r11", "r12"]);
    const all = list(Object.fromEntries(list().map((r) => [r.id, { unread: true }])));
    expect(ids(recentRows(all, 5, always))).toEqual(ids(list()));
  });

  it("count a chat both unread and working once, and keep the list's order", () => {
    const rows = list({ r9: { unread: true, working: true }, r3: { working: true } });
    const shown = recentRows(rows, 2, always);
    expect(ids(shown)).toEqual(["r1", "r2", "r3", "r9"]);
    expect(shown.filter((r) => r.id === "r9")).toHaveLength(1);
  });
});

// #28535: 等你回复, running and unread chats take none of the count's places; together they show up to a cap
describe("Recent's plan", () => {
  type Row = { id: string; kind?: AlwaysKind };
  const kindOf = (r: Row) => r.kind;
  const ids = (rows: Row[]) => rows.map((r) => r.id);
  const list = (marks: Record<string, AlwaysKind> = {}, length = 20): Row[] =>
    Array.from({ length }, (_, i) => `r${i + 1}`).map((id) => ({ id, kind: marks[id] }));
  const marks = (kind: AlwaysKind, ...nums: number[]) => Object.fromEntries(nums.map((n) => [`r${n}`, kind]));

  it("is the first n, with nothing to fold, while no chat waits on you, works or is unread", () => {
    const plan = planRecent(list(), 5, 12, kindOf, false);
    expect(plan.waiting).toEqual([]);
    expect(ids(plan.recent)).toEqual(["r1", "r2", "r3", "r4", "r5"]);
    expect(plan.foldAt).toBeNull();
    expect(plan.folded).toEqual({ waiting: 0, running: 0, unread: 0 });
  });

  it("puts 等你回复 apart and keeps the others in Recent's order, none of them taking a place", () => {
    const plan = planRecent(list({ ...marks("waiting", 9, 2), ...marks("running", 3, 15), ...marks("unread", 18) }), 5, 12, kindOf, false);
    expect(ids(plan.waiting)).toEqual(["r2", "r9"]);
    expect(ids(plan.recent)).toEqual(["r1", "r3", "r4", "r5", "r6", "r7", "r15", "r18"]);
    expect(plan.foldAt).toBeNull();
  });

  it("gives the cap's places to 等你回复 first, then in the list's order, and folds the rest, which take no place either", () => {
    // 2 waiting late in the list, 8 running, 4 unread: 14, so the last 2 the list reaches (r12, r13, both unread) fold
    const rows = list({ ...marks("waiting", 19, 20), ...marks("running", 1, 2, 3, 4, 5, 6, 7, 8), ...marks("unread", 10, 11, 12, 13) });
    const plan = planRecent(rows, 2, 12, kindOf, false);
    expect(ids(plan.waiting)).toEqual(["r19", "r20"]);
    expect(ids(plan.recent)).toEqual(["r1", "r2", "r3", "r4", "r5", "r6", "r7", "r8", "r9", "r10", "r11", "r14"]);
    expect(plan.folded).toEqual({ waiting: 0, running: 0, unread: 2 });
    expect(plan.foldAt).toBe("recent");
    // open, every one of them shows where it sits; the row still knows what it folds
    const open = planRecent(rows, 2, 12, kindOf, true);
    expect(ids(open.recent)).toEqual(["r1", "r2", "r3", "r4", "r5", "r6", "r7", "r8", "r9", "r10", "r11", "r12", "r13", "r14"]);
    expect(open.folded).toEqual(plan.folded);
    expect(open.foldAt).toBe("recent");
  });

  it("folds under 等你回复 when more chats wait on you than the cap, with every running and unread one", () => {
    const rows = list({ ...marks("waiting", 1, 2, 3, 4, 5), ...marks("running", 6), ...marks("unread", 7) });
    const plan = planRecent(rows, 3, 4, kindOf, false);
    expect(ids(plan.waiting)).toEqual(["r1", "r2", "r3", "r4"]);
    expect(ids(plan.recent)).toEqual(["r8", "r9", "r10"]);
    expect(plan.folded).toEqual({ waiting: 1, running: 1, unread: 1 });
    expect(plan.foldAt).toBe("waiting");
  });
});
