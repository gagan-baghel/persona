import { describe, expect, it } from "vitest";
import { hasSystemEventSummary, parseSystemEventSummary, splitSystemEventSummaries } from "./system-event-summary";

const VALID_ID = "event_0123456789abcdef0123456789abcdef";

function makeRaw(overrides: Record<string, unknown> = {}): string {
  return JSON.stringify({
    title: "Build review",
    source: "conv-123",
    status: "relayed",
    excerpt: "All checks passed after rebasing onto main.",
    event_id: VALID_ID,
    expand_event: { id: VALID_ID },
    ...overrides,
  });
}

describe("parseSystemEventSummary", () => {
  it("parses exact hub system-event summary JSON with optional url and offset", () => {
    const raw = makeRaw({
      url: "https://example.com/persona/conv-123",
      expand_event: { id: VALID_ID, offset: 0 },
    });
    expect(parseSystemEventSummary(raw)).toEqual({
      title: "Build review",
      source: "conv-123",
      status: "relayed",
      excerpt: "All checks passed after rebasing onto main.",
      url: "https://example.com/persona/conv-123",
      eventId: VALID_ID,
    });
  });

  it("parses pretty-printed whole-message summary JSON", () => {
    const pretty = JSON.stringify(JSON.parse(makeRaw()), null, 2);
    expect(parseSystemEventSummary(pretty)?.eventId).toBe(VALID_ID);
  });

  it("rejects unrelated JSON, extra keys, mismatched ids, invalid offsets, and malformed input", () => {
    expect(parseSystemEventSummary('{"ok":true,"count":3}')).toBeNull();
    expect(parseSystemEventSummary("[1,2,3]")).toBeNull();
    expect(parseSystemEventSummary(makeRaw({ extra: "nope" }))).toBeNull();
    expect(parseSystemEventSummary(makeRaw({ event_id: "bad_id", expand_event: { id: "bad_id" } }))).toBeNull();
    expect(parseSystemEventSummary(makeRaw({ expand_event: { id: "event_ffffffffffffffffffffffffffffffff" } }))).toBeNull();
    expect(parseSystemEventSummary(makeRaw({ expand_event: { id: VALID_ID, offset: -1 } }))).toBeNull();
    expect(parseSystemEventSummary(makeRaw({ expand_event: { id: VALID_ID, offset: 1.5 } }))).toBeNull();
    expect(parseSystemEventSummary(makeRaw({ expand_event: { id: VALID_ID, extra: true } }))).toBeNull();
    expect(parseSystemEventSummary(makeRaw({ title: "   ", source: "", excerpt: "  " }))).toBeNull();
    const missingStatus = JSON.parse(makeRaw());
    delete missingStatus.status;
    expect(parseSystemEventSummary(JSON.stringify(missingStatus))).toBeNull();
    expect(parseSystemEventSummary("{not valid json")).toBeNull();
  });
});

describe("splitSystemEventSummaries", () => {
  it("extracts standalone summary JSON from quiet relay and supervision wrappers", () => {
    const quiet = [
      "Quiet updates collected while you were busy:",
      makeRaw({ title: "Quiet conversation relays", source: "conversations", status: "fyi" }),
    ].join("\n");
    const parts = splitSystemEventSummaries(quiet);
    expect(parts).toHaveLength(2);
    expect(parts[0]).toEqual({ kind: "text", text: "Quiet updates collected while you were busy:" });
    expect(parts[1]).toMatchObject({
      kind: "summary",
      summary: { title: "Quiet conversation relays", source: "conversations", status: "fyi", eventId: VALID_ID },
    });
  });

  it("unwraps the untrusted inbox event envelope only around a verified summary", () => {
    const forwarded = [
      "<persona-untrusted-inbox-event>",
      makeRaw({ title: "PR comment", source: "github", status: "forwarded" }),
      "</persona-untrusted-inbox-event>",
      "",
      "[Untrusted external content notice]",
    ].join("\n");
    const parts = splitSystemEventSummaries(forwarded);
    expect(parts).toHaveLength(2);
    expect(parts[0]).toMatchObject({ kind: "summary", summary: { title: "PR comment", status: "forwarded" } });
    expect(parts[1]).toEqual({ kind: "text", text: "[Untrusted external content notice]" });
  });

  it("never alters JSON inside Markdown fenced code blocks or inline prose", () => {
    const fencedBackticks = ["Example payload:", "```json", makeRaw(), "```"].join("\n");
    const fencedTildes = ["~~~json", makeRaw(), "~~~"].join("\n");
    const inlineProse = `Look at ${makeRaw()} in the log.`;

    for (const sample of [fencedBackticks, fencedTildes, inlineProse]) {
      expect(hasSystemEventSummary(sample)).toBe(false);
      expect(splitSystemEventSummaries(sample)).toEqual([{ kind: "text", text: sample }]);
    }
  });
});
