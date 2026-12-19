import { describe, expect, it } from "vitest";
import { pinnedCounts } from "./model-switch-all";
import type { ModelConversationPicks, ModelDirectionPins } from "./model-switch-all-wire";

const pin = (id: string) => ({ direction_id: id, provider: "launcher.claude" });
const picks = (...rows: { session_id: string; pinned?: boolean }[]) =>
  ({ conversations: rows.map((r) => ({ machine_id: "m", current: { provider: "launcher.claude" }, ...r })), routines: [] }) as unknown as ModelConversationPicks;

describe("pinnedCounts", () => {
  it("counts only the pins of current leads, as the hub skips only those", () => {
    const pins = { pins: [pin("lead"), pin("former")], leads: [{ direction_id: "lead", title: "Lead", pinned: true }] } as unknown as ModelDirectionPins;
    expect(pinnedCounts(pins, picks({ session_id: "lead", pinned: true }, { session_id: "chat", pinned: true }))).toEqual({ directions: 1, conversations: 1 });
  });

  it("counts a former lead's own pinned pick as a conversation", () => {
    const pins = { pins: [pin("former")], leads: [] } as unknown as ModelDirectionPins;
    expect(pinnedCounts(pins, picks({ session_id: "former", pinned: true }))).toEqual({ directions: 0, conversations: 1 });
  });

  it("counts every pin from an older server without leads", () => {
    const pins = { pins: [pin("a"), pin("b")] } as unknown as ModelDirectionPins;
    expect(pinnedCounts(pins, null)).toEqual({ directions: 2, conversations: 0 });
  });

  it("is zero with nothing read", () => {
    expect(pinnedCounts(null, null)).toEqual({ directions: 0, conversations: 0 });
  });
});
