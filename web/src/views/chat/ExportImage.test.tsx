// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import type { ForwardChat, ForwardPick } from "../../lib/forward";
import type { ShareImageSelectionSource, ShareImageSource } from "../../lib/share-image";
import { SHARE_REDACT_TERMS_KEY } from "../../lib/share-redact";
import type { Item, Session } from "../../lib/types";
import { dropToastsSaying, Toasts } from "../../ui/atoms";
import {
  clampShareWidth,
  computeStageScale,
  disposeShareImageHost,
  ExportImage,
  keep,
  MIN_SHARE_WIDTH,
  SHARE_WIDTH_SLIDER_MAX,
  sheetMetrics,
  WIDTH_PRESETS,
} from "../shell/chat/ExportImage";
import { loadSharePrefs, saveSharePrefs, SHARE_IMAGE_PREFS_KEY } from "./share-image-prefs";
import { openShareImage, openShareMessage, openShareSelection } from "../shell/chat/share-image";
import { REPO_URL_TEXT, ShareBrandFooter } from "./ShareImageParts";

const toBlobMock = vi.hoisted(() => vi.fn());
const getFontEmbedCSSMock = vi.hoisted(() => vi.fn());

vi.mock("html-to-image", () => ({
  toBlob: (...args: unknown[]) => toBlobMock(...args),
  getFontEmbedCSS: (...args: unknown[]) => getFontEmbedCSSMock(...args),
}));

vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let blobSeq = 0;
let clipboardText = "";
let clipboardItems: unknown[] = [];
let clipboardWriteMock: ReturnType<typeof vi.fn>;

async function flushStudio(ready: () => boolean = () => Boolean(document.querySelector("[data-share-preview-body] [data-export-block]"))) {
  const until = Date.now() + 2000;
  while (Date.now() < until) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 15));
    });
    if (ready()) return;
  }
}

function setInputValue(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

function selectTextInPreview(needle: string) {
  const body = document.querySelector<HTMLElement>("[data-share-preview-body]")!;
  const walker = document.createTreeWalker(body, NodeFilter.SHOW_TEXT);
  let targetNode: Text | null = null;
  let offset = -1;
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const idx = (n.nodeValue ?? "").indexOf(needle);
    if (idx >= 0) {
      targetNode = n as Text;
      offset = idx;
      break;
    }
  }
  if (!targetNode) throw new Error(`Could not find text "${needle}" in preview`);
  const range = document.createRange();
  range.setStart(targetNode, offset);
  range.setEnd(targetNode, offset + needle.length);
  range.getClientRects = () => ([{ left: 10, top: 20, width: 80, height: 18, right: 90, bottom: 38, x: 10, y: 20, toJSON: () => ({}) }] as unknown as DOMRectList);
  const sel = window.getSelection()!;
  sel.removeAllRanges();
  sel.addRange(range);
  return range;
}

const session = {
  machine_id: "m1",
  session_id: "s1",
  cwd: "/Users/example/secret-project",
  space_name: "SecretSpace",
} as Session;

// Assemble synthetic credentials so repository scanners never mistake them for live secrets or addresses.
const SAMPLE_KEY = "sk-" + "SampleAlpha1234".repeat(2);
const SAMPLE_EMAIL = "sample+tag@example.test";
const SAMPLE_PHONE = "138" + "0013" + "8000";
const SAMPLE_IP = [198, 51, 100, 24].join(".");
const SAMPLE_HOME = "/Users/" + "sample-user";

const items: Item[] = [
  { id: "u#1", seq: 1, role: "user", kind: "text", text: "How do I configure Nebula retries?", ts: "2026-12-08T09:00:00Z" },
  {
    id: "r#2",
    seq: 2,
    role: "assistant",
    kind: "text",
    text: [
      "Use **exponential backoff** for Nebula deployments.",
      `Remove key \`${SAMPLE_KEY}\`, email ${SAMPLE_EMAIL}, phone ${SAMPLE_PHONE}, IP ${SAMPLE_IP}, and path ${SAMPLE_HOME}/workspace/.env before sharing.`,
    ].join("\n\n"),
    ts: "2026-12-08T09:01:00Z",
  },
];

const chat: ForwardChat = {
  mid: "m1",
  sid: "s1",
  assistant: true,
  title: "Retry strategy",
  items,
  session,
  machine: "Secret-MacBook-Pro",
};

const userPick: ForwardPick = { itemId: "u#1", text: items[0].text!, isUser: true, ts: items[0].ts };
const replyPick: ForwardPick = { itemId: "r#2", text: items[1].text!, isUser: false, ts: items[1].ts };

const defaultSource: ShareImageSource = {
  kind: "messages",
  chat,
  without: [replyPick],
  with: [userPick, replyPick],
};

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  blobSeq = 0;
  clipboardText = "";
  clipboardItems = [];
  document.documentElement.classList.remove("dark");
  toBlobMock.mockReset().mockImplementation(async () => new Blob([`png-${++blobSeq}`], { type: "image/png" }));
  getFontEmbedCSSMock.mockReset().mockResolvedValue("");
  vi.spyOn(URL, "createObjectURL").mockImplementation(() => `blob:test-${++blobSeq}`);
  vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(96);
  vi.spyOn(HTMLImageElement.prototype, "complete", "get").mockReturnValue(true);

  class FakeClipboardItem {
    items: Record<string, Blob | Promise<Blob>>;
    constructor(data: Record<string, Blob | Promise<Blob>>) { this.items = data; }
  }
  Object.defineProperty(window, "isSecureContext", {
    configurable: true,
    value: true,
  });
  (globalThis as { ClipboardItem?: unknown }).ClipboardItem = FakeClipboardItem;
  clipboardWriteMock = vi.fn(async (data: unknown[]) => {
    clipboardItems = data;
    for (const entry of data as Array<{ items?: Record<string, Blob | Promise<Blob>> }>) {
      const png = entry?.items?.["image/png"];
      if (png instanceof Promise) await png;
    }
  });
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: {
      writeText: vi.fn(async (txt: string) => { clipboardText = txt; }),
      write: clipboardWriteMock,
    },
  });

  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => {
    root.unmount();
    disposeShareImageHost();
  });
  host.remove();
  localStorage.clear();
  document.documentElement.classList.remove("dark");
  vi.restoreAllMocks();
  await initI18n("zh-Hans");
});

describe("Share-Image Studio UI (#26357)", () => {
  const previewImage = '[data-share-preview-body] [data-export-block-role="user"] img';
  function screenshotSource(): ShareImageSource {
    const picture: Item = { id: "u#2", seq: 2, role: "user", kind: "image", image: { mime: "image/png", lazy: true } };
    const pick = { ...userPick, images: [picture] };
    return { kind: "messages", chat: { ...chat, items: [items[0], picture] }, without: [pick], with: [pick] };
  }

  it("keeps a single screenshot whole in the exported user message", async () => {
    act(() => root.render(<ExportImage source={screenshotSource()} onClose={() => {}} />));
    await flushStudio(() => Boolean(document.querySelector(previewImage)));

    const image = document.querySelector<HTMLImageElement>(previewImage);
    expect(image).not.toBeNull();
    expect(image!.classList.contains("object-contain")).toBe(true);
    expect(image!.classList.contains("size-24")).toBe(false);
  });

  it("refreshes the export preview when an image URL arrives", async () => {
    act(() => root.render(<ExportImage source={screenshotSource()} onClose={() => {}} />));
    await flushStudio(() => Boolean(document.querySelector(previewImage)));
    const staged = document.querySelector('[data-share-source-staging] [data-export-block-role="user"] img')!;
    const url = "/sample-screenshot.png";

    // The signed image renderer can set src after the preview has cloned the staging content.
    act(() => staged.setAttribute("src", url));
    const shownURL = () => document.querySelector(previewImage)?.getAttribute("src");
    await flushStudio(() => shownURL() === url);

    expect(shownURL()).toBe(url);
  });

  it("renders and copies a user message's quote without either format of recovery block", async () => {
    const text = [
      '<persona-context kind="compaction-recovery" title="Compaction recovery" checkpoint="cp-1">[state | project] Private state</persona-context>',
      '<persona-context kind="context" title="Compaction recovery" checkpoint="cp-2">[rule | source] Private rule</persona-context>',
      '<persona-context kind="context" title="Deployment notes" url="">Current retry policy</persona-context>',
      userPick.text,
    ].join("\n");
    const source: ShareImageSource = { ...defaultSource, chat: { ...chat, items: [{ ...items[0], text }, items[1]] } };
    act(() => root.render(<ExportImage source={source} onClose={() => {}} />));
    await flushStudio();

    const preview = document.querySelector("[data-share-preview-body]")?.textContent;
    expect(preview).toContain("Current retry policy");
    expect(preview).toContain(userPick.text);
    expect(preview).not.toMatch(/Compaction recovery|Private state|Private rule/);
    await act(async () => document.querySelector<HTMLButtonElement>('[data-testid="export-copy-text"]')!.click());
    expect(clipboardText).toContain("Current retry policy");
    expect(clipboardText).not.toMatch(/Compaction recovery|Private state|Private rule/);
  });

  it("renders dual-column workbench, pure official Persona brand footer (no custom assistant name), custom footer note, and 4 footer layouts", async () => {
    act(() => root.render(<ExportImage source={defaultSource} onClose={() => {}} />));
    await flushStudio();

    const sheet = document.querySelector<HTMLElement>("[data-export-sheet]")!;
    expect(sheet).not.toBeNull();
    expect(sheet.dataset.exportWidth).toBe(String(WIDTH_PRESETS.mobile));
    expect(sheet.dataset.exportFramed).toBe("true");
    expect(sheet.dataset.surface).toBe("mist");
    expect(sheet.dataset.exportTheme).toBe("light");

    const footer = sheet.querySelector<HTMLElement>("[data-export-brand-footer]")!;
    expect(footer.dataset.footerLayout).toBe("left");
    expect(footer.querySelector(".share-footer-left-lines")).toBeNull();
    const leftRow = footer.querySelector<HTMLElement>(".share-footer-left-row")!;
    expect(leftRow).not.toBeNull();
    expect(leftRow.classList.contains("min-w-0")).toBe(true);
    expect(leftRow.classList.contains("flex-1")).toBe(true);
    expect(leftRow.querySelector(".share-footer-left-brand")?.textContent).toBe("Persona");
    expect(leftRow.querySelector(".share-footer-left-sep")?.textContent).toBe("·");
    const leftNote = leftRow.querySelector<HTMLElement>(".share-footer-left-note")!;
    expect(leftNote.textContent).toBe(REPO_URL_TEXT);
    expect(leftNote.classList.contains("truncate")).toBe(true);
    expect(footer.textContent).not.toContain("· Asuna");
    const icon = footer.querySelector<HTMLImageElement>("[data-export-brand-icon]")!;
    expect(icon.dataset.exportBrandIcon).toBe("light");
    expect(icon.getAttribute("src")).toContain("app-icon-128.png");

    // Privacy guardrails: machine name, cwd, and space name never leak.
    expect(sheet.textContent).not.toContain("Secret-MacBook-Pro");
    expect(sheet.textContent).not.toContain("secret-project");
    expect(sheet.textContent).not.toContain("SecretSpace");

    // Custom footer note replaces default repo link
    const noteInput = document.querySelector<HTMLInputElement>("[data-footer-note-input]")!;
    act(() => setInputValue(noteInput, "Shared from weekly review"));
    expect(sheet.querySelector("[data-export-brand-footer]")?.textContent).toContain("Shared from weekly review");
    expect(sheet.querySelector("[data-export-brand-footer]")?.textContent).not.toContain("github.com/nwverse/persona");

    // Footer layouts: outer sits outside card, falls back to left on plain surface
    act(() => document.querySelector<HTMLButtonElement>('[data-fl="outer"]')!.click());
    expect(sheet.querySelector("[data-export-brand-footer]")?.getAttribute("data-footer-layout")).toBe("outer");
    expect(sheet.querySelector("[data-export-card] [data-export-brand-footer]")).toBeNull();

    act(() => document.querySelector<HTMLButtonElement>('[data-surface-option="plain"]')!.click());
    expect(sheet.dataset.surface).toBe("plain");
    expect(sheet.dataset.exportFramed).toBe("false");
    expect(sheet.querySelector("[data-export-card] [data-export-brand-footer]")?.getAttribute("data-footer-layout")).toBe("left");

    // Center & split layouts
    act(() => document.querySelector<HTMLButtonElement>('[data-fl="center"]')!.click());
    expect(sheet.querySelector("[data-export-brand-footer]")?.getAttribute("data-footer-layout")).toBe("center");
    act(() => document.querySelector<HTMLButtonElement>('[data-fl="split"]')!.click());
    expect(sheet.querySelector("[data-export-brand-footer]")?.getAttribute("data-footer-layout")).toBe("split");
  });

  it("renders bottom-left brand footer as a single compact row with truncated long note and right-aligned pagination badge (#28227)", () => {
    const longNote = "Weekly architecture review digest — shared with design and engineering teams across every workspace";
    act(() => {
      root.render(
        <ShareBrandFooter
          dark={false}
          layout="left"
          note={longNote}
          page="1 / 3"
        />,
      );
    });

    const footer = host.querySelector<HTMLElement>('[data-export-brand-footer][data-footer-layout="left"]')!;
    expect(footer).not.toBeNull();
    expect(footer.querySelector(".share-footer-left-lines, .share-footer-primary-line, .share-footer-sub-line")).toBeNull();

    const row = footer.querySelector<HTMLElement>(".share-footer-left-row")!;
    expect(row).not.toBeNull();
    expect(row.classList.contains("min-w-0")).toBe(true);
    expect(row.classList.contains("flex-1")).toBe(true);

    const icon = row.querySelector<HTMLImageElement>("[data-export-brand-icon]")!;
    expect(icon.dataset.exportBrandIcon).toBe("light");
    expect(icon.classList.contains("shrink-0")).toBe(true);

    const brand = row.querySelector<HTMLElement>(".share-footer-left-brand")!;
    expect(brand.textContent).toBe("Persona");
    expect(brand.classList.contains("shrink-0")).toBe(true);

    const sep = row.querySelector<HTMLElement>(".share-footer-left-sep")!;
    expect(sep.textContent).toBe("·");
    expect(sep.getAttribute("aria-hidden")).toBe("true");
    expect(sep.classList.contains("shrink-0")).toBe(true);

    const noteEl = row.querySelector<HTMLElement>(".share-footer-left-note")!;
    expect(noteEl.textContent).toBe(longNote);
    expect(noteEl.classList.contains("min-w-0")).toBe(true);
    expect(noteEl.classList.contains("truncate")).toBe(true);

    const pageTag = footer.querySelector<HTMLElement>(":scope > .share-page-tag")!;
    expect(pageTag).not.toBeNull();
    expect(pageTag.textContent).toBe("1 / 3");
    expect(pageTag.classList.contains("shrink-0")).toBe(true);
    expect(row.contains(pageTag)).toBe(false);

    // Dark mode switches to dark brand icon and falls back to default repo URL when note is blank
    act(() => {
      root.render(
        <ShareBrandFooter
          dark
          layout="left"
          note="   "
        />,
      );
    });
    const darkFooter = host.querySelector<HTMLElement>('[data-export-brand-footer][data-footer-layout="left"]')!;
    expect(darkFooter.querySelector<HTMLImageElement>("[data-export-brand-icon]")?.dataset.exportBrandIcon).toBe("dark");
    expect(darkFooter.querySelector<HTMLImageElement>("[data-export-brand-icon]")?.getAttribute("src")).toContain("app-icon-dark-128.png");
    expect(darkFooter.querySelector(".share-footer-left-note")?.textContent).toBe(REPO_URL_TEXT);
    expect(darkFooter.querySelector(".share-page-tag")).toBeNull();
  });

  it("syncs 4 surface swatches with resolved light/dark theme, supports bidirectional theme & width switches, and triggers onPickInChat", async () => {
    const onClose = vi.fn();
    const onPickInChat = vi.fn();
    const onIncludeChange = vi.fn();
    act(() => root.render(
      <ExportImage
        source={{ ...defaultSource, initialInclude: true, onIncludeChange, onPickInChat }}
        onClose={onClose}
      />,
    ));
    await flushStudio();

    const surfaceGrid = document.querySelector<HTMLElement>("[data-surface-grid]")!;
    expect(surfaceGrid.dataset.previewTheme).toBe("light");

    // Force Dark export on light browser
    act(() => document.querySelector<HTMLButtonElement>('[data-theme-option="dark"]')!.click());
    const sheet = document.querySelector<HTMLElement>("[data-export-sheet]")!;
    expect(sheet.dataset.exportTheme).toBe("dark");
    expect(sheet.getAttribute("data-terminal-scheme")).toBe("dark");
    expect(sheet.classList.contains("dark")).toBe(true);
    expect(surfaceGrid.dataset.previewTheme).toBe("dark");
    expect(sheet.querySelector<HTMLImageElement>("[data-export-brand-icon]")?.getAttribute("src")).toContain("app-icon-dark-128.png");

    // Dark browser -> force Light export
    act(() => document.documentElement.classList.add("dark"));
    act(() => document.querySelector<HTMLButtonElement>('[data-theme-option="light"]')!.click());
    expect(sheet.dataset.exportTheme).toBe("light");
    expect(sheet.getAttribute("data-terminal-scheme")).toBe("light");
    expect(sheet.classList.contains("dark")).toBe(false);
    expect(surfaceGrid.dataset.previewTheme).toBe("light");
    expect(sheet.querySelector<HTMLImageElement>("[data-export-brand-icon]")?.getAttribute("src")).toContain("app-icon-128.png");

    // Surface presets: paper & aurora
    act(() => document.querySelector<HTMLButtonElement>('[data-surface-option="paper"]')!.click());
    expect(sheet.dataset.surface).toBe("paper");
    act(() => document.querySelector<HTMLButtonElement>('[data-surface-option="aurora"]')!.click());
    expect(sheet.dataset.surface).toBe("aurora");

    // Width presets: 390 (mobile) -> 640 (standard) -> 840 (wide)
    act(() => document.querySelector<HTMLButtonElement>('[data-width-option="standard"]')!.click());
    expect(sheet.dataset.exportWidth).toBe(String(WIDTH_PRESETS.standard));
    act(() => document.querySelector<HTMLButtonElement>('[data-width-option="wide"]')!.click());
    expect(sheet.dataset.exportWidth).toBe(String(WIDTH_PRESETS.wide));

    // Include questions sync
    act(() => document.querySelector<HTMLButtonElement>('[data-opt="includeQuestion"]')!.click());
    expect(onIncludeChange).toHaveBeenCalledWith(false);

    // Select in chat closes Studio and calls onPickInChat
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="export-pick-in-chat"]')!.click());
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onPickInChat).toHaveBeenCalledTimes(1);
  });

  it("integrates share-redact.ts with irreversible solid/mosaic masks, decoupled category counts, single-item exemption, anonSender, and redacted text copy", async () => {
    act(() => root.render(<ExportImage source={defaultSource} onClose={() => {}} />));
    await flushStudio();

    const sheet = () => document.querySelector<HTMLElement>("[data-export-sheet]")!;
    const badge = () => document.querySelector<HTMLElement>("[data-redact-badge]")!;

    // Default mode is semantic redact: all detected secrets/PII/network paths are redacted with 0 plaintext in preview sheet.
    expect(document.querySelector('[data-cat-count="secrets"]')?.textContent).toBe("1");
    expect(document.querySelector('[data-cat-count="pii"]')?.textContent).toBe("2");
    expect(document.querySelector('[data-cat-count="networkPaths"]')?.textContent).toBe("2");
    expect(badge().textContent).toBe("Handled 5/5");
    expect(badge().classList.contains("clean")).toBe(true);
    expect(sheet().textContent).not.toContain(SAMPLE_KEY);
    expect(sheet().textContent).not.toContain(SAMPLE_EMAIL);
    expect(sheet().textContent).not.toContain(SAMPLE_PHONE);
    expect(sheet().textContent).not.toContain(SAMPLE_IP);
    expect(sheet().textContent).not.toContain(SAMPLE_HOME);

    // Decoupled scanning: turning off Secrets preserves Secrets count = 1 and shows honest orange warning (Handled 4/5).
    act(() => document.querySelector<HTMLButtonElement>('[data-cat="secrets"]')!.click());
    expect(document.querySelector('[data-cat-count="secrets"]')?.textContent).toBe("1");
    expect(badge().textContent).toBe("Handled 4/5");
    expect(badge().classList.contains("clean")).toBe(false);
    // Re-enable Secrets
    act(() => document.querySelector<HTMLButtonElement>('[data-cat="secrets"]')!.click());
    expect(badge().textContent).toBe("Handled 5/5");

    // Irreversible Solid & Mosaic modes: zero plaintext anywhere in the preview card DOM.
    act(() => document.querySelector<HTMLButtonElement>('[data-mode="mask-solid"]')!.click());
    expect(sheet().querySelectorAll(".r-token.mode-solid").length).toBe(5);
    expect(sheet().textContent).not.toContain(SAMPLE_KEY);
    expect(sheet().textContent).not.toContain(SAMPLE_EMAIL);

    act(() => document.querySelector<HTMLButtonElement>('[data-mode="mask-mosaic"]')!.click());
    expect(sheet().querySelectorAll(".r-token.mode-mosaic").length).toBe(5);
    expect(sheet().textContent).not.toContain(SAMPLE_KEY);
    expect(sheet().textContent).not.toContain(SAMPLE_IP);

    // Original mode: counts stay real and badge warns unhandled
    act(() => document.querySelector<HTMLButtonElement>('[data-mode="off"]')!.click());
    expect(badge().textContent).toBe("5 unhandled");
    expect(badge().classList.contains("clean")).toBe(false);

    // Back to Redact + single-occurrence exemption & restore
    act(() => document.querySelector<HTMLButtonElement>('[data-mode="redact"]')!.click());
    const firstToken = sheet().querySelector<HTMLElement>("[data-redact-id]")!;
    act(() => firstToken.click());
    expect(sheet().querySelectorAll(".r-token.is-exempt").length).toBe(1);
    expect(badge().textContent).toBe("Handled 4/5");
    const restoreBtn = document.querySelector<HTMLButtonElement>("[data-restore-exempt]")!;
    expect(restoreBtn).not.toBeNull();
    act(() => restoreBtn.click());
    expect(sheet().querySelectorAll(".r-token.is-exempt").length).toBe(0);
    expect(badge().textContent).toBe("Handled 5/5");

    // Add custom blocked term & check persistence
    const termInput = document.querySelector<HTMLInputElement>("[data-term-input]")!;
    act(() => setInputValue(termInput, "Nebula"));
    act(() => document.querySelector<HTMLButtonElement>("[data-term-add]")!.click());
    expect(sheet().textContent).not.toContain("Nebula");
    expect(JSON.parse(localStorage.getItem(SHARE_REDACT_TERMS_KEY) ?? "[]")).toContain("Nebula");

    // Anonymous sender removes speaker header
    expect(sheet().querySelector("[data-share-speaker]")).not.toBeNull();
    act(() => document.querySelector<HTMLButtonElement>('[data-toggle="anonSender"]')!.click());
    expect(sheet().querySelector("[data-share-speaker]")).toBeNull();

    // Copy redacted plain text uses redactPlainText (no sensitive plaintext in clipboard)
    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-testid="export-copy-text"]')!.click();
    });
    expect(clipboardText).toContain("[redacted]");
    expect(clipboardText).not.toContain(SAMPLE_KEY);
    expect(clipboardText).not.toContain(SAMPLE_EMAIL);
    expect(clipboardText).not.toContain("Nebula");
  });

  it("renders all 4 watermark styles (tiled SVG pattern, center, corner, ribbon) × 2 strengths", async () => {
    act(() => root.render(<ExportImage source={defaultSource} onClose={() => {}} />));
    await flushStudio();

    expect(document.querySelector("[data-share-watermark]")).toBeNull();
    act(() => document.querySelector<HTMLButtonElement>('[data-toggle="watermark"]')!.click());
    expect(document.querySelector('[data-share-watermark="tiled"] svg pattern')).not.toBeNull();

    const wmInput = document.querySelector<HTMLInputElement>("[data-watermark-input]")!;
    act(() => setInputValue(wmInput, "CONFIDENTIAL · @Alex"));
    expect(document.querySelector('[data-share-watermark="tiled"] svg pattern')?.textContent).toContain("CONFIDENTIAL · @Alex");

    act(() => document.querySelector<HTMLButtonElement>('[data-wm-style="center"]')!.click());
    expect(document.querySelector('[data-share-watermark="center"]')?.textContent).toContain("CONFIDENTIAL · @Alex");

    act(() => document.querySelector<HTMLButtonElement>('[data-wm-style="corner"]')!.click());
    expect(document.querySelector('[data-share-watermark="corner"]')?.textContent).toContain("CONFIDENTIAL · @Alex");

    act(() => document.querySelector<HTMLButtonElement>('[data-wm-style="ribbon"]')!.click());
    expect(document.querySelector('[data-share-watermark="ribbon"]')?.textContent).toContain("CONFIDENTIAL · @Alex");

    act(() => document.querySelector<HTMLButtonElement>('[data-wm-strength="strong"]')!.click());
    expect(document.querySelector('[data-share-watermark="ribbon"]')?.getAttribute("data-watermark-strength")).toBe("strong");
  });

  it("supports drag-to-highlight, popover edits/conversions, mask-once/block-term brushes, and keyboard Undo/Redo without hijacking inputs", async () => {
    act(() => root.render(<ExportImage source={defaultSource} onClose={() => {}} />));
    await flushStudio();

    const card = document.querySelector<HTMLElement>("[data-export-card]")!;
    // Drag highlight across text
    act(() => {
      card.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0 }));
      selectTextInPreview("exponential backoff");
      document.dispatchEvent(new Event("selectionchange"));
      document.dispatchEvent(new MouseEvent("mouseup", { bubbles: true }));
    });
    const hl = card.querySelector<HTMLElement>(".quote-hl")!;
    expect(hl).not.toBeNull();
    expect(hl.dataset.hlColor).toBe("amber");
    expect(hl.dataset.hlStyle).toBe("fill");

    // Click highlight -> popover opens -> change color to mint & stroke to wave
    act(() => hl.click());
    const pop = document.querySelector<HTMLElement>("[data-share-hl-popover]")!;
    expect(pop).not.toBeNull();
    act(() => pop.querySelector<HTMLButtonElement>('[data-c="mint"]')!.click());
    act(() => pop.querySelector<HTMLButtonElement>('[data-pop-style="wave"]')!.click());
    expect(card.querySelector<HTMLElement>(".quote-hl")?.dataset.hlColor).toBe("mint");
    expect(card.querySelector<HTMLElement>(".quote-hl")?.dataset.hlStyle).toBe("wave");

    // Keyboard Undo inside focused <input> must NOT undo highlight
    const termInput = document.querySelector<HTMLInputElement>("[data-term-input]")!;
    termInput.focus();
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "z", ctrlKey: true, bubbles: true }));
    });
    expect(card.querySelector<HTMLElement>(".quote-hl")?.dataset.hlStyle).toBe("wave");

    // Blur input -> Ctrl+Z undoes stroke change, Ctrl+Y redoes it
    termInput.blur();
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "z", ctrlKey: true, bubbles: true }));
    });
    expect(card.querySelector<HTMLElement>(".quote-hl")?.dataset.hlStyle).toBe("fill");
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "y", ctrlKey: true, bubbles: true }));
    });
    expect(card.querySelector<HTMLElement>(".quote-hl")?.dataset.hlStyle).toBe("wave");

    // Convert highlight to one-time mask via popover (does not persist to SHARE_REDACT_TERMS_KEY)
    act(() => card.querySelector<HTMLElement>(".quote-hl")!.click());
    act(() => document.querySelector<HTMLButtonElement>("[data-hl-to-mask-once]")!.click());
    expect(card.querySelector(".quote-hl")).toBeNull();
    expect(card.textContent).not.toContain("exponential backoff");
    expect(localStorage.getItem(SHARE_REDACT_TERMS_KEY)).toBeNull();

    // Switch brush to mask-once & clear manual masks
    act(() => document.querySelector<HTMLButtonElement>('[data-brush="mask-once"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>("[data-clear-manual-masks]")!.click());
    expect(card.textContent).toContain("exponential backoff");
  });

  it("persists Studio preferences across sessions, degrades silently on storage errors, keeps session state clean, and clears cache on Reset", async () => {
    act(() => root.render(<ExportImage source={defaultSource} onClose={() => {}} />));
    await flushStudio();

    // Change persisted prefs
    act(() => document.querySelector<HTMLButtonElement>('[data-opt="heading"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-fl="split"]')!.click());
    act(() => setInputValue(document.querySelector<HTMLInputElement>("[data-footer-note-input]")!, "Team digest"));
    act(() => document.querySelector<HTMLButtonElement>('[data-mode="mask-solid"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-cat="pii"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-toggle="anonSender"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-toggle="watermark"]')!.click());
    act(() => setInputValue(document.querySelector<HTMLInputElement>("[data-watermark-input]")!, "DRAFT"));
    act(() => document.querySelector<HTMLButtonElement>('[data-wm-style="ribbon"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-wm-strength="strong"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-surface-option="aurora"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-theme-option="dark"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-width-option="standard"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-paging-option="single"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('.share-stage-tools-right [data-c="violet"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('.share-stage-tools-right [data-hl-style="underline"]')!.click());

    // Also add a session-only highlight that must NOT persist
    const card = document.querySelector<HTMLElement>("[data-export-card]")!;
    act(() => {
      card.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0 }));
      selectTextInPreview("exponential backoff");
      document.dispatchEvent(new MouseEvent("mouseup", { bubbles: true }));
    });
    expect(card.querySelector(".quote-hl")).not.toBeNull();

    // Unmount and remount fresh ExportImage
    act(() => root.render(null));
    act(() => root.render(<ExportImage source={defaultSource} onClose={() => {}} />));
    await flushStudio();

    const sheet = document.querySelector<HTMLElement>("[data-export-sheet]")!;
    expect(document.querySelector<HTMLButtonElement>('[data-opt="heading"]')?.getAttribute("aria-pressed")).toBe("false");
    expect(sheet.querySelector("[data-export-brand-footer]")?.getAttribute("data-footer-layout")).toBe("split");
    expect(sheet.querySelector("[data-export-brand-footer]")?.textContent).toContain("Team digest");
    expect(document.querySelector<HTMLButtonElement>('[data-mode="mask-solid"]')?.getAttribute("aria-checked")).toBe("true");
    expect(document.querySelector<HTMLButtonElement>('[data-cat="pii"]')?.getAttribute("aria-pressed")).toBe("false");
    expect(document.querySelector<HTMLButtonElement>('[data-toggle="anonSender"]')?.getAttribute("aria-pressed")).toBe("true");
    expect(document.querySelector('[data-share-watermark="ribbon"]')?.textContent).toContain("DRAFT");
    expect(document.querySelector('[data-share-watermark="ribbon"]')?.getAttribute("data-watermark-strength")).toBe("strong");
    expect(sheet.dataset.surface).toBe("aurora");
    expect(sheet.dataset.exportTheme).toBe("dark");
    expect(sheet.dataset.exportWidth).toBe("640");
    expect(document.querySelector<HTMLButtonElement>('[data-paging-option="single"]')?.getAttribute("aria-checked")).toBe("true");
    expect(document.querySelector<HTMLButtonElement>('.share-stage-tools-right [data-c="violet"]')?.getAttribute("aria-checked")).toBe("true");
    expect(document.querySelector<HTMLButtonElement>('.share-stage-tools-right [data-hl-style="underline"]')?.getAttribute("aria-checked")).toBe("true");
    // Session-only highlight did NOT persist
    expect(sheet.querySelector(".quote-hl")).toBeNull();

    // Reset clears saved preference cache and restores defaults
    act(() => document.querySelector<HTMLButtonElement>('button[aria-label="Reset defaults"]')!.click());
    expect(localStorage.getItem(SHARE_IMAGE_PREFS_KEY)).toBeNull();
    expect(sheet.dataset.surface).toBe("mist");
    expect(sheet.dataset.exportWidth).toBe("390");
    expect(document.querySelector<HTMLButtonElement>('[data-mode="redact"]')?.getAttribute("aria-checked")).toBe("true");

    // Corrupted JSON and throwing storage degrade silently without throwing
    localStorage.setItem(SHARE_IMAGE_PREFS_KEY, "{broken-json");
    expect(loadSharePrefs().surface).toBe("mist");
    const brokenStore = {
      getItem: () => { throw new Error("blocked"); },
      setItem: () => { throw new Error("quota"); },
      removeItem: () => { throw new Error("blocked"); },
      clear() {},
      key: () => null,
      length: 0,
    } as Storage;
    expect(loadSharePrefs(brokenStore).mode).toBe("redact");
    expect(() => saveSharePrefs(loadSharePrefs(), brokenStore)).not.toThrow();
  });

  it("captures PNG blobs via html-to-image on Copy image and Download PNG and strips interactive controls via keep()", async () => {
    act(() => root.render(<ExportImage source={defaultSource} onClose={() => {}} />));
    await flushStudio();

    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-testid="export-copy"]')!.click();
    });
    await flushStudio(() => toBlobMock.mock.calls.length === 1 && clipboardItems.length === 1);
    expect(toBlobMock).toHaveBeenCalledTimes(1);
    expect(clipboardItems).toHaveLength(1);

    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-testid="export-download"]')!.click();
    });
    await flushStudio(() => toBlobMock.mock.calls.length === 2);
    expect(toBlobMock).toHaveBeenCalledTimes(2);

    const wrapper = document.createElement("div");
    wrapper.innerHTML = `
      <div data-code-bar><span>ts</span><button type="button">Copy</button></div>
      <div data-mermaid><svg></svg><button type="button">Zoom</button></div>
      <div data-table-copy><button type="button">Copy table</button></div>
      <div data-html-card-actions><span>Bar</span></div>
      <div class="share-live-brush-overlay"></div>
      <div data-share-page-break>Break</div>
      <div data-share-resize-handle="right"><span class="share-resize-grip"></span></div>
      <div data-share-resize-badge>840px</div>
      <div class="share-delete-hover-overlay" data-share-delete-hover="b:msg:1/body/0"><div class="share-delete-hover-box"><span data-share-delete-badge>Delete</span></div></div>
      <p>Kept text</p>
    `;
    expect(keep(wrapper.querySelector("[data-code-bar] span")!)).toBe(true);
    expect(keep(wrapper.querySelector("[data-code-bar] button")!)).toBe(false);
    expect(keep(wrapper.querySelector("[data-mermaid] button")!)).toBe(false);
    expect(keep(wrapper.querySelector("[data-table-copy] button")!)).toBe(false);
    expect(keep(wrapper.querySelector("[data-html-card-actions]")!)).toBe(false);
    expect(keep(wrapper.querySelector(".share-live-brush-overlay")!)).toBe(false);
    expect(keep(wrapper.querySelector("[data-share-page-break]")!)).toBe(false);
    expect(keep(wrapper.querySelector("[data-share-resize-handle]")!)).toBe(false);
    expect(keep(wrapper.querySelector("[data-share-resize-badge]")!)).toBe(false);
    expect(keep(wrapper.querySelector(".share-delete-hover-overlay")!)).toBe(false);
    expect(keep(wrapper.querySelector("[data-share-delete-badge]")!)).toBe(false);
    expect(keep(wrapper.querySelector("p")!)).toBe(true);
  });

  it("supports 3 width presets, uncapped free-form width input (e.g. 1400px / 1800px), slider sync, lower-bound floor, and legacy narrow/wide migration", async () => {
    // Legacy preference migration: widthMode "narrow" -> 390, "wide" -> 640
    localStorage.setItem(SHARE_IMAGE_PREFS_KEY, JSON.stringify({ widthMode: "narrow" }));
    expect(loadSharePrefs().canvasWidth).toBe(390);
    localStorage.setItem(SHARE_IMAGE_PREFS_KEY, JSON.stringify({ widthMode: "wide" }));
    expect(loadSharePrefs().canvasWidth).toBe(640);
    // Exact numeric width (including ultra-wide > 1000px) persists uncapped; below floor clamps to MIN_SHARE_WIDTH
    localStorage.setItem(SHARE_IMAGE_PREFS_KEY, JSON.stringify({ canvasWidth: 1600 }));
    expect(loadSharePrefs().canvasWidth).toBe(1600);
    localStorage.setItem(SHARE_IMAGE_PREFS_KEY, JSON.stringify({ canvasWidth: 180 }));
    expect(loadSharePrefs().canvasWidth).toBe(MIN_SHARE_WIDTH);
    localStorage.clear();

    act(() => root.render(<ExportImage source={defaultSource} onClose={() => {}} />));
    await flushStudio();

    const sheet = () => document.querySelector<HTMLElement>("[data-export-sheet]")!;
    const slider = () => document.querySelector<HTMLInputElement>("[data-width-slider]")!;
    const input = () => document.querySelector<HTMLInputElement>("[data-width-input]")!;

    expect(sheet().dataset.exportWidth).toBe("390");
    expect(input().value).toBe("390");
    expect(input().getAttribute("max")).toBeNull();

    // 3 presets: 390 / 640 / 840
    act(() => document.querySelector<HTMLButtonElement>('[data-width-option="standard"]')!.click());
    expect(sheet().dataset.exportWidth).toBe("640");
    expect(input().value).toBe("640");
    act(() => document.querySelector<HTMLButtonElement>('[data-width-option="wide"]')!.click());
    expect(sheet().dataset.exportWidth).toBe("840");
    expect(input().value).toBe("840");

    // Slider updates width and input
    act(() => setInputValue(slider(), "960"));
    expect(sheet().dataset.exportWidth).toBe("960");
    expect(input().value).toBe("960");

    // Uncapped free-form numeric width (1400px, 1800px) applies live without artificial 1000px cap
    act(() => setInputValue(input(), "14"));
    // Intermediate sub-floor typing does not prematurely overwrite the draft or clamp width
    expect(input().value).toBe("14");
    expect(sheet().dataset.exportWidth).toBe("960");

    act(() => setInputValue(input(), "1400"));
    expect(sheet().dataset.exportWidth).toBe("1400");
    expect(sheet().style.width).toBe("1400px");
    // Slider thumb pins cleanly at its max while canvasWidth stays 1400
    expect(Number(slider().value)).toBe(SHARE_WIDTH_SLIDER_MAX);
    expect(loadSharePrefs().canvasWidth).toBe(1400);

    act(() => setInputValue(input(), "1800"));
    expect(sheet().dataset.exportWidth).toBe("1800");
    expect(loadSharePrefs().canvasWidth).toBe(1800);

    // Sub-floor value clamps cleanly to MIN_SHARE_WIDTH (320) on blur
    act(() => {
      input().focus();
      setInputValue(input(), "200");
      input().blur();
    });
    expect(sheet().dataset.exportWidth).toBe(String(MIN_SHARE_WIDTH));
    expect(input().value).toBe(String(MIN_SHARE_WIDTH));
    expect(loadSharePrefs().canvasWidth).toBe(MIN_SHARE_WIDTH);

    // Pressing Enter also commits and clamps sub-floor input
    act(() => {
      input().focus();
      setInputValue(input(), "150");
      input().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    });
    expect(sheet().dataset.exportWidth).toBe(String(MIN_SHARE_WIDTH));
    expect(input().value).toBe(String(MIN_SHARE_WIDTH));

    // Reset restores default 390px and clears persisted width
    act(() => document.querySelector<HTMLButtonElement>('button[aria-label="Reset defaults"]')!.click());
    expect(sheet().dataset.exportWidth).toBe("390");
    expect(input().value).toBe("390");
    expect(localStorage.getItem(SHARE_IMAGE_PREFS_KEY)).toBeNull();
  });

  it("supports stage-edge drag resizing with live width badge, keyboard stepping, fit-to-stage scaling, and true-width PNG export", async () => {
    const clientWidthSpy = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(function (this: HTMLElement) {
      if (this.hasAttribute("data-export-preview")) return 840;
      return 0;
    });
    const origGetComputedStyle = window.getComputedStyle;
    const csSpy = vi.spyOn(window, "getComputedStyle").mockImplementation((el: Element) => {
      const base = origGetComputedStyle.call(window, el);
      if (el instanceof HTMLElement && el.hasAttribute("data-export-preview")) {
        return new Proxy(base, {
          get(target, prop) {
            if (prop === "paddingLeft" || prop === "paddingRight") return "28px";
            const value = Reflect.get(target, prop);
            return typeof value === "function" ? value.bind(target) : value;
          },
        });
      }
      return base;
    });

    try {
      act(() => root.render(<ExportImage source={defaultSource} onClose={() => {}} />));
      await flushStudio();

      const sheet = () => document.querySelector<HTMLElement>("[data-export-sheet]")!;
      const metaPill = () => document.querySelector<HTMLElement>("[data-share-meta-pill]")!;
      const rightHandle = () => document.querySelector<HTMLElement>('[data-share-resize-handle="right"]')!;
      const frame = () => document.querySelector<HTMLElement>("[data-share-canvas-frame]")!;
      const scaleBox = () => document.querySelector<HTMLElement>("[data-share-scale-box]")!;

      // At 390px inside 784px available stage width: unscaled (100%)
      expect(metaPill().textContent).toContain("390px · Light");
      expect(metaPill().textContent).not.toContain("%");

      // Drag right edge handle +225px -> +450px total width (centered symmetry) = 840px
      act(() => {
        rightHandle().dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, button: 0, clientX: 500 }));
      });
      expect(document.querySelector("[data-share-resize-badge]")?.textContent).toContain("390px");

      act(() => {
        window.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, clientX: 725 }));
      });
      expect(sheet().dataset.exportWidth).toBe("840");
      expect(document.querySelector("[data-share-resize-badge]")?.textContent).toContain("840px");

      act(() => {
        window.dispatchEvent(new MouseEvent("pointerup", { bubbles: true, clientX: 725 }));
      });
      expect(document.querySelector("[data-share-resize-badge]")).toBeNull();
      expect(loadSharePrefs().canvasWidth).toBe(840);

      // Keyboard ArrowRight + Shift steps by +50px
      act(() => {
        rightHandle().dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", shiftKey: true, bubbles: true }));
      });
      expect(sheet().dataset.exportWidth).toBe("890");

      // Enter ultra-wide 1400px: stageInnerWidth = 840 - 56 = 784 -> 784 / 1400 = 0.56 (56%)
      const input = document.querySelector<HTMLInputElement>("[data-width-input]")!;
      act(() => setInputValue(input, "1400"));
      expect(sheet().dataset.exportWidth).toBe("1400");
      expect(metaPill().textContent).toContain("1400px (56%)");
      expect(frame().dataset.previewScale).toBe("56");
      expect(frame().style.width).toBe("784px");
      expect(scaleBox().style.transform).toContain("scale(0.56)");

      // Exporting PNG clones the sheet at true unscaled 1400px with no resize handle or badge inside
      let capturedNodeWidth = "";
      let capturedHasHandle = false;
      toBlobMock.mockImplementationOnce(async (node: HTMLElement) => {
        capturedNodeWidth = node.style.width;
        capturedHasHandle = Boolean(node.querySelector("[data-share-resize-handle], [data-share-resize-badge]"));
        return new Blob(["png-1400"], { type: "image/png" });
      });
      await act(async () => {
        document.querySelector<HTMLButtonElement>('[data-testid="export-download"]')!.click();
      });
      await flushStudio(() => capturedNodeWidth !== "");
      expect(capturedNodeWidth).toBe("1400px");
      expect(capturedHasHandle).toBe(false);
    } finally {
      clientWidthSpy.mockRestore();
      csSpy.mockRestore();
    }
  });

  it("computes smooth continuous sheetMetrics and stage scale across arbitrary widths", () => {
    expect(clampShareWidth(200)).toBe(MIN_SHARE_WIDTH);
    expect(clampShareWidth(1400)).toBe(1400);
    expect(clampShareWidth(2400)).toBe(2400);

    const m390 = sheetMetrics(390, "mist");
    const m640 = sheetMetrics(640, "mist");
    const m840 = sheetMetrics(840, "mist");
    const m1400 = sheetMetrics(1400, "mist");
    const m1400Plain = sheetMetrics(1400, "plain");

    expect(m390).toMatchObject({ canvasWidth: 390, outerPad: 22, cardPadX: 20, cardPadTop: 20, cardPadBottom: 16 });
    expect(m640).toMatchObject({ canvasWidth: 640, outerPad: 28, cardPadX: 26, cardPadTop: 24, cardPadBottom: 18 });
    expect(m840.outerPad).toBeGreaterThan(m640.outerPad);
    expect(m840.contentWidth).toBe(840 - m840.outerPad * 2 - m840.cardPadX * 2);
    expect(m1400.canvasWidth).toBe(1400);
    expect(m1400.contentWidth).toBeGreaterThan(1200);
    expect(m1400Plain.outerPad).toBe(0);
    expect(m1400Plain.contentWidth).toBe(1400 - m1400Plain.cardPadX * 2);

    expect(computeStageScale(390, 800)).toBe(1);
    expect(computeStageScale(840, 840)).toBe(1);
    expect(computeStageScale(1400, 784)).toBeCloseTo(0.56, 4);
    expect(computeStageScale(1400, 0)).toBe(1);
  });
});

describe("Share-Image Studio canvas delete mode (#27073)", () => {
  it("supports click-to-delete on headings, paragraphs, list items, table rows, code blocks, and blockquotes with hover overlay and empty-shell pruning", async () => {
    const richText = [
      "Keep this summary paragraph.",
      "",
      "## Trailing Heading To Remove",
      "",
      "- Alpha item",
      "- Beta item",
      "",
      "| ColA | ColB |",
      "| --- | --- |",
      "| Row1A | Row1B |",
      "| Row2A | Row2B |",
      "",
      "> Quoted note to prune",
      "",
      "```ts",
      "const strayCode = 42;",
      "```",
    ].join("\n");
    const richItem: Item = { id: "r#rich", seq: 2, role: "assistant", kind: "text", text: richText, ts: "2026-12-08T09:05:00Z" };
    const richChat: ForwardChat = { ...chat, items: [richItem] };
    const richPick: ForwardPick = { itemId: "r#rich", text: richText, isUser: false, ts: richItem.ts };
    const richSource: ShareImageSource = { kind: "messages", chat: richChat, without: [richPick], with: [richPick] };

    act(() => root.render(<ExportImage source={richSource} onClose={() => {}} />));
    await flushStudio();

    const card = () => document.querySelector<HTMLElement>("[data-export-card]")!;
    const body = () => document.querySelector<HTMLElement>("[data-share-preview-body]")!;

    // Switch to Delete brush mode
    const deleteBtn = document.querySelector<HTMLButtonElement>('[data-brush="delete"]')!;
    expect(deleteBtn).not.toBeNull();
    act(() => deleteBtn.click());
    expect(deleteBtn.getAttribute("aria-checked")).toBe("true");
    expect(card().dataset.brushMode).toBe("delete");

    // Hovering a heading shows the subtle hover outline & compact delete badge
    const h2 = body().querySelector<HTMLElement>("h2")!;
    expect(h2.textContent).toContain("Trailing Heading To Remove");
    vi.spyOn(card(), "getBoundingClientRect").mockReturnValue({
      left: 0, top: 0, width: 390, height: 600, right: 390, bottom: 600, x: 0, y: 0, toJSON: () => ({}),
    } as DOMRect);
    vi.spyOn(h2, "getBoundingClientRect").mockReturnValue({
      left: 20, top: 60, width: 350, height: 28, right: 370, bottom: 88, x: 20, y: 60, toJSON: () => ({}),
    } as DOMRect);
    act(() => {
      h2.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, clientX: 50, clientY: 70 }));
    });
    expect(document.querySelector("[data-share-delete-hover]")).not.toBeNull();
    expect(document.querySelector("[data-share-delete-badge]")?.textContent).toContain("Delete");

    // Exporting PNG while hovering strips the hover overlay cleanly
    let exportedHasDeleteHover = true;
    toBlobMock.mockImplementationOnce(async (node: HTMLElement) => {
      exportedHasDeleteHover = Boolean(node.querySelector(".share-delete-hover-overlay, [data-share-delete-hover]"));
      return new Blob(["png-clean"], { type: "image/png" });
    });
    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-testid="export-download"]')!.click();
    });
    await flushStudio(() => exportedHasDeleteHover === false);
    expect(exportedHasDeleteHover).toBe(false);

    // Click heading -> deleted cleanly
    act(() => {
      const liveH2 = body().querySelector<HTMLElement>("h2")!;
      liveH2.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0, clientX: 50, clientY: 70 }));
      document.dispatchEvent(new MouseEvent("mouseup", { bubbles: true, clientX: 50, clientY: 70 }));
      liveH2.click();
    });
    expect(body().querySelector("h2")).toBeNull();
    expect(body().textContent).not.toContain("Trailing Heading To Remove");

    // Click both list items -> empty <ul> is pruned (no orphan bullet shell)
    expect(body().querySelectorAll("ul li")).toHaveLength(2);
    act(() => body().querySelector<HTMLElement>("ul li")!.click());
    expect(body().querySelectorAll("ul li")).toHaveLength(1);
    act(() => body().querySelector<HTMLElement>("ul li")!.click());
    expect(body().querySelector("ul")).toBeNull();

    // Click table rows until all rows are gone -> <tbody>, <thead>, <table>, and .md-table are pruned
    expect(body().querySelectorAll("tr")).toHaveLength(3);
    act(() => body().querySelector<HTMLElement>("tbody tr")!.click());
    expect(body().textContent).not.toContain("Row1A");
    expect(body().textContent).toContain("Row2A");
    act(() => body().querySelector<HTMLElement>("tbody tr")!.click());
    expect(body().querySelector("tbody")).toBeNull();
    act(() => body().querySelector<HTMLElement>("thead tr")!.click());
    expect(body().querySelector("table")).toBeNull();
    expect(body().querySelector(".md-table")).toBeNull();

    // Click blockquote paragraph -> empty <blockquote> is pruned
    expect(body().querySelector("blockquote")).not.toBeNull();
    act(() => body().querySelector<HTMLElement>("blockquote p")!.click());
    expect(body().querySelector("blockquote")).toBeNull();

    // Click code block -> whole .code-block is removed
    expect(body().querySelector(".code-block, [data-code-block]")).not.toBeNull();
    act(() => body().querySelector<HTMLElement>(".code-block, [data-code-block]")!.click());
    expect(body().querySelector(".code-block, [data-code-block]")).toBeNull();
    expect(body().textContent).not.toContain("strayCode");

    // Summary paragraph still remains intact
    expect(body().textContent).toContain("Keep this summary paragraph.");
    // Original chat item was never mutated
    expect(richItem.text).toContain("Trailing Heading To Remove");
  });

  it("supports drag-to-delete inline text (including 1-char selections and post-redaction offsets) without deleting the whole block, plus last-content guard", async () => {
    const singleSource: ShareImageSelectionSource = {
      kind: "selection",
      chat,
      role: "assistant",
      speaker: "Persona",
      snapshot: {
        html: `<p>Contact ${SAMPLE_EMAIL} for updates (draft remark)!</p>`,
        hasPartialEdges: false,
        plainText: `Contact ${SAMPLE_EMAIL} for updates (draft remark)!`,
      },
    };

    act(() => root.render(<ExportImage source={singleSource} onClose={() => {}} />));
    await flushStudio();

    const card = () => document.querySelector<HTMLElement>("[data-export-card]")!;
    const body = () => document.querySelector<HTMLElement>("[data-share-preview-body]")!;
    act(() => document.querySelector<HTMLButtonElement>('[data-brush="delete"]')!.click());

    // Drag across " (draft remark)" AFTER the redacted email token -> must delete the exact snippet, NOT shifted characters
    act(() => {
      card().dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0, clientX: 40, clientY: 20 }));
      selectTextInPreview(" (draft remark)");
      document.dispatchEvent(new Event("selectionchange"));
      document.dispatchEvent(new MouseEvent("mouseup", { bubbles: true, clientX: 140, clientY: 20 }));
      // Synthetic click right after drag must NOT delete the entire paragraph
      body().querySelector<HTMLElement>("p")!.click();
    });
    expect(body().textContent).toContain("for updates!");
    expect(body().textContent).not.toContain("(draft remark)");
    expect(body().querySelector("[data-redact-id]")).not.toBeNull();

    // Drag a single character "!" (length >= 1)
    act(() => {
      card().dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0, clientX: 100, clientY: 20 }));
      selectTextInPreview("!");
      document.dispatchEvent(new MouseEvent("mouseup", { bubbles: true, clientX: 108, clientY: 20 }));
    });
    expect(body().textContent).toContain("for updates");
    expect(body().textContent).not.toContain("!");

    // Last-visible-content guard: clicking the only remaining paragraph must be blocked even with heading ON
    act(() => {
      const p = body().querySelector<HTMLElement>("p")!;
      p.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0, clientX: 40, clientY: 20 }));
      document.dispatchEvent(new MouseEvent("mouseup", { bubbles: true, clientX: 40, clientY: 20 }));
      p.click();
    });
    expect(body().querySelector("p")).not.toBeNull();
    expect(body().textContent).toContain("for updates");
  });

  it("recalculates redaction counts immediately after deletion, preserves deletions across theme/width/surface/mode switches, syncs Copy Redacted Text, and restores via Undo/Redo/Reset without touching localStorage", async () => {
    act(() => root.render(<ExportImage source={defaultSource} onClose={() => {}} />));
    await flushStudio();

    const body = () => document.querySelector<HTMLElement>("[data-share-preview-body]")!;
    const badge = () => document.querySelector<HTMLElement>("[data-redact-badge]")!;

    // Initially 5 sensitive items in the second paragraph of r#2
    expect(badge().textContent).toBe("Handled 5/5");
    expect(document.querySelector('[data-cat-count="secrets"]')?.textContent).toBe("1");
    expect(document.querySelector('[data-cat-count="pii"]')?.textContent).toBe("2");
    expect(document.querySelector('[data-cat-count="networkPaths"]')?.textContent).toBe("2");

    // Delete the sensitive paragraph
    act(() => document.querySelector<HTMLButtonElement>('[data-brush="delete"]')!.click());
    const paragraphs = Array.from(body().querySelectorAll<HTMLElement>("p"));
    const sensitivePara = paragraphs.find((p) => p.textContent?.includes("Remove key"))!;
    expect(sensitivePara).toBeDefined();
    act(() => sensitivePara.click());

    // Sensitive counts drop immediately to 0 and badge reports clean
    expect(document.querySelector('[data-cat-count="secrets"]')?.textContent).toBe("0");
    expect(document.querySelector('[data-cat-count="pii"]')?.textContent).toBe("0");
    expect(document.querySelector('[data-cat-count="networkPaths"]')?.textContent).toBe("0");
    expect(badge().textContent).toBe("No sensitive items");
    expect(badge().classList.contains("clean")).toBe(true);
    expect(body().textContent).not.toContain("Remove key");
    expect(body().textContent).toContain("exponential backoff");

    // Switching theme, surface, width, and redaction mode preserves the deletion
    act(() => document.querySelector<HTMLButtonElement>('[data-theme-option="dark"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-surface-option="aurora"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-width-option="wide"]')!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-mode="mask-solid"]')!.click());
    expect(body().textContent).not.toContain("Remove key");
    expect(body().textContent).toContain("exponential backoff");
    expect(badge().textContent).toBe("No sensitive items");

    // Copy redacted text matches post-deletion preview 100%
    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-testid="export-copy-text"]')!.click();
    });
    expect(clipboardText).toContain("exponential backoff");
    expect(clipboardText).not.toContain("Remove key");
    expect(clipboardText).not.toContain(SAMPLE_KEY);
    expect(clipboardText).not.toContain(SAMPLE_EMAIL);

    // Deletions are never persisted to localStorage
    const savedRaw = localStorage.getItem(SHARE_IMAGE_PREFS_KEY) ?? "";
    expect(savedRaw).not.toContain("removedBlockIds");
    expect(savedRaw).not.toContain("removedTextOps");

    // Ctrl+Z undoes deletion and immediately restores sensitive counts
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "z", ctrlKey: true, bubbles: true }));
    });
    expect(body().textContent).toContain("Remove key");
    expect(badge().textContent).toBe("Handled 5/5");
    expect(document.querySelector('[data-cat-count="secrets"]')?.textContent).toBe("1");

    // Ctrl+Shift+Z redoes deletion
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "z", ctrlKey: true, shiftKey: true, bubbles: true }));
    });
    expect(body().textContent).not.toContain("Remove key");
    expect(badge().textContent).toBe("No sensitive items");

    // Toolbar Restore button restores deleted content (and is itself undoable)
    const restoreBtn = document.querySelector<HTMLButtonElement>("[data-restore-deleted]")!;
    expect(restoreBtn).not.toBeNull();
    act(() => restoreBtn.click());
    expect(body().textContent).toContain("Remove key");
    expect(badge().textContent).toBe("Handled 5/5");

    // Undo restore -> deleted again; Reset defaults restores everything cleanly
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "z", ctrlKey: true, bubbles: true }));
    });
    expect(body().textContent).not.toContain("Remove key");
    act(() => document.querySelector<HTMLButtonElement>('button[aria-label="Reset defaults"]')!.click());
    expect(body().textContent).toContain("Remove key");
    expect(badge().textContent).toBe("Handled 5/5");

    // Original chat items remain untouched
    expect(items[1]!.text).toContain(SAMPLE_KEY);
  });

  it("deletes Mermaid diagram containers, prunes nested lists and emptied message speakers, and keeps session state clean on reopen", async () => {
    const selectionWithDiagram: ShareImageSelectionSource = {
      kind: "selection",
      chat,
      role: "assistant",
      speaker: "Persona",
      question: userPick,
      initialInclude: true,
      snapshot: {
        html: [
          "<ul><li>Parent<ul><li>Nested leaf</li></ul></li></ul>",
          '<div data-mermaid=""><div data-mermaid-diagram=""><svg><text>Flow</text></svg></div></div>',
          "<h2>二、核心约定（双方对齐项）</h2>",
          "<p>Final kept sentence.</p>",
        ].join(""),
        hasPartialEdges: false,
        plainText: "Parent\nNested leaf\n二、核心约定（双方对齐项）\nFinal kept sentence.",
      },
    };

    act(() => root.render(<ExportImage source={selectionWithDiagram} onClose={() => {}} />));
    await flushStudio();

    const body = () => document.querySelector<HTMLElement>("[data-share-preview-body]")!;
    act(() => document.querySelector<HTMLButtonElement>('[data-brush="delete"]')!.click());

    // Delete the trailing Chinese heading
    const heading = body().querySelector<HTMLElement>("h2")!;
    expect(heading.textContent).toBe("二、核心约定（双方对齐项）");
    act(() => heading.click());
    expect(body().querySelector("h2")).toBeNull();

    // Delete the Mermaid diagram container cleanly by clicking its inner SVG
    const svg = body().querySelector<SVGElement>("[data-mermaid] svg")!;
    expect(svg).not.toBeNull();
    act(() => svg.dispatchEvent(new MouseEvent("click", { bubbles: true })));
    expect(body().querySelector("[data-mermaid]")).toBeNull();

    // Delete nested list leaf -> inner <ul> is pruned while parent <li> remains
    const innerLi = body().querySelector<HTMLElement>("ul ul li")!;
    act(() => innerLi.click());
    expect(body().querySelector("ul ul")).toBeNull();
    expect(body().querySelectorAll("ul > li")).toHaveLength(1);

    // Delete user question bubble -> emptied user [data-export-block] is pruned cleanly
    const userBubble = body().querySelector<HTMLElement>("[data-share-user-bubble]")!;
    act(() => userBubble.click());
    expect(body().querySelector("[data-share-user-bubble]")).toBeNull();
    expect(body().textContent).not.toContain("How do I configure Nebula retries?");

    // Copy redacted text matches remaining content only
    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-testid="export-copy-text"]')!.click();
    });
    expect(clipboardText).toContain("Final kept sentence.");
    expect(clipboardText).not.toContain("二、核心约定");
    expect(clipboardText).not.toContain("Nested leaf");
    expect(clipboardText).not.toContain("How do I configure Nebula retries?");

    // Reopening Studio starts fresh with zero carried-over deletions
    act(() => root.render(null));
    act(() => root.render(<ExportImage source={selectionWithDiagram} onClose={() => {}} />));
    await flushStudio();
    expect(body().querySelector("h2")?.textContent).toBe("二、核心约定（双方对齐项）");
    expect(body().querySelector("[data-mermaid]")).not.toBeNull();
  });
});

describe("unified lazy share-image entry (views/shell/chat/share-image.ts)", () => {
  it("mounts a single reusable host across repeated openShareImage / openShareMessage calls", async () => {
    await act(async () => {
      await openShareMessage(chat, replyPick);
    });
    await flushStudio();

    expect(document.querySelectorAll("[data-share-image-host]")).toHaveLength(1);
    expect(document.querySelector('[data-opt="includeQuestion"]')).not.toBeNull();

    await act(async () => {
      await openShareMessage(chat, userPick);
    });
    await flushStudio();

    expect(document.querySelectorAll("[data-share-image-host]")).toHaveLength(1);
    expect(document.querySelector('[data-opt="includeQuestion"]')).toBeNull();

    await act(async () => {
      await openShareImage(defaultSource);
    });
    await flushStudio();
    expect(document.querySelectorAll("[data-share-image-host]")).toHaveLength(1);
    expect(document.querySelector('[data-opt="includeQuestion"]')).not.toBeNull();
  });

  it("supports kind: 'selection' with Complete edge paragraphs, Include questions, user bubbles, and privacy guardrails", async () => {
    const selectionSource: ShareImageSelectionSource = {
      kind: "selection",
      chat,
      role: "assistant",
      speaker: "Persona",
      ts: Date.parse("2026-12-08T09:01:00Z"),
      question: userPick,
      snapshot: {
        html: '<ol start="3"><li><span class="share-ellipsis" aria-hidden="true">…</span>use exponential backoff</li><li>cap max delay<span class="share-ellipsis" aria-hidden="true">…</span></li></ol>',
        expandedHtml: '<ol start="3"><li>Always use exponential backoff</li><li>Always cap max delay cleanly</li></ol>',
        hasPartialEdges: true,
        plainText: "use exponential backoff\ncap max delay",
      },
    };

    act(() => root.render(<ExportImage source={selectionSource} onClose={() => {}} />));
    await flushStudio();

    const sheet = () => document.querySelector<HTMLElement>("[data-export-sheet]")!;
    expect(sheet().querySelector("[data-export-selection='assistant']")).not.toBeNull();
    expect(sheet().querySelector("ol")?.getAttribute("start")).toBe("3");
    expect(sheet().querySelectorAll(".share-ellipsis")).toHaveLength(2);
    expect(sheet().textContent).not.toContain("How do I configure Nebula retries?");

    act(() => document.querySelector<HTMLButtonElement>('[data-opt="expandEdges"]')!.click());
    expect(sheet().querySelectorAll(".share-ellipsis")).toHaveLength(0);
    expect(sheet().textContent).toContain("Always use exponential backoff");

    act(() => document.querySelector<HTMLButtonElement>('[data-opt="includeQuestion"]')!.click());
    await flushStudio(() => sheet().textContent?.includes("How do I configure Nebula retries?") === true);
    expect(sheet().textContent).toContain("How do I configure Nebula retries?");

    act(() => root.render(null));
    await act(async () => {
      await openShareSelection(chat, {
        role: "user",
        itemId: "u#1",
        snapshot: {
          html: "<p>configure retries</p>",
          hasPartialEdges: false,
          plainText: "configure retries",
        },
      });
    });
    await flushStudio(() => Boolean(document.querySelector("[data-export-selection='user']")));
    expect(document.querySelector("[data-export-selection='user']")?.textContent).toContain("configure retries");
    expect(document.querySelector('[data-opt="expandEdges"]')).toBeNull();
    expect(document.querySelector('[data-opt="includeQuestion"]')).toBeNull();
  });

  it("emits a single redacted-text copied toast instead of stacking a duplicate Copied toast", async () => {
    act(() => root.render(<><ExportImage source={defaultSource} onClose={() => {}} /><Toasts /></>));
    await flushStudio();
    act(() => {
      for (const span of document.querySelectorAll('[aria-live="polite"] > div span')) {
        if (span.textContent) dropToastsSaying(span.textContent);
      }
    });
    const nowSpy = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 10_000);
    try {
      await act(async () => {
        document.querySelector<HTMLButtonElement>('[data-testid="export-copy-text"]')!.click();
        await Promise.resolve();
      });
      const toasts = [...document.querySelectorAll('[aria-live="polite"] > div')].map((el) => el.textContent);
      expect(toasts).toEqual(["Copied redacted text"]);
    } finally {
      nowSpy.mockRestore();
      act(() => {
        dropToastsSaying("Copied");
        dropToastsSaying("Copied redacted text");
      });
    }
  });
});

describe("Share-Image Studio clipboard copy (#31767)", () => {
  function clearVisibleToasts() {
    act(() => {
      for (const span of document.querySelectorAll('[aria-live="polite"] > div span')) {
        if (span.textContent) dropToastsSaying(span.textContent);
      }
    });
  }

  function visibleToasts(): string[] {
    return [...document.querySelectorAll('[aria-live="polite"] > div')].map((el) => el.textContent ?? "");
  }

  it("shows an actionable HTTPS/localhost toast and skips rendering in non-secure HTTP contexts across locales", async () => {
    Object.defineProperty(window, "isSecureContext", { configurable: true, value: false });

    const expectedByLang = [
      ["en", "Copying images requires HTTPS or localhost — use Download PNG instead"],
      ["zh-Hans", "复制图片需要 HTTPS 或 localhost，请改用「下载 PNG」"],
      ["ja", "画像のコピーには HTTPS または localhost が必要です。「PNG をダウンロード」をお使いください"],
    ] as const;

    for (const [lang, expected] of expectedByLang) {
      await initI18n(lang);
      act(() => root.render(<><ExportImage source={defaultSource} onClose={() => {}} /><Toasts /></>));
      await flushStudio();
      clearVisibleToasts();

      const copyBtn = document.querySelector<HTMLButtonElement>('[data-testid="export-copy"]')!;
      await act(async () => {
        copyBtn.click();
        await Promise.resolve();
      });

      expect(toBlobMock).not.toHaveBeenCalled();
      expect(clipboardWriteMock).not.toHaveBeenCalled();
      expect(visibleToasts()).toContain(expected);
      expect(copyBtn.disabled).toBe(false);

      clearVisibleToasts();
      act(() => root.render(null));
    }
  });

  it("shows an actionable unsupported-browser toast when ClipboardItem or clipboard.write is missing", async () => {
    (globalThis as { ClipboardItem?: unknown }).ClipboardItem = undefined;

    act(() => root.render(<><ExportImage source={defaultSource} onClose={() => {}} /><Toasts /></>));
    await flushStudio();
    clearVisibleToasts();

    const copyBtn = document.querySelector<HTMLButtonElement>('[data-testid="export-copy"]')!;
    await act(async () => {
      copyBtn.click();
      await Promise.resolve();
    });

    expect(toBlobMock).not.toHaveBeenCalled();
    expect(clipboardWriteMock).not.toHaveBeenCalled();
    expect(visibleToasts()).toContain("This browser can't copy images directly — use Download PNG instead");
    expect(copyBtn.disabled).toBe(false);
    clearVisibleToasts();
  });

  it("starts clipboard.write synchronously with Promise<Blob> during click for single-page export and resets state after resolution", async () => {
    let resolveBlob!: (blob: Blob) => void;
    toBlobMock.mockImplementationOnce(
      () => new Promise<Blob>((resolve) => { resolveBlob = resolve; }),
    );

    act(() => root.render(<><ExportImage source={defaultSource} onClose={() => {}} /><Toasts /></>));
    await flushStudio();
    clearVisibleToasts();

    const copyBtn = document.querySelector<HTMLButtonElement>('[data-testid="export-copy"]')!;
    // Trigger click synchronously: clipboard.write must be called before toBlob resolves.
    act(() => {
      copyBtn.click();
    });

    expect(clipboardWriteMock).toHaveBeenCalledTimes(1);
    expect(clipboardItems).toHaveLength(1);
    const firstItem = clipboardItems[0] as { items: Record<string, Blob | Promise<Blob>> };
    expect(firstItem.items["image/png"]).toBeInstanceOf(Promise);
    expect(copyBtn.disabled).toBe(true);
    expect(visibleToasts()).toEqual([]);

    await flushStudio(() => typeof resolveBlob === "function");
    const renderedPng = new Blob(["rendered-png"], { type: "image/png" });
    await act(async () => {
      resolveBlob(renderedPng);
      await Promise.resolve();
    });
    await flushStudio(() => !copyBtn.disabled && visibleToasts().includes("Image copied"));

    await expect(firstItem.items["image/png"]).resolves.toBe(renderedPng);
    expect(visibleToasts()).toContain("Image copied");
    expect(copyBtn.disabled).toBe(false);
    clearVisibleToasts();
  });

  it("preserves the multi-page copied_first_page toast when auto-paginated export produces multiple pages", async () => {
    const longBlocks = Array.from({ length: 10 }, (_, i) => ({
      id: `m#${i + 1}`,
      seq: i + 1,
      role: i % 2 === 0 ? ("user" as const) : ("assistant" as const),
      kind: "text" as const,
      text: `Long paragraph ${i + 1} `.repeat(12),
      ts: `2026-12-08T09:${String(i).padStart(2, "0")}:00Z`,
    }));
    const longPicks: ForwardPick[] = longBlocks.map((m) => ({
      itemId: m.id,
      text: m.text,
      isUser: m.role === "user",
      ts: m.ts,
    }));
    const multiSource: ShareImageSource = {
      kind: "messages",
      chat: { ...chat, items: longBlocks },
      without: longPicks,
      with: longPicks,
    };

    const heightSpy = vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(function (this: HTMLElement) {
      return this.hasAttribute("data-export-block") ? 800 : 44;
    });
    try {
      act(() => root.render(<><ExportImage source={multiSource} onClose={() => {}} /><Toasts /></>));
      await flushStudio(() => /^Download \d+$/.test(document.querySelector('[data-testid="export-download"]')?.textContent?.trim() ?? ""));
      clearVisibleToasts();

      const copyBtn = document.querySelector<HTMLButtonElement>('[data-testid="export-copy"]')!;
      await act(async () => {
        copyBtn.click();
      });
      await flushStudio(() => !copyBtn.disabled && visibleToasts().some((msg) => msg.includes("Copied page 1 of")));

      expect(clipboardWriteMock).toHaveBeenCalledTimes(1);
      expect(toBlobMock.mock.calls.length).toBeGreaterThan(1);
      expect(visibleToasts()).toContain(
        `Copied page 1 of ${toBlobMock.mock.calls.length} (switch to Single image to copy all)`,
      );
      expect(copyBtn.disabled).toBe(false);
      clearVisibleToasts();
    } finally {
      heightSpy.mockRestore();
    }
  });

  it("falls back to writing the resolved Blob when ClipboardItem rejects Promise payloads", async () => {
    class BlobOnlyClipboardItem {
      items: Record<string, Blob>;
      constructor(data: Record<string, Blob | Promise<Blob>>) {
        for (const value of Object.values(data)) {
          if (!(value instanceof Blob)) throw new TypeError("Blob required");
        }
        this.items = data as Record<string, Blob>;
      }
    }
    (globalThis as { ClipboardItem?: unknown }).ClipboardItem = BlobOnlyClipboardItem;

    const nowSpy = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 20_000);
    try {
      act(() => root.render(<><ExportImage source={defaultSource} onClose={() => {}} /><Toasts /></>));
      await flushStudio();
      clearVisibleToasts();

      const copyBtn = document.querySelector<HTMLButtonElement>('[data-testid="export-copy"]')!;
      await act(async () => {
        copyBtn.click();
      });
      await flushStudio(() => !copyBtn.disabled && visibleToasts().includes("Image copied"));

      expect(clipboardWriteMock).toHaveBeenCalledTimes(1);
      const item = clipboardItems[0] as { items: Record<string, Blob> };
      expect(item.items["image/png"]).toBeInstanceOf(Blob);
      expect(visibleToasts()).toContain("Image copied");
      expect(copyBtn.disabled).toBe(false);
      clearVisibleToasts();
    } finally {
      nowSpy.mockRestore();
    }
  });

  it("shows copy_failed toast and resets exporting state when rendering fails or clipboard.write rejects", async () => {
    const baseNow = Date.now() + 30_000;
    const nowSpy = vi.spyOn(Date, "now").mockReturnValue(baseNow);
    try {
      toBlobMock.mockRejectedValueOnce(new Error("canvas render failed"));

      act(() => root.render(<><ExportImage source={defaultSource} onClose={() => {}} /><Toasts /></>));
      await flushStudio();
      clearVisibleToasts();

      const copyBtn = document.querySelector<HTMLButtonElement>('[data-testid="export-copy"]')!;
      await act(async () => {
        copyBtn.click();
      });
      await flushStudio(() => !copyBtn.disabled && visibleToasts().includes("Couldn't copy the image"));
      expect(visibleToasts()).toContain("Couldn't copy the image");
      expect(copyBtn.disabled).toBe(false);

      clearVisibleToasts();
      nowSpy.mockReturnValue(baseNow + 10_000);
      clipboardWriteMock.mockRejectedValueOnce(new DOMException("Permission denied", "NotAllowedError"));
      await act(async () => {
        copyBtn.click();
      });
      await flushStudio(() => !copyBtn.disabled && visibleToasts().includes("Couldn't copy the image"));
      expect(visibleToasts()).toContain("Couldn't copy the image");
      expect(copyBtn.disabled).toBe(false);
      clearVisibleToasts();
    } finally {
      nowSpy.mockRestore();
    }
  });
});
