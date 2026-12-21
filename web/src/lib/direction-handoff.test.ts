// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "./api";
import {
  buildDirectionHandoffBody,
  canHandoffDirection,
  directionHandoffPath,
  eligibleDirectionHandoffTargets,
  handoffDirection,
  isDirectionHandoffBusy,
  isDirectionHandoffNotFound,
  isDirectionHandoffRouteMissing,
} from "./direction-handoff";
import type { AssistantInfo, Session } from "./types";

const makeSession = (over: Partial<Session> = {}): Session => ({
  machine_id: "hub",
  session_id: "dir-1",
  title: "Release Rollout",
  cwd: "/persona",
  status: "idle",
  state: "idle",
  assistant: true,
  ...over,
});

const makeAssistant = (over: Partial<AssistantInfo> = {}): AssistantInfo => ({
  machine_id: "hub",
  main: "main-1",
  background_supervisor: "bg-1",
  leaders: ["dir-1", "dir-2"],
  conversations: [],
  ...over,
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe("direction-handoff client (#32597)", () => {
  it("builds URL paths with URI encoding and sanitizes request payloads", () => {
    expect(directionHandoffPath("dir/1")).toBe("/assistant/directions/dir%2F1/handoff");
    expect(buildDirectionHandoffBody({})).toEqual({});
    expect(
      buildDirectionHandoffBody({
        carry: "summary",
        old_conversation: "archive",
        machine_id: "  hub  ",
        model: "  ",
        prompt: "Continue rollout",
      }),
    ).toEqual({
      carry: "summary",
      old_conversation: "archive",
      machine_id: "hub",
      prompt: "Continue rollout",
    });
    expect(
      buildDirectionHandoffBody({
        target_conversation_id: "conv-9",
        carry: "none",
        old_conversation: "keep",
      }),
    ).toEqual({
      target_conversation_id: "conv-9",
      carry: "none",
      old_conversation: "keep",
    });
    expect(() =>
      buildDirectionHandoffBody({
        target_conversation_id: "conv-9",
        prompt: "Cannot combine",
      }),
    ).toThrow(/prompt cannot be combined/i);
  });

  it("checks active direction eligibility and excludes main, built-in, archived, read-only, and non-leaders", () => {
    const assistant = makeAssistant();
    expect(canHandoffDirection(makeSession({ session_id: "dir-1" }), { assistant })).toBe(true);
    expect(canHandoffDirection(makeSession({ session_id: "dir-1" }), { assistant, readOnly: true })).toBe(false);
    expect(canHandoffDirection(makeSession({ session_id: "dir-1" }), { assistant, external: true })).toBe(false);
    expect(canHandoffDirection(makeSession({ session_id: "main-1" }), { assistant, leader: true })).toBe(false);
    expect(canHandoffDirection(makeSession({ session_id: "bg-1" }), { assistant, leader: true })).toBe(false);
    expect(canHandoffDirection(makeSession({ session_id: "conv-plain" }), { assistant })).toBe(false);
    expect(canHandoffDirection(makeSession({ session_id: "dir-1", archived: true }), { assistant })).toBe(false);
    expect(canHandoffDirection(makeSession({ session_id: "dir-1", space: "health" }), { assistant })).toBe(false);
    expect(canHandoffDirection(makeSession({ session_id: "dir-1", assistant: false }), { assistant })).toBe(false);
    expect(
      canHandoffDirection(makeSession({ session_id: "dir-1", manager: "m2" }), {
        assistant: makeAssistant({ manager: "m1" }),
      }),
    ).toBe(false);
  });

  it("filters eligible existing target conversations for handoff", () => {
    const assistant = makeAssistant();
    const list = [
      makeSession({ session_id: "dir-1" }),
      makeSession({ session_id: "dir-2" }),
      makeSession({ session_id: "main-1" }),
      makeSession({ session_id: "bg-1" }),
      makeSession({ session_id: "conv-ok", title: "Scratch chat" }),
      makeSession({ session_id: "conv-archived", archived: true }),
      makeSession({ session_id: "conv-aside", origin: "aside" }),
      makeSession({ session_id: "conv-space", space: "health" }),
      makeSession({ session_id: "conv-agent", assistant: false }),
    ];
    expect(eligibleDirectionHandoffTargets(list, "dir-1", assistant).map((s) => s.session_id)).toEqual(["conv-ok"]);
  });

  it("classifies busy, missing-route, and domain not-found API errors", () => {
    expect(isDirectionHandoffBusy(new ApiError(409, "busy", { code: "conversation_busy" }, true))).toBe(true);
    expect(isDirectionHandoffBusy(new ApiError(409, "conflict", {}, true))).toBe(false);
    expect(isDirectionHandoffRouteMissing(new ApiError(404, "404 page not found", {}, false))).toBe(true);
    expect(isDirectionHandoffRouteMissing(new ApiError(405, "method not allowed", {}, false))).toBe(true);
    expect(isDirectionHandoffRouteMissing(new ApiError(404, "no active conversation-backed direction", { error: "no active conversation-backed direction" }, true))).toBe(false);
    expect(isDirectionHandoffNotFound(new ApiError(404, "no active conversation-backed direction", { error: "no active conversation-backed direction" }, true))).toBe(true);
  });

  it("POSTs to /api/v1/assistant/directions/{id}/handoff and parses the receipt", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          ok: true,
          old_conversation_id: "dir-1",
          new_conversation_id: "dir-2",
          machine_id: "hub",
          carried: true,
          archived: true,
          transferred_todos: 3,
          direction_name: "Release Rollout",
          project: "persona",
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      ),
    );

    const receipt = await handoffDirection("dir-1", { carry: "summary", old_conversation: "archive" });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0]!;
    expect(url).toBe("/api/v1/assistant/directions/dir-1/handoff");
    expect(init?.method).toBe("POST");
    expect(JSON.parse(String(init?.body))).toEqual({ carry: "summary", old_conversation: "archive" });
    expect(receipt).toEqual({
      ok: true,
      old_conversation_id: "dir-1",
      new_conversation_id: "dir-2",
      machine_id: "hub",
      carried: true,
      archived: true,
      transferred_todos: 3,
      direction_name: "Release Rollout",
      project: "persona",
    });
  });

  it("rejects malformed receipts missing new_conversation_id", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response(JSON.stringify({ ok: true }), { status: 200, headers: { "content-type": "application/json" } }),
    );
    await expect(handoffDirection("dir-1")).rejects.toThrow(/invalid direction handoff response/i);
  });
});
