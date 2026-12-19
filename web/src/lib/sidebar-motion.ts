// The wide-screen sidebar folding and unfolding in transforms (lib/sidebar-transition.ts loads it on the pointer's
// approach; docs/web/web.md "Panel motion"): the column keeps the narrower of its two widths while things move, so the
// page is laid out once (where an unfolding rests, where a folding starts); the full sidebar floats over the page and
// opens or closes as a wipe (its layer slid under the column's edge and its contents back by as much, so they stand
// still), the rail cross-fades with it or slides in and out from nothing, and the page's parts slide along.
import { drawnShift, followersOf, OPEN_EASE, type Follower } from "../ui/follow";
import { SIDEBAR_COLLAPSE_MS, SIDEBAR_EXPAND_MS, type SidebarMode } from "./sidebar-transition";

/** A sidebar motion in transforms (moveSidebar): what it runs, and the page's parts it moves. */
export type Moving = { anims: Animation[]; keep: Animation[]; followers: Follower[] };

const shiftX = (x: number) => `translateX(${x.toFixed(2)}px)`;

/**
 * Moves the sidebar from `from` to `to` in transforms, from wherever `prev` drew things; `done` once it rests, with
 * the page in its new layout. The full layer's and the rail's motions that end with the layer gone are kept (`keep`)
 * until React unmounts it, so no frame draws it back where it started.
 */
export function moveSidebar(o: {
  from: SidebarMode; to: SidebarMode;
  /** The unfolded width, and the column's at either end. */
  full: number; fromW: number; toW: number;
  /** The shell's gap where there is no sidebar (to or from hidden; else 0), and the rail's width. */
  gap: number; railW: number;
  shell: HTMLElement; column: HTMLElement; main: HTMLElement | null;
  fullLayer: HTMLElement | null; railLayer: HTMLElement | null;
  prev: Moving | null;
}, done: () => void): Moving {
  const { from, to, fromW, toW, shell, column, main, prev } = o;
  const full = o.fullLayer, rail = o.railLayer, W = o.full, SIDEBAR_RAIL_WIDTH = o.railW;
  const content = full?.firstElementChild instanceof HTMLElement ? full.firstElementChild : null;
  const parts = [full, content, rail, ...(prev?.followers.map((f) => f.el) ?? [])].filter((el): el is HTMLElement => Boolean(el));
  // where each is drawn now: a motion turned back starts there
  const at = new Map(parts.map((el) => [el, { x: drawnShift(el), o: Number(getComputedStyle(el).opacity) }]));
  for (const a of [...(prev?.anims ?? []), ...(prev?.keep ?? [])]) a.cancel();
  const setW = (w: number) => {
    column.style.width = `${w}px`;
    if (o.gap) shell.style.paddingLeft = `${(o.gap * (1 - Math.min(1, w / SIDEBAR_RAIL_WIDTH))).toFixed(2)}px`;
    else shell.style.removeProperty("padding-left");
  };
  const opening = toW > fromW;
  const moving: Moving = { anims: [], keep: [], followers: [] };
  const { anims, keep } = moving;
  // the sidebar's own timing, the same as before this part loads (sidebar-transition's frames: 240 / 220 ms on one
  // curve, DESIGN_SYSTEM.md 2.7; 280 / 240 read as slow, the owner 2026-12-02), not a side panel's 320 / 240
  const ms = opening ? SIDEBAR_EXPAND_MS : SIDEBAR_COLLAPSE_MS;
  const easing = OPEN_EASE; // cubic-bezier(0.22, 1, 0.36, 1), sidebar-transition's SIDEBAR_EASE, both ways
  const start = () => {
    // the page's parts that move: read with the column as it was, then as it will be
    setW(fromW);
    const followers = (moving.followers = main ? followersOf(main, () => setW(toW)) : []);
    // while things move the page keeps the wider of its two layouts, the column's contents over it
    setW(Math.min(fromW, toW));
    column.style.overflow = "visible";
    column.style.zIndex = "21";
    shell.dataset.sidebarAnimating = "1";
    const run = (list: Animation[], el: HTMLElement, frames: Keyframe[], o: KeyframeAnimationOptions = {}) =>
      list.push(el.animate(frames, { duration: ms, easing, fill: "forwards", ...o }));
    const drawnX = (el: HTMLElement, otherwise: number) => (at.has(el) && at.get(el)!.x[0] !== 0 ? at.get(el)!.x[0] : otherwise);
    /** Opacity from where it is drawn to `to`, between `start` and `end` of the motion (fractions). */
    const fade = (el: HTMLElement, to: number, start: number, end: number, list: Animation[]) => {
      const now = at.get(el)?.o ?? 1;
      list.push(el.animate([{ opacity: now }, { opacity: now, offset: start }, { opacity: to, offset: end }, { opacity: to }], { duration: ms, easing: "linear", fill: "forwards" }));
    };
    // the full sidebar: a wipe, its layer slid under the column's edge and its contents back by as much
    if (full && content && (from === "expanded" || to === "expanded")) {
      const closed = W - (to === "expanded" ? fromW : toW);
      if (to === "expanded") {
        run(anims, full, [{ transform: shiftX(drawnX(full, -closed)) }, { transform: "none" }]);
        run(anims, content, [{ transform: shiftX(drawnX(content, closed)) }, { transform: "none" }]);
      } else {
        run(keep, full, [{ transform: shiftX(drawnX(full, 0)) }, { transform: shiftX(-closed) }]);
        run(keep, content, [{ transform: shiftX(drawnX(content, 0)) }, { transform: shiftX(closed) }]);
        // onto the rail: it fades into the rail's icons at the end, rather than going at once
        if (to === "rail") fade(full, 0, 0.55, 1, keep);
      }
    }
    // the rail: over the opening sidebar it fades out at the start; from or to nothing it slides
    if (rail) {
      if (from === "rail" && to === "expanded") fade(rail, 0, 0, 0.35, keep);
      else if (from === "rail" && to === "hidden") run(keep, rail, [{ transform: shiftX(drawnX(rail, 0)) }, { transform: shiftX(-SIDEBAR_RAIL_WIDTH) }]);
      else if (to === "rail" && from === "hidden") run(anims, rail, [{ transform: shiftX(drawnX(rail, -SIDEBAR_RAIL_WIDTH)) }, { transform: "none" }]);
      else if (to === "rail" && (at.get(rail)?.o ?? 1) < 1) fade(rail, 1, 0, 1, anims);
    }
    for (const f of followers) {
      const was = at.get(f.el)?.x;
      // opening: the page keeps its layout and its parts go where the new one puts them; folding: the page has its new
      // layout and its parts come from where they were
      const [x, y] = was ?? (opening ? [0, 0] : [f.dx, f.dy]);
      run(anims, f.el, [{ transform: `translate(${x.toFixed(2)}px, ${y.toFixed(2)}px)` }, { transform: opening ? `translate(${-f.dx}px, ${-f.dy}px)` : "none" }]);
    }
    void Promise.all([...anims, ...keep].map((a) => a.finished)).then(() => {
      // the page takes its layout and its parts their places in one go; what goes keeps its last frame until unmounted
      const commit = () => {
        column.style.width = "";
        column.style.overflow = "";
        column.style.zIndex = "";
        shell.style.removeProperty("padding-left");
        delete shell.dataset.sidebarAnimating;
        for (const a of anims) a.cancel();
        done();
      };
      // no cross-fade here (ui/relayout.ts): its pictures of the column and of a page whose left edge moves were drawn
      // stretched five times and twice over (the owner, 2026-12-03); a chat column at most as wide as the page beside
      // a sidebar only slides, its lines keep their wrap
      commit();
    }, () => {});
  };
  start();
  return moving;
}

