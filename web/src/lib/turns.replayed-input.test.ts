import { describe, expect, it } from "vitest";
import { withQuoteBlock } from "./drafts";
import { chatLines, segments } from "./turns";
import type { Item } from "./types";

const text = withQuoteBlock([{ text: "A selected passage", comment: { body: "Check this passage" } }], "");
const user = (id: string, seq: number, client_msg_id?: string, extra: Partial<Item> = {}): Item => ({ id, seq, role: "user", kind: "text", text, client_msg_id, ...extra });
const thought: Item = { id: "work#0", seq: 2, role: "assistant", kind: "thinking", text: "Inspecting the passage" };
const answer: Item = { id: "answer#0", seq: 4, role: "assistant", kind: "text", text: "Checked the passage" };

describe("a replay of the same client input", () => {
  it.each([
    { live: false, queued: false }, { live: false, queued: true },
    { live: true, queued: false }, { live: true, queued: true },
  ])("draws one quote-only bubble across transcript identities (%j)", ({ live, queued }) => {
    const items = [user("first#0", 1, "one-send", { queued }), thought, user("replayed#0", 3, "one-send"), ...(live ? [] : [answer])];
    const lines = chatLines(items, { live });
    const shown = lines.flatMap((line) => line.kind === "segment" ? [line.seg] : []);
    expect(shown.filter((seg) => seg.user)).toHaveLength(1);
    expect(shown.find((seg) => seg.user)?.user).toMatchObject({ id: "replayed#0", text, client_msg_id: "one-send" });
    expect(shown.flatMap((seg) => seg.steps).some((step) => step.kind === "thinking" && step.item.id === thought.id)).toBe(true);
    expect(shown.some((seg) => seg.emptyResponse)).toBe(false);
    if (!live) expect(shown.some((seg) => seg.answer?.id === answer.id)).toBe(true);
    expect(segments(items).filter((seg) => seg.user)).toHaveLength(1);
  });

  it("does not confuse equal messages from distinct sends or untagged history", () => {
    for (const ids of [["one", "two"], [undefined, undefined], [undefined, "two"]]) {
      const items = [user("first#0", 1, ids[0]), answer, user("second#0", 5, ids[1])];
      expect(chatLines(items).filter((line) => line.kind === "segment" && line.seg.user)).toHaveLength(2);
    }
  });

  it("does not leave an empty owner exchange before an intervening supervision round", () => {
    const supervision: Item = {
      id: "supervision#0", seq: 3, role: "user", kind: "text", text: "Review a synthetic task",
      injected: { kind: "system", state: "supervise", line: "Review a synthetic task" },
    };
    const items = [user("first#0", 1, "one-send"), thought, supervision, user("replayed#0", 4, "one-send")];
    const lines = chatLines(items, { live: true, background: true, main: true });
    const owner = lines.filter((line) => line.kind === "segment" && line.seg.user);
    expect(owner).toHaveLength(1);
    expect(owner[0].kind === "segment" && owner[0].seg.user?.id).toBe("replayed#0");
    expect(lines.some((line) => line.kind === "supervision")).toBe(true);
    expect(lines.some((line) => line.kind === "segment" && line.seg.emptyResponse)).toBe(false);
    expect(lines.some((line) => line.kind === "segment" && line.seg.steps.some((step) => step.kind === "thinking"))).toBe(true);
  });

  it("keeps every block of the selected transcript record, including equal text blocks", () => {
    const image: Item = { id: "replayed#2", seq: 3, role: "user", kind: "image", image: { mime: "image/png", lazy: true }, client_msg_id: "one-send" };
    const items = [user("first#0", 1, "one-send"), thought, user("replayed#0", 3, "one-send"), user("replayed#1", 3, "one-send"), image];
    const shown = segments(items).filter((seg) => seg.user);
    expect(shown).toHaveLength(1);
    expect(shown[0].user?.rawInput?.map((it) => it.id)).toEqual(["replayed#0", "replayed#1", "replayed#2"]);
    expect(shown[0].user?.images).toHaveLength(1);
  });

  it("keeps unrelated sends that shared the first transcript record", () => {
    const items = [user("mixed#0", 1, "one-send"), user("mixed#1", 1, "other-send"), user("replayed#0", 3, "one-send")];
    // One transcript record can combine several independently queued sends. Each send has its own block span.
    expect(segments(items).flatMap((seg) => seg.user?.rawInput ?? []).map((it) => it.client_msg_id)).toEqual(["other-send", "one-send"]);
  });
});
