import { describe, expect, it } from "vitest";
import { ACCEPT_ALL_MAX, acceptAllItems, verificationItem } from "./accept-verifications";
import type { Todo } from "./todos";

const at = "2026-12-03T13:00:00Z";
const base: Todo = {
  id: "uc", title: "Finished", origin: "main", created_at: at, updated_at: at,
  supervision: { supervisor: "main", state: "user_check", reviews: [{ at, verdict: "accepted" }] },
};

describe("which rows Accept all sends (#21863)", () => {
  it("names the verification round a row shows", () => {
    expect(verificationItem({ ...base, ask: { asked_at: at, verdict: "Ready" } })).toEqual({ todo_id: "uc", asked_at: at });
    expect(verificationItem({ ...base, ask: { outcome: "done", asked_at: at, verdict: "Ready" } })).toEqual({ todo_id: "uc", asked_at: at });
    expect(verificationItem(base)).toEqual({ todo_id: "uc" });
  });

  it("never sends a decision, a question, another conclusion or a closed task", () => {
    expect(verificationItem({ ...base, ask: { outcome: "decide", asked_at: at, verdict: "Pick one", recommend: "A" } })).toBeUndefined();
    expect(verificationItem({ ...base, ask: { outcome: "cannot", asked_at: at, verdict: "Blocked" } })).toBeUndefined();
    expect(verificationItem({ ...base, supervision: { ...base.supervision!, state: "needs_user" } })).toBeUndefined();
    expect(verificationItem(base, 1)).toBeUndefined();
    expect(verificationItem({ ...base, done_at: at })).toBeUndefined();
  });

  it("sends at most the hub's limit", () => {
    const rows = Array.from({ length: ACCEPT_ALL_MAX + 5 }, (_, i) => ({ todo: { ...base, id: `uc-${i}` } }));
    expect(acceptAllItems(rows)).toHaveLength(ACCEPT_ALL_MAX);
  });
});
