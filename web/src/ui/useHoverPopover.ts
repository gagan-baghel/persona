// A chip whose card opens on a resting mouse pointer and closes once the pointer has left both, and which a click (a
// tap, Enter) pins open until a press or the focus goes outside them, or Escape, which hands the focus back to the chip.
// A card opened from the keyboard takes the focus (`byKeyboard`: the card focuses its first control as it mounts).
// The sent bubble's comments (views/chat/CommentCard.tsx SentCommentsChip) and the composer's pasted text
// (views/chat/ComposerOverlays.tsx) open their cards this way (the owner, 2026-12-02).
import { useCallback, useEffect, useRef, useState } from "react";

/** A pointer resting on the chip opens the card after this, and leaving the chip and the card closes it after this, so
 *  the pointer can cross the gap between them. */
export const HOVER_OPEN_MS = 120;
export const HOVER_CLOSE_MS = 160;

export function useHoverPopover(preload?: () => unknown) {
  const [open, setOpen] = useState<"hover" | "pinned" | null>(null);
  const [byKeyboard, setByKeyboard] = useState(false);
  const anchorRef = useRef<HTMLButtonElement>(null);
  const popRef = useRef<HTMLDivElement>(null);
  const timer = useRef(0);
  const dismiss = useRef<(() => void) | null>(null);
  const close = useCallback(() => {
    window.clearTimeout(timer.current);
    timer.current = 0;
    dismiss.current?.();
    dismiss.current = null;
    setOpen(null);
    setByKeyboard(false);
  }, []);
  useEffect(() => () => {
    window.clearTimeout(timer.current);
    dismiss.current?.();
  }, []);
  const inside = (target: EventTarget | null) =>
    target instanceof Node && Boolean(anchorRef.current?.contains(target) || popRef.current?.contains(target));
  const pin = (keyboard: boolean) => {
    window.clearTimeout(timer.current);
    timer.current = 0;
    dismiss.current?.();
    const onDown = (e: PointerEvent) => {
      if (!inside(e.target)) close();
    };
    const onFocus = (e: FocusEvent) => {
      if (!inside(e.target)) close();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      close();
      anchorRef.current?.focus({ preventScroll: true });
    };
    document.addEventListener("pointerdown", onDown, true);
    document.addEventListener("focusin", onFocus, true);
    window.addEventListener("keydown", onKey, true);
    dismiss.current = () => {
      document.removeEventListener("pointerdown", onDown, true);
      document.removeEventListener("focusin", onFocus, true);
      window.removeEventListener("keydown", onKey, true);
    };
    void preload?.();
    setByKeyboard(keyboard);
    setOpen("pinned");
  };
  return {
    open,
    byKeyboard,
    anchorRef,
    popRef,
    close,
    /** The chip's click: pins the card, or closes a pinned one. A click from the keyboard (`detail` 0) moves the focus in. */
    toggle: (e: React.MouseEvent) => (open === "pinned" ? close() : pin(e.detail === 0)),
    /** The chip's and the card's pointer entering: a mouse opens it after a rest, and stays on its way between them. */
    enter: (e: React.PointerEvent) => {
      if (e.pointerType !== "mouse") return;
      window.clearTimeout(timer.current);
      timer.current = 0;
      void preload?.();
      if (!open) timer.current = window.setTimeout(() => setOpen((o) => o ?? "hover"), HOVER_OPEN_MS);
    },
    /** The chip's and the card's pointer leaving: a card the pointer opened closes once it has left both. */
    leave: (e: React.PointerEvent) => {
      if (e.pointerType !== "mouse") return;
      window.clearTimeout(timer.current);
      timer.current = 0;
      if (open !== "pinned") timer.current = window.setTimeout(() => setOpen((o) => (o === "hover" ? null : o)), HOVER_CLOSE_MS);
    },
  };
}
