// Full-screen viewer for a conversation's images (iOS ImageViewer.swift): ← / → (or a swipe) through all of them,
// n / m on top; the wheel, a trackpad pinch or two fingers zoom 1–6× at the pointer, a drag moves a zoomed picture,
// a double click / tap zooms in there and back, + / - / 0 from the keyboard; "Edit" (box + pen, then into the composer
// for the next message), "Copy" where the browser allows it, "Download", "Open in new tab". Esc or a click beside the picture
// closes it (not while zoomed).
import { Suspense, useEffect, useLayoutEffect, useRef, useState, type Ref } from "react";
import { createPortal } from "react-dom";
import { imageURL } from "../../lib/api";
import { fetchWithAuth, isHubApiURL, openHubFileInNewTab, useSignedURL } from "../../lib/url-sign";
import { useCloseOnBack } from "../../lib/back-close";
import { addQuote, getQuotes, sendDraft, type DraftImage } from "../../lib/drafts";
import { safeWebURL } from "../../lib/format";
import { isSameOriginBlobURL, MEDIA_CTRL_CHARS, safeApiPath } from "../../lib/safe-media-url";
import type { EditedImage } from "../../lib/image-edit";
import { clampView, doubleTapView, fingers, fitRect, IDENTITY, isZoomed, panView, wheelFactor, zoomAt, type Point, type Rect, type Size, type View } from "../../lib/image-zoom";
import type { Item } from "../../lib/types";
import { cx, EASE, Spinner, toast } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import { NARROW, useMedia } from "../../ui/media-query";
import { useModalFocus } from "../../ui/overlay";
import { lazyPage } from "../../lib/lazy-page";
import type { QuoteComment } from "../../lib/comments";
import type { CommentBarAnchor } from "./CommentBar";
import { CommentBarOverlay } from "./CommentBarOverlay";
import { useChatActions } from "./chat-actions";
import { t } from "../../i18n";

// Drawn only while an image is edited. Opening a viewer that offers Edit starts the fetch, so the editor is normally
// ready without putting it on every cold app's idle tier. A failed preload is retried by the editor's first render.
const ImageEditor = lazyPage(() => import("./ImageEditor").then((m) => m.ImageEditor));

export interface ViewerImage {
  id: string;
  src: string;
  mime?: string;
  /** The original reference in a reply, separate from the authenticated URL used to display it. */
  image?: QuoteComment["image"];
  /** What it is (a file's name, "Screenshot · MacBook"): on top, beside n / m. */
  label?: string;
  /** The name "Download" saves it under. */
  name?: string;
  /** A raster preview for a format the browser may be unable to display. Download still saves the original. */
  previewFallback?: string;
}

/** A button of the viewer's bottom bar for the picture shown ("Copy path", "Open in Files"). */
export interface ViewerAction {
  key: string;
  icon: IconName;
  label: string;
  run: () => void;
}

// Only non-scriptable raster image MIME types may become top-level same-origin blob: documents.
const SAFE_RASTER_IMAGE_MIME = /^image\/(?:png|jpeg|jpg|gif|webp|avif|bmp|x-icon|vnd\.microsoft\.icon)$/i;
const SAFE_DATA_IMAGE_MIME = /^image\/[a-z0-9.+-]+$/i;

function normalizeRasterMime(raw: string): string | undefined {
  const mime = raw.split(";", 1)[0].trim().toLowerCase();
  if (!SAFE_RASTER_IMAGE_MIME.test(mime)) return undefined;
  return mime === "image/jpg" ? "image/jpeg" : mime;
}

function safeDataImageMime(raw: string): string | undefined {
  if (!raw || MEDIA_CTRL_CHARS.test(raw)) return undefined;
  const m = /^data:([^,]+),/i.exec(raw);
  return m ? normalizeRasterMime(m[1]) : undefined;
}

function viewerImage(item: Item, mid: string, sid: string): ViewerImage {
  const mime = item.image?.mime?.split(";", 1)[0].trim() ?? "";
  const src = item.image?.data && SAFE_DATA_IMAGE_MIME.test(mime) ? `data:${mime};base64,${item.image.data}` : imageURL(mid, sid, item.id);
  return { id: item.id, src, mime: item.image?.mime };
}

/** The viewer for a picture in the chat: the whole conversation's images when it is among them, else just this one. */
export function ChatImageViewer({ item, mid, sid, onClose }: { item: Item; mid: string; sid: string; onClose: () => void }) {
  const chat = useChatActions();
  const [{ images, index }] = useState(() => {
    const all = (chat?.images() ?? []).filter((i) => i.kind === "image");
    const at = all.findIndex((i) => i.id === item.id);
    return at >= 0 ? { images: all.map((i) => viewerImage(i, mid, sid)), index: at } : { images: [viewerImage(item, mid, sid)], index: 0 };
  });
  const attach = chat?.canCompose
    ? (img: DraftImage, edited?: EditedImage) => {
        if (!sendDraft(chat.draftKey, { type: "image", image: img, edited })) {
          toast(t("chat-imageviewer.no_composer"), "error");
          return false;
        }
        toast(t("chat-imageviewer.attached"), "ok");
        return true;
      }
    : undefined;
  return <ImageViewer images={images} start={index} onClose={onClose} attach={attach} />;
}

const canCopyImage = () => typeof window !== "undefined" && window.isSecureContext && "ClipboardItem" in window && Boolean(navigator.clipboard?.write);

export function ImageViewer({
  images,
  start,
  onClose,
  attach,
  actions,
  openInFiles,
}: {
  images: ViewerImage[];
  start: number;
  onClose: () => void;
  /** Where an edited picture goes (the chat's composer), with its source, edits and history to carry on from there;
   *  none hides "Edit". True when it was taken. */
  attach?: (img: DraftImage, edited?: EditedImage) => boolean;
  /** More buttons for the picture at `index`, after "Download". */
  actions?: (index: number) => ViewerAction[];
  /** Opens the current picture's file after closing the viewer. */
  openInFiles?: (index: number) => void;
}) {
  const [index, setIndex] = useState(() => Math.min(Math.max(start, 0), images.length - 1));
  const [view, setView] = useState<View>(IDENTITY);
  const [editing, setEditing] = useState(false);
  useEffect(() => {
    if (attach) void ImageEditor.preload().catch(() => {});
  }, [attach]);
  const [loadIssue, setLoadIssue] = useState<Record<string, "fallback" | "failed">>({});
  const chat = useChatActions();
  const [note, setNote] = useState<{ image: NonNullable<ViewerImage["image"]>; draftKey: string; number: number; anchor: CommentBarAnchor } | null>(null);
  const noteButton = useRef<HTMLButtonElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const swipe = useRef<{ x: number; y: number } | null>(null);
  const cur = images[index];
  const usingFallback = loadIssue[cur.id] === "fallback";
  const failed = loadIssue[cur.id] === "failed";
  const previewSrc = (usingFallback && cur.previewFallback) || cur.src;
  const signedPreviewSrc = useSignedURL(previewSrc);
  const many = images.length > 1;
  // Back (a phone's back gesture) closes the viewer, not the chat under it
  const narrow = useMedia(NARROW);
  const [backStep, setBackStep] = useState(0);
  useCloseOnBack(true, () => {
    if (!note) return onClose();
    setNote(null);
    setBackStep((step) => step + 1);
  }, narrow, backStep);
  const wasWriting = useRef(false);
  useLayoutEffect(() => {
    if (wasWriting.current && !note) noteButton.current?.focus({ preventScroll: true });
    wasWriting.current = Boolean(note);
  }, [note]);
  // fitted like the app's viewer (scaled to fit, small pictures too): the picture's own size and the room it has
  const area = useRef<HTMLDivElement>(null);
  const [natural, setNatural] = useState<{ width: number; height: number } | null>(null);
  const picture = useRef<HTMLImageElement>(null);
  // another picture starts with no size known, at 1×, in the render that shows it: an effect would come after a frame
  // drawn at the last picture's size, or after this one's load and wipe it (a first open, from the lazy chunk, #11511)
  const [shownId, setShownId] = useState(cur.id);
  if (shownId !== cur.id) {
    setShownId(cur.id);
    setNatural(null);
    setView(IDENTITY);
  }
  // one the browser already has (cached, a data: address) is complete before its load event: sized before it is drawn.
  // Any other is still coming: a spinner says so until its size is known, from the first frame (never for one complete).
  const [coming, setComing] = useState<string | null>(null);
  useLayoutEffect(() => {
    const el = picture.current;
    if (el?.complete && el.naturalWidth) setNatural({ width: el.naturalWidth, height: el.naturalHeight });
    else setComing(cur.id);
  }, [cur.id, signedPreviewSrc]);
  // room: the content box the picture fits in, where it starts (the padding) and the whole area a zoomed one may fill
  const [room, setRoom] = useState<{ width: number; height: number; left: number; top: number; outerWidth: number; outerHeight: number } | null>(null);
  useLayoutEffect(() => {
    const el = area.current;
    if (!el) return;
    const measure = () => {
      const cs = getComputedStyle(el);
      const left = parseFloat(cs.paddingLeft) || 0,
        top = parseFloat(cs.paddingTop) || 0;
      setRoom({ width: el.clientWidth - left - (parseFloat(cs.paddingRight) || 0), height: el.clientHeight - top - (parseFloat(cs.paddingBottom) || 0), left, top, outerWidth: el.clientWidth, outerHeight: el.clientHeight });
    };
    // once before the first paint (the observer's first call comes after it), then on every resize
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const fitted = natural && room ? fitRect(natural, room) : null;
  // the fitted picture in the area's coordinates, which the zoom works in (lib/image-zoom.ts)
  const fit = fitted && room && fitted.width > 0 ? { ...fitted, x: fitted.x + room.left, y: fitted.y + room.top } : null;
  const whole = room ? { width: room.outerWidth, height: room.outerHeight } : null;
  // held to the current size: a resize (or a rotated phone) never leaves the picture off an edge
  const shown = fit && whole ? clampView(view, fit, whole) : IDENTITY;
  const zoomed = isZoomed(shown);
  const viewRef = useRef(shown);
  viewRef.current = shown;
  // for the event handlers: the latest layout, not the one of the render that bound them
  const geo = useRef({ fit, whole, natural });
  geo.current = { fit, whole, natural };
  /** A change to the view from the current one (several events can land before a render). */
  const update = (f: (v: View, fit: Rect, whole: Size) => View) => {
    const { fit, whole } = geo.current;
    if (fit && whole) setView((v) => f(clampView(v, fit, whole), fit, whole));
  };
  // pointers on the area: one drags a zoomed picture (or swipes at 1×), two pinch
  const pointers = useRef(new Map<number, Point>());
  const gesture = useRef<{ moved: boolean; last?: Point; pinch?: { dist: number; mid: Point; base: View }; type: string }>({ moved: false, type: "mouse" });
  const lastTap = useRef<{ t: number; x: number; y: number } | null>(null);
  const [dragging, setDragging] = useState(false);

  const go = (d: number) => {
    setView(IDENTITY);
    setIndex((i) => Math.min(Math.max(i + d, 0), images.length - 1));
  };
  /** A zoom step from the keyboard, at the area's middle; 0 is back to fit. */
  const zoomBy = (factor: number) => update((v, fit, whole) => (factor === 0 ? IDENTITY : zoomAt(v, factor, { x: whole.width / 2, y: whole.height / 2 }, fit, whole)));
  const local = (e: { clientX: number; clientY: number }): Point => {
    const r = area.current!.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  };
  /** Where a double click / tap zooms: the picture, or anywhere once zoomed; never a button (← / →) on top. */
  const zoomTarget = (target: EventTarget, current: EventTarget) =>
    !(target instanceof Element && target.closest("button")) && (target !== current || isZoomed(viewRef.current));

  // the wheel and a trackpad pinch (ctrl + wheel) zoom at the pointer; React's wheel listener is passive, so it can
  // not keep the page itself from zooming
  useEffect(() => {
    const el = area.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      if (!geo.current.fit) return;
      e.preventDefault();
      const p = local(e),
        factor = wheelFactor(e);
      update((v, fit, whole) => zoomAt(v, factor, p, fit, whole));
    };
    el.addEventListener("wheel", wheel, { passive: false });
    return () => el.removeEventListener("wheel", wheel);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (editing || note) return;
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      } else if (e.key === "ArrowLeft") go(-1);
      else if (e.key === "ArrowRight") go(1);
      else if ((e.key === "+" || e.key === "=") && !e.metaKey && !e.ctrlKey) zoomBy(1.5);
      else if (e.key === "-" && !e.metaKey && !e.ctrlKey) zoomBy(1 / 1.5);
      else if (e.key === "0" && !e.metaKey && !e.ctrlKey) zoomBy(0);
    };
    // capture: before the chat's own Esc (interrupt) and any menu
    addEventListener("keydown", key, true);
    return () => removeEventListener("keydown", key, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [editing, note, images.length, onClose]);

  // focus in, Tab kept in, back to what opened it on close; the editor on top (portaled beside the viewer) has its own
  useModalFocus(box);

  const copy = async () => {
    try {
      const blob = await (await fetchWithAuth(previewSrc)).blob();
      // the clipboard takes PNG everywhere; other types are converted first
      const png = blob.type === "image/png" ? blob : await toPNG(blob);
      await navigator.clipboard.write([new ClipboardItem({ "image/png": png })]);
      toast(t("chat-imageviewer.copied"), "ok");
    } catch {
      toast(t("chat-imageviewer.copy_failed"), "error");
    }
  };

  const download = async () => {
    try {
      const response = await fetchWithAuth(cur.src);
      if (!response.ok) throw new Error(`Image download failed: HTTP ${response.status}`);
      const blob = await response.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = cur.name || `image-${index + 1}.${(blob.type.split("/")[1] || "png").replace("jpeg", "jpg")}`;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch {
      toast(t("chat-imageviewer.download_failed"), "error");
    }
  };

  // the original in a new tab; browsers refuse to open a data: address at the top level, so safe raster data:
  // images go as a blob with a validated non-scriptable MIME (never SVG/HTML as a same-origin blob: document).
  const openOriginal = async () => {
    const raw = cur.src.trim();
    if (!raw || MEDIA_CTRL_CHARS.test(raw)) return;
    if (/^data:/i.test(raw)) {
      const mime = safeDataImageMime(raw);
      if (!mime) return;
      try {
        const res = await fetch(raw);
        if (!res.ok) return;
        const blob = await res.blob();
        const safeType = blob.type.trim() ? normalizeRasterMime(blob.type) : mime;
        if (!safeType) return;
        const url = URL.createObjectURL(new Blob([blob], { type: safeType }));
        window.open(url, "_blank", "noopener,noreferrer");
        setTimeout(() => URL.revokeObjectURL(url), 60_000);
      } catch {
        // Ignore unreadable embedded image sources.
      }
      return;
    }
    if (/^blob:/i.test(raw)) {
      if (!isSameOriginBlobURL(raw)) return;
      try {
        const res = await fetch(raw);
        if (!res.ok) return;
        const blob = await res.blob();
        const safeType = normalizeRasterMime(blob.type);
        if (!safeType) return;
        const url = URL.createObjectURL(new Blob([blob], { type: safeType }));
        window.open(url, "_blank", "noopener,noreferrer");
        setTimeout(() => URL.revokeObjectURL(url), 60_000);
      } catch {
        // Ignore unreadable blob image sources.
      }
      return;
    }
    const webTarget = safeWebURL(raw);
    if (webTarget) {
      window.open(webTarget, "_blank", "noopener,noreferrer");
      return;
    }
    const apiTarget = safeApiPath(raw);
    if (!apiTarget) return;
    openHubFileInNewTab(apiTarget, { name: cur.name });
  };

  // the bottom bar; more than three don't fit a phone with their words, so there they are icons
  const canComment = Boolean(chat?.canCompose && cur.image);
  const startNote = () => {
    if (!chat?.canCompose || !cur.image || !noteButton.current) return;
    const { left, right, top, bottom } = noteButton.current.getBoundingClientRect();
    const number = getQuotes(chat.draftKey).list.filter((q) => q.comment).length + 1;
    setNote({ image: cur.image, draftKey: chat.draftKey, number, anchor: { x: (left + right) / 2, top, bottom } });
  };
  const bar: (ViewerAction & { disabled?: boolean })[] = [
    ...(attach ? [{ key: "edit", icon: "pencil" as const, label: t("chat-imageviewer.edit"), run: () => setEditing(true), disabled: failed }] : []),
    ...(canCopyImage() ? [{ key: "copy", icon: "copy" as const, label: t("chat-imageviewer.copy"), run: () => void copy(), disabled: failed }] : []),
    { key: "download", icon: "download", label: t("chat-imageviewer.download"), run: () => void download(), disabled: failed },
    ...(canComment ? [{ key: "comment", icon: "chat" as const, label: t("chat-comments.comment_image"), run: startNote, disabled: failed }] : []),
    ...(actions?.(index) ?? []),
    ...(openInFiles ? [{ key: "open-in-files", icon: "folder" as const, label: t("chat-turnimages.open_in_files"), run: () => {
      onClose();
      openInFiles(index);
    } }] : []),
  ];

  return createPortal(
    <div
      ref={box}
      role="dialog"
      aria-modal="true"
      aria-label={[cur.label || t("chat-imageviewer.image"), many ? `${index + 1} / ${images.length}` : ""].filter(Boolean).join(" ")}
      tabIndex={-1}
      className="fixed inset-0 z-50 flex flex-col bg-black/90 text-white outline-none backdrop-blur-sm"
      style={{ animation: "fade-in 150ms ease-out both" }}
      // a click on the dark around the picture closes it, the bars' empty stretches included (the owner, 2026-12-02;
      // only the middle used to). Beside the picture not when that ended a drag, nor while it is zoomed (a click there
      // is the first half of the double click back to fit); never a double click's second click (← / → went away under
      // it on the last picture), nor while a note is written
      data-viewer-backdrop
      onClick={(e) => {
        const el = e.target as HTMLElement;
        if (el.dataset?.viewerBackdrop === undefined || e.detail >= 2 || note) return;
        if (el === area.current && (gesture.current.moved || zoomed)) return;
        onClose();
      }}
    >
      <div inert={Boolean(note)} data-viewer-backdrop className="flex h-14 shrink-0 items-center gap-2 px-3">
        <RoundButton icon="x" label={t("chat-imageviewer.close")} onClick={onClose} />
        <div data-viewer-backdrop className="flex-1" />
        {cur.label && <span className="selection-inverted min-w-0 truncate text-[13px] font-medium">{cur.label}</span>}
        {many && (
          <span className="selection-inverted shrink-0 rounded-full bg-white/15 px-3 py-1 text-[12.5px] font-medium tabular-nums whitespace-nowrap" aria-live="polite">
            {index + 1} / {images.length}
          </span>
        )}
        <div data-viewer-backdrop className="flex-1" />
        <RoundButton icon="external" label={t("chat-imageviewer.open_in_new_tab")} onClick={() => void openOriginal()} />
      </div>

      <div
        ref={area}
        inert={Boolean(note)}
        data-viewer-backdrop
        className="relative flex min-h-0 flex-1 items-center justify-center overflow-hidden px-4 sm:px-16"
        // the viewer takes every touch gesture: a pinch zooms the picture, not the page
        style={{ touchAction: "none" }}
        onDoubleClick={(e) => {
          // touch has its own double tap below; a browser that also sends dblclick would undo it
          if (gesture.current.type !== "mouse" || !zoomTarget(e.target, e.currentTarget)) return;
          const p = local(e);
          update((v, fit, whole) => doubleTapView(v, p, fit, whole, geo.current.natural));
        }}
        onPointerDown={(e) => {
          // a new first pointer starts a new gesture: nothing left over from a pointer that went up elsewhere
          if (e.isPrimary) pointers.current.clear();
          const p = local(e);
          pointers.current.set(e.pointerId, p);
          const ps = [...pointers.current.values()];
          if (ps.length === 1) {
            gesture.current = { moved: false, last: p, type: e.pointerType };
            if (!zoomed && e.pointerType !== "mouse") swipe.current = { x: e.clientX, y: e.clientY };
          } else if (ps.length === 2) {
            // a second finger: a pinch from here, never a swipe or a tap
            swipe.current = null;
            const { dist, mid } = fingers(ps[0], ps[1]);
            gesture.current = { moved: true, type: e.pointerType, pinch: { dist, mid, base: viewRef.current } };
            e.currentTarget.setPointerCapture(e.pointerId);
          }
        }}
        onPointerMove={(e) => {
          if (!pointers.current.has(e.pointerId)) return;
          const p = local(e);
          pointers.current.set(e.pointerId, p);
          const gs = gesture.current,
            ps = [...pointers.current.values()];
          if (gs.pinch && ps.length >= 2) {
            const { dist, mid } = fingers(ps[0], ps[1]),
              pinch = gs.pinch;
            if (pinch.dist <= 0) return;
            // from the view the pinch started with, so it does not drift however many moves arrive
            update((_, fit, whole) => panView(zoomAt(pinch.base, dist / pinch.dist, pinch.mid, fit, whole), mid.x - pinch.mid.x, mid.y - pinch.mid.y, fit, whole));
            return;
          }
          const last = gs.last ?? p;
          if (!gs.moved && Math.hypot(p.x - last.x, p.y - last.y) < 4) return; // a click, not yet a drag
          // capture only once it is a drag: a captured click would land on the area and close the viewer
          if (!gs.moved && zoomed) {
            e.currentTarget.setPointerCapture(e.pointerId);
            setDragging(true);
          }
          gs.moved = true;
          gs.last = p;
          if (zoomed) update((v, fit, whole) => panView(v, p.x - last.x, p.y - last.y, fit, whole));
        }}
        onPointerUp={(e) => {
          if (!pointers.current.delete(e.pointerId)) return;
          const gs = gesture.current;
          const rest = [...pointers.current.values()];
          if (gs.pinch) {
            // one finger left after a pinch drags from where it is, without a jump
            if (rest.length === 1) gesture.current = { moved: true, last: rest[0], type: gs.type };
            else if (rest.length === 0) gs.pinch = undefined;
            return;
          }
          setDragging(false);
          const s = swipe.current;
          swipe.current = null;
          if (s && !zoomed) {
            const dx = e.clientX - s.x,
              dy = e.clientY - s.y;
            if (Math.abs(dx) > 50 && Math.abs(dy) < 80) return go(dx < 0 ? 1 : -1);
          }
          // a touch double tap on the picture (or anywhere on a zoomed one): zoom in there, or back to fit
          if (gs.moved || e.pointerType === "mouse") return;
          const p = local(e),
            prev = lastTap.current;
          if (prev && e.timeStamp - prev.t < 300 && Math.hypot(p.x - prev.x, p.y - prev.y) < 30 && zoomTarget(e.target, e.currentTarget)) {
            lastTap.current = null;
            update((v, fit, whole) => doubleTapView(v, p, fit, whole, geo.current.natural));
          } else lastTap.current = { t: e.timeStamp, x: p.x, y: p.y };
        }}
        onPointerCancel={(e) => {
          pointers.current.delete(e.pointerId);
          swipe.current = null;
          setDragging(false);
          if (pointers.current.size === 0) gesture.current.pinch = undefined;
        }}
      >
        {failed ? (
          <span className="selection-inverted text-[13px] text-white/70">{t("chat-imageviewer.unreadable")}</span>
        ) : (!isHubApiURL(previewSrc) || signedPreviewSrc) ? (
          <img
            key={`${cur.id}:${usingFallback}`}
            ref={picture}
            src={signedPreviewSrc}
            alt=""
            draggable={false}
            onLoad={(e) => setNatural({ width: e.currentTarget.naturalWidth, height: e.currentTarget.naturalHeight })}
            onError={() => setLoadIssue((issues) => ({ ...issues, [cur.id]: !usingFallback && cur.previewFallback ? "fallback" : "failed" }))}
            title={zoomed ? t("chat-imageviewer.zoomed_hint") : t("chat-imageviewer.zoom_hint")}
            className={cx("select-none rounded-[8px] object-contain", fit ? "absolute max-w-none" : "max-h-full max-w-full", !zoomed && "shadow-overlay", zoomed ? (dragging ? "cursor-grabbing" : "cursor-grab") : "cursor-zoom-in")}
            // fitted at rest; zoomed with translate / scale (not transform, which the pop-in animation owns). Hidden until
            // its size is known (the spinner below meanwhile), so it is never drawn at its own size first: it pops in fitted.
            style={{
              ...(natural ? { animation: `pop-in 220ms ${EASE} both` } : { visibility: "hidden" }),
              ...(fit
                ? { left: fit.x, top: fit.y, width: fit.width, height: fit.height, transformOrigin: "0 0", translate: `${shown.x}px ${shown.y}px`, scale: `${shown.scale}` }
                : {}),
            }}
          />
        ) : null}
        {coming === cur.id && !natural && !failed && (
          <div role="status" className="pointer-events-none absolute inset-0 flex items-center justify-center">
            <Spinner size={20} />
            <span className="sr-only">{t("common.loading")}</span>
          </div>
        )}
        {many && !zoomed && (
          <>
            <SideButton side="left" disabled={index === 0} onClick={() => go(-1)} />
            <SideButton side="right" disabled={index === images.length - 1} onClick={() => go(1)} />
          </>
        )}
      </div>

      <div inert={Boolean(note)} data-dialog-footer data-viewer-backdrop className={cx("flex shrink-0 items-center justify-center gap-2 px-4 pt-2 pb-[max(12px,env(safe-area-inset-bottom))]", note && "invisible")}>
        {bar.map((b) => (
          <BarButton
            key={b.key}
            ref={b.key === "comment" ? noteButton : undefined}
            icon={b.icon}
            label={b.label}
            onClick={b.run}
            disabled={b.disabled}
            compact={b.key !== "open-in-files" && (bar.length > 3 || (bar.length === 3 && (Boolean(openInFiles) || (canComment && b.key !== "comment"))))}
          />
        ))}
      </div>

      {note && (
        <CommentBarOverlay
          portal={box.current}
          anchor={note.anchor}
          context={note.image.src}
          showContextOnDesktop
          number={note.number}
          ariaLabel={t("chat-comments.note_label", { n: note.number })}
          autoFocus
          captureEscape
          onCancel={() => setNote(null)}
          onSave={(body) => {
            addQuote(note.draftKey, { text: note.image.src, comment: { body, image: note.image } }, false);
            setNote(null);
            toast(t("chat-comments.added", { n: note.number }), "ok");
          }}
        />
      )}
      {editing && attach && (
        <Suspense
          fallback={
            <div role="status" data-editor-loading className="pointer-events-none absolute inset-0 z-10 flex items-center justify-center">
              <Spinner size={20} />
              <span className="sr-only">{t("common.loading")}</span>
            </div>
          }
        >
          <ImageEditor
            src={cur.src}
            doneTitle={t("chat-imageviewer.add_to_composer")}
            onCancel={() => setEditing(false)}
            onDone={(img, state) => {
              setEditing(false);
              if (attach(img, { source: cur.src, ...state })) onClose();
            }}
          />
        </Suspense>
      )}
    </div>,
    document.body,
  );
}

async function toPNG(blob: Blob): Promise<Blob> {
  const canvas = document.createElement("canvas");
  const bitmap = await createImageBitmap(blob);
  try {
    canvas.width = bitmap.width;
    canvas.height = bitmap.height;
    canvas.getContext("2d")!.drawImage(bitmap, 0, 0);
  } finally {
    bitmap.close();
  }
  return new Promise((resolve, reject) => canvas.toBlob(png => png ? resolve(png) : reject(new Error("png")), "image/png"));
}

function RoundButton({ icon, label, onClick }: { icon: IconName; label: string; onClick: () => void }) {
  return (
    <button type="button" aria-label={label} title={label} onClick={onClick} className="touch-hit flex size-9 shrink-0 items-center justify-center rounded-full bg-white/15 transition-colors hover:bg-white/25">
      <Icon name={icon} size={15} />
    </button>
  );
}

function SideButton({ side, disabled, onClick }: { side: "left" | "right"; disabled: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      aria-label={side === "left" ? t("chat-imageviewer.previous") : t("chat-imageviewer.next")}
      title={side === "left" ? t("chat-imageviewer.previous") : t("chat-imageviewer.next")}
      disabled={disabled}
      onClick={onClick}
      className={cx(
        "absolute top-1/2 hidden size-10 -translate-y-1/2 items-center justify-center rounded-full bg-white/15 transition-[background-color,opacity] hover:bg-white/25 disabled:pointer-events-none disabled:opacity-0 sm:flex",
        side === "left" ? "left-3" : "right-3",
      )}
    >
      <Icon name={side === "left" ? "chevronLeft" : "chevronRight"} size={18} stroke={2.2} />
    </button>
  );
}

/** `compact`: just its icon on a phone (its words for screen readers and as its tooltip). */
function BarButton({ ref, icon, label, onClick, disabled, compact }: { ref?: Ref<HTMLButtonElement>; icon: IconName; label: string; onClick: () => void; disabled?: boolean; compact?: boolean }) {
  return (
    <button
      type="button"
      onClick={onClick}
      ref={ref}
      disabled={disabled}
      title={compact ? label : undefined}
      className={cx(
        "selection-inverted touch-hit flex h-9 items-center gap-1.5 rounded-full bg-white/15 px-4 text-[13px] font-medium whitespace-nowrap transition-[background-color,transform] hover:bg-white/25 active:scale-[0.97] disabled:opacity-40",
        compact && "max-sm:size-11 max-sm:justify-center max-sm:px-0",
      )}
    >
      <Icon name={icon} size={14} />
      <span className={compact ? "max-sm:sr-only" : undefined}>{label}</span>
    </button>
  );
}
