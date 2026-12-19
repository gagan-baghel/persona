// A panel beside the page opening and closing smoothly however busy the page is (docs/web/web.md "Panel motion"; the
// owner, 2026-12-02). While it moves, the panel floats over the page instead of taking its room, so the page is not laid
// out again on any frame of it: the parts of the page that will move (or have moved) because of the panel slide along
// in transforms, and the page takes its new layout once, where the motion rests (open) or starts (close). Only
// transforms and opacity are animated (Web Animations, the compositor's: a long reply streaming in does not stall
// them), easing out without overshoot; a motion stopped halfway turns back from where it is drawn. What the panel shows is
// mounted and laid out before it moves (its first frame may take long, the motion never skips because of it).
//
// The page's moving parts are found, not marked: the outermost boxes of the page that keep their size but change
// place between the two layouts (a centered chat column, a header's trailing buttons). A box that changes size (a full-
// width scroller, a column that rewraps) is looked into instead, to a depth and a count; past them, it just takes its
// new layout where the page does.
import { canMove, CLOSE_EASE, drawnShift, followersOf, OPEN_EASE, PANEL_CLOSE_MS, PANEL_OPEN_MS, PANEL_WAIT_MS, type Follower } from "./follow";
import { relayout } from "./relayout";

export { canMove, drawnShift, followersOf, PANEL_CLOSE_MS, PANEL_OPEN_MS, PANEL_WAIT_MS, type Follower } from "./follow";

const shift = (x: number, y = 0) => `translate(${x.toFixed(2)}px, ${y.toFixed(2)}px)`;

export interface PanelMotionParts {
  /** The panel: in the page's flow at rest, floating over it while it moves. */
  panel: HTMLElement;
  /** The page beside it whose parts slide along (none: the panel moves over the page, as on a narrow screen). */
  page?: HTMLElement | null;
  /** The side it comes from. */
  side: "left" | "right";
  /** Takes the panel out of the page's flow (true: over it, the page laid out without its room) or puts it back;
   *  `keep` false: only to read the layout the other way, undone before anything is drawn. */
  float: (over: boolean, keep: boolean) => void;
  /** It is at rest in the page's flow already (a panel whose motion was turned off and on again while it stayed), not
   *  floating as a panel is mounted for its first frame: its first close takes it out of the flow first. */
  atRest?: boolean;
}

/**
 * A panel's motion: `open` after it was mounted floating (its first frame), `close` before it goes. Each turns back
 * a motion still running. Without Web Animations or with reduced motion, the panel just takes or leaves its place.
 */
export function panelMotion(parts: PanelMotionParts) {
  const { panel, side, float } = parts;
  let running: Animation[] = [];
  let followers: Follower[] = [];
  let floating = !parts.atRest;
  let turn = 0;

  // the panel's way off screen: its width and the gap to the window's edge
  const away = () => {
    const box = panel.getBoundingClientRect();
    const out = side === "right" ? innerWidth - box.left : box.right;
    return side === "right" ? out : -out;
  };
  /** Stops what moves, keeping each part where it is drawn; returns those places. */
  const halt = () => {
    const at = new Map<HTMLElement, [number, number]>();
    for (const el of [panel, ...followers.map((f) => f.el)]) at.set(el, drawnShift(el));
    for (const a of running) a.cancel();
    running = [];
    return at;
  };
  const run = (el: HTMLElement, from: string, to: string, ms: number, easing: string) =>
    running.push(el.animate([{ transform: from }, { transform: to }], { duration: ms, easing, fill: "forwards" }));
  /** Once all has moved: `then`, given what lets go of what moved, except `keep` (a panel that went keeps its last frame
   *  until it is unmounted: let go before, it is drawn back where it was for a frame). */
  const settle = (mine: number, then: (release: () => void) => void, keep?: Animation) => {
    const these = running;
    void Promise.all(these.map((a) => a.finished)).then(() => {
      if (mine !== turn) return;
      then(() => {
        for (const a of these) if (a !== keep) a.cancel();
        if (running === these) running = keep ? [keep] : [];
      });
    }, () => {});
  };
  const setFloat = (over: boolean) => {
    floating = over;
    float(over, true);
  };

  return {
    /** Opens: the panel comes in over the page, the page's parts slide to where they go, the page takes its layout.
     *  `ready`: what it shows is still coming (a part loaded on first use); it waits off screen for it, a while. */
    open(ready?: Promise<unknown>) {
      const mine = ++turn;
      if (!canMove(panel)) {
        setFloat(false);
        return;
      }
      const at = halt();
      const page = parts.page;
      // where the page's parts go: its layout with the panel's room taken, read and then undone
      followers = page && floating
        ? followersOf(page, () => float(false, false)).map((f) => ({ ...f, dx: -f.dx, dy: -f.dy }))
        : [];
      if (page && floating) float(true, false);
      const [px] = at.get(panel) ?? [0, 0];
      run(panel, shift(px || away()), "none", PANEL_OPEN_MS, OPEN_EASE);
      for (const f of followers) {
        const [x, y] = at.get(f.el) ?? [0, 0];
        run(f.el, shift(x, y), shift(f.dx, f.dy), PANEL_OPEN_MS, OPEN_EASE);
      }
      if (ready) {
        // drawn where it starts, held there until what it shows is in (its long first frame then comes before any
        // motion, never in the middle of one)
        const these = running;
        for (const a of these) a.pause();
        void Promise.race([ready, new Promise((done) => setTimeout(done, PANEL_WAIT_MS))]).then(() => {
          if (mine === turn) for (const a of these) a.play();
        });
      }
      // the page takes its layout as the parts are let go, cross-faded (its lines' new wrap fades in, ui/relayout.ts)
      settle(mine, (release) => relayout(page ?? null, [panel], () => {
        if (mine !== turn) return;
        setFloat(false);
        followers = [];
        release();
      }));
    },
    /** Closes: the page takes its layout without the panel at once, its parts slide back from where they were drawn,
     *  the panel goes; then `done`. */
    close(done: () => void) {
      const mine = ++turn;
      if (!canMove(panel)) {
        done();
        return;
      }
      const at = halt();
      const page = parts.page;
      const go = () => {
        if (mine !== turn) return;
        if (!wasFloating) {
          followers = page ? followersOf(page, () => setFloat(true)) : [];
          if (!page) setFloat(true);
        }
        for (const f of followers) {
          const [x, y] = at.get(f.el) ?? [f.dx, f.dy];
          run(f.el, shift(x, y), "none", PANEL_CLOSE_MS, CLOSE_EASE);
        }
        const [px] = at.get(panel) ?? [0, 0];
        run(panel, shift(px), shift(away()), PANEL_CLOSE_MS, CLOSE_EASE);
        const leave = running[running.length - 1];
        settle(mine, (release) => {
          followers = [];
          release();
          done();
        }, leave);
      };
      // at rest beside the page, the page takes its layout without it at the start, cross-faded; already over it (an
      // opening turned back), the page has that layout
      const wasFloating = floating;
      if (wasFloating) go();
      else relayout(page ?? null, [panel], go);
    },
    /** Ends any motion at once (the panel was unmounted, or went away some other way). */
    stop() {
      ++turn;
      for (const a of running) a.cancel();
      running = [];
      followers = [];
    },
  };
}

export type PanelMotion = ReturnType<typeof panelMotion>;
