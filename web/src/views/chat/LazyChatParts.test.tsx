// @vitest-environment jsdom
// Sent comment previews, the attached-photo block and the step photo grid load after the first screen
// (src/startup-preload.ts FIRST_SCREEN_BUDGET): before their chunk is in, the bubble draws its other words and nothing
// else, and once it is in the same block appears.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { splitQuotes } from "../../lib/drafts";
import type { Item } from "../../lib/types";
import { AttachedPhotos, MessagePictures, Thumb } from "./LazyPhotos";
import { QuoteStack } from "./Quote";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("chunks deferred from the first screen", () => {
  it("draws a sent comment's preview once its chunk is in", async () => {
    const comment = ["Comment 1", "Selected text:", "> The passage.", "", "A note."].map((l) => `> ${l}`).join("\n");
    const blocks = splitQuotes([comment, "What I typed."].join("\n\n"))!.quotes;
    act(() => root.render(<QuoteStack blocks={blocks} />));
    expect(host.querySelector("[data-sent-comment-rows]")).toBeNull();
    await vi_waitFor(() => host.querySelector("[data-sent-comment-rows]") !== null);
  });

  it("draws attached photos and a step's photo grid once their chunks are in", async () => {
    const item: Item = { id: "img", role: "user", kind: "image", seq: 0, image: { mime: "image/png", data: "cGhvdG8=" } };
    act(() => root.render(<><AttachedPhotos paths={["/p/one.png"]} mid="m" sid="s" cwd="/p" />
      <MessagePictures items={[item]} mid="m" sid="s" /><Thumb item={item} mid="m" sid="s" /></>));
    const inlineImages = () => host.querySelectorAll('img[src^="data:"]');
    expect(host.querySelector("[data-attached-photos]")).toBeNull();
    expect(inlineImages()).toHaveLength(0);
    await vi_waitFor(() => host.querySelector("[data-attached-photos]") !== null && inlineImages().length === 2);
  });
});

async function vi_waitFor(ok: () => boolean) {
  for (let i = 0; i < 100 && !ok(); i++) await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
  expect(ok()).toBe(true);
}
