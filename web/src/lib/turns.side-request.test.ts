// The hub's side-conversation wrapping (server/internal/prompts/assistant/side_conversation.md, #24254): its note for the
// Agent is no quote and its standalone marker is never drawn; every other context block shows as before.
import { describe, expect, it } from "vitest";
import type { Item } from "./types";
import { parseUserText, segments } from "./turns";

const NOTE = "This message does not replace or complete your assigned task. Answer it separately, then continue that task.";
const wrapped = (words: string) => `<persona-context kind="side-conversation">\n${NOTE}\n</persona-context>\n<persona-side-conversation />\n${words}`;

describe("parseUserText and the side-conversation wrapping (#24254)", () => {
  it("keeps only the message: the note goes to `side`, the marker is gone", () => {
    const p = parseUserText(wrapped("Check why the settings page keeps loading."));
    expect(p.text).toBe("Check why the settings page keeps loading.");
    expect(p.contexts).toEqual([]);
    expect(p.side).toEqual({ note: NOTE });
  });

  it("strips the marker when it comes alone, at the start or inside the text, and still says it is a side request", () => {
    expect(parseUserText("<persona-side-conversation />plain side request")).toMatchObject({ text: "plain side request", side: { note: "" } });
    expect(parseUserText("<persona-side-conversation/>\nfirst line\nsecond line")).toMatchObject({ text: "first line\nsecond line", side: { note: "" } });
    expect(parseUserText("before\n<persona-side-conversation />\nafter").text).toBe("before\nafter");
  });

  it("shows a context block with no kind as before, beside the stripped marker", () => {
    const p = parseUserText("<persona-context>Source: another conversation.</persona-context>\n<persona-side-conversation />\nDid you handle it?");
    expect(p.text).toBe("Did you handle it?");
    expect(p.contexts).toEqual([{ kind: "context", title: undefined, url: undefined, text: "Source: another conversation." }]);
    expect(p.side).toEqual({ note: "" });
  });

  it("leaves messages without the wrapping alone: no `side`, contexts of every kind kept", () => {
    const p = parseUserText('<persona-context kind="doc" title="Spec" url="">Body</persona-context>\nRead the spec.');
    expect(p.text).toBe("Read the spec.");
    expect(p.contexts).toEqual([{ kind: "doc", title: "Spec", url: "", text: "Body" }]);
    expect(p).not.toHaveProperty("side");
    expect(parseUserText("a <persona-side-conversation> tag that is not the marker").text).toBe("a <persona-side-conversation> tag that is not the marker");
  });

  it("gives the chat's user message the side request", () => {
    const items: Item[] = [{ id: "u1#0", seq: 1, role: "user", kind: "text", text: wrapped("Look at the loading spinner."), ts: "2026-12-06T09:00:00Z" }];
    const [seg] = segments(items);
    expect(seg.user?.text).toBe("Look at the loading spinner.");
    expect(seg.user?.contexts).toEqual([]);
    expect(seg.user?.side).toEqual({ note: NOTE });
  });
});
