import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const node = { id: "m1", node_version: "v1-202611241200" };
const otherNode = { id: "m2", node_version: "v1-202611241100" };
const versionsKey = "persona.thumbNodeVersions";

async function noteVersions(...machines: { id: string; node_version?: string }[]) {
  (await import("./thumb-epoch")).noteNodeVersions(machines);
}

async function filesThumb(mid = node.id) {
  return (await import("./file-thumbs")).thumbSrc(mid, "/w/portrait.jpg", "/w", 128, 100);
}

describe("machine file URLs", () => {
  beforeEach(() => {
    const storage = new Map([["persona.token", "jd test"]]);
    vi.stubGlobal("localStorage", {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => storage.set(key, value),
      removeItem: (key: string) => storage.delete(key),
    });
  });
  afterEach(() => { vi.unstubAllGlobals(); vi.resetModules(); });

  it("builds tokenless file download and thumbnail URLs (no long-lived token in query)", async () => {
    await noteVersions({ ...node, node_version: "v1.2.3+dirty" });
    const { fileDownloadURL, fileThumbURL } = await import("./api");
    expect(fileDownloadURL("m 1", "a b.mp4", "/w")).toBe("/api/v1/machines/m%201/file/download?path=a%20b.mp4&cwd=%2Fw");
    expect(fileDownloadURL("m1", "/x.pdf", undefined, { inline: true })).toBe(
      "/api/v1/machines/m1/file/download?path=%2Fx.pdf&cwd=&inline=1",
    );
    expect(fileThumbURL("m1", "~/p.heic", "", 128, { versioned: true })).toBe(
      "/api/v1/machines/m1/file/thumb?path=~%2Fp.heic&cwd=&size=128&thumb=v2-v1.2.3%2Bdirty",
    );
  });

  it("bypasses thumbnail URLs from before the node-version epoch", async () => {
    await noteVersions(node);
    const url = "/api/v1/machines/m1/file/thumb?path=%2Fw%2Fportrait.jpg&cwd=%2Fw&size=128";
    const current = await filesThumb();
    expect(current).not.toBe(`${url}&v=100-`);
    expect(current).not.toBe(`${url}&thumb=v2-m2a4v7x0-oldpage&v=100-`);
  });

  it("reuses a fresh versioned thumbnail after reloading before the machines arrive", async () => {
    const cache = new Set<string>();
    const request = vi.fn();
    const load = (url: string) => {
      if (cache.has(url)) return;
      request(url);
      cache.add(url);
    };
    await noteVersions(node);
    const before = await filesThumb();
    load(before);
    vi.resetModules(); // next page load, with only the saved versions
    const after = await filesThumb();
    load(after);
    expect(after).toBe(before);
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("changes only the upgraded machine's versioned thumbnail URL after reloading", async () => {
    await noteVersions(node, otherNode);
    const before = await filesThumb();
    const otherBefore = await filesThumb(otherNode.id);
    await noteVersions({ ...node, node_version: "v1-202611251200" }, otherNode);
    expect(await filesThumb()).toBe(before);
    vi.resetModules();
    const after = await filesThumb();
    expect(after).not.toBe(before);
    expect(await filesThumb(otherNode.id)).toBe(otherBefore);
  });

  it("corrects a thumbnail URL pinned from storage only once on the first page after an upgrade", async () => {
    localStorage.setItem(versionsKey, JSON.stringify({ [node.id]: node.node_version }));
    expect(await filesThumb()).toContain(`&thumb=v2-${node.node_version}&`);

    const upgraded = { ...node, node_version: "v1-202611251200" };
    await noteVersions(upgraded);
    const corrected = await filesThumb();
    expect(corrected).toContain(`&thumb=v2-${upgraded.node_version}&`);

    await noteVersions({ ...node, node_version: "v1-202611261200" });
    expect(await filesThumb()).toBe(corrected);
  });

  it("keeps saved versions for listed machines without a version and drops machines that left", async () => {
    localStorage.setItem(versionsKey, JSON.stringify({ m1: node.node_version, m2: otherNode.node_version, m3: "old", removed: "old" }));
    await noteVersions({ id: node.id }, { id: otherNode.id, node_version: "" }, { id: "m3", node_version: "new" });
    expect(JSON.parse(localStorage.getItem(versionsKey) ?? "null")).toEqual({
      m1: node.node_version,
      m2: otherNode.node_version,
      m3: "new",
    });
    expect(await filesThumb()).toContain(`&thumb=v2-${node.node_version}&`);

    const upgraded = { ...node, node_version: "v1-202611251200" };
    await noteVersions(upgraded);
    expect(await filesThumb()).toContain(`&thumb=v2-${upgraded.node_version}&`);
  });

  it("changes a path-only thumbnail's URL on reload even with a known node version", async () => {
    const pathOnly = async () => (await import("./api")).fileThumbURL(node.id, "/w/portrait.jpg", "/w", 128);
    await noteVersions(node);
    const before = await pathOnly();
    vi.resetModules();
    expect(await pathOnly()).not.toBe(before);
  });

  it("keeps the epoch chosen before the machine version arrived until the next page", async () => {
    await noteVersions({ id: node.id }, otherNode);
    const before = await filesThumb();
    const otherBefore = await filesThumb(otherNode.id);
    expect(before).toMatch(/&thumb=v2-[a-z0-9]+-[a-z0-9]+&v=100-$/);
    await noteVersions(node, otherNode);
    expect(await filesThumb()).toBe(before);
    expect(await filesThumb(otherNode.id)).toBe(otherBefore);
    vi.resetModules();
    expect(await filesThumb()).toContain(`&thumb=v2-${node.node_version}&`);
  });
});
