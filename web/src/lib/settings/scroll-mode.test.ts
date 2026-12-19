// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { isSettingsScrollModeModified, readSettingsScrollMode, subscribeSettingsScrollMode, writeSettingsScrollMode } from "./scroll-mode";

const key = "persona.settings.scroll-mode";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

it("defaults to paginated Settings and persists the user's opt-in and rollback", () => {
  expect(readSettingsScrollMode()).toBe(false);
  expect(writeSettingsScrollMode(true)).toBe(true);
  expect(readSettingsScrollMode()).toBe(true);
  expect(writeSettingsScrollMode(false)).toBe(true);
  expect(readSettingsScrollMode()).toBe(false);
  expect(localStorage.getItem(key)).toBeNull();
});

it.each(["1", "0", "true", "", "unknown"])("only counts the saved opt-in encoding as modified: %j", (saved) => {
  localStorage.setItem(key, saved);
  expect(readSettingsScrollMode()).toBe(saved === "1");
  expect(isSettingsScrollModeModified()).toBe(saved === "1");
  expect(localStorage.getItem(key)).toBe(saved);
});

it("notifies this tab on change and follows writes or clears in other tabs", () => {
  const seen = vi.fn(() => readSettingsScrollMode());
  const off = subscribeSettingsScrollMode(seen);
  writeSettingsScrollMode(true);
  writeSettingsScrollMode(true);
  window.dispatchEvent(new StorageEvent("storage", { key: "persona.unrelated" }));
  expect(seen).toHaveBeenCalledTimes(1);
  expect(seen).toHaveLastReturnedWith(true);

  localStorage.removeItem(key);
  window.dispatchEvent(new StorageEvent("storage", { key }));
  expect(seen).toHaveLastReturnedWith(false);
  window.dispatchEvent(new StorageEvent("storage", { key: null }));
  expect(seen).toHaveBeenCalledTimes(3);

  off();
  writeSettingsScrollMode(true);
  window.dispatchEvent(new StorageEvent("storage", { key }));
  expect(seen).toHaveBeenCalledTimes(3);
});

it("keeps the default when storage is unavailable and reports a failed write", () => {
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("blocked"); });
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("blocked"); });
  expect(readSettingsScrollMode()).toBe(false);
  expect(isSettingsScrollModeModified()).toBe(false);
  expect(writeSettingsScrollMode(true)).toBe(false);
});
