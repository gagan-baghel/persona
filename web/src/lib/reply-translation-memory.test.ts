// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetTranslations, keepTranslation, KEPT, KEPT_DAYS, keptTranslation, replyTranslationId, STORE } from "./reply-translation-memory";

const DAY = 86_400_000;
let now = Date.UTC(2026, 11, 11, 12);

beforeEach(() => {
  now = Date.UTC(2026, 11, 11, 12);
  vi.spyOn(Date, "now").mockImplementation(() => now);
  localStorage.clear();
});
afterEach(() => vi.restoreAllMocks());

const id = (n: number) => replyTranslationId("m", "s", `reply#${n}`);

describe("which replies show their translation", () => {
  it("keeps a reply's language and display, and forgets it on Show original", () => {
    keepTranslation(id(0), "zh-Hans", "translation");
    keepTranslation(id(1), "zh-Hans", "bilingual");
    expect(keptTranslation(id(0), "zh-Hans")).toBe("translation");
    expect(keptTranslation(id(1), "zh-Hans")).toBe("bilingual");
    expect(keptTranslation(id(0), "ja")).toBeUndefined();
    expect(keptTranslation(id(2), "zh-Hans")).toBeUndefined();
    keepTranslation(id(0), "zh-Hans", null);
    keepTranslation(id(1), "zh-Hans", null);
    expect(keptTranslation(id(0), "zh-Hans")).toBeUndefined();
    expect(localStorage.getItem(STORE)).toBeNull();
  });

  it("keeps ids, languages and displays only, never text", () => {
    keepTranslation(replyTranslationId("m", "s", "reply#0", "fp-1"), "zh-Hans", "bilingual");
    expect(JSON.parse(localStorage.getItem(STORE)!)).toEqual({ '["m","s","reply#0","fp-1"]': { at: now, lang: "zh-Hans", mode: "bilingual" } });
    // An item id that names only a position is another reply once its source changes.
    expect(keptTranslation(replyTranslationId("m", "s", "reply#0", "fp-2"), "zh-Hans")).toBeUndefined();
  });

  it("keeps the last KEPT replies, none older than KEPT_DAYS", () => {
    for (let n = 0; n < KEPT + 5; n++) {
      now += 1000;
      keepTranslation(id(n), "zh-Hans", "bilingual");
    }
    expect(Object.keys(JSON.parse(localStorage.getItem(STORE)!))).toHaveLength(KEPT);
    expect(keptTranslation(id(4), "zh-Hans")).toBeUndefined();
    expect(keptTranslation(id(5), "zh-Hans")).toBe("bilingual");
    now += KEPT_DAYS * DAY;
    expect(keptTranslation(id(KEPT + 4), "zh-Hans")).toBeUndefined();
    keepTranslation(id(-1), "zh-Hans", "bilingual");
    expect(Object.keys(JSON.parse(localStorage.getItem(STORE)!))).toEqual([id(-1)]);
  });

  it("writes again for a reply drawn again only once a day", () => {
    keepTranslation(id(0), "zh-Hans", "bilingual");
    const set = vi.spyOn(Storage.prototype, "setItem");
    now += DAY - 1;
    keepTranslation(id(0), "zh-Hans", "bilingual");
    expect(set).not.toHaveBeenCalled();
    now += 1;
    keepTranslation(id(0), "zh-Hans", "bilingual");
    expect(set).toHaveBeenCalledTimes(1);
  });

  it("reads what another tab wrote, and starts over from what it cannot read", () => {
    keepTranslation(id(0), "zh-Hans", "bilingual");
    localStorage.setItem(STORE, JSON.stringify({ [id(1)]: { at: now, lang: "zh-Hans", mode: "translation" } }));
    expect(keptTranslation(id(0), "zh-Hans")).toBeUndefined();
    expect(keptTranslation(id(1), "zh-Hans")).toBe("translation");
    localStorage.setItem(STORE, "{not json");
    expect(keptTranslation(id(1), "zh-Hans")).toBeUndefined();
    keepTranslation(id(2), "zh-Hans", "bilingual");
    expect(keptTranslation(id(2), "zh-Hans")).toBe("bilingual");
  });

  it("keeps it for this page when storage fails, without an error", () => {
    for (const method of ["getItem", "setItem", "removeItem"] as const) {
      vi.spyOn(Storage.prototype, method).mockImplementation(() => { throw new DOMException("denied", "SecurityError"); });
    }
    expect(() => keepTranslation(id(0), "zh-Hans", "translation")).not.toThrow();
    expect(keptTranslation(id(0), "zh-Hans")).toBe("translation");
    expect(() => keepTranslation(id(0), "zh-Hans", null)).not.toThrow();
    expect(keptTranslation(id(0), "zh-Hans")).toBeUndefined();
    expect(() => forgetTranslations()).not.toThrow();
  });

  it("forgets every reply on sign-out", () => {
    keepTranslation(id(0), "zh-Hans", "bilingual");
    forgetTranslations();
    expect(keptTranslation(id(0), "zh-Hans")).toBeUndefined();
    expect(localStorage.getItem(STORE)).toBeNull();
  });

  it("reads nothing on import", async () => {
    vi.resetModules();
    const get = vi.spyOn(Storage.prototype, "getItem");
    await import("./reply-translation-memory");
    expect(get).not.toHaveBeenCalled();
  });
});
