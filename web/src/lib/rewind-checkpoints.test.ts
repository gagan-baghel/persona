import { describe, expect, it } from "vitest";
import { checkpointForPrompt } from "./rewind-checkpoints";
import type { Item } from "./types";

const user = (id: string, text: string): Item => ({ id, seq: 0, role: "user", kind: "text", text });
const reply = (id: string): Item => ({ id, seq: 0, role: "assistant", kind: "text", text: "ok" });
const points = [
  { turn: 1, ref: "refs/persona/checkpoints/s/1", hash: "a", created_at: "", changed: 2 },
  { turn: 2, ref: "refs/persona/checkpoints/s/2", hash: "b", created_at: "", changed: 0 },
];

describe("checkpoint for a prompt", () => {
  const items = [user("a#0", "first"), reply("a1#0"), user("b#0", "second"), reply("b1#0"), user("c#0", "third"), reply("c1#0")];

  it("maps the state before the Nth prompt to turn N", () => {
    expect(checkpointForPrompt(items, "b#0", points)).toEqual(points[0]);
    expect(checkpointForPrompt(items, "c#0", points)).toEqual(points[1]);
  });

  it("has no checkpoint before the first prompt, or for a turn the node did not capture", () => {
    expect(checkpointForPrompt(items, "a#0", points)).toBeNull();
    expect(checkpointForPrompt(items, "c#0", points.slice(0, 1))).toBeNull();
  });

  it("counts one transcript entry once, even across its blocks", () => {
    const image: Item = { id: "b#1", seq: 0, role: "user", kind: "image", image: { mime: "image/png" } };
    const got = [user("a#0", "first"), reply("a1#0"), user("b#0", "second"), image, reply("b1#0"), user("c#0", "third")];
    expect(checkpointForPrompt(got, "c#0", points)).toEqual(points[1]);
  });
});
