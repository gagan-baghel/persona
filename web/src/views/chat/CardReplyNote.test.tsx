// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { cardReplyPlaces, cardReplySummary, CardReplyPlaces, cardItemOf, type CardReplyPlace } from "../../lib/card-reply-place";
import { segments, type ChatLine, type UserMessage } from "../../lib/turns";
import type { Item } from "../../lib/types";
import { CardConversation } from "../../ui/AssistantCard";
import { ChatActionsContext, type ChatActions } from "./chat-actions";
import { UserBubble } from "./SegmentView";

const tag = (view: string, action: string, values: Record<string, string> = {}) =>
  `\n<persona-action view="${view}" action="${action}">${JSON.stringify({ values })}</persona-action>`;
const cardText = "Pick one:\n\n```persona-view\n{}\n```";
const formReply = `Book it\nDate: 2026-12-24\nGuests: 3${tag("a1/0", "submit", { date: "2026-12-24", guests: "3" })}`;

const item = (id: string, seq: number, role: "user" | "assistant", text: string): Item => ({ id, seq, role, kind: "text", text }) as Item;
const lines = (items: Item[]): ChatLine[] => segments(items).map((seg) => ({ kind: "segment", id: seg.id, seg, live: false }));

describe("cardReplyPlaces", () => {
  it("attaches a card answer right under the reply that drew its card", () => {
    const places = cardReplyPlaces(lines([item("u0", 1, "user", "Plan dinner"), item("a1", 2, "assistant", cardText), item("u2", 3, "user", formReply)]));
    expect(places.get("u2")).toEqual({ attached: true, loaded: true });
  });

  it("is a receipt when other words come between, the card is older, or the card is not loaded", () => {
    const older = lines([
      item("u0", 1, "user", "Plan dinner"), item("a1", 2, "assistant", cardText),
      item("u2", 3, "user", "Something else first"), item("a3", 4, "assistant", "Sure."),
      item("u4", 5, "user", formReply),
    ]);
    expect(cardReplyPlaces(older).get("u4")).toEqual({ attached: false, loaded: true });
    // a feed row between the card and its answer
    const [first, third] = lines([item("u0", 1, "user", "Plan dinner"), item("a1", 2, "assistant", cardText), item("u2", 3, "user", formReply)]);
    expect(cardReplyPlaces([first, null, third]).get("u2")).toEqual({ attached: false, loaded: true });
    // the card's page is not loaded
    expect(cardReplyPlaces(lines([item("u2", 3, "user", formReply)])).get("u2")).toEqual({ attached: false, loaded: false });
  });

  it("leaves ordinary messages alone, even one that only mentions the tag", () => {
    const places = cardReplyPlaces(lines([
      item("a1", 2, "assistant", cardText),
      item("u2", 3, "user", 'see <persona-action view="a1/0" action="x">{}</persona-action> in the middle\nok'),
      item("u3", 4, "user", "plain words"),
    ]));
    expect(places.size).toBe(0);
  });

  it("names the card's item and sums up the choice in one line", () => {
    expect(cardItemOf("item#0/2")).toBe("item#0");
    expect(cardReplySummary("Book it\nDate: 2026-12-24", { date: "2026-12-24", guests: "3" })).toBe("Book it · 2026-12-24 · 3");
    expect(cardReplySummary("Choose B", {})).toBe("Choose B");
  });
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const chat: ChatActions = { draftKey: "fixture/c1", canCompose: true, speaker: "Persona", title: "Chat", images: () => [] };
let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

const msg = (text: string, extra: Partial<UserMessage> = {}): UserMessage => ({ id: "u2", text, images: [], contexts: [], ts: "2026-12-07T10:00:00Z", ...extra });

async function mount(m: UserMessage, place?: CardReplyPlace, props: Partial<Parameters<typeof UserBubble>[0]> = {}) {
  await act(async () => root.render(
    <ChatActionsContext.Provider value={chat}>
      <CardConversation.Provider value="c1">
        <CardReplyPlaces.Provider value={new Map(place ? [["u2", place]] : [])}>
          <div data-card-key="a1/0">card</div>
          <UserBubble msg={m} mid="fixture" sid="c1" {...props} />
        </CardReplyPlaces.Provider>
      </CardConversation.Provider>
    </ChatActionsContext.Provider>,
  ));
  await act(async () => { await vi.dynamicImportSettled(); });
}
const note = () => host.querySelector<HTMLElement>("[data-card-reply]");
const toggle = () => note()!.querySelector<HTMLButtonElement>("button[aria-expanded]")!;

describe("a card answer in the chat (plan B)", () => {
  it("right under its card: one quiet line, no bubble, opening to the whole text and the values", async () => {
    await mount(msg(formReply), { attached: true, loaded: true });
    expect(note()?.dataset.cardReply).toBe("attached");
    expect(host.querySelector("[data-bubble-text]")).toBeNull();
    expect(toggle().textContent).toContain(t("ui-assistantcard.reply_chosen"));
    expect(toggle().textContent).toContain(t("ui-disclosure.full_text"));
    expect(host.textContent).not.toContain("persona-action");
    expect(host.querySelector("[data-card-reply-detail]")).toBeNull();
    await act(async () => toggle().click());
    expect(toggle().getAttribute("aria-expanded")).toBe("true");
    const detail = host.querySelector("[data-card-reply-detail]")!;
    expect(detail.textContent).toContain("Book it");
    expect(detail.textContent).toContain("Guests: 3");
    expect(detail.querySelector("[data-card-reply-values]")?.textContent).toContain("guests3");
    await act(async () => toggle().click());
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
  });

  it("anywhere else: a one-line receipt naming the choice that goes back to the card", async () => {
    await mount(msg(formReply), { attached: false, loaded: true });
    expect(note()?.dataset.cardReply).toBe("receipt");
    expect(toggle().textContent).toContain(t("ui-assistantcard.reply_receipt"));
    expect(host.querySelector("[data-card-reply-summary]")?.textContent).toBe("Book it · 2026-12-24 · 3");
    const card = host.querySelector<HTMLElement>('[data-card-key="a1/0"]')!;
    const scroll = vi.fn();
    card.scrollIntoView = scroll;
    await act(async () => host.querySelector<HTMLButtonElement>("[data-card-reply-jump]")!.click());
    expect(scroll).toHaveBeenCalledOnce();
    expect(card.hasAttribute("data-card-revealed")).toBe(true);
    await act(async () => toggle().click());
    expect(host.querySelector("[data-card-reply-detail]")?.textContent).toContain("Date: 2026-12-24");
  });

  it("no jump when the card is not loaded; no place at all reads as a receipt", async () => {
    await mount(msg(formReply), { attached: false, loaded: false });
    expect(host.querySelector("[data-card-reply-jump]")).toBeNull();
    await mount(msg(formReply));
    expect(note()?.dataset.cardReply).toBe("receipt");
  });

  it("with an attachment: a receipt, the attachment still drawn above it", async () => {
    await mount(msg(formReply, { photos: ["/tmp/photo.jpg"] }), { attached: true, loaded: true });
    expect(note()?.dataset.cardReply).toBe("receipt");
  });

  it("still sending or failed: the bubble stays with its state", async () => {
    await mount(msg(formReply), { attached: true, loaded: true }, { sendState: "failed", onDelete: () => {} });
    expect(note()).toBeNull();
    expect(host.querySelector("[data-from-card]")).not.toBeNull();
    expect(host.querySelector("[data-bubble-text]")?.textContent).toContain("Book it");
    await mount(msg(formReply), { attached: true, loaded: true }, { sendState: "sending" });
    expect(note()).toBeNull();
  });

  it("an ordinary message keeps its bubble", async () => {
    await mount(msg("Just a normal message"), { attached: true, loaded: true });
    expect(note()).toBeNull();
    expect(host.querySelector("[data-bubble-text]")?.textContent).toBe("Just a normal message");
  });
});
