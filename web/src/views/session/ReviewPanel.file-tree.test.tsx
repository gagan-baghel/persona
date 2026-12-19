// @vitest-environment jsdom
// ReviewPanel's #19588 web-only review navigation: the wide file tree, narrow menu fallback, one-file mode, keyboard
// guards, and Viewed/comment-draft state kept while diff cards mount and unmount.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { GitReview } from "../../lib/session-review";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  (globalThis as { CSS?: unknown }).CSS ??= { escape: (s: string) => s.replace(/["\\]/g, "\\$&") };
  Element.prototype.scrollIntoView ??= vi.fn();
});

const review: GitReview = {
  root: "/w",
  scope: "uncommitted",
  base: { hash: "a1b2c3d4e5f6", short: "a1b2c3d" },
  head: { hash: "b1b2c3d4e5f6", short: "b1b2c3d", branch: "feature" },
  files: [
    {
      path: "src/app/a.ts",
      status: "modified",
      added: 2,
      deleted: 1,
      revision: "r-a",
      hunks: [{ old_start: 1, new_start: 1, lines: ["-old one", "+new one", "+new two", " keep"] }],
    },
    {
      path: "src/app/b.ts",
      status: "added",
      added: 4,
      deleted: 0,
      revision: "r-b",
      hunks: [{ old_start: 0, new_start: 1, lines: ["+one", "+two"] }],
    },
    {
      path: "server/internal/c.ts",
      status: "deleted",
      added: 0,
      deleted: 3,
      revision: "r-c",
      hunks: [{ old_start: 1, new_start: 0, lines: ["-one", "-two", "-three"] }],
    },
  ],
};

vi.mock("../../lib/session-review", async (importOriginal) => {
  const real = await importOriginal<typeof import("../../lib/session-review")>();
  return { ...real, loadReview: () => Promise.resolve(review) };
});
vi.mock("../../lib/use-fs-live", () => ({ useFsLive: () => {} }));

import { t } from "../../i18n";
import { closePanel, getPanel, type ReviewSpot } from "../../lib/panel";
import { REVIEW_SINGLE_FILE_KEY, REVIEW_TREE_OPEN_KEY } from "./review-file-tree";
import { ReviewPanel } from "./ReviewPanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let wide = true;
let host: HTMLDivElement;
let root: Root;

const media = (query: string) => ({
  get matches() {
    return query === "(min-width: 1024px)" ? wide : false;
  },
  media: query,
  onchange: null,
  addEventListener() {},
  removeEventListener() {},
  addListener() {},
  removeListener() {},
  dispatchEvent: () => false,
});

beforeEach(() => {
  wide = true;
  vi.stubGlobal("matchMedia", media);
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    return { width: this.dataset.reviewTreePane === undefined ? 1200 : 240, height: 800, top: 0, left: 0, right: 1200, bottom: 800, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
  });
  closePanel();
  localStorage.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const settle = () => act(async () => {
  for (let i = 0; i < 6; i++) await new Promise((resolve) => setTimeout(resolve, 0));
});
const flushFrame = () => act(async () => {
  await new Promise((resolve) => requestAnimationFrame(() => resolve(null)));
});
const draw = async (props: { at?: ReviewSpot; opened?: object } = {}) => {
  await act(async () => root.render(<ReviewPanel mid="m" sid="s" cwd="/w" at={props.at} opened={props.opened} onClose={() => {}} />));
  await settle();
};
const buttonByLabel = (label: string) => [...host.querySelectorAll<HTMLButtonElement>("button")].find((button) => button.getAttribute("aria-label") === label || button.title === label);
const click = async (element: Element) => act(async () => element.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })));
const treeCheckbox = (path: string) => host.querySelector<HTMLButtonElement>(`[data-review-tree-pane] button[aria-label="${t("review.viewed")}: ${path}"]`)!;
const diffCheckbox = (path: string) => host.querySelector<HTMLButtonElement>(`[data-diff-path="${path}"] button[role="checkbox"]`)!;
const expandDiff = async (path: string) => {
  const toggle = host.querySelector<HTMLButtonElement>(`[data-diff-path="${path}"] button[aria-expanded="false"]`);
  if (toggle) await click(toggle);
};

describe("ReviewPanel file tree (#19588)", () => {
  it("renders the wide tree with folded folders, search, statuses, counts and two-way Viewed sync", async () => {
    await draw();
    const pane = host.querySelector("[data-review-tree-pane]");
    expect(pane).toBeTruthy();
    expect(pane?.querySelector('[role="tree"]')?.getAttribute("aria-label")).toBe(t("review.files_label"));
    expect(pane?.textContent).toContain("src/app");
    expect(pane?.textContent).toContain("server/internal");
    expect(pane?.textContent).toContain("M");
    expect(pane?.textContent).toContain("A");
    expect(pane?.textContent).toContain("D");
    expect(pane?.textContent).toContain("+2");
    expect(pane?.textContent).toContain("−1");
    expect(host.querySelector('[role="separator"]')).toBeTruthy();

    const search = host.querySelector<HTMLInputElement>("[data-review-tree-pane] input[type='search']")!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(search, "a.ts");
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(pane?.textContent).toContain("a.ts");
    expect(pane?.textContent).not.toContain("b.ts");
    await click(buttonByLabel(t("review.clear_search"))!);
    expect(search.value).toBe("");

    await click(treeCheckbox("src/app/a.ts"));
    expect(diffCheckbox("src/app/a.ts").getAttribute("aria-checked")).toBe("true");
    await click(diffCheckbox("src/app/a.ts"));
    expect(treeCheckbox("src/app/a.ts").getAttribute("aria-checked")).toBe("false");
  });

  it("remembers tree collapse and falls back to the existing file menu on narrow screens", async () => {
    await draw();
    await click(buttonByLabel(t("review.hide_tree"))!);
    expect(host.querySelector("[data-review-tree-pane]")).toBeNull();
    expect(localStorage.getItem(REVIEW_TREE_OPEN_KEY)).toBe("0");

    wide = false;
    await draw();
    expect(host.querySelector("[data-review-tree-pane]")).toBeNull();
    const menu = buttonByLabel(t("review.jump"))!;
    expect(menu).toBeTruthy();
    await click(menu);
    const menuItem = [...document.body.querySelectorAll<HTMLElement>("[role='menuitem'], button, [role='option']")].find((el) => el.textContent?.includes("src/app/b.ts"));
    expect(menuItem).toBeTruthy();
    await click(menuItem!);
    expect(host.querySelector('[data-diff-path="src/app/b.ts"]')).toBeTruthy();
  });
});

describe("ReviewPanel one-file-at-a-time mode", () => {
  it("defaults to all files, remembers the preference, and steps with buttons while protecting text input and IME", async () => {
    await draw();
    expect(host.querySelectorAll("[data-diff-path]")).toHaveLength(3);
    const toggle = host.querySelector<HTMLButtonElement>("[data-review-single-file]")!;
    await click(toggle);
    expect(localStorage.getItem(REVIEW_SINGLE_FILE_KEY)).toBe("1");
    expect(host.querySelectorAll("[data-diff-path]")).toHaveLength(1);
    expect(host.querySelector('[data-diff-path="src/app/a.ts"]')).toBeTruthy();

    await click(buttonByLabel(t("review.next_file"))!);
    expect(host.querySelector('[data-diff-path="src/app/b.ts"]')).toBeTruthy();
    const panel = host.querySelector<HTMLElement>("[data-review-panel]")!;
    act(() => panel.focus());
    act(() => panel.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true, cancelable: true })));
    expect(host.querySelector('[data-diff-path="server/internal/c.ts"]')).toBeTruthy();
    act(() => panel.focus());
    act(() => panel.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft", bubbles: true, cancelable: true })));
    expect(host.querySelector('[data-diff-path="src/app/b.ts"]')).toBeTruthy();

    const search = host.querySelector<HTMLInputElement>("input[type='search']")!;
    act(() => search.focus());
    act(() => search.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true, cancelable: true })));
    expect(host.querySelector('[data-diff-path="src/app/b.ts"]')).toBeTruthy();
    act(() => panel.focus());
    // React's jsdom synthetic event does not preserve a read-only isComposing override; reviewFileKeyStep.test
    // covers that real KeyboardEvent field. Here verify the legacy keyCode 229 IME sentinel and editable targets.
    act(() => panel.focus());
    act(() => panel.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", keyCode: 229, bubbles: true, cancelable: true })));
    expect(host.querySelector('[data-diff-path="src/app/b.ts"]')).toBeTruthy();
    act(() => panel.focus());
    act(() => panel.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", keyCode: 229, bubbles: true, cancelable: true })));
    expect(host.querySelector('[data-diff-path="src/app/b.ts"]')).toBeTruthy();
  });

  it("keeps Viewed marks and an unsubmitted inline comment when switching modes and files", async () => {
    await draw();
    await click(treeCheckbox("src/app/a.ts"));
    await click(host.querySelector("[data-review-single-file]")!);
    await expandDiff("src/app/a.ts");
    expect(diffCheckbox("src/app/a.ts").getAttribute("aria-checked")).toBe("true");

    const line = host.querySelector<HTMLButtonElement>('[data-diff-path="src/app/a.ts"] [data-ln="new"]')!;
    await click(line);
    const textarea = host.querySelector<HTMLTextAreaElement>('[data-diff-path="src/app/a.ts"] textarea')!;
    expect(textarea).toBeTruthy();
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(textarea, "draft note");
      textarea.dispatchEvent(new Event("input", { bubbles: true }));
    });

    await click(buttonByLabel(t("review.next_file"))!);
    expect(host.querySelector('[data-diff-path="src/app/b.ts"]')).toBeTruthy();
    await click(buttonByLabel(t("review.previous_file"))!);
    await expandDiff("src/app/a.ts");
    expect(host.querySelector<HTMLTextAreaElement>('[data-diff-path="src/app/a.ts"] textarea')?.value).toBe("draft note");

    await click(host.querySelector("[data-review-single-file]")!);
    expect(host.querySelectorAll("[data-diff-path]")).toHaveLength(3);
    expect(diffCheckbox("src/app/a.ts").getAttribute("aria-checked")).toBe("true");
    await expandDiff("src/app/a.ts");
    expect(host.querySelector<HTMLTextAreaElement>('[data-diff-path="src/app/a.ts"] textarea')?.value).toBe("draft note");
  });

  it("honors deep-linked files and lines in one-file mode without breaking missing-path boundaries", async () => {
    const scrollSpy = vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(() => {});
    localStorage.setItem(REVIEW_SINGLE_FILE_KEY, "1");

    await draw({ at: { path: "/w/src/app/b.ts", file: true }, opened: {} });
    await flushFrame();
    expect(host.querySelectorAll("[data-diff-path]")).toHaveLength(1);
    expect(host.querySelector('[data-diff-path="src/app/b.ts"]')).toBeTruthy();
    expect(scrollSpy.mock.contexts.some((el) => (el as Element).getAttribute?.("data-diff-path") === "src/app/b.ts")).toBe(true);
    expect(host.textContent).toContain("2 / 3");

    // Once the deep link settles, manual navigation stays where the user goes instead of snapping back.
    await click(buttonByLabel(t("review.previous_file"))!);
    expect(host.querySelector('[data-diff-path="src/app/a.ts"]')).toBeTruthy();

    // Even when a tree filter currently hides the target, a new deep link clears it, mounts the file, and scrolls to the line.
    const search = host.querySelector<HTMLInputElement>("[data-review-tree-pane] input[type='search']")!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(search, "a.ts");
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(search.value).toBe("a.ts");
    scrollSpy.mockClear();

    await draw({ at: { path: "/w/server/internal/c.ts", line: 2, old: true }, opened: {} });
    await flushFrame();
    expect(host.querySelectorAll("[data-diff-path]")).toHaveLength(1);
    expect(host.querySelector('[data-diff-path="server/internal/c.ts"]')).toBeTruthy();
    expect(search.value).toBe("");
    expect(host.textContent).toContain("3 / 3");
    const scrolledLineIndex = scrollSpy.mock.contexts.findIndex(
      (el) => (el as Element).getAttribute?.("data-ln") === "old" && (el as Element).getAttribute?.("data-n") === "2",
    );
    expect(scrolledLineIndex).toBeGreaterThanOrEqual(0);
    expect(scrollSpy.mock.calls[scrolledLineIndex]?.[0]).toEqual({ block: "center" });

    // Missing comment path (no file fallback) leaves the current file intact and opens no other panel.
    await draw({ at: { path: "src/missing.ts", line: 5 }, opened: {} });
    await flushFrame();
    expect(host.querySelector('[data-diff-path="server/internal/c.ts"]')).toBeTruthy();
    expect(getPanel()).toBeNull();

    // Missing changed-file deep link still falls back to opening the file panel.
    await draw({ at: { path: "/w/src/missing.ts", file: true }, opened: {} });
    await flushFrame();
    expect(getPanel()).toEqual({ kind: "file", mid: "m", path: "/w/src/missing.ts", cwd: "/w", sid: "s" });
  });

  it("reconciles the narrow ReviewBar navigation with one-file mode without conflicting or dead controls", async () => {
    wide = false;
    localStorage.setItem(REVIEW_SINGLE_FILE_KEY, "1");
    await draw();

    expect(host.querySelector("[data-review-tree-pane]")).toBeNull();
    const prevButtons = host.querySelectorAll<HTMLButtonElement>(`button[aria-label="${t("extensions-review.prev_file")}"]`);
    const nextButtons = host.querySelectorAll<HTMLButtonElement>(`button[aria-label="${t("extensions-review.next_file")}"]`);
    expect(prevButtons).toHaveLength(1);
    expect(nextButtons).toHaveLength(1);

    const bar = host.querySelector<HTMLElement>(".sticky.bottom-3")!;
    expect(bar).toBeTruthy();
    const prev = bar.querySelector<HTMLButtonElement>(`button[aria-label="${t("extensions-review.prev_file")}"]`)!;
    const next = bar.querySelector<HTMLButtonElement>(`button[aria-label="${t("extensions-review.next_file")}"]`)!;
    expect(bar.textContent).toContain("1 / 3");
    expect(prev.disabled).toBe(true);
    expect(next.disabled).toBe(false);
    expect(host.querySelector('[data-diff-path="src/app/a.ts"]')).toBeTruthy();

    await click(next);
    expect(host.querySelectorAll("[data-diff-path]")).toHaveLength(1);
    expect(host.querySelector('[data-diff-path="src/app/b.ts"]')).toBeTruthy();
    expect(bar.textContent).toContain("2 / 3");
    expect(prev.disabled).toBe(false);
    expect(next.disabled).toBe(false);

    await click(next);
    expect(host.querySelectorAll("[data-diff-path]")).toHaveLength(1);
    expect(host.querySelector('[data-diff-path="server/internal/c.ts"]')).toBeTruthy();
    expect(bar.textContent).toContain("3 / 3");
    expect(prev.disabled).toBe(false);
    expect(next.disabled).toBe(true);

    await click(prev);
    expect(host.querySelector('[data-diff-path="src/app/b.ts"]')).toBeTruthy();
    expect(bar.textContent).toContain("2 / 3");

    // Header jump menu stays synchronized with ReviewBar counter and button states.
    await click(buttonByLabel(t("review.jump"))!);
    const firstMenuItem = [...document.body.querySelectorAll<HTMLElement>("[role='menuitem'], button, [role='option']")].find((el) => el.textContent?.includes("src/app/a.ts"));
    expect(firstMenuItem).toBeTruthy();
    await click(firstMenuItem!);
    expect(host.querySelector('[data-diff-path="src/app/a.ts"]')).toBeTruthy();
    expect(bar.textContent).toContain("1 / 3");
    expect(prev.disabled).toBe(true);
    expect(next.disabled).toBe(false);

    // Deep-linking to another file on a narrow screen keeps ReviewBar synchronized with the mounted card.
    await draw({ at: { path: "/w/server/internal/c.ts", file: true }, opened: {} });
    await flushFrame();
    expect(host.querySelectorAll("[data-diff-path]")).toHaveLength(1);
    expect(host.querySelector('[data-diff-path="server/internal/c.ts"]')).toBeTruthy();
    expect(bar.textContent).toContain("3 / 3");
    expect(prev.disabled).toBe(false);
    expect(next.disabled).toBe(true);

    // Turning one-file mode back off restores all diff cards and unblocks ReviewBar scroll navigation.
    await click(host.querySelector("[data-review-single-file]")!);
    expect(host.querySelectorAll("[data-diff-path]")).toHaveLength(3);
    expect(prev.disabled).toBe(false);
    expect(next.disabled).toBe(false);
  });
});
