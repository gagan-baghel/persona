// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { readSettingsFocusMode, subscribeSettingsFocusMode, writeSettingsFocusMode } from "./focus-mode";

const key = "persona.settings.focus_mode";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

it("defaults to off and persists full-screen focus mode opt-in and rollback", () => {
  expect(readSettingsFocusMode()).toBe(false);
  expect(writeSettingsFocusMode(true)).toBe(true);
  expect(readSettingsFocusMode()).toBe(true);
  expect(localStorage.getItem(key)).toBe("1");
  expect(writeSettingsFocusMode(false)).toBe(true);
  expect(readSettingsFocusMode()).toBe(false);
  expect(localStorage.getItem(key)).toBeNull();
});

it("notifies this tab on change and follows writes or clears in other tabs", () => {
  const seen = vi.fn(() => readSettingsFocusMode());
  const off = subscribeSettingsFocusMode(seen);
  writeSettingsFocusMode(true);
  writeSettingsFocusMode(true);
  window.dispatchEvent(new StorageEvent("storage", { key: "persona.unrelated" }));
  expect(seen).toHaveBeenCalledTimes(1);
  expect(seen).toHaveLastReturnedWith(true);

  localStorage.removeItem(key);
  window.dispatchEvent(new StorageEvent("storage", { key }));
  expect(seen).toHaveLastReturnedWith(false);
  window.dispatchEvent(new StorageEvent("storage", { key: null }));
  expect(seen).toHaveBeenCalledTimes(3);

  off();
  writeSettingsFocusMode(true);
  window.dispatchEvent(new StorageEvent("storage", { key }));
  expect(seen).toHaveBeenCalledTimes(3);
});

it("keeps the default when storage is unavailable and reports a failed write", () => {
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("blocked"); });
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("blocked"); });
  expect(readSettingsFocusMode()).toBe(false);
  expect(writeSettingsFocusMode(true)).toBe(false);
});
