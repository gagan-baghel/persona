// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { getPanel, openPanel } from "./panel";
import { getQuotes, quoteBlocks } from "./drafts";
import { btwQuestion } from "./side-chat";
import { closeSideQuestion, openSideQuestion, rememberSideQuestion, replaceSideQuestion, sideDraftKey, sideQuestionTabs } from "./side-question-tabs";
import type { Session } from "./types";

describe("side-question entry and tab drafts", () => {
  it("keeps quotes in separate drafts and reopens a saved conversation after closing its tab", () => {
    const session = { machine_id: "box", session_id: "parent", title: "Example chat" } as Session;
    const quote = { text: "selected passage", from: "Example chat", source: { url: "/s/box/parent?at=reply%230", label: "Example chat" } };
    openSideQuestion(session, quote);
    openSideQuestion(session);
    const rows = sideQuestionTabs("box", "parent");
    expect(rows).toHaveLength(2);
    const draft = rows[0]!.id;
    const q = getQuotes(sideDraftKey("box", "parent", draft)).list;
    expect(q).toHaveLength(1);
    expect(q[0]).toMatchObject(quote);
    expect(quoteBlocks(q)[0]).toContain("/s/box/parent?at=reply%230");
    expect(getQuotes("box/parent").list).toEqual([]);
    replaceSideQuestion("box", "parent", draft, "saved");
    closeSideQuestion("box", "parent", "saved");
    expect(sideQuestionTabs("box", "parent").some((r) => r.id === "saved")).toBe(false);
    rememberSideQuestion("box", "parent", "saved");
    expect(sideQuestionTabs("box", "parent").at(-1)).toEqual({ id: "saved", draft: undefined });
    expect(getPanel()?.kind).toBe("sides");
    openPanel(null);
  });
  it("parses only the /btw command and preserves a multiline question", () => {
    expect(btwQuestion("/btw Why?\nExplain briefly.")).toBe("Why?\nExplain briefly.");
    for (const text of ["/btween no", "quote /btw why", "/compact"]) expect(btwQuestion(text)).toBeUndefined();
  });
});
