interface HighlightBucket {
  base: Range[];
  draft: Range[];
  pulsed: Range[];
}

const HIGHLIGHT_NAME = "persona-comment";
// The words a comment is being written for. Painted like the browser selection that picked them (styles.css), so the
// selection can still lie on top of them without mixing its fill with another highlight's text color.
const HIGHLIGHT_DRAFT_NAME = "persona-comment-draft";
const HIGHLIGHT_FLASH_NAME = "persona-comment-flash";

// CSS.highlights is document-global. Publish the union of ranges from chat panes and file previews.
const highlightBuckets = new Map<symbol, HighlightBucket>();

export function supportsCustomHighlight(): boolean {
  return typeof CSS !== "undefined" && Boolean(CSS.highlights) && typeof Highlight !== "undefined";
}

function publish(name: string, ranges: Range[]): void {
  if (ranges.length) CSS.highlights.set(name, new Highlight(...ranges));
  else CSS.highlights.delete(name);
}

function publishCustomHighlights(): void {
  if (!supportsCustomHighlight()) return;
  const base: Range[] = [];
  const draft: Range[] = [];
  const pulsed: Range[] = [];
  for (const bucket of highlightBuckets.values()) {
    base.push(...bucket.base);
    draft.push(...bucket.draft);
    pulsed.push(...bucket.pulsed);
  }
  publish(HIGHLIGHT_NAME, base);
  publish(HIGHLIGHT_DRAFT_NAME, draft);
  publish(HIGHLIGHT_FLASH_NAME, pulsed);
}

export function setInstanceHighlights(owner: symbol, base: Range[], pulsed: Range[], draft: Range[] = []): void {
  if (base.length || draft.length || pulsed.length) {
    highlightBuckets.set(owner, { base, draft, pulsed });
    publishCustomHighlights();
  } else {
    clearInstanceHighlights(owner);
  }
}

export function clearInstanceHighlights(owner: symbol): void {
  if (highlightBuckets.delete(owner)) publishCustomHighlights();
}

/**
 * Clears the browser selection when it overlaps the words about to flash. The selection paints above every highlight
 * with its own fill but, setting no text color, the flash's light words: unreadable, and the flash itself hidden.
 */
export function clearSelectionOver(range: Range | undefined): void {
  const selection = typeof document === "undefined" ? null : document.getSelection();
  if (!range || !selection || selection.isCollapsed || !selection.rangeCount) return;
  const picked = selection.getRangeAt(0);
  try {
    // Overlap: the selection starts before the words end and ends after they start.
    if (picked.compareBoundaryPoints(Range.END_TO_START, range) < 0 && picked.compareBoundaryPoints(Range.START_TO_END, range) > 0) selection.removeAllRanges();
  } catch {
    // The words left the document; nothing to clear.
  }
}
