// @vitest-environment jsdom
// ui/use-panel-motion.ts: an opening per panel shown, never another for a panel already in its place whose motion was
// turned off and on again (the session overview hidden while a detail it opened takes the side panel); motion turned off
// partway settles the panel at once.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const calls = vi.hoisted(() => ({ open: 0, close: 0, closed: [] as (() => void)[], made: [] as { atRest?: boolean }[] }));
vi.mock("./panel-motion", () => ({
  canMove: () => true,
  panelMotion: (parts: { atRest?: boolean }) => (calls.made.push(parts), {
    open: () => { calls.open++; },
    close: (done: () => void) => { calls.close++; calls.closed.push(done); },
    stop: () => {},
  }),
}));
import { usePanelMotion } from "./use-panel-motion";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  calls.open = 0;
  calls.close = 0;
  calls.closed = [];
  calls.made = [];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

function Panel({ value, enabled }: { value: string | null; enabled: boolean }) {
  const p = usePanelMotion(value, { enabled, side: "right", push: true, page: () => null, float: (el, over) => el.toggleAttribute("data-over", over) });
  return p.shown == null ? null : <aside ref={p.ref} data-floating={p.floating || undefined} data-leaving={p.leaving || undefined}>{p.shown}</aside>;
}
const aside = () => host.querySelector("aside");
const show = (value: string | null, enabled = true) => act(() => root.render(<Panel value={value} enabled={enabled} />));

it("opens a panel once, and not again when its motion is turned off and on while it stays", () => {
  show("files");
  expect(calls.open).toBe(1);
  show("files", false); // hidden from motion (another panel took its place for a while)
  show("files", true);
  expect(calls.open).toBe(1);
});

it("opens again after it went, and turns back when opened while it goes", () => {
  show("files");
  show(null);
  expect(calls.close).toBe(1);
  show("files"); // opened again before the closing ended
  expect(calls.open).toBe(2);
  show(null);
  act(() => calls.closed.at(-1)!());
  show("files");
  expect(calls.open).toBe(3);
});

it("puts a panel in the page's flow at once when its motion is turned off while it opens", () => {
  show("files"); // opening: drawn over the page until its motion ends
  act(() => aside()!.toggleAttribute("data-over", true));
  expect(aside()!.hasAttribute("data-floating")).toBe(true);
  show("files", false); // maximized within the opening
  expect(aside()!.hasAttribute("data-floating")).toBe(false);
  expect(aside()!.hasAttribute("data-over")).toBe(false);
  show("files", true);
  expect(calls.open).toBe(1);
  expect(aside()!.hasAttribute("data-floating")).toBe(false);
});

it("drops a panel at once when its motion is turned off while it goes", () => {
  show("files");
  show(null);
  expect(aside()!.hasAttribute("data-leaving")).toBe(true);
  show(null, false);
  expect(aside()).toBeNull();
});

it("hands a panel already in its place to the motion made when its motion comes back as at rest", () => {
  show("files");
  expect(calls.made.at(-1)?.atRest).toBe(false); // mounted floating for its first frame
  show("files", false);
  show("files", true);
  expect(calls.made).toHaveLength(2);
  expect(calls.made.at(-1)?.atRest).toBe(true); // in the page's flow: a close lays the page out without it first
});
