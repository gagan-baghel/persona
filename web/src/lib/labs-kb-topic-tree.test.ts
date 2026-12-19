// @vitest-environment jsdom
// Settings › Labs "topics inside topics": off by default, kept in this browser only, updates checked.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { parseDocument, type ConfigurationDocument } from "./configuration/contract";
import { KB_TOPIC_TREE_KEY, kbTopicTree, subscribeKbTopicTree } from "./labs-kb-topic-tree-store";
import { kbTopicTreeLabsSource } from "./labs-kb-topic-tree";

const source = kbTopicTreeLabsSource();
const read = async () => (await source.read()) as ConfigurationDocument;
beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
});
afterEach(() => localStorage.clear());

describe("the topic tree lab", () => {
  it("is a valid toggle document, off by default, scoped to this browser", async () => {
    const doc = await read();
    expect(parseDocument(doc).writable).toBe(true);
    expect(doc.groups[0].fields[0]).toMatchObject({ id: "topic_tree", kind: "toggle", default: false });
    expect(doc.groups[0].fields[0].read_only).toBeUndefined();
    expect(doc.values).toEqual({ topic_tree: false });
    expect(JSON.stringify(doc)).toContain("This browser only");
    expect(kbTopicTree()).toBe(false);
  });

  it("turns on and off, storing nothing when off", async () => {
    const doc = await read();
    const on = (await source.update({ schema_version: 1, id: doc.id, revision: doc.revision, changes: { topic_tree: true } })) as ConfigurationDocument;
    expect(kbTopicTree()).toBe(true);
    expect(localStorage.getItem(KB_TOPIC_TREE_KEY)).toBe("1");
    const off = (await source.update({ schema_version: 1, id: on.id, revision: on.revision, reset: ["topic_tree"] })) as ConfigurationDocument;
    expect(off.values).toEqual({ topic_tree: false });
    expect(localStorage.getItem(KB_TOPIC_TREE_KEY)).toBeNull();
  });

  it("tells a knowledge view in this tab, and the form itself, when it turns on or off", async () => {
    const view = vi.fn();
    const form = vi.fn();
    const offView = subscribeKbTopicTree(view);
    const offForm = source.subscribe!(form);
    const doc = await read();
    await source.update({ schema_version: 1, id: doc.id, revision: doc.revision, changes: { topic_tree: true } });
    expect(view).toHaveBeenCalled();
    expect(form).toHaveBeenCalled();
    offView();
    offForm();
    view.mockClear();
    form.mockClear();
    await source.update({ schema_version: 1, id: doc.id, revision: String(true), reset: ["topic_tree"] });
    expect(view).not.toHaveBeenCalled();
    expect(form).not.toHaveBeenCalled();
  });

  it("keeps the knowledge views' store out of Settings' code", () => {
    // A module both import becomes a chunk of its own, and its name rides on the first screen's preload map
    // (FIRST_SCREEN_BUDGET): the Labs source reads and writes the key itself.
    const code = readFileSync(join(__dirname, "labs-kb-topic-tree.ts"), "utf8");
    expect(code).not.toMatch(/from\s+["']\.\/labs-kb-topic-tree-store["']/);
  });
});
