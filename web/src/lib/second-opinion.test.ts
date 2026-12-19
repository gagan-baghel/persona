import { describe, expect, it } from "vitest";
import { decisionContentHash, planContentHash, sha256Hex, sha256HexFallback } from "./second-opinion";
import type { TodoAsk } from "./todos";

describe("second-opinion hashing", () => {
  it("fallback SHA-256 matches Web Crypto SHA-256 on ASCII, UTF-8, and HTML characters", async () => {
    for (const sample of ["", "abc", "Deploy <v2> & verify", "方案二审：检查回滚步骤"]) {
      const subtle = await sha256Hex(sample);
      const fallback = sha256HexFallback(sample);
      expect(fallback).toBe(subtle);
      expect(fallback).toMatch(/^[0-9a-f]{64}$/);
    }
    expect(sha256HexFallback("abc")).toBe("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad");
  });

  it("planContentHash normalizes default permission and changes when prompt or task fields change", async () => {
    const base = await planContentHash("plan-1", [
      { title: "Deploy <v2> & verify", prompt: "Run rollout", machine: "m1", cwd: "/repo", permission: "default", readonly: false },
    ]);
    const sameWithoutDefault = await planContentHash("plan-1", [
      { title: "Deploy <v2> & verify", prompt: "Run rollout", machine: "m1", cwd: "/repo", permission: "", readonly: false },
    ]);
    const edited = await planContentHash("plan-1", [
      { title: "Deploy <v2> & verify", prompt: "Run rollout with rollback", machine: "m1", cwd: "/repo", permission: "", readonly: false },
    ]);
    expect(base).toMatch(/^sha256:[0-9a-f]{64}$/);
    expect(base).toBe(sameWithoutDefault);
    expect(edited).not.toBe(base);
  });

  it("decisionContentHash normalizes fractional asked_at timestamps and changes when options change", async () => {
    const ask1: TodoAsk = {
      outcome: "decide",
      verdict: "Needs decision",
      asked_at: "2026-12-06T12:00:00.500Z",
      question: "Ship now?",
      options: [{ label: "Ship", leads_to: "Deploy today" }],
    };
    const askSameSecond: TodoAsk = { ...ask1, asked_at: "2026-12-06T12:00:00Z" };
    const askEdited: TodoAsk = { ...ask1, options: [{ label: "Delay", leads_to: "Wait until Monday" }] };
    const h1 = await decisionContentHash("todo-1", "Release", ask1);
    const h2 = await decisionContentHash("todo-1", "Release", askSameSecond);
    const h3 = await decisionContentHash("todo-1", "Release", askEdited);
    expect(h1).toBe(h2);
    expect(h3).not.toBe(h1);

    // Go zero time ("0001-01-01T00:00:00Z") must hash identically to empty/omitted asked_at.
    const hZero = await decisionContentHash("todo-1", "Release", { ...ask1, asked_at: "0001-01-01T00:00:00Z" });
    const hEmpty = await decisionContentHash("todo-1", "Release", { ...ask1, asked_at: "" });
    expect(hZero).toBe(hEmpty);
  });
});
