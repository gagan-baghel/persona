// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { parseDocument, type ConfigurationDocument } from "./configuration/contract";
import { verifyDrawerLabsSource } from "./labs-verify-drawer";
import { VERIFY_DRAWER_KEY, verifyDrawerEnabled } from "./labs";

afterEach(() => localStorage.clear());

it("defaults off, validates updates and stores only the browser's opt-in", async () => {
  const source = verifyDrawerLabsSource();
  const doc = (await source.read()) as ConfigurationDocument;
  expect(parseDocument(doc).writable).toBe(true);
  expect(doc.groups[0].fields[0]).toMatchObject({ id: "enabled", kind: "toggle", default: false });
  expect(doc.groups[0].fields[0].details).toHaveLength(3);
  expect(doc.values).toEqual({ enabled: false });
  const notify = vi.fn();
  const unsubscribe = source.subscribe!(notify);
  try {
    const change = { schema_version: doc.schema_version, id: doc.id, revision: doc.revision, changes: { enabled: true } };
    const on = (await source.update(change)) as ConfigurationDocument;
    expect(verifyDrawerEnabled()).toBe(true);
    expect(localStorage.getItem(VERIFY_DRAWER_KEY)).toBe("1");
    expect(notify).toHaveBeenCalledTimes(1);
    await expect(source.update(change)).rejects.toMatchObject({ code: "configuration_conflict" });
    expect(on.values).toEqual({ enabled: true });
    const off = (await source.update({ ...change, revision: on.revision, changes: undefined, reset: ["enabled"] })) as ConfigurationDocument;
    expect(off.values).toEqual({ enabled: false });
    expect(localStorage.getItem(VERIFY_DRAWER_KEY)).toBeNull();
    expect(notify).toHaveBeenCalledTimes(2);
    localStorage.setItem(VERIFY_DRAWER_KEY, "unknown");
    expect(verifyDrawerEnabled()).toBe(false);
    window.dispatchEvent(new StorageEvent("storage", { key: VERIFY_DRAWER_KEY }));
    expect(notify).toHaveBeenCalledTimes(3);
  } finally {
    unsubscribe();
  }
});
