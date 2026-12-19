// Native scrollbar presentation only: never cancel scrolling or replace the browser's thumb/keyboard behavior.
import { useEffect } from "react";

export const CHAT_SCROLLBAR = { idleMs: 1000, edgeWidth: 12 } as const;

export function useChatScrollbar(scroller: HTMLDivElement | null) {
  useEffect(() => {
    if (!scroller || !globalThis.CSS?.supports?.("scrollbar-color", "transparent transparent")) return;
    let timer = 0;
    let dragging = false;
    const show = () => {
      clearTimeout(timer);
      if (scroller.dataset.scrollbarVisible !== "true") scroller.dataset.scrollbarVisible = "true";
    };
    // Only an active thumb drag can pin the thumb. A pointer resting motionless on the edge after scrolling
    // stops never does, so the idle timer below is free to fade.
    const fade = () => {
      clearTimeout(timer);
      timer = window.setTimeout(() => {
        if (!dragging) delete scroller.dataset.scrollbarVisible;
      }, CHAT_SCROLLBAR.idleMs);
    };
    const scroll = () => { show(); fade(); };
    const atEdge = (event: MouseEvent) => {
      const bounds = scroller.getBoundingClientRect();
      const edge = Math.max(CHAT_SCROLLBAR.edgeWidth, scroller.offsetWidth - scroller.clientWidth);
      return event.clientX >= bounds.right - edge && event.clientX <= bounds.right
        && event.clientY >= bounds.top && event.clientY <= bounds.bottom;
    };
    // Actual pointer movement over the strip is activity: it reveals the thumb and re-arms the idle fade.
    // Movement over message text does nothing, so it can never postpone a pending fade. Mouse-only: touch and
    // pen visibility is driven entirely by scroll events, so a touch fling collapses on its last real scroll
    // and a press on the edge is never mistaken for a native thumb drag.
    const move = (event: MouseEvent) => {
      if (!atEdge(event)) return;
      show();
      fade();
    };
    const down = (event: MouseEvent) => {
      if (event.button === 0 && atEdge(event)) { dragging = true; show(); }
    };
    // The release is observed on the window: a native thumb drag can carry the pointer outside the scroller
    // and suppress movement events, but the up still lands here.
    const up = (event: MouseEvent) => {
      if (!dragging) return;
      dragging = false;
      move(event);
      fade();
    };
    const blur = () => { dragging = false; fade(); };
    scroller.dataset.chatScrollbar = "native";
    scroller.addEventListener("scroll", scroll, { passive: true });
    scroller.addEventListener("mousemove", move, { passive: true });
    scroller.addEventListener("mousedown", down, { passive: true });
    window.addEventListener("mouseup", up, { passive: true });
    window.addEventListener("blur", blur);
    return () => {
      clearTimeout(timer);
      scroller.removeEventListener("scroll", scroll);
      scroller.removeEventListener("mousemove", move);
      scroller.removeEventListener("mousedown", down);
      window.removeEventListener("mouseup", up);
      window.removeEventListener("blur", blur);
      delete scroller.dataset.chatScrollbar;
      delete scroller.dataset.scrollbarVisible;
    };
  }, [scroller]);
}
