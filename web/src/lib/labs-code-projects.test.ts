// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";
import { parseDocument, type ConfigurationDocument } from "./configuration/contract";
import { CODE_PROJECTS_LABS_KEY, codeProjectsLabsSource } from "./labs-code-projects";

const source = codeProjectsLabsSource();
const read = async () => (await source.read()) as ConfigurationDocument;
beforeEach(() => localStorage.clear());

describe("the code-projects Labs trial", () => {
  it("is a valid browser-local toggle, off by default", async () => {
    const doc = await read();
    expect(parseDocument(doc).writable).toBe(true);
    expect(doc.id).toBe("code-projects");
    expect(doc.groups[0].fields[0]).toMatchObject({ id: "enabled", kind: "toggle", default: false });
    expect(doc.values).toEqual({ enabled: false });
    expect(doc.groups[0].fields[0].details?.map((d) => d.title)).toHaveLength(3);
  });

  it("turns on and off with a checked revision and removes the stored value when off", async () => {
    const doc = await read();
    const on = await source.update({ schema_version: 1, id: doc.id, revision: doc.revision, changes: { enabled: true } }) as ConfigurationDocument;
    expect(on.values).toEqual({ enabled: true });
    expect(localStorage.getItem(CODE_PROJECTS_LABS_KEY)).toBe("1");
    const off = await source.update({ schema_version: 1, id: on.id, revision: on.revision, reset: ["enabled"] }) as ConfigurationDocument;
    expect(off.values).toEqual({ enabled: false });
    expect(localStorage.getItem(CODE_PROJECTS_LABS_KEY)).toBeNull();
  });
});
