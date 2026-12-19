import { describe, expect, it } from "vitest";
import { PENDING_CARD_ACTION_KEYS } from "./card-actions-wire";
import { cardOffer, declaresActions, offersHandBack } from "./card-actions";

describe("cardOffer", () => {
  it("falls back to the card's own rule where the hub declares nothing (a hub before #24104)", () => {
    expect(cardOffer(undefined, "later", true)).toEqual({ offered: true, disabled: false });
    expect(cardOffer(undefined, "skip", false)).toEqual({ offered: false, disabled: false });
    expect(cardOffer(null, "later", true)).toEqual({ offered: true, disabled: false });
    expect(declaresActions(undefined)).toBe(false);
  });

  it("offers exactly what a declared card lists, disabled where it says so", () => {
    const card = { card_class: "answer", actions: [{ key: "later" }, { key: "dismiss", disabled: true }] };
    expect(declaresActions(card)).toBe(true);
    expect(cardOffer(card, "later", false)).toEqual({ offered: true, disabled: false });
    expect(cardOffer(card, "dismiss", false)).toEqual({ offered: true, disabled: true });
    // not listed: not offered, whatever the old rule would have said
    expect(cardOffer(card, "ask_in_main", true)).toEqual({ offered: false, disabled: false });
  });

  it("reads a declared card without actions (one held by its supervisor) as offering none", () => {
    expect(cardOffer({ card_class: "approve" }, "hand_back", true).offered).toBe(false);
    expect(offersHandBack({ card: { card_class: "approve" } })).toBe(false);
  });

  it("keeps no_hand_back as the rule without a card", () => {
    expect(offersHandBack({})).toBe(true);
    expect(offersHandBack({ no_hand_back: true })).toBe(false);
    expect(offersHandBack({ no_hand_back: true, card: { actions: [{ key: "hand_back" }] } })).toBe(true);
  });

  // The table every client reads (spec/fixtures/card-actions): each expected card offers exactly its listed keys.
  it("reads every expected card of the shared table as the hub declares it", async () => {
    const { readFileSync } = await import("node:fs");
    const table = JSON.parse(readFileSync(new URL("../../../spec/fixtures/card-actions/cases.json", import.meta.url), "utf8")) as {
      cases: { name: string; expected: { actions?: { key: string; disabled?: boolean }[] } }[];
    };
    expect(table.cases.length).toBeGreaterThan(0);
    for (const c of table.cases) {
      if (!c.expected || !("card_class" in c.expected || "actions" in c.expected)) continue;
      for (const key of PENDING_CARD_ACTION_KEYS) {
        const listed = c.expected.actions?.find((a) => a.key === key);
        expect(cardOffer(c.expected, key, !listed), `${c.name}: ${key}`).toEqual({ offered: Boolean(listed), disabled: listed?.disabled === true });
      }
    }
  });
});
