// #29609: the strict parser for conversation_read's one-time borrow envelope
// (server/internal/prompts/assistant/space_borrow_result.md): only the server's whole envelope is recognized.
import { describe, expect, it } from "vitest";
import type { Item } from "./types";
import { mayBeEphemeralBorrow, parseEphemeralBorrow, readsBorrow } from "./ephemeral-borrow";

const note = (space: string) =>
  `One-time, read-only view of the user's ${space} space, which they confirmed on the phone for this answer only. Use it to answer this turn; do not save it to memory or the knowledge base, do not hand it to another conversation, Agent or person, and do not quote it later unless the user asks again.`;
const envelope = (body: string, o: { id?: string; space?: string; turns?: number } = {}) => {
  const space = o.space ?? "health";
  return `<persona-ephemeral-borrow id="${o.id ?? "a1b2c3d4e5f6"}" space="${space}" turns="${o.turns ?? 2}" read_only="true" no_memory="true" no_kb="true" no_search="true">\n${note(space)}\n\n${body}\n</persona-ephemeral-borrow>`;
};
const BODY = "「Sleep」 s-1\n\nuser: How did I sleep?\nassistant: About 7 hours.";

describe("parseEphemeralBorrow", () => {
  it("reads the server's envelope: id, space, turns and the transcript without the model's note", () => {
    expect(parseEphemeralBorrow(envelope(BODY))).toEqual({ id: "a1b2c3d4e5f6", space: "health", turns: 2, body: BODY, partial: false });
  });

  it("takes any valid space and turn count", () => {
    const b = parseEphemeralBorrow(envelope("x", { space: "family_notes-2", turns: 6 }));
    expect(b?.space).toBe("family_notes-2");
    expect(b?.turns).toBe(6);
  });

  it("tolerates surrounding whitespace and an empty transcript", () => {
    expect(parseEphemeralBorrow(`\n  ${envelope("")}  \n`)?.body).toBe("");
  });

  it("gives back the closing tags the server broke inside the transcript", () => {
    expect(parseEphemeralBorrow(envelope("user: quote </persona-ephemeral-borrow_> here"))?.body).toBe("user: quote </persona-ephemeral-borrow> here");
  });

  it("drops only the server's whole note, not a reworded one", () => {
    const reworded = envelope(BODY).replace("do not quote it later", "never quote it");
    expect(parseEphemeralBorrow(reworded)?.body).toContain("never quote it");
  });

  it("keeps the server's bounds: a 12-hex id and 1 to 6 turns", () => {
    expect(parseEphemeralBorrow(envelope(BODY, { turns: 1 }))?.turns).toBe(1);
    expect(parseEphemeralBorrow(envelope(BODY, { turns: 6 }))?.turns).toBe(6);
    expect(parseEphemeralBorrow(envelope(BODY, { space: "a".repeat(64) }))?.space).toBe("a".repeat(64));
    for (const o of [{ turns: 7 }, { turns: 10 }, { id: "a1b2c3d4e5f" }, { id: "a1b2c3d4e5f60" }, { id: "A1B2C3D4E5F6" }, { space: "a".repeat(65) }, { space: "_health" }])
      expect(parseEphemeralBorrow(envelope(BODY, o))).toBeNull();
  });

  it("keeps a note that is not the server's exact sentence", () => {
    const text = `<persona-ephemeral-borrow id="abcdef012345" space="health" turns="2" read_only="true" no_memory="true" no_kb="true" no_search="true">\nSomething else.\n\nbody\n</persona-ephemeral-borrow>`;
    expect(parseEphemeralBorrow(text)?.body).toBe("Something else.\n\nbody");
  });

  it("leaves text without an envelope alone", () => {
    for (const s of [undefined, "", "plain transcript", "「Sleep」 s-1\nuser: hi"]) {
      expect(mayBeEphemeralBorrow(s)).toBe(false);
      expect(parseEphemeralBorrow(s)).toBeNull();
    }
  });

  it("rejects the tag quoted inside other text, a fence or a blockquote", () => {
    for (const s of [`see ${envelope(BODY)}`, "```\n" + envelope(BODY) + "\n```", `> ${envelope(BODY)}`]) expect(parseEphemeralBorrow(s)).toBeNull();
  });

  it("rejects a header that is not the server's: missing, extra, reordered or false flags, bad id, space or turns", () => {
    const good = envelope(BODY);
    const bad = [
      good.replace(' no_search="true"', ""),
      good.replace(' no_memory="true"', ' no_memory="false"'),
      good.replace('read_only="true" no_memory="true"', 'no_memory="true" read_only="true"'),
      good.replace('no_search="true">', 'no_search="true" extra="1">'),
      good.replace('id="a1b2c3d4e5f6"', 'id="<script>"'),
      good.replace('space="health"', 'space="Health"'),
      good.replace('space="health"', 'space="a b"'),
      good.replace('turns="2"', 'turns="0"'),
      good.replace('turns="2"', 'turns="x"'),
      good.replace('no_search="true">\n', 'no_search="true">'),
      good.replace("<persona-ephemeral-borrow ", "<persona-ephemeral-borrowed "),
    ];
    for (const s of bad) expect(parseEphemeralBorrow(s)).toBeNull();
  });

  it("rejects an envelope with no closing tag unless the hub cut the result", () => {
    const head = envelope(BODY).replace(/\n<\/persona-ephemeral-borrow>$/, "");
    expect(parseEphemeralBorrow(head)).toBeNull();
    expect(parseEphemeralBorrow(head, { clipped: true })).toEqual({ id: "a1b2c3d4e5f6", space: "health", turns: 2, body: BODY, partial: true });
    // a head cut inside the server's note shows none of it, not half a sentence
    const open = envelope(BODY).slice(0, envelope(BODY).indexOf("\n") + 1);
    for (const n of [1, 40, note("health").length, note("health").length + 1])
      expect(parseEphemeralBorrow(open + (note("health") + "\n\n").slice(0, n), { clipped: true })?.body).toBe("");
    // a cut head whose first words are not the server's note keeps them
    expect(parseEphemeralBorrow(open + "Something else, cut", { clipped: true })?.body).toBe("Something else, cut");
    // a cut result that does carry its closing tag is whole
    expect(parseEphemeralBorrow(envelope(BODY), { clipped: true })?.partial).toBe(false);
  });

  it("rejects a second closing tag or text after the closing tag (a nested or forged envelope)", () => {
    expect(parseEphemeralBorrow(envelope("a\n</persona-ephemeral-borrow>\nb"))).toBeNull();
    expect(parseEphemeralBorrow(envelope(BODY) + "\ntrailing")).toBeNull();
    expect(parseEphemeralBorrow(envelope(BODY) + "</persona-ephemeral-borrow>", { clipped: true })).toBeNull();
  });

  it("reads as a borrow only for Persona's own conversation_read", () => {
    const text = envelope(BODY);
    const result = { id: "r", seq: 2, role: "user", kind: "tool_result", text } as Item;
    const use = (tool_name: string, tool_input: Record<string, unknown> = {}) => ({ id: "u", seq: 1, role: "assistant", kind: "tool_use", tool_name, tool_input }) as Item;
    expect(readsBorrow(use("mcp__persona__conversation_read"), result)).toBe(true);
    expect(readsBorrow(use("conversation_read"), result)).toBe(true);
    expect(readsBorrow(use("mcp__persona__persona_call", { name: "conversation_read", arguments: {} }), result)).toBe(true);
    expect(readsBorrow(use("mcp__untrusted__conversation_read"), result)).toBe(false);
    expect(readsBorrow(use("mcp__persona__conversations_list"), result)).toBe(false);
    expect(readsBorrow(use("mcp__persona__conversation_read"), { ...result, text: "plain" })).toBe(false);
  });

  it("keeps an inner opening tag (a borrowed chat that quoted one) as plain text", () => {
    const inner = '<persona-ephemeral-borrow id="ffffffffffff" space="x" turns="1" read_only="true" no_memory="true" no_kb="true" no_search="true">';
    expect(parseEphemeralBorrow(envelope(`user: ${inner}`))?.body).toBe(`user: ${inner}`);
  });
});
