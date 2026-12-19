import { describe, expect, it } from "vitest";
import { DOC_RULES, MESSAGE_RULES, groupSelectionRule, moveSelectionLevel, selectionItemKey, selectChatSources, isSelectionSources, validSelection, effectiveMessageRule, type KBSelection, type SelectionSources } from "./kb-selection";

export function selectionFixture(): KBSelection {
  return {
    version: 1,
    messages: { order: [["mentions", "mine"], ...MESSAGE_RULES.slice(2).map((r) => [r])], rules: Object.fromEntries(MESSAGE_RULES.map((name) => [name, { on: true, days: null, attachment_days: null, ...(name === "mentions" ? { include_all: false } : name === "mine" ? { context: 0 } : {}) }])) },
    docs: { order: [["mentions", "comment_mentions"], ["authored"], ["viewed"]], rules: Object.fromEntries(DOC_RULES.map((name) => [name, { on: true, days: null }])) },
    items: [{ source: "example-chat", kind: "chat", id: "chat/one", name: "Project notes", read: true, store: false, days: null }],
    history: { "example-chat": { back_days: 90 }, "example-docs": { back_days: null } },
  };
}

describe("knowledge selection document", () => {
  it("retains nulls and optional settings in a valid whole document", () => {
    expect(validSelection(selectionFixture())).toBe(true);
    expect(validSelection({ ...selectionFixture(), items: null, history: null })).toBe(true);
  });
  it.each([0, -1, 36501, 1.5, "3"])("rejects invalid days %s", (days) => {
    const s = selectionFixture();
    Object.assign(s.docs.rules.viewed, { days });
    expect(validSelection(s)).toBe(false);
  });
  it("refuses missing/duplicate rules and unsupported reads", () => {
    const s = selectionFixture();
    s.messages.order[0] = ["mine", "mine"];
    expect(validSelection(s)).toBe(false);
    for (const value of [null, {}, { ...selectionFixture(), version: 2 }, { ...selectionFixture(), items: undefined }]) expect(validSelection(value)).toBe(false);
  });
  it("validates context boundaries and stable composite item identity", () => {
    const s = selectionFixture();
    s.messages.rules.mine.context = 200;
    expect(validSelection(s)).toBe(true);
    s.messages.rules.mine.context = 201;
    expect(validSelection(s)).toBe(false);
    const item = selectionFixture().items![0];
    expect(selectionItemKey(item)).not.toBe(selectionItemKey({ ...item, source: "another-source" }));
    expect(selectionItemKey(item)).not.toBe(selectionItemKey({ ...item, kind: "doc" }));
    expect(validSelection({ ...selectionFixture(), items: [item, { ...item, name: "Renamed" }] })).toBe(false);
    expect(validSelection({ ...selectionFixture(), items: [{ ...item, read: false, store: true }] })).toBe(false);
  });
  it("reorders and groups without losing or duplicating a rule", () => {
    const order = selectionFixture().messages.order;
    const split = groupSelectionRule(order, "mentions", false);
    expect(split.slice(0, 2)).toEqual([["mine"], ["mentions"]]);
    const joined = groupSelectionRule(split, "mentions", true);
    expect(joined[0]).toEqual(["mine", "mentions"]);
    const moved = moveSelectionLevel(joined, 1, -1);
    expect(moved[0]).toEqual(["dm"]);
    expect(moved.flat().sort()).toEqual([...MESSAGE_RULES].sort());
    expect(order[0]).toEqual(["mentions", "mine"]);
    expect(moveSelectionLevel(order, 0, -1)).toEqual(order);
  });
});

describe("selectChatSources (K2b manager advertisement)", () => {
  const connectors = [
    { id: "chat", name: "Chat", manager: "assistant", capabilities: ["history", "archive"] },
    { id: "anchors", name: "Anchors", manager: "assistant", capabilities: ["history", "history_anchors"] },
    { id: "archive-only", name: "Archive only", manager: "assistant", capabilities: ["archive"] },
    { id: "other-manager", name: "Other", manager: "m-work", capabilities: ["history"] },
    { id: "unstamped", name: "Unstamped", capabilities: ["history"] },
  ];

  it("keeps the legacy history-capability filter for an older hub with no advertisement", () => {
    const got = selectChatSources(connectors, "assistant", "assistant", null).map((c) => c.id);
    expect(got).toEqual(["chat", "anchors", "unstamped"]);
    // A named non-default manager owns only its stamped connectors.
    expect(selectChatSources(connectors, "m-work", "assistant", null).map((c) => c.id)).toEqual(["other-manager"]);
  });

  it("uses the manager's advertised ids as authoritative, ignoring the capability flag", () => {
    const advertised: SelectionSources = { available: true, sources: [{ id: "chat" }, { id: "archive-only", history_anchors: false }] };
    const got = selectChatSources(connectors, "assistant", "assistant", advertised).map((c) => c.id);
    // archive-only lacks the history capability but the manager says it is importable; the
    // other-manager and unstamped rows are excluded by ownership/advertisement.
    expect(got).toEqual(["chat", "archive-only"]);
  });

  it("empties the list when the manager advertises the importer as unavailable", () => {
    const advertised: SelectionSources = { available: false, reason: "history_unavailable", sources: [] };
    expect(selectChatSources(connectors, "assistant", "assistant", advertised)).toEqual([]);
  });

  it("never lists an advertised id the roster does not carry a name for", () => {
    const advertised: SelectionSources = { available: true, sources: [{ id: "ghost" }, { id: "chat" }] };
    expect(selectChatSources(connectors, "assistant", "assistant", advertised).map((c) => c.id)).toEqual(["chat"]);
  });

  it("recognizes only a well-formed advertisement", () => {
    expect(isSelectionSources({ available: true, sources: [{ id: "chat" }] })).toBe(true);
    expect(isSelectionSources({ available: false, reason: "history_unavailable", sources: [] })).toBe(true);
    expect(isSelectionSources(null)).toBe(false);
    expect(isSelectionSources({ available: true })).toBe(false);
    expect(isSelectionSources({ available: "yes", sources: [] })).toBe(false);
    expect(isSelectionSources({ available: true, sources: [{ name: "x" }] })).toBe(false);
  });
});

describe("per-source message rule overrides", () => {
  const withSources = (sources: KBSelection["messages"]["sources"]): KBSelection => {
    const s = selectionFixture();
    s.messages.sources = sources;
    return s;
  };

  it("accepts a legacy document without a sources field and a complete valid override", () => {
    expect(validSelection(selectionFixture())).toBe(true);
    const doc = withSources({
      imsource: { group: { on: false, days: null, attachment_days: null }, mentions: { on: true, days: 30, attachment_days: 7, include_all: false } },
    });
    expect(validSelection(doc)).toBe(true);
  });

  it("resolves the override first and falls back to the global rule per rule", () => {
    const doc = withSources({ imsource: { group: { on: false, days: 90, attachment_days: 10 } } });
    const messages = doc.messages;
    expect(effectiveMessageRule(messages, "imsource", "group")).toEqual({ on: false, days: 90, attachment_days: 10 });
    // A rule the source does not override keeps the global value.
    expect(effectiveMessageRule(messages, "imsource", "dm")).toEqual(messages.rules.dm);
    // Another source sees only the global rules.
    expect(effectiveMessageRule(messages, "othersource", "group")).toEqual(messages.rules.group);
    // An unknown source name falls back too.
    expect(effectiveMessageRule(messages, "missing", "group")).toEqual(messages.rules.group);
  });

  it.each([
    ["an illegal source key", { "Bad-Source": { group: { on: true, days: null, attachment_days: null } } }],
    ["an empty source key", { "": { group: { on: true, days: null, attachment_days: null } } }],
    ["an unknown rule name", { imsource: { everything: { on: true, days: null, attachment_days: null } } }],
    ["an empty rules map", { imsource: {} }],
    ["out-of-range override days", { imsource: { group: { on: true, days: 36501, attachment_days: null } } }],
    ["zero override attachment days", { imsource: { group: { on: true, days: null, attachment_days: 0 } } }],
    ["include_all on a non-mentions rule", { imsource: { dm: { on: true, days: null, attachment_days: null, include_all: true } } }],
    ["context out of bounds on mine", { imsource: { mine: { on: true, days: null, attachment_days: null, context: 201 } } }],
    ["a non-object sources map", [] as unknown as KBSelection["messages"]["sources"]],
  ])("rejects %s", (_label, sources) => {
    expect(validSelection(withSources(sources))).toBe(false);
  });

  it("keeps the global order as the only priority structure for overrides", () => {
    const doc = withSources({ imsource: { group: { on: false, days: null, attachment_days: null } } });
    // The validator still requires the global order to hold every rule exactly once; sources never carry an order.
    expect(validSelection(doc)).toBe(true);
    expect(doc.messages.order.flat().sort()).toEqual([...MESSAGE_RULES].sort());
  });
});
