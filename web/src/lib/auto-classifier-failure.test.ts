import { describe, expect, it } from "vitest";
import { detectAutoClassifierFailure } from "./auto-classifier-failure";
import type { Item, Session } from "./types";

const baseSession: Session = {
  machine_id: "m1",
  session_id: "s1",
  title: "List workspace files",
  cwd: "/home/example/project",
  status: "idle",
  permission_mode: "auto",
};

describe("detectAutoClassifierFailure", () => {
  it("detects server-side auto mode classifier no-verdict errors in auto mode", () => {
    const items: Item[] = [
      { id: "u1", seq: 1, role: "user", kind: "text", text: "List files" },
      {
        id: "r1",
        seq: 2,
        role: "assistant",
        kind: "tool_result",
        is_error: true,
        text: "The server-side auto mode classifier gave no verdict, so auto mode cannot determine the safety of Bash.",
      },
    ];
    expect(detectAutoClassifierFailure(baseSession, items)).toEqual({ id: "r1" });
  });

  it("clears once the session switches out of auto mode", () => {
    const items: Item[] = [
      {
        id: "r1",
        seq: 2,
        role: "assistant",
        kind: "tool_result",
        is_error: true,
        text: "The server-side auto mode classifier gave no verdict.",
      },
    ];
    expect(detectAutoClassifierFailure({ ...baseSession, permission_mode: "default" }, items)).toBeNull();
  });

  it("clears when a newer tool call succeeded in auto mode", () => {
    const items: Item[] = [
      {
        id: "r1",
        seq: 2,
        role: "assistant",
        kind: "tool_result",
        is_error: true,
        text: "The server-side auto mode classifier gave no verdict.",
      },
      {
        id: "r2",
        seq: 3,
        role: "assistant",
        kind: "tool_result",
        is_error: false,
        text: "README.md",
      },
    ];
    expect(detectAutoClassifierFailure(baseSession, items)).toBeNull();
  });

  it("detects classifier failures surfaced on session.turn_error and ignores assistant chats", () => {
    const failed: Session = { ...baseSession, turn_error: "Auto mode could not evaluate this action" };
    expect(detectAutoClassifierFailure(failed, [])).toEqual({ id: "turn:Auto mode could not evaluate this action" });
    expect(detectAutoClassifierFailure({ ...failed, assistant: true }, [])).toBeNull();
  });
});
