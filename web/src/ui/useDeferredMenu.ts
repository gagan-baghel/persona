// A click-open menu whose chunk may still be on its way: the eager trigger owns dismissal until the loaded Menu takes over.
// Escape, Tab, outside-click and narrow-screen Back therefore work from the first click, including before the first commit.
import { useEffect, useLayoutEffect, useRef } from "react";
import { openOverlay } from "../lib/back-close";
import { composing } from "../lib/send-history";
import { useMenu } from "./atoms";
import { NARROW_QUERY, useMedia } from "./overlay";

export function useDeferredMenu(ready: () => boolean) {
  const menu = useMenu();
  const narrow = useMedia(NARROW_QUERY);
  const dismissCleanup = useRef<(() => void) | null>(null);
  const backClose = useRef<(() => void) | undefined>(undefined);
  const close = () => {
    dismissCleanup.current?.();
    dismissCleanup.current = null;
    menu.close();
  };
  const armDismissal = (anchor: HTMLElement) => {
    dismissCleanup.current?.();
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const handBack = () => {
      const active = document.activeElement as HTMLElement | null;
      if (active && active !== document.body && !active.closest('[role="menu"]')) return;
      for (const el of [opener, anchor]) {
        if (!el?.isConnected) continue;
        el.focus({ preventScroll: true });
        if (document.activeElement === el) return;
      }
    };
    const onDown = (e: PointerEvent) => {
      const target = e.target;
      if (target instanceof Element && target.closest('[role="menu"]')) return;
      if (target instanceof Node && anchor.contains(target)) return;
      close();
    };
    const onKey = (e: KeyboardEvent) => {
      if (composing(e) || e.ctrlKey || e.metaKey || e.altKey) return;
      if (e.key === "Tab") {
        handBack();
        close();
        return;
      }
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      handBack();
      close();
    };
    document.addEventListener("pointerdown", onDown, true);
    window.addEventListener("keydown", onKey, true);
    backClose.current = narrow ? openOverlay(close) : undefined;
    dismissCleanup.current = () => {
      document.removeEventListener("pointerdown", onDown, true);
      window.removeEventListener("keydown", onKey, true);
      backClose.current?.();
      backClose.current = undefined;
    };
  };
  // A roster or page change can remove the trigger while its owner stays mounted. Do not leave an invisible pending
  // menu owning global keys or a narrow-screen Back entry after that commit.
  useLayoutEffect(() => {
    if (menu.anchor?.isConnected === false) close();
  });
  useEffect(() => {
    if (!menu.anchor) return;
    if (narrow && !ready() && !backClose.current) backClose.current = openOverlay(close);
    else if (!narrow) {
      backClose.current?.();
      backClose.current = undefined;
    }
  }, [narrow, menu.anchor, ready]);
  useEffect(() => () => dismissCleanup.current?.(), []);

  return {
    anchor: menu.anchor,
    close,
    open: (e: React.MouseEvent<HTMLElement>) => {
      if (menu.anchor) close();
      else {
        armDismissal(e.currentTarget);
        menu.open(e);
      }
    },
    /** Opens it at an element of the caller's choosing: another menu's button, once that menu has closed. */
    openAt: (el: HTMLElement | null) => {
      if (menu.anchor) close();
      if (!el) return;
      armDismissal(el);
      menu.openAt(el);
    },
    beforeBackClose: () => {
      backClose.current?.();
      backClose.current = undefined;
    },
  };
}
