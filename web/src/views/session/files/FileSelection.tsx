import { useCallback, useEffect, useMemo, useRef, useState, type RefObject } from "react";
import { t } from "../../../i18n";
import { readElementBounds, sameBounds } from "../../../lib/comment-marks";
import { addCodeComment, commentKey } from "../../../lib/comment-target";
import { codeQuote, diffPick, rangeLabel, type DiffScope } from "../../../lib/comments";
import { addQuote } from "../../../lib/drafts";
import type { DiffLine } from "../../../lib/files";
import { closePanel, type Panel } from "../../../lib/panel";
import { composing } from "../../../lib/send-history";
import { focusKind } from "../../../lib/shortcuts";
import { mediaMatches, NARROW } from "../../../lib/viewport";
import { scrollBehavior } from "../../../ui/stream/motion";
import type { CommentBarAnchor, CommentBarBounds } from "../../chat/CommentBar";
import { CommentBarOverlay, preloadCommentBar } from "../../chat/CommentBarOverlay";
import { diffName } from "../../chat/CommentCard";
import { snapshotRevision } from "../../../lib/text-digest";
import { captureMarkdownAnchor } from "./markdown-anchor";

export type FileCommentTarget = Omit<Extract<Panel, { kind: "file" }>, "kind" | "line" | "to" | "navigationId" | "markdown">;

interface MarkdownSelectionSource {
  root: RefObject<HTMLDivElement | null>;
  revision?: string;
  complete: boolean;
  text: string;
}

interface FileSelectionDraft {
  key: string;
  doc: Document;
  text: string;
  range: Range;
  markdown?: MarkdownSelectionSource;
  line?: number;
  to?: number;
  diff?: NonNullable<ReturnType<typeof diffPick>>;
  location: string;
  anchor: CommentBarAnchor | null;
  focused: boolean;
}

function isCommentShortcut(e: KeyboardEvent): boolean {
  return !e.defaultPrevented && e.key.toLowerCase() === "c" && !e.metaKey && !e.ctrlKey &&
    !e.altKey && !e.shiftKey && !e.repeat && !composing(e) && focusKind(e.target) === "page";
}

function codeEdge(node: Node, offset: number) {
  const element = node.nodeType === Node.ELEMENT_NODE ? node as Element : node.parentElement;
  const row = element?.closest("[data-line]");
  const span = row?.querySelector("[data-file-code-text]");
  const line = Number(row?.getAttribute("data-line"));
  if (!span || !line || (node !== row && !span.contains(node))) return null;
  const prefix = span.ownerDocument.createRange();
  prefix.selectNodeContents(span);
  const marker = span.querySelector("[data-file-truncation-marker]");
  if (marker) prefix.setEndBefore(marker);
  // Endpoints in or beyond the marker stop at the last visible source character.
  if (prefix.comparePoint(node, offset) <= 0) prefix.setEnd(node, offset);
  return { line, offset: prefix.toString().length };
}

/** The source rows are virtualized and contain a gutter. Rebuild the selection from its text endpoints and source lines. */
function selectedCode(range: Range, lines: readonly string[], maxWidth: number) {
  const start = codeEdge(range.startContainer, range.startOffset);
  const end = codeEdge(range.endContainer, range.endOffset);
  // Controls and virtual spacers have no code edge. Both edges must resolve to loaded source rows.
  if (!start || !end || start.line > end.line || end.line > lines.length) return null;
  const startLength = Math.min(lines[start.line - 1].length, maxWidth);
  const first = start.offset > 0 && start.offset >= startLength && start.line < end.line ? start.line + 1 : start.line;
  const last = end.offset === 0 && end.line > start.line ? end.line - 1 : end.line;
  const text = lines.slice(first - 1, last).map((raw, index) => {
    const line = first + index;
    const visibleLength = Math.min(raw.length, maxWidth);
    const from = line === start.line ? Math.min(start.offset, visibleLength) : 0;
    const to = line === end.line ? Math.min(end.offset, visibleLength) : visibleLength;
    return raw.slice(from, to);
  }).join("\n");
  return { text, line: first, to: last };
}

function sameAnchor(a: CommentBarAnchor | null, b: CommentBarAnchor | null): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return a.x === b.x && a.top === b.top && a.bottom === b.bottom;
}

function selectionRectInBounds(range: Range, bounds: DOMRect): CommentBarAnchor | null {
  const rects = typeof range.getClientRects === "function" ? range.getClientRects() : [];
  const first = rects[0];
  const last = rects[rects.length - 1];
  if (!first || !last) return null;
  const x = last.right;
  const top = first.top;
  const bottom = last.top + last.height;
  if (bottom <= bounds.top || bottom > bounds.bottom || x < bounds.left || x > bounds.right) return null;
  return { x: (last.left + last.right) / 2, top, bottom };
}

function sameDraft(a: FileSelectionDraft | null, b: FileSelectionDraft): boolean {
  return Boolean(
    a &&
    a.key === b.key &&
    a.text === b.text &&
    a.line === b.line &&
    a.to === b.to &&
    a.location === b.location &&
    a.markdown === b.markdown &&
    a.range.startContainer === b.range.startContainer && a.range.startOffset === b.range.startOffset &&
    a.range.endContainer === b.range.endContainer && a.range.endOffset === b.range.endOffset &&
    sameAnchor(a.anchor, b.anchor),
  );
}

/** Offer a floating comment bar for text selected in a file or diff. */
export function FileSelection({ view, file, lines, source, maxWidth = Infinity, diff, markdown }: {
  view: RefObject<HTMLElement | null>;
  file: FileCommentTarget;
  lines?: readonly string[];
  source?: boolean;
  maxWidth?: number;
  diff?: { rows: readonly DiffLine[]; scope: DiffScope };
  markdown?: MarkdownSelectionSource;
}) {
  const { mid, sid, cwd, path } = file;
  const diffRows = diff?.rows;
  const scope = diff?.scope;
  const sourceLines = useMemo(() => diffRows ? diffRows.map((row) => row.text) : lines, [diffRows, lines]);
  const [draft, setDraft] = useState<FileSelectionDraft | null>(null);
  const draftRef = useRef<FileSelectionDraft | null>(null);
  draftRef.current = draft;
  const markdownRef = useRef(markdown);
  markdownRef.current = markdown;
  const draftNoteRef = useRef("");
  const barInputRef = useRef<HTMLTextAreaElement>(null);
  const [paneBounds, setPaneBounds] = useState<CommentBarBounds | null>(null);

  const syncBounds = useCallback(() => {
    const next = readElementBounds(view.current);
    setPaneBounds((prev) => (sameBounds(prev, next) ? prev : next));
  }, [view]);

  const hide = useCallback(() => {
    draftNoteRef.current = "";
    draftRef.current = null;
    setDraft(null);
  }, []);

  const reposition = useCallback(() => {
    const root = view.current;
    if (!root) return;
    const bounds = root.getBoundingClientRect();
    const nextBounds = bounds.width > 0 && bounds.height > 0 ? { left: bounds.left, top: bounds.top, right: bounds.right, bottom: bounds.bottom } : null;
    setPaneBounds((prev) => (sameBounds(prev, nextBounds) ? prev : nextBounds));
    const cur = draftRef.current;
    if (!cur) return;
    const nextAnchor = cur.range.startContainer.isConnected && cur.range.endContainer.isConnected
      ? selectionRectInBounds(cur.range, bounds)
      : null;
    if (!nextAnchor && !cur.focused && draftNoteRef.current === "") {
      hide();
    } else {
      setDraft((prev) => (prev && !sameAnchor(prev.anchor, nextAnchor) ? { ...prev, anchor: nextAnchor } : prev));
    }
  }, [view, hide]);

  const jumpToDraft = useCallback(() => {
    const cur = draftRef.current;
    if (!cur) return;
    if (cur.range.startContainer.isConnected) {
      const target =
        cur.range.startContainer.nodeType === Node.ELEMENT_NODE
          ? (cur.range.startContainer as Element)
          : cur.range.startContainer.parentElement;
      target?.scrollIntoView?.({ block: "center", behavior: scrollBehavior() });
    }
    requestAnimationFrame(reposition);
  }, [reposition]);

  const save = useCallback((note: string) => {
    const selection = draftRef.current;
    hide();
    if (!selection || commentKey(mid, sid) !== selection.key) return;
    const { key, doc, text, line, to, location } = selection;
    doc.getSelection()?.removeAllRanges();
    if (selection.diff && scope) {
      const { from, to, old, lines } = selection.diff;
      addCodeComment(key, codeQuote({ file: path, path, from, to, old, lines, diff: scope, lang: "diff", mid, sid, cwd }), note);
    } else {
      const panel = { kind: "file" as const, path, line, to, mid, sid, cwd };
      const root = markdown === selection.markdown ? markdown?.root.current : null;
      const anchor = root ? captureMarkdownAnchor(root, selection.range, { mid, path }, markdown?.revision ?? null) : null;
      const add = () => addQuote(key, { text: sourceLines ? text : text.trim(), comment: { body: note, file: { location, panel, ...(anchor ? { markdown: anchor } : {}) } } }, false);
      if (anchor && !anchor.revision && markdown?.complete && globalThis.crypto?.subtle) {
        void snapshotRevision(markdown.text).then((revision) => {
          anchor.revision = revision ?? null;
          add();
        });
      } else add();
    }
    if (mediaMatches(NARROW)) closePanel();
  }, [mid, sid, cwd, path, scope, sourceLines, markdown, hide]);

  const keepOrHide = useCallback(() => {
    const note = draftNoteRef.current.trim();
    if (note) save(note);
    else hide();
  }, [save, hide]);

  useEffect(() => {
    const root = view.current;
    if (!root) return;
    hide();
    const doc = root.ownerDocument;
    let raf = 0;
    let dragging = false;
    const read = () => {
      if (draftRef.current?.focused || (draftRef.current && draftNoteRef.current !== "")) {
        reposition();
        return;
      }
      const key = commentKey(mid, sid);
      const sel = doc.getSelection();
      if (!key || dragging || !sel || sel.isCollapsed || !sel.rangeCount) return hide();
      const range = sel.getRangeAt(0);
      if (!root.contains(range.commonAncestorContainer)) return hide();
      const code = sourceLines && selectedCode(range, sourceLines, maxWidth);
      const text = sourceLines ? code?.text : sel.toString();
      if (!text?.trim()) return hide();
      const pickedDiff = diffRows && code ? diffPick(diffRows, code.line - 1, code.to - 1) : null;
      if (diffRows && !pickedDiff) return hide();
      const bounds = root.getBoundingClientRect();
      const anchor = selectionRectInBounds(range, bounds);
      if (!anchor) return hide();
      const nextBounds = bounds.width > 0 && bounds.height > 0 ? { left: bounds.left, top: bounds.top, right: bounds.right, bottom: bounds.bottom } : null;
      setPaneBounds((prev) => (sameBounds(prev, nextBounds) ? prev : nextBounds));
      const label = path.replaceAll("\r", "\\r").replaceAll("\n", "\\n");
      const line = source ? code?.line : undefined;
      const to = source ? code?.to : undefined;
      const location = pickedDiff && scope
        ? `${label}:${rangeLabel(pickedDiff.from, pickedDiff.to)} · ${diffName(scope)}`
        : line === undefined ? label : `${label}:${rangeLabel(line, to ?? line)}`;
      void preloadCommentBar().catch(() => {});
      const next: FileSelectionDraft = {
        key,
        doc,
        text,
        range: range.cloneRange(),
        markdown: markdownRef.current,
        line,
        to,
        diff: pickedDiff ?? undefined,
        location,
        anchor,
        focused: false,
      };
      setDraft((prev) => (sameDraft(prev, next) ? prev : next));
    };
    const soon = () => {
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(read);
    };
    const down = (e: PointerEvent) => {
      const target = e.target as Element | null;
      if (target?.closest?.("[data-comment-bar]")) return;
      dragging = Boolean(target && root.contains(target) && !target.closest?.("[data-gutter]"));
      if (!draftRef.current?.focused && draftNoteRef.current === "") hide();
    };
    const up = () => {
      if (!dragging) return;
      dragging = false;
      soon();
    };
    const press = (e: KeyboardEvent) => {
      if (!draftRef.current || !isCommentShortcut(e)) return;
      e.preventDefault();
      setDraft((d) => (d && !d.focused ? { ...d, focused: true } : d));
      barInputRef.current?.focus({ preventScroll: true });
    };
    doc.addEventListener("selectionchange", soon);
    doc.addEventListener("pointerdown", down, true);
    doc.addEventListener("pointerup", up, true);
    doc.addEventListener("pointercancel", up, true);
    doc.addEventListener("keydown", press);
    doc.addEventListener("scroll", soon, { capture: true, passive: true });
    window.addEventListener("resize", soon);
    return () => {
      cancelAnimationFrame(raf);
      doc.removeEventListener("selectionchange", soon);
      doc.removeEventListener("pointerdown", down, true);
      doc.removeEventListener("pointerup", up, true);
      doc.removeEventListener("pointercancel", up, true);
      doc.removeEventListener("keydown", press);
      doc.removeEventListener("scroll", soon, true);
      window.removeEventListener("resize", soon);
    };
  }, [view, sourceLines, source, maxWidth, diffRows, scope, mid, sid, path, hide, reposition]);

  const draftOpen = Boolean(draft);
  useEffect(() => {
    if (!draftOpen) return;
    syncBounds();
    const root = view.current;
    const ro = root && typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => {
      syncBounds();
      reposition();
    }) : null;
    if (ro && root) ro.observe(root);
    return () => ro?.disconnect();
  }, [draftOpen, view, syncBounds, reposition]);

  return draft && (
    <CommentBarOverlay
      anchor={draft.anchor}
      bounds={paneBounds}
      context={draft.location}
      showContextOnDesktop
      inputRef={barInputRef}
      autoFocus={draft.focused}
      shortcutHint="C"
      selectionText={draft.text}
      onInputFocus={() => setDraft((d) => (d && !d.focused ? { ...d, focused: true } : d))}
      onInputBlur={() => setDraft((d) => (d && d.focused ? { ...d, focused: false } : d))}
      onJumpToSource={draft.anchor ? undefined : jumpToDraft}
      onDraftChange={(next) => {
        draftNoteRef.current = next;
      }}
      onSave={save}
      onCancel={hide}
      onDismiss={keepOrHide}
      onYield={keepOrHide}
      ariaLabel={t("chat-comments.box_label")}
    />
  );
}
