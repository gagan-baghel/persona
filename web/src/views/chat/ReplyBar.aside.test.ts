// @vitest-environment jsdom
// "Send to main chat" on a reply in a Persona conversation's side chat (lib/side-chat.ts): the reply goes into the
// parent conversation's composer as a context card, never sent; only a side chat offers it.
import { beforeAll, describe, expect, it } from "vitest";
import { initI18n, t } from "../../i18n";
import { getQuotes } from "../../lib/drafts";
import type { ChatActions } from "./chat-actions";
import { sendToParentActions } from "../shell/chat/ReplyBar";

const chat: ChatActions = { draftKey: "m/aside", canCompose: true, speaker: "Persona", title: "Side question", images: () => [] };

beforeAll(async () => {
  await initI18n("en");
});

describe("sendToParentActions", () => {
  it("is offered only in a side chat, for a reply with words", () => {
    expect(sendToParentActions("Answer", chat)).toEqual([]);
    expect(sendToParentActions("   ", { ...chat, parent: { draftKey: "m/main", main: true, title: "" } })).toEqual([]);
    expect(sendToParentActions("Answer", null)).toEqual([]);
  });

  it("uses the same insert action for every parent conversation", () => {
    const label = (parent: NonNullable<ChatActions["parent"]>) => sendToParentActions("Answer", { ...chat, parent })[0].label;
    for (const parent of [{ draftKey: "m/main", main: true, title: "Persona" }, { draftKey: "m/c", main: false, title: "Trip plan" }, { draftKey: "m/c", main: false, title: "" }]) expect(label(parent)).toBe(t("side-question.insert"));
  });

  it("puts the full answer in the parent's quote draft without sending it", async () => {
    const [action] = sendToParentActions("Short", { ...chat, parent: { draftKey: "m/main", main: true, title: "" } }, () => Promise.resolve("Full answer"));
    action.onSelect();
    await new Promise((r) => setTimeout(r, 0));
    const ctx = getQuotes("m/main").list;
    expect(ctx).toHaveLength(1);
    expect(ctx[0]).toMatchObject({ text: "Full answer", from: "Side question" });
    expect(getQuotes("m/aside").list).toEqual([]);
  });
});
