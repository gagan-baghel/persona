// @vitest-environment jsdom
// Settings › Labs "keep the sidebar in place" (#21604): off by default, kept per browser, updates checked.
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { parseDocument, type ConfigurationDocument } from "./configuration/contract";
import { readSidebarKeepPlace } from "./labs";
import { SIDEBAR_KEEP_PLACE_KEY, sidebarKeepPlace, sidebarKeepPlaceLabsSource } from "./labs-sidebar-keep-place";

const source = sidebarKeepPlaceLabsSource();
const read = async () => (await source.read()) as ConfigurationDocument;
beforeEach(() => localStorage.clear());
afterEach(() => localStorage.clear());

describe("the keep-place lab", () => {
  it("is a valid toggle document, off by default", async () => {
    const doc = await read();
    expect(parseDocument(doc).writable).toBe(true);
    expect(doc.groups[0].fields[0]).toMatchObject({ id: "keep_place", kind: "toggle", default: false });
    expect(doc.values).toEqual({ keep_place: false });
    expect(readSidebarKeepPlace()).toBeNull();
    expect(sidebarKeepPlace()).toBe(false);
  });

  it("keeps explicit off distinct from an unset or reset choice", async () => {
    const doc = await read();
    const on = (await source.update({ schema_version: 1, id: doc.id, revision: doc.revision, changes: { keep_place: true } })) as ConfigurationDocument;
    expect(sidebarKeepPlace()).toBe(true);
    expect(localStorage.getItem(SIDEBAR_KEEP_PLACE_KEY)).toBe("1");
    const off = (await source.update({ schema_version: 1, id: on.id, revision: on.revision, changes: { keep_place: false } })) as ConfigurationDocument;
    expect(off.values).toEqual({ keep_place: false });
    expect(localStorage.getItem(SIDEBAR_KEEP_PLACE_KEY)).toBe("0");
    expect(off.revision).not.toBe(doc.revision);
    await expect(source.update({ schema_version: 1, id: doc.id, revision: doc.revision, changes: { keep_place: true } })).rejects.toMatchObject({ code: "configuration_conflict" });
    const reset = (await source.update({ schema_version: 1, id: off.id, revision: off.revision, reset: ["keep_place"] })) as ConfigurationDocument;
    expect(reset).toEqual(doc);
    expect(localStorage.getItem(SIDEBAR_KEEP_PLACE_KEY)).toBeNull();
  });

  it.each([["1", true], ["0", false]] as const)("reads an existing %s without rewriting it", async (raw, enabled) => {
    localStorage.setItem(SIDEBAR_KEEP_PLACE_KEY, raw);
    expect(readSidebarKeepPlace()).toBe(enabled);
    expect(sidebarKeepPlace()).toBe(enabled);
    expect((await read()).values).toEqual({ keep_place: enabled });
    expect(localStorage.getItem(SIDEBAR_KEEP_PLACE_KEY)).toBe(raw);
  });
});
