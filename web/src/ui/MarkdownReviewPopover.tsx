import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n";
import { api, enc, errorText, isAbort } from "../lib/api";
import { dirName, fileName, type FileContent } from "../lib/files";
import type { ReviewDraftInput } from "../sharing/ReviewShareDialog";
import { lazyOverlay } from "../views/LazyOverlay";
import { Button, EASE, toast } from "./atoms";
import { Icon } from "./icons";
import { placeBeside } from "./place-beside";

const ReviewShareDialog = lazyOverlay(() => import("../sharing/ReviewShareDialog").then((m) => m.default));

const MAX_MARKDOWN_BYTES = 64 << 20;

// Keep at most one Markdown-link hover popover open across a transcript.
let activeDismiss: (() => void) | null = null;

async function readMachineMarkdown(mid: string, path: string, cwd: string | undefined, signal: AbortSignal): Promise<string> {
  let offset = 0;
  let revision = "";
  const pages: string[] = [];
  do {
    const url = `/machines/${enc(mid)}/file?path=${enc(path)}&cwd=${enc(cwd ?? "")}${offset > 0 ? `&offset=${offset}` : ""}&stream=1`;
    const f = await api<FileContent>(url, { signal });
    if (f.is_dir) throw new Error(t("session-files-fileview.open_failed"));
    const emptyText =
      offset === 0 &&
      f.text === undefined &&
      f.size === 0 &&
      !f.offset &&
      !f.next &&
      !f.truncated &&
      !f.is_dir &&
      !f.stream &&
      f.data === undefined;
    const text = emptyText ? "" : f.text;
    if (typeof text !== "string") throw new Error(t("session-files-fileview.read_incomplete"));
    if (revision && f.revision && revision !== f.revision) {
      throw new Error(t("session-files-fileview.file_changed_detail"));
    }
    revision ||= f.revision || "";
    pages.push(text);
    const next = f.next ?? 0;
    if ((next > 0 && next <= offset) || (!next && f.truncated) || next > MAX_MARKDOWN_BYTES) {
      throw new Error(t("session-files-fileview.read_incomplete"));
    }
    offset = next;
  } while (offset > 0);
  const markdown = pages.join("");
  if (!markdown.trim()) throw new Error(t("session-files-fileview.empty_file"));
  return markdown;
}

export function MarkdownReviewPopover({
  open,
  anchorRef,
  mid,
  cwd,
  path,
  sourceSession,
  onKeepOpen,
  onLeaveSoon,
  onClose,
}: {
  open: boolean;
  anchorRef: RefObject<HTMLAnchorElement | null>;
  mid: string;
  cwd?: string;
  path: string;
  sourceSession?: string;
  onKeepOpen: () => void;
  onLeaveSoon: () => void;
  onClose: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [draft, setDraft] = useState<ReviewDraftInput | null>(null);
  const [place, setPlace] = useState<ReturnType<typeof placeBeside> | null>(null);
  const popRef = useRef<HTMLDivElement>(null);
  const acRef = useRef<AbortController | null>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const dismiss = useCallback(() => {
    acRef.current?.abort();
    acRef.current = null;
    setBusy(false);
    onCloseRef.current();
  }, []);

  useEffect(() => {
    acRef.current?.abort();
    acRef.current = null;
    setBusy(false);
  }, [mid, path]);

  useEffect(() => () => {
    acRef.current?.abort();
    acRef.current = null;
  }, []);

  useEffect(() => {
    if (!open || draft) return;
    void ReviewShareDialog.preload().catch(() => {});
    if (activeDismiss && activeDismiss !== dismiss) activeDismiss();
    activeDismiss = dismiss;
    return () => {
      if (activeDismiss === dismiss) activeDismiss = null;
    };
  }, [open, draft, dismiss]);

  useLayoutEffect(() => {
    if (!open || draft) return;
    const update = () => {
      const el = anchorRef.current;
      if (el) setPlace(placeBeside(el.getBoundingClientRect(), 360, { prefer: "below", minRoom: 110, maxHeight: 240, gap: 6 }));
    };
    update();
    window.addEventListener("resize", update);
    window.addEventListener("scroll", update, true);
    return () => {
      window.removeEventListener("resize", update);
      window.removeEventListener("scroll", update, true);
    };
  }, [open, draft, anchorRef, path]);

  useEffect(() => {
    if (!open || draft) return;
    const onDown = (e: PointerEvent) => {
      const target = e.target;
      if (target instanceof Node && (anchorRef.current?.contains(target) || popRef.current?.contains(target))) return;
      dismiss();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      const returnToAnchor = popRef.current?.contains(document.activeElement);
      dismiss();
      if (returnToAnchor) anchorRef.current?.focus({ preventScroll: true });
    };
    document.addEventListener("pointerdown", onDown, true);
    window.addEventListener("keydown", onKey, true);
    return () => {
      document.removeEventListener("pointerdown", onDown, true);
      window.removeEventListener("keydown", onKey, true);
    };
  }, [open, draft, anchorRef, dismiss]);

  const handlePublish = async () => {
    if (busy) return;
    acRef.current?.abort();
    const ac = new AbortController();
    acRef.current = ac;
    setBusy(true);
    try {
      const markdown = await readMachineMarkdown(mid, path, cwd, ac.signal);
      if (ac.signal.aborted) return;
      setDraft({
        markdown,
        mid,
        sid: sourceSession,
        cwd: dirName(path) || cwd,
        itemId: path,
        defaultTitle: fileName(path),
      });
      onCloseRef.current();
    } catch (e) {
      if (!isAbort(e) && !ac.signal.aborted) {
        toast(errorText(e), "error");
      }
    } finally {
      if (acRef.current === ac) acRef.current = null;
      setBusy(false);
    }
  };

  return (
    <>
      {open && !draft && typeof document !== "undefined" && createPortal(
        <div
          ref={popRef}
          role="dialog"
          aria-label={fileName(path)}
          data-markdown-review-popover=""
          tabIndex={-1}
          onPointerEnter={(e) => {
            if (e.pointerType !== "touch") onKeepOpen();
          }}
          onPointerLeave={(e) => {
            if (e.pointerType !== "touch" && !busy) onLeaveSoon();
          }}
          onFocus={onKeepOpen}
          onBlur={(e) => {
            if (busy) return;
            const next = e.relatedTarget;
            if (next instanceof Node && (popRef.current?.contains(next) || anchorRef.current?.contains(next))) return;
            onLeaveSoon();
          }}
          className="fixed z-40 flex flex-col gap-2 rounded-card border border-line-strong bg-surface p-2.5 text-left text-ink shadow-overlay"
          style={{
            width: "min(360px, calc(100vw - 16px))",
            left: place?.left ?? 8,
            top: place?.top,
            bottom: place?.bottom,
            maxHeight: place?.maxHeight ?? 240,
            visibility: place ? undefined : "hidden",
            animation: `pop-in 140ms ${EASE} both`,
          }}
        >
          <div className="flex min-w-0 items-start gap-2">
            <Icon name="file" size={14} className="mt-0.5 shrink-0 text-ink-3" />
            <span
              data-markdown-review-path=""
              className="min-w-0 flex-1 font-mono text-submeta leading-[1.45] text-ink-2 [overflow-wrap:anywhere] select-text"
            >
              {path}
            </span>
          </div>
          <div className="flex items-center justify-end gap-1.5 border-t border-line pt-2">
            <Button
              size="sm"
              tone="secondary"
              icon="external"
              busy={busy}
              onClick={() => void handlePublish()}
            >
              {t("review-sharing.action")}
            </Button>
          </div>
        </div>,
        document.body,
      )}
      {draft && (
        <ReviewShareDialog
          key={`${mid}/${path}`}
          draft={draft}
          onClose={() => setDraft(null)}
        />
      )}
    </>
  );
}
