// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { imageURL, setToken } from "../../lib/api";
import { loadPages } from "../../lib/lazy-page";
import { applyCompleteSessions, reset } from "../../lib/store";
import type { Item, Machine, Session } from "../../lib/types";
import { resetSignedURLCache } from "../../lib/url-sign";
import { mockUrlSignFetch } from "../../test/url-sign-fixture";
import { MessagePictures, Thumb } from "./Steps";
import { TurnImages } from "./TurnImages";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const machine = { id: "main", name: "Main", online: true };
const item: Item = { id: "one#1", seq: 1, role: "user", kind: "image", image: { mime: "image/jpeg", lazy: true, version: "image-version" } };
const renderers = {
  MessagePictures: (picture: Item) => <MessagePictures items={[picture]} mid="main" sid="chat" />,
  Thumb: (picture: Item) => <Thumb item={picture} mid="main" sid="chat" />,
  TurnImages: (picture: Item) => <TurnImages images={[{ key: picture.id, item: picture, label: "Screenshot", source: "screenshot" }]} mid="main" sid="chat" />,
};

function machineInventory(machines: Machine[]) {
  const chat = { machine_id: "main", session_id: "chat", title: "Chat", status: "idle", state: "idle" } as Session;
  act(() => applyCompleteSessions([chat], [], { machines, loaded: true }));
}

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const signed = (u: string) => `${u}${u.includes("?") ? "&" : "?"}sig=v1.test`;

beforeEach(async () => {
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  resetSignedURLCache();
  setToken("tok-test");
  vi.stubGlobal("fetch", mockUrlSignFetch());
  reset();
  await loadPages();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetSignedURLCache();
  vi.unstubAllGlobals();
});

const sources = () => Array.from(document.images, (image) => image.getAttribute("src"));

const inlineItem: Item = { ...item, image: { mime: "image/png", data: "cGljdHVyZQ==" } };

function previewBox() {
  return host.querySelector<HTMLElement>('[data-photo-grid="1"]') ?? host.querySelector("button")!;
}

describe.each(Object.entries(renderers))("%s", (_name, render) => {
  it("sizes an image with no metadata from the loaded pixels", async () => {
    act(() => root.render(render(inlineItem)));
    await flush();
    const before = Number.parseFloat(previewBox().style.width);
    const image = host.querySelector("img")!;
    Object.defineProperties(image, {
      naturalWidth: { value: 1200 },
      naturalHeight: { value: 400 },
    });
    act(() => image.dispatchEvent(new Event("load")));

    expect(Number.parseFloat(previewBox().style.width)).toBeGreaterThan(before);
    expect(image.classList.contains("object-contain")).toBe(true);
  });

  it("uses the preview until the viewer opens the original", async () => {
    act(() => root.render(render(item)));
    await flush();
    // Cached transcript items can be drawn before capabilities arrive.
    expect(sources().filter(Boolean)).toEqual([]);
    machineInventory([{ ...machine, session_image_preview: true }]);
    await flush();
    const original = imageURL("main", "chat", item.id);
    const preview = imageURL("main", "chat", item.id, { preview: 800, version: "image-version" });
    expect(sources()).toEqual([signed(preview)]);
    expect(document.querySelector('[role="dialog"]')).toBeNull();

    act(() => host.querySelector("button")!.click());
    await flush();
    expect(document.querySelector('[role="dialog"] img')?.getAttribute("src")).toBe(signed(original));
    expect(sources()).toEqual([signed(preview), signed(original)]);
  });

  it("uses the original URL on an older node", async () => {
    machineInventory([machine]);
    act(() => root.render(render(item)));
    await flush();
    expect(sources()).toEqual([signed(imageURL("main", "chat", item.id))]);
  });
});

it("uses a cached portrait's size and drops it when the image source changes", async () => {
  const complete = vi.spyOn(HTMLImageElement.prototype, "complete", "get").mockReturnValue(true);
  const width = vi.spyOn(HTMLImageElement.prototype, "naturalWidth", "get").mockReturnValue(400);
  const height = vi.spyOn(HTMLImageElement.prototype, "naturalHeight", "get").mockReturnValue(1200);
  try {
    act(() => root.render(renderers.MessagePictures(inlineItem)));
    await flush();
    expect(previewBox().style.aspectRatio).toBe("120 / 240");

    complete.mockReturnValue(false);
    const replacement = { ...inlineItem, image: { mime: "image/png", data: "bmV3" } };
    act(() => root.render(renderers.MessagePictures(replacement)));
    expect(previewBox().style.aspectRatio).toBe("200 / 200");
  } finally {
    complete.mockRestore();
    width.mockRestore();
    height.mockRestore();
  }
});

it("keeps several message photos in the compact grid after they load", async () => {
  const second = { ...inlineItem, id: "two#1" };
  act(() => root.render(<MessagePictures items={[inlineItem, second]} mid="main" sid="chat" />));
  await flush();
  const grid = host.querySelector<HTMLElement>('[data-photo-grid="2"]')!;
  const pictures = [...grid.querySelectorAll("img")];
  Object.defineProperties(pictures[0], {
    naturalWidth: { value: 1200 },
    naturalHeight: { value: 400 },
  });
  act(() => pictures[0].dispatchEvent(new Event("load")));

  expect(grid.style.width).toBe("263px");
  expect(pictures).toHaveLength(2);
  expect(pictures.every((img) => img.classList.contains("object-cover"))).toBe(true);
});

it("uses the physical node's capability on a logical session URL", async () => {
  const source = { id: "source", name: "Source", online: true };
  const projected: Item = { ...item, id: "segment:second:one#1", image: { ...item.image!, source_machine: source.id } };
  const original = imageURL("main", "chat", projected.id);
  const preview = imageURL("main", "chat", projected.id, { preview: 800, version: "image-version" });
  machineInventory([{ ...machine, session_image_preview: true }, source]);
  act(() => root.render(renderers.MessagePictures(projected)));
  await flush();
  expect(sources()).toEqual([signed(original)]);

  machineInventory([machine, { ...source, session_image_preview: true }]);
  await flush();
  expect(sources()).toEqual([signed(preview)]);

  machineInventory([machine, { ...source, session_image_preview: true, online: false }]);
  await flush();
  expect(sources()).toEqual([signed(original)]);
});
