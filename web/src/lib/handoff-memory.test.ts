import { describe, expect, it } from "vitest";
import fixture from "../../../spec/fixtures/inbox/handoff_memory.json";
import { conversationTarget, forgetHandOffs, handOffEntries, handOffSourceKey, HANDOFF_MEMORY_LIMIT, recallHandOff, rememberHandOff, resolveHandOff } from "./handoff-memory";

/** A scratch Storage. */
function memoryStore(): Storage {
  const m = new Map<string, string>();
  return {
    get length() { return m.size; },
    clear: () => m.clear(),
    getItem: (k) => m.get(k) ?? null,
    key: (i) => [...m.keys()][i] ?? null,
    removeItem: (k) => void m.delete(k),
    setItem: (k, v) => void m.set(k, String(v)),
  };
}

describe("Hand to AI memory per source (#2121, spec/fixtures/inbox/handoff_memory.json)", () => {
  it("keeps the shared limit", () => {
    expect(fixture.schema_version).toBe(1);
    expect(fixture.limit).toBe(HANDOFF_MEMORY_LIMIT);
  });

  for (const c of fixture.keys) {
    it(`source key: ${c.name}`, () => {
      expect(handOffSourceKey(c.source, "mutes" in c ? c.mutes : undefined)).toBe(c.key);
    });
  }

  for (const c of fixture.resolve) {
    it(`resolve: ${c.name}`, () => {
      const r = resolveHandOff(c.remembered, (path) => (c.listed as string[]).includes(path));
      expect(r?.target ?? null).toBe(c.target);
      expect(r?.lastTime ?? false).toBe(c.last_time);
      expect(r?.gone ?? false).toBe(c.gone);
    });
  }

  it("recalls a conversation by both machine and session, only among conversation offers", () => {
    const target = conversationTarget("studio", "planning");
    expect(target).toBe("conversation:studio/planning");
    expect(resolveHandOff(target, () => false, (path) => path === "studio/planning")).toEqual({ target, lastTime: true, gone: false });
    const gone = { target: "main", lastTime: false, gone: true };
    expect(resolveHandOff(target, () => true, (path) => path === "laptop/planning")).toEqual(gone);
    expect(resolveHandOff(target, () => true)).toEqual(gone);
  });

  it.each(["conversation:", "conversation:studio", "conversation:/planning", "conversation:studio/"])("ignores an incomplete reference %s", (target) => {
    expect(resolveHandOff(target, () => true, () => true)).toBeNull();
  });

  it("keeps conversation memory independent for the same source on different managers", () => {
    const store = memoryStore();
    const mutes = [{ tag: "repo", value: "example/weather", name: "Weather" }];
    const primary = handOffSourceKey("github", mutes)!;
    const secondary = handOffSourceKey("github", mutes, "manager-two")!;
    const target = conversationTarget("studio", "planning");
    rememberHandOff(primary, "new", store);
    rememberHandOff(secondary, target, store);
    expect(recallHandOff(primary, store)).toBe("new");
    expect(recallHandOff(secondary, store)).toBe(target);
  });

  it("keeps one entry per source, latest first", () => {
    const store = memoryStore();
    for (const [key, target] of fixture.recency.remember) rememberHandOff(key, target, store);
    expect(handOffEntries(store).map((e) => e.source)).toEqual(fixture.recency.order);
    for (const [key, target] of Object.entries(fixture.recency.recall)) expect(recallHandOff(key, store)).toBe(target);
  });

  it("keeps the most recent sources and forgets on sign-out", () => {
    const store = memoryStore();
    for (let i = 0; i < HANDOFF_MEMORY_LIMIT + 5; i++) rememberHandOff(`github|repo:a/${i}`, "main", store);
    expect(handOffEntries(store)).toHaveLength(HANDOFF_MEMORY_LIMIT);
    expect(recallHandOff("github|repo:a/0", store)).toBeNull();
    forgetHandOffs(store);
    expect(handOffEntries(store)).toEqual([]);
  });

  it("does not throw when storage operations or localStorage access are blocked", () => {
    const blocked: Storage = {
      get length(): number { throw new DOMException("blocked", "SecurityError"); },
      clear() { throw new DOMException("blocked", "SecurityError"); },
      getItem() { throw new DOMException("blocked", "SecurityError"); },
      key() { throw new DOMException("blocked", "SecurityError"); },
      removeItem() { throw new DOMException("blocked", "SecurityError"); },
      setItem() { throw new DOMException("blocked", "SecurityError"); },
    };
    expect(handOffEntries(blocked)).toEqual([]);
    expect(recallHandOff("github|repo:a/b", blocked)).toBeNull();
    expect(() => rememberHandOff("github|repo:a/b", "main", blocked)).not.toThrow();
    expect(() => forgetHandOffs(blocked)).not.toThrow();

    const prevDesc = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
    Object.defineProperty(globalThis, "localStorage", {
      configurable: true,
      get() { throw new DOMException("Storage disabled", "SecurityError"); },
    });
    try {
      expect(handOffEntries()).toEqual([]);
      expect(recallHandOff("github|repo:a/b")).toBeNull();
      expect(() => rememberHandOff("github|repo:a/b", "main")).not.toThrow();
      expect(() => forgetHandOffs()).not.toThrow();
    } finally {
      if (prevDesc) Object.defineProperty(globalThis, "localStorage", prevDesc);
      else delete (globalThis as Record<string, unknown>).localStorage;
    }
  });
});
