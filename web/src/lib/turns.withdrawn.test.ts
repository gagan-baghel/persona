// A message Claude Code took back before answering it (Item.withdrawn, #24231): it stays in the items, but the chat
// draws no bubble for it, starts no exchange with it and waits for no reply to it. A turn that had started before the
// interruption (its reply and the "Interrupted" notice) is drawn as before.
import { describe, expect, it } from "vitest";
import { awaitingTurn } from "../views/chat/dock";
import { chatLines, segments } from "./turns";
import type { Item } from "./types";

const now = Date.parse("2026-12-06T10:00:30Z");
const earlier: Item[] = [
  { id: "u1#0", seq: 1, role: "user", kind: "text", text: "List the open issues", ts: "2026-12-06T09:59:00Z" },
  { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: "There are three.", ts: "2026-12-06T09:59:10Z" },
];
const taken = (extra: Partial<Item> = {}): Item[] => [
  { id: "u2#0", seq: 3, role: "user", kind: "text", text: "Close the oldest one", ts: "2026-12-06T10:00:00Z", client_msg_id: "send-2", withdrawn: true, ...extra },
  { id: "u2#1", seq: 3, role: "user", kind: "image", image: { mime: "image/png", lazy: true }, ts: "2026-12-06T10:00:00Z", client_msg_id: "send-2", withdrawn: true, ...extra },
];
const bubbles = (lines: ReturnType<typeof chatLines>) => lines.flatMap((l) => (l.kind === "segment" && l.seg.user ? [l.seg.user] : []));

describe("a withdrawn message (#24231)", () => {
  it("is not drawn, starts no exchange and leaves the previous answer the latest", () => {
    const items = [...earlier, ...taken()];
    const lines = chatLines(items, { live: false });
    expect(bubbles(lines).map((u) => u.id)).toEqual(["u1#0"]);
    expect(lines.some((l) => l.kind === "segment" && l.seg.emptyResponse)).toBe(false);
    const segs = segments(items);
    expect(segs).toHaveLength(1);
    expect(segs[0].answer?.id).toBe("a1#0");
    // the items themselves stay for history and search
    expect(items.filter((it) => it.withdrawn)).toHaveLength(2);
  });

  it("makes nothing wait for a reply: no Thinking, no empty-response note, even right after it was written", () => {
    const items = [...earlier, ...taken()];
    expect(awaitingTurn(segments(items).at(-1), "idle", now)).toBe(false);
    // the same message not withdrawn is a turn waiting to start
    expect(awaitingTurn(segments([...earlier, ...taken({ withdrawn: undefined })]).at(-1), "idle", now)).toBe(true);
    // the first message of a chat taken back: an empty chat, not a turn
    expect(segments(taken())).toEqual([]);
    expect(chatLines(taken(), { live: false, statusUnknown: true })).toEqual([]);
  });

  it("does not hide the next message, sent beside it", () => {
    const next: Item = { id: "u3#0", seq: 4, role: "user", kind: "text", text: "Close the newest one", ts: "2026-12-06T10:00:20Z", client_msg_id: "send-3" };
    const lines = chatLines([...earlier, ...taken(), next], { live: true });
    expect(bubbles(lines).map((u) => u.id)).toEqual(["u1#0", "u3#0"]);
  });

  it("leaves a turn that had started and was interrupted as it was: its reply and the Interrupted notice", () => {
    const items: Item[] = [
      ...earlier,
      { id: "u2#0", seq: 3, role: "user", kind: "text", text: "Close the oldest one", ts: "2026-12-06T10:00:00Z", client_msg_id: "send-2" },
      { id: "a2#0", seq: 4, role: "assistant", kind: "text", text: "Closing issue one", ts: "2026-12-06T10:00:05Z" },
      { id: "n2#0", seq: 5, role: "system", kind: "notice", text: "Interrupted", ts: "2026-12-06T10:00:06Z" }, // i18n-ignore: transcript marker
    ];
    const lines = chatLines(items, { live: false });
    expect(bubbles(lines).map((u) => u.id)).toEqual(["u1#0", "u2#0"]);
    expect(lines.flatMap((l) => (l.kind === "segment" ? [l.seg] : [])).at(-1)?.answer?.id).toBe("a2#0");
    expect(lines.some((l) => l.kind === "notice" && l.item.id === "n2#0")).toBe(true);
  });
});
