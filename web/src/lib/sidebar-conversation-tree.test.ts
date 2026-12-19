// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { readSidebarConversationTreeEnabled, subscribeSidebarConversationTree, writeSidebarConversationTreeEnabled } from "./sidebar-conversation-tree";

const key = "persona.sidebar-conversation-tree";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("sidebar conversation tree preference", () => {
  it("starts off, persists On, and clears the override when turned Off", () => {
    const updates: boolean[] = [];
    const unsubscribe = subscribeSidebarConversationTree(() => updates.push(readSidebarConversationTreeEnabled()));
    try {
      expect(readSidebarConversationTreeEnabled()).toBe(false);
      expect(writeSidebarConversationTreeEnabled(true)).toBe(true);
      expect(localStorage.getItem(key)).toBe("1");
      expect(readSidebarConversationTreeEnabled()).toBe(true);
      expect(writeSidebarConversationTreeEnabled(true)).toBe(true);
      expect(writeSidebarConversationTreeEnabled(false)).toBe(true);
      expect(localStorage.getItem(key)).toBeNull();
      expect(updates).toEqual([true, false]);
    } finally {
      unsubscribe();
    }
  });

  it("follows another tab's writes and clear events, and detaches on unsubscribe", () => {
    const updates: boolean[] = [];
    const unsubscribe = subscribeSidebarConversationTree(() => updates.push(readSidebarConversationTreeEnabled()));
    const storageEvent = (changedKey: string | null) => window.dispatchEvent(new StorageEvent("storage", { key: changedKey }));
    try {
      localStorage.setItem(key, "1");
      storageEvent("unrelated-setting");
      storageEvent(key);
      localStorage.clear();
      storageEvent(null);
      expect(updates).toEqual([true, false]);
    } finally {
      unsubscribe();
    }
    storageEvent(key);
    expect(updates).toEqual([true, false]);
  });

  it("defaults to Off when storage is unavailable", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("Storage unavailable"); });
    expect(readSidebarConversationTreeEnabled()).toBe(false);
    expect(writeSidebarConversationTreeEnabled(true)).toBe(false);
  });
});
