// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { runFeedCacheSync } from "./feed-cache-sync";
import type { Item, ItemsPage } from "./types";

const item = (seq: number, role: Item["role"] = "assistant", patch: Partial<Item> = {}): Item =>
  ({ id: `item-${seq}`, seq, role, kind: "text", text: `Message ${seq}`, ...patch });

const latest: Item[] = [item(10, "user"), item(11)];

const reconcile = (page: ItemsPage, clearFloor: number | undefined = 0, seed: Item[] = latest, covered = 11) =>
  runFeedCacheSync(6, { history: "h1", covered }, page, clearFloor, seed, false);

describe("cached delta reconciliation verdict", () => {
  it("merges a contiguous growth page and keeps the delta's trusted top cursor", async () => {
    const verdict = await reconcile({ history: "h1", items: [item(12)], to_seq: 12, from_seq: 11 });
    expect(verdict).toMatchObject({ status: "merged" });
    const page = (verdict as { page: ItemsPage }).page;
    expect(page.items.map((row) => row.seq)).toEqual([10, 11, 12]);
    expect(page.to_seq).toBe(12);
  });

  it("accepts an empty no-op delta whose cursor equals the covered cursor", async () => {
    const verdict = await reconcile({ history: "h1", items: [], to_seq: 11, more_after: false });
    expect(verdict).toMatchObject({ status: "merged" });
    const page = (verdict as { page: ItemsPage }).page;
    expect(page.items.map((row) => row.seq)).toEqual([10, 11]);
    expect(page.to_seq).toBe(11);
  });

  it("flags a same-generation tail shrink as authoritative instead of preserving the high cursor", async () => {
    // The cached tail reached seq 11, but the same history now ends at seq 8 (a same-generation rewrite/truncation).
    const verdict = await reconcile({ history: "h1", items: [], to_seq: 8 });
    expect(verdict).toEqual({ status: "authoritative", reason: "shrink" });
  });

  it("flags an untrusted range that jumps past the covered cursor as authoritative", async () => {
    const verdict = await reconcile({ history: "h1", items: [item(14)], to_seq: 14, from_seq: 13 });
    expect(verdict).toEqual({ status: "authoritative", reason: "range" });
  });

  it("flags a declared to_seq below an included item as an untrusted range", async () => {
    const verdict = await reconcile({ history: "h1", items: [item(12), item(13)], to_seq: 12 });
    expect(verdict).toEqual({ status: "authoritative", reason: "range" });
  });

  it("flags an impossible committed cursor above the page top as authoritative", async () => {
    const verdict = await reconcile({ history: "h1", items: [item(12)], to_seq: 12, committed_to_seq: 99 });
    expect(verdict).toEqual({ status: "authoritative", reason: "cursor" });
  });

  it("accepts a committed cursor at or below the page top", async () => {
    const verdict = await reconcile({ history: "h1", items: [item(12)], to_seq: 13, committed_to_seq: 12 });
    expect(verdict).toMatchObject({ status: "merged" });
  });

  it("flags a history rotation as authoritative with the history reason", async () => {
    const verdict = await reconcile({ history: "h2", items: [item(1)], to_seq: 1 });
    expect(verdict).toEqual({ status: "authoritative", reason: "history" });
  });

  it("flags an advanced clear floor as authoritative with the clear reason", async () => {
    const verdict = await reconcile({ history: "h1", items: [item(12)], to_seq: 12, clear_floor_seq: 5 }, 0);
    expect(verdict).toEqual({ status: "authoritative", reason: "clear" });
  });

  it("keeps a fallback page as null so the caller preserves its partial semantics", async () => {
    const verdict = await reconcile({ history: "h1", items: [item(12)], to_seq: 12, fallback: true });
    expect(verdict).toBeNull();
  });
});
