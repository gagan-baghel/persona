// @vitest-environment jsdom
// Which tab gets back a message Claude Code took back before answering it (#24231, lib/own-sends.ts): only the one that
// sent it, once, and only while it is the newest message of the chat.
import { beforeEach, describe, expect, it } from "vitest";
import { claimRestore, noteOwnSend, ownSend, resetOwnSendsForTests, withdrawnOwnSend } from "./own-sends";
import type { Item } from "./types";

const CHAT = "mac/s1";
const picture = { mime: "image/png", data: "iVBORw0KGgo=" };
const answered: Item[] = [
  { id: "u1#0", seq: 1, role: "user", kind: "text", text: "Earlier", client_msg_id: "send-1" },
  { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: "Done." },
];
const taken = (id: string | null = "send-2", seq = 3): Item[] => [
  { id: `u${seq}#0`, seq, role: "user", kind: "text", text: "Tidy the README", client_msg_id: id ?? undefined, withdrawn: true },
  { id: `u${seq}#1`, seq, role: "user", kind: "image", image: { mime: "image/png", lazy: true }, client_msg_id: id ?? undefined, withdrawn: true },
];
/** A reload of this tab: its memory goes, its sessionStorage and the browser's localStorage stay. */
const reload = () => resetOwnSendsForTests();
/** Another tab of the same browser: its own (empty) sessionStorage, the shared localStorage. */
const otherTab = () => {
  sessionStorage.clear();
  resetOwnSendsForTests();
};

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  resetOwnSendsForTests();
});

describe("this tab's own sends", () => {
  it("keeps the words across a reload of this tab, the pictures only while the page lives", () => {
    noteOwnSend(CHAT, "send-2", { text: "Tidy the README", images: [picture] }, 1000);
    expect(ownSend(CHAT, "send-2")).toEqual({ id: "send-2", text: "Tidy the README", images: 1, at: 1000, pictures: [picture] });
    reload();
    expect(ownSend(CHAT, "send-2")).toEqual({ id: "send-2", text: "Tidy the README", images: 1, at: 1000 });
    expect(ownSend("mac/other", "send-2")).toBeUndefined();
  });

  it("is not another tab's", () => {
    noteOwnSend(CHAT, "send-2", { text: "Tidy the README", images: [] });
    otherTab();
    expect(ownSend(CHAT, "send-2")).toBeUndefined();
    expect(withdrawnOwnSend(CHAT, [...answered, ...taken()])).toBeUndefined();
  });

  it("stays bounded", () => {
    for (let i = 0; i < 100; i++) noteOwnSend(CHAT, `send-${i}`, { text: `message ${i}`, images: [] });
    reload();
    expect(ownSend(CHAT, "send-0")).toBeUndefined();
    expect(ownSend(CHAT, "send-99")?.text).toBe("message 99");
    expect(JSON.parse(sessionStorage.getItem("persona.ownSends") ?? "[]").length).toBeLessThanOrEqual(50);
  });
});

describe("withdrawnOwnSend (#24231)", () => {
  it("gives this tab's newest withdrawn message, words and items, once", () => {
    noteOwnSend(CHAT, "send-2", { text: "Tidy the README", images: [picture] }, 1000);
    const back = withdrawnOwnSend(CHAT, [...answered, ...taken()]);
    expect(back?.send).toMatchObject({ id: "send-2", text: "Tidy the README", pictures: [picture] });
    expect(back?.items.map((it) => it.id)).toEqual(["u3#0", "u3#1"]);
    expect(claimRestore(CHAT, "send-2")).toBe(true);
    expect(claimRestore(CHAT, "send-2")).toBe(false);
    expect(withdrawnOwnSend(CHAT, [...answered, ...taken()])).toBeUndefined();
  });

  it("does not give one already put back after a reload, nor in a duplicated tab", () => {
    noteOwnSend(CHAT, "send-2", { text: "Tidy the README", images: [] });
    expect(claimRestore(CHAT, "send-2")).toBe(true);
    reload();
    expect(withdrawnOwnSend(CHAT, [...answered, ...taken()])).toBeUndefined();
    // a duplicated tab copies sessionStorage, but the browser remembers what went back
    const copied = sessionStorage.getItem("persona.ownSends")!;
    otherTab();
    sessionStorage.setItem("persona.ownSends", copied);
    expect(ownSend(CHAT, "send-2")).toBeDefined();
    expect(withdrawnOwnSend(CHAT, [...answered, ...taken()])).toBeUndefined();
  });

  it("gives nothing once a later message follows it, even one only queued", () => {
    noteOwnSend(CHAT, "send-2", { text: "Tidy the README", images: [] });
    const later: Item = { id: "u4#0", seq: 4, role: "user", kind: "text", text: "Never mind", client_msg_id: "send-3" };
    expect(withdrawnOwnSend(CHAT, [...answered, ...taken(), later])).toBeUndefined();
    expect(withdrawnOwnSend(CHAT, [...answered, ...taken(), { ...later, queued: true }])).toBeUndefined();
    // a background task's wake line after it is no message of the owner's
    expect(withdrawnOwnSend(CHAT, [...answered, ...taken(), { id: "w1#0", seq: 4, role: "user", kind: "text", text: "Task done", wake: true }])?.send.id).toBe("send-2");
    // another withdrawn message after it is the newest one: that one, not this
    noteOwnSend(CHAT, "send-3", { text: "Never mind", images: [] });
    expect(withdrawnOwnSend(CHAT, [...answered, ...taken(), ...taken("send-3", 4)])?.send.id).toBe("send-3");
  });

  it("gives nothing for a message with no client_msg_id: typed at the computer, it is not this tab's", () => {
    noteOwnSend(CHAT, "send-2", { text: "Tidy the README", images: [] });
    expect(withdrawnOwnSend(CHAT, [...answered, ...taken(null)])).toBeUndefined();
  });

  it("gives nothing when the newest message was not withdrawn", () => {
    noteOwnSend(CHAT, "send-1", { text: "Earlier", images: [] });
    expect(withdrawnOwnSend(CHAT, answered)).toBeUndefined();
    expect(withdrawnOwnSend(CHAT, [])).toBeUndefined();
  });
});
