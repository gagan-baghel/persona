// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../../i18n";
import { getQuotes, setQuotes } from "../../../lib/drafts";
import type { FileContent } from "../../../lib/files";
import { forgetPanels, keptSpot } from "../../../lib/panel-memory";
import { preloadCommentBar } from "../../chat/CommentBarOverlay";
import {
  CODE_WRAP_KEY,
  estimateWrappedOffsets,
  lineAtWrappedOffset,
  WRAP_DIRECT_LIMIT,
  wrappedColumnsPerLine,
} from "./code-wrap";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: query === "(any-pointer: fine)",
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

let apiHandler: ((route: string) => Promise<FileContent>) | null = null;

vi.mock("../../../lib/api", async (original) => ({
  ...(await original<typeof import("../../../lib/api")>()),
  api: (route: string) => {
    if (!apiHandler) throw new Error(`Unexpected api call: ${route}`);
    return apiHandler(route);
  },
}));
vi.mock("../../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../../ui/atoms")>()),
  toast: vi.fn(),
}));

const { FileView } = await import("./FileView");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const MID = "m1";
const SID = "s1";
const KEY = `${MID}/${SID}`;

const codeFile = (path: string, text: string): FileContent => ({
  path,
  name: path.split("/").pop() || "model.py",
  size: text.length,
  mime: "text/x-python",
  text,
  next: 0,
  truncated: false,
  is_dir: false,
  revision: "r1",
});

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

let host: HTMLDivElement;
let root: Root;

beforeAll(async () => {
  await preloadCommentBar();
});

beforeEach(async () => {
  apiHandler = null;
  localStorage.clear();
  forgetPanels();
  setQuotes(KEY, []);
  await initI18n("en");
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  document.getSelection()?.removeAllRanges();
  host.remove();
  localStorage.clear();
  forgetPanels();
  setQuotes(KEY, []);
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("code-wrap estimation helpers", () => {
  it("estimates wrapped vertical offsets accounting for wide CJK columns and line truncation", () => {
    const lines = [
      "short",
      "这是一个很长的中文注释用来验证全角字符按双倍列宽估算折行高度以及行偏移定位准确性",
      "x".repeat(5000),
    ];
    const offsets = estimateWrappedOffsets(lines, 20, 20, 4000);
    expect(offsets.length).toBe(4);
    expect(offsets[0]).toBe(0);
    // Line 0 ("short", 5 cols <= 20): 1 visual line = 20px
    expect(offsets[1]).toBe(20);
    // Line 1 (39 CJK chars = 78 cols -> ceil(78 / 20) = 4 visual lines = 80px)
    expect(offsets[2]).toBe(100);
    // Line 2 (capped at 4001 cols -> ceil(4001 / 20) = 201 visual lines = 4020px)
    expect(offsets[3]).toBe(100 + 201 * 20);

    expect(lineAtWrappedOffset(offsets, 0)).toBe(0);
    expect(lineAtWrappedOffset(offsets, 19)).toBe(0);
    expect(lineAtWrappedOffset(offsets, 20)).toBe(1);
    expect(lineAtWrappedOffset(offsets, 99)).toBe(1);
    expect(lineAtWrappedOffset(offsets, 100)).toBe(2);
    expect(lineAtWrappedOffset(offsets, 999999)).toBe(2);
  });

  it("clamps wrappedColumnsPerLine to a safe minimum on narrow widths", () => {
    expect(wrappedColumnsPerLine(100, 4)).toBe(16);
    expect(wrappedColumnsPerLine(480, 3)).toBeGreaterThan(40);
  });
});

describe("FileView CodeView word wrap", () => {
  it("toggles soft word-wrap, switches layout semantics, and persists across file switches and reloads", async () => {
    const longLine = "# " + "这是一个非常长的中文注释用于验证侧栏自动换行开关与折行布局效果 ".repeat(6) + "https://example.com/" + "token".repeat(20);
    const files: Record<string, FileContent> = {
      "/work/model.py": codeFile("/work/model.py", `def forward(x):\n    ${longLine}\n    return x\n`),
      "/work/other.py": codeFile("/work/other.py", `value = "${"a".repeat(220)}"\n`),
    };
    apiHandler = async (route) => {
      const p = new URL(route, "https://hub.invalid").searchParams.get("path")!;
      return files[p];
    };

    await act(async () => {
      root.render(<FileView mid={MID} sid={SID} path="/work/model.py" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
    });
    await flush();

    const wrapBtn = host.querySelector<HTMLButtonElement>("[data-code-wrap]")!;
    expect(wrapBtn).not.toBeNull();
    expect(wrapBtn.getAttribute("aria-label")).toBe(t("ui-markdown.toggle_wrap"));
    expect(wrapBtn.getAttribute("aria-pressed")).toBe("false");
    expect(wrapBtn.textContent).toContain(t("ui-markdown.wrap"));

    const scroller = host.querySelector<HTMLDivElement>('[data-testid="file-code"]')!;
    const inner = scroller.firstElementChild as HTMLDivElement;
    const row2 = scroller.querySelector<HTMLDivElement>('[data-line="2"]')!;
    const codeText2 = row2.querySelector<HTMLSpanElement>("[data-file-code-text]")!;

    // Default unwrapped layout preserved
    expect(scroller.getAttribute("data-wrap")).toBeNull();
    expect(inner.style.minWidth).toContain("calc(");
    expect(row2.style.height).toBe("20px");
    expect(row2.style.minHeight).toBe("");
    expect(codeText2.className).toContain("whitespace-pre");
    expect(codeText2.className).not.toContain("whitespace-pre-wrap");

    // Enable soft word-wrap
    await act(async () => {
      wrapBtn.click();
    });
    await flush();

    expect(wrapBtn.getAttribute("aria-pressed")).toBe("true");
    expect(wrapBtn.className).toContain("bg-hover-2");
    expect(wrapBtn.className).toContain("text-ink");
    expect(localStorage.getItem(CODE_WRAP_KEY)).toBe("1");
    expect(scroller.getAttribute("data-wrap")).toBe("true");
    expect(inner.style.minWidth).toBe("");
    expect(inner.className).toContain("w-full");
    expect(inner.className).toContain("min-w-0");
    expect(row2.style.height).toBe("");
    expect(row2.style.minHeight).toBe("20px");
    expect(codeText2.className).toContain("whitespace-pre-wrap");
    expect(codeText2.className).toContain("break-words");
    expect(codeText2.className).toContain("min-w-0");
    expect(codeText2.className).toContain("flex-1");

    // Switch to another file -> wrap preference stays enabled
    await act(async () => {
      root.render(<FileView mid={MID} sid={SID} path="/work/other.py" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
    });
    await flush();
    expect(host.querySelector<HTMLButtonElement>("[data-code-wrap]")!.getAttribute("aria-pressed")).toBe("true");
    expect(host.querySelector<HTMLDivElement>('[data-testid="file-code"]')!.getAttribute("data-wrap")).toBe("true");

    // Unmount and remount (simulating reopen / page reload) -> preference restored from localStorage
    await act(async () => {
      root.unmount();
    });
    root = createRoot(host);
    await act(async () => {
      root.render(<FileView mid={MID} sid={SID} path="/work/model.py" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
    });
    await flush();
    const reopenedBtn = host.querySelector<HTMLButtonElement>("[data-code-wrap]")!;
    expect(reopenedBtn.getAttribute("aria-pressed")).toBe("true");

    // Toggle back off -> persists "0" and restores unwrapped fixed-height layout
    await act(async () => {
      reopenedBtn.click();
    });
    await flush();
    expect(reopenedBtn.getAttribute("aria-pressed")).toBe("false");
    expect(localStorage.getItem(CODE_WRAP_KEY)).toBe("0");
    const reopenedScroller = host.querySelector<HTMLDivElement>('[data-testid="file-code"]')!;
    expect(reopenedScroller.getAttribute("data-wrap")).toBeNull();
    expect((reopenedScroller.firstElementChild as HTMLDivElement).style.minWidth).toContain("calc(");
  });

  it("falls back safely in memory when localStorage throws", async () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    apiHandler = async () => codeFile("/work/a.py", "print('hello')\n");

    await act(async () => {
      root.render(<FileView mid={MID} sid={SID} path="/work/a.py" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
    });
    await flush();

    const wrapBtn = host.querySelector<HTMLButtonElement>("[data-code-wrap]")!;
    expect(wrapBtn.getAttribute("aria-pressed")).toBe("false");
    await act(async () => {
      wrapBtn.click();
    });
    await flush();
    expect(wrapBtn.getAttribute("aria-pressed")).toBe("true");
  });

  it("jumps accurately to real variable-height DOM rows, preserves scroll line on wrap toggle, and records/restores real first visible line in useKeepScroll", async () => {
    localStorage.setItem(CODE_WRAP_KEY, "1");
    const lines = Array.from({ length: 30 }, (_, i) => `line_${i + 1} = "${"long_segment_".repeat(12)}"`);
    apiHandler = async () => codeFile("/work/model.py", lines.join("\n"));

    // Simulate variable wrapped row heights: each row is 60px tall (3 visual lines) instead of 20px!
    const ROW_H = 60;
    const PAD = 8;
    const CLIENT_H = 300;
    const origRect = HTMLElement.prototype.getBoundingClientRect;
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      if (this.getAttribute("data-testid") === "file-code") {
        return { left: 0, top: 0, right: 360, bottom: CLIENT_H, width: 360, height: CLIENT_H } as DOMRect;
      }
      const lineAttr = this.getAttribute("data-line");
      if (lineAttr) {
        const n = Number(lineAttr);
        const scroller = this.closest<HTMLElement>('[data-testid="file-code"]');
        const scrollTop = scroller?.scrollTop ?? 0;
        const wrapped = scroller?.getAttribute("data-wrap") === "true";
        const h = wrapped ? ROW_H : 20;
        const top = PAD + (n - 1) * h - scrollTop;
        return { left: 0, top, right: 360, bottom: top + h, width: 360, height: h } as DOMRect;
      }
      return origRect.call(this);
    });
    const origClientHeight = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "clientHeight");
    Object.defineProperty(HTMLElement.prototype, "clientHeight", {
      configurable: true,
      get() {
        return this.getAttribute("data-testid") === "file-code" ? CLIENT_H : 0;
      },
    });
    vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => window.setTimeout(() => cb(0), 0));
    vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => window.clearTimeout(id));

    try {
      // 1. Open with deep-link line={10} lineTo={12} while wrapped
      await act(async () => {
        root.render(<FileView mid={MID} sid={SID} path="/work/model.py" cwd="/work" line={10} lineTo={12} onClose={() => {}} onOpenPath={() => {}} />);
      });
      await flush();

      const scroller = host.querySelector<HTMLDivElement>('[data-testid="file-code"]')!;
      // Line 10 true top = 8 + 9 * 60 = 548; 1/3 down = 548 - 100 = 448 (naive fixed math would wrongly be 8 + 9*20 - 100 = 88!)
      expect(scroller.scrollTop).toBe(448);
      expect(scroller.querySelector('[data-line="10"]')?.className).toContain("bg-accent-tint");
      expect(scroller.querySelector('[data-line="12"]')?.className).toContain("bg-accent-tint");

      // 2. Scroll to line 15 (top = 8 + 14 * 60 = 848) and verify useKeepScroll records line 15 (not naive 848/20+1 = 43)
      scroller.scrollTop = 848;
      await act(async () => {
        scroller.dispatchEvent(new Event("scroll"));
        await new Promise((r) => setTimeout(r, 380));
      });
      expect(keptSpot(MID, "/work/model.py", "source")).toEqual({ line: 15 });

      // 3. Toggle wrap OFF -> should keep line 15 at top (8 + 14 * 20 = 288)
      const wrapBtn = host.querySelector<HTMLButtonElement>("[data-code-wrap]")!;
      await act(async () => {
        wrapBtn.click();
      });
      await flush();
      expect(scroller.scrollTop).toBe(8 + 14 * 20);

      // 4. Toggle wrap back ON -> should keep line 15 at top (8 + 14 * 60 = 848)
      await act(async () => {
        wrapBtn.click();
      });
      await flush();
      expect(scroller.scrollTop).toBe(8 + 14 * 60);

      // 5. Reopen the file without `line`, scroll to line 15 in normal mode, then reopen again -> restores to real wrapped DOM offset 848
      await act(async () => {
        root.unmount();
      });
      root = createRoot(host);
      await act(async () => {
        root.render(<FileView mid={MID} sid={SID} path="/work/model.py" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
      });
      await flush();
      const reopened = host.querySelector<HTMLDivElement>('[data-testid="file-code"]')!;
      reopened.scrollTop = 848;
      await act(async () => {
        reopened.dispatchEvent(new Event("scroll"));
        await new Promise((r) => setTimeout(r, 380));
      });
      expect(keptSpot(MID, "/work/model.py", "rendered")).toEqual({ line: 15 });

      await act(async () => {
        root.unmount();
      });
      root = createRoot(host);
      await act(async () => {
        root.render(<FileView mid={MID} sid={SID} path="/work/model.py" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
      });
      await flush();
      const restoredScroller = host.querySelector<HTMLDivElement>('[data-testid="file-code"]')!;
      expect(restoredScroller.scrollTop).toBe(8 + 14 * 60);
    } finally {
      if (origClientHeight) Object.defineProperty(HTMLElement.prototype, "clientHeight", origClientHeight);
      else delete (HTMLElement.prototype as { clientHeight?: number }).clientHeight;
    }
  });

  it("bounds DOM rows on very large files (> WRAP_DIRECT_LIMIT) when wrapped and jumps accurately to deep lines", async () => {
    localStorage.setItem(CODE_WRAP_KEY, "1");
    const total = WRAP_DIRECT_LIMIT + 500;
    const text = Array.from({ length: total }, (_, i) => `row_${i + 1} = ${i}`).join("\n");
    apiHandler = async () => codeFile("/work/huge.py", text);

    await act(async () => {
      root.render(<FileView mid={MID} sid={SID} path="/work/huge.py" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
    });
    await flush();

    const scroller = host.querySelector<HTMLDivElement>('[data-testid="file-code"]')!;
    const initialRows = scroller.querySelectorAll("[data-line]");
    expect(initialRows.length).toBeGreaterThan(0);
    expect(initialRows.length).toBeLessThan(300);

    // Jump to line 2800 (outside initial window) -> window shifts to include line 2800 and mounts it
    await act(async () => {
      root.render(<FileView mid={MID} sid={SID} path="/work/huge.py" cwd="/work" line={2800} onClose={() => {}} onOpenPath={() => {}} />);
    });
    await flush();
    const jumpedScroller = host.querySelector<HTMLDivElement>('[data-testid="file-code"]')!;
    expect(jumpedScroller.querySelector('[data-line="2800"]')).not.toBeNull();
    expect(jumpedScroller.querySelectorAll("[data-line]").length).toBeLessThan(300);
  });

  it("supports gutter line comments, multi-line drag pick, LineBox jump-to-source, and FileSelection comments when wrapped", async () => {
    localStorage.setItem(CODE_WRAP_KEY, "1");
    const lines = Array.from({ length: 20 }, (_, i) =>
      i === 1 ? `    return 'very_long_token_' + '${"abcdef".repeat(30)}'` : `line_${i + 1} = ${i}`,
    );
    apiHandler = async () => codeFile("/work/model.py", lines.join("\n"));

    const scrollToSpy = vi.fn();
    const origScrollTo = Element.prototype.scrollTo;
    Element.prototype.scrollTo = scrollToSpy;
    vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => window.setTimeout(() => cb(0), 0));
    vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => window.clearTimeout(id));

    const ROW_H = 60;
    const PAD = 8;
    const CLIENT_H = 300;
    const origRect = HTMLElement.prototype.getBoundingClientRect;
    const origClientHeight = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "clientHeight");
    Object.defineProperty(HTMLElement.prototype, "clientHeight", {
      configurable: true,
      get() {
        return this.getAttribute("data-testid") === "file-code" ? CLIENT_H : 0;
      },
    });
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      if (this.getAttribute("data-testid") === "file-code") {
        return { left: 0, top: 0, right: 420, bottom: CLIENT_H, width: 420, height: CLIENT_H } as DOMRect;
      }
      const scroller = this.closest<HTMLElement>('[data-testid="file-code"]');
      const scrollTop = scroller?.scrollTop ?? 0;
      const gutterAt = this.getAttribute("data-gutter-at");
      if (gutterAt) {
        const n = Number(gutterAt);
        const top = PAD + (n - 1) * ROW_H - scrollTop;
        return { left: 0, top, right: 48, bottom: top + ROW_H, width: 48, height: ROW_H } as DOMRect;
      }
      const lineAttr = this.getAttribute("data-line");
      if (lineAttr) {
        const n = Number(lineAttr);
        const top = PAD + (n - 1) * ROW_H - scrollTop;
        return { left: 0, top, right: 420, bottom: top + ROW_H, width: 420, height: ROW_H } as DOMRect;
      }
      return origRect.call(this);
    });

    try {
      await act(async () => {
        root.render(<FileView mid={MID} sid={SID} path="/work/model.py" cwd="/work" onClose={() => {}} onOpenPath={() => {}} />);
      });
      await flush();

      const scroller = host.querySelector<HTMLDivElement>('[data-testid="file-code"]')!;

      // 1. Multi-line gutter drag pick (lines 2..3) -> opens LineBox, docks on scroll-away, and jump-to-source targets real DOM row
      const g2 = host.querySelector<HTMLButtonElement>('[data-gutter="2"]')!;
      const g3 = host.querySelector<HTMLButtonElement>('[data-gutter="3"]')!;
      expect(g2.className).toContain("items-start");

      await act(async () => {
        g2.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, button: 0 }));
        g3.dispatchEvent(new MouseEvent("pointerover", { bubbles: true }));
        window.dispatchEvent(new Event("pointerup"));
      });
      await flush();

      const bar = document.querySelector<HTMLElement>("[data-comment-bar]");
      expect(bar).not.toBeNull();
      expect(bar?.textContent).toContain("model.py:2-3");

      // Scroll line 2..3 off screen so LineBox docks and exposes onJumpToSource button
      scroller.scrollTop = 900;
      await act(async () => {
        scroller.dispatchEvent(new Event("scroll"));
        await new Promise((r) => setTimeout(r, 20));
      });
      await flush();

      const jumpBtn = document.querySelector<HTMLButtonElement>("[data-comment-jump]");
      expect(jumpBtn).not.toBeNull();
      await act(async () => {
        jumpBtn!.click();
      });
      // True top of line 2 = 8 + 1 * 60 = 68; 1/3 down of 300 = 100 -> clamped to max(0, 68 - 100) = 0; let's also verify on line 10!
      expect(scrollToSpy).toHaveBeenCalled();

      // Save the 2-3 comment and verify NumberDot badge on line 2
      const input = bar!.querySelector<HTMLTextAreaElement>("textarea")!;
      await act(async () => {
        const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
        setter.call(input, "Check wrapped line");
        input.dispatchEvent(new Event("input", { bubbles: true }));
      });
      await act(async () => {
        input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
      });
      await flush();

      expect(getQuotes(KEY).list).toHaveLength(1);
      expect(getQuotes(KEY).list[0].comment?.body).toBe("Check wrapped line");
      expect(g2.getAttribute("aria-label")).toBe(t("chat-comments.gutter_marked", { n: 1 }));

      // 2. Pick line 10, scroll away, click jump-to-source -> verifies exact wrapped DOM coordinate (8 + 9*60 - 100 = 448)
      scrollToSpy.mockClear();
      scroller.scrollTop = 448;
      const g10 = host.querySelector<HTMLButtonElement>('[data-gutter="10"]')!;
      await act(async () => {
        g10.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, button: 0 }));
        window.dispatchEvent(new Event("pointerup"));
      });
      await flush();
      scroller.scrollTop = 0;
      await act(async () => {
        scroller.dispatchEvent(new Event("scroll"));
        await new Promise((r) => setTimeout(r, 20));
      });
      await flush();
      const jumpBtn10 = document.querySelector<HTMLButtonElement>("[data-comment-jump]")!;
      expect(jumpBtn10).not.toBeNull();
      await act(async () => {
        jumpBtn10.click();
      });
      expect(scrollToSpy).toHaveBeenCalledWith(expect.objectContaining({ top: 448 }));
      // Cancel LineBox before testing FileSelection
      await act(async () => {
        document.querySelector<HTMLTextAreaElement>("[data-comment-bar] textarea")!.dispatchEvent(
          new KeyboardEvent("keydown", { key: "Escape", bubbles: true }),
        );
      });
      await flush();

      // 3. Text selection (FileSelection) on wrapped line 2 -> opens floating CommentBar with exact original line text
      const codeSpan = host.querySelector<HTMLSpanElement>('[data-line="2"] [data-file-code-text]')!;
      const walker = document.createTreeWalker(codeSpan, NodeFilter.SHOW_TEXT);
      const firstText = walker.nextNode() as Text;
      const range = document.createRange();
      range.setStart(firstText, 0);
      range.setEnd(firstText, firstText.length);
      Object.defineProperty(range, "getClientRects", {
        value: () => [{ left: 60, top: 70, right: 200, bottom: 90, width: 140, height: 20 } as DOMRect],
      });
      await act(async () => {
        document.getSelection()!.removeAllRanges();
        document.getSelection()!.addRange(range);
        document.dispatchEvent(new Event("selectionchange"));
        await new Promise((r) => setTimeout(r, 20));
      });
      await flush();

      const selBar = document.querySelector<HTMLElement>("[data-comment-bar]");
      expect(selBar).not.toBeNull();
      expect(selBar?.textContent).toContain("model.py:2");
    } finally {
      Element.prototype.scrollTo = origScrollTo;
      if (origClientHeight) Object.defineProperty(HTMLElement.prototype, "clientHeight", origClientHeight);
      else delete (HTMLElement.prototype as { clientHeight?: number }).clientHeight;
    }
  });
});
