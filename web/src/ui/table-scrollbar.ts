// A wide Markdown table's horizontal scrollbar, pinned to the bottom of the chat (#30164).
//
// A table wider than the column scrolls sideways in its own box, and its scrollbar sits on its bottom edge. Reading
// the middle of a long table, that edge is below the chat's visible area: a mouse user had to scroll down to it, drag,
// and scroll back up. While a wide table crosses the chat's bottom edge, a second bar sits on that edge under the
// table's columns, synced both ways with the table. When the table's own bar comes into view the second one goes, so
// there are never two.
//
// Nothing is read per scroll. An IntersectionObserver whose root is the chat's bottom edge (the chat's box with its top
// moved down its whole height) says when a table starts or stops crossing that edge, and only a table that overflows is
// watched (TableBlock tells from its ResizeObserver's report, after layout). Only the table crossing the edge can have
// the bar, and one chat shows one bar even so (a table in another table's cell crosses with it). A crossing shorter
// than PIN_DELAY shows nothing: a streaming table growing past the edge before the chat follows it, a jump gliding by.
//
// The bar is the browser's own scrollbar (drawn to show without a scroll first: table-scrollbar.css, which loads with
// this file so the first screen does not carry it) on an empty box as wide as the table that scrolls as far, so a
// drag, a click on the track and a sideways wheel work as on the table. It is for a mouse or a trackpad (a fine
// pointer); a touch screen swipes the table itself. It is a pointer aid: hidden from screen readers, out of the tab
// order and never taking the focus (the composer keeps it); the table keeps its keyboard scrolling. It sits in the
// chat's scroll box after the messages, on a sticky line of no height: a wheel or a swipe over it still scrolls the
// chat, the floating pills stay over it, and a copy, a share image or an export of a message never contains it.
//
// That line goes into the chat once, when a table there is first found wide, and is then only shown and hidden: a
// child added to or taken from the chat's box changes its last child, and the browser restyles every message under it,
// a frame or more in a long chat, which the bar coming or going mid-scroll cost each time.

import "./table-scrollbar.css";

const SCROLL_BOXES = "[data-chat-scroll],[data-fold-scroll],[data-scroll-box]";

/** How long a table crosses the chat's bottom edge before its bar shows, in ms. */
export const PIN_DELAY = 120;

/** A chat's bar, on its line, and the function that hides it for the table it shows for. */
interface Rail {
  line: HTMLDivElement;
  bar: HTMLDivElement;
  run: HTMLDivElement;
  hide?: () => void;
}

const rails = new WeakMap<Element, Rail>();

/** The chat's bar, put in after the messages the first time, hidden. */
function rail(chat: Element): Rail {
  const had = rails.get(chat);
  if (had?.line.isConnected) return had;
  const line = document.createElement("div");
  line.className = "sticky bottom-0 h-0";
  line.hidden = true;
  const bar = document.createElement("div");
  bar.dataset.tableScrollbar = "";
  bar.className = "absolute bottom-0 h-3 overflow-x-auto";
  bar.setAttribute("aria-hidden", "true");
  bar.tabIndex = -1;
  // a press keeps the focus where it is (the composer), as a press on the table's own scrollbar does
  bar.addEventListener("mousedown", (e) => e.preventDefault());
  const run = document.createElement("div");
  run.className = "h-px";
  bar.append(run);
  line.append(bar);
  chat.append(line);
  const made = { line, bar, run };
  rails.set(chat, made);
  return made;
}

export interface TableScrollbarPin {
  /** The table's ResizeObserver report: whether it overflows now. A shown bar is placed again. */
  update(wide: boolean): void;
  stop(): void;
}

/** The first background color behind an element that is not see-through, read as a bar shows. */
function backdrop(from: Element): string {
  for (let el: Element | null = from; el; el = el.parentElement) {
    const color = getComputedStyle(el).backgroundColor;
    if (color && color !== "transparent" && !/^rgba\(.*,\s*0\)$|\/\s*0\)$/.test(color)) return color;
  }
  return "";
}

/** Watches a table in a chat; undefined for a table elsewhere (a document, a card's own scroll box, a fold) or under a touch screen. */
export function pinTableScrollbar(table: HTMLTableElement): TableScrollbarPin | undefined {
  const chat = table.parentElement?.closest(SCROLL_BOXES);
  if (!chat?.hasAttribute("data-chat-scroll") || typeof IntersectionObserver === "undefined") return undefined;
  // a touch screen swipes the table itself, and draws scrollbars only while they scroll
  if (!globalThis.matchMedia?.("(pointer: fine)").matches) return undefined;
  let watch: IntersectionObserver | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  /** The chat's bar while it shows for this table. */
  let held: Rail | undefined;
  let resize: ResizeObserver | undefined;

  const follow = () => {
    if (held && Math.abs(held.bar.scrollLeft - table.scrollLeft) >= 1) held.bar.scrollLeft = table.scrollLeft;
  };
  const drive = () => {
    if (held && Math.abs(table.scrollLeft - held.bar.scrollLeft) >= 1) table.scrollLeft = held.bar.scrollLeft;
  };
  // Under the table's columns: from its left edge, as wide as its scrollport, scrolling as far as it does.
  const place = () => {
    if (!held) return;
    const left = table.getBoundingClientRect().left + table.clientLeft - held.line.getBoundingClientRect().left;
    held.bar.style.left = `${left}px`;
    held.bar.style.width = `${table.clientWidth}px`;
    held.run.style.width = `${table.scrollWidth}px`;
    follow();
  };
  const hide = () => {
    clearTimeout(timer);
    if (!held) return;
    table.removeEventListener("scroll", follow);
    held.bar.removeEventListener("scroll", drive);
    resize?.disconnect();
    if (held.hide === hide) {
      held.line.hidden = true;
      held.hide = undefined;
    }
    held = resize = undefined;
  };
  const show = () => {
    if (held) return;
    const r = rail(chat);
    r.hide?.();
    r.hide = hide;
    held = r;
    // the band under the thumb hides the cut-off row under it, in the color the chat sits on (a page, a panel, a dialog)
    r.bar.style.backgroundColor = backdrop(chat);
    r.line.hidden = false;
    place();
    table.addEventListener("scroll", follow, { passive: true });
    r.bar.addEventListener("scroll", drive, { passive: true });
    // the column is centered in the chat: a wider or narrower chat moves the table without resizing it
    if (typeof ResizeObserver !== "undefined") {
      resize = new ResizeObserver(place);
      resize.observe(chat);
    }
  };
  const cross: IntersectionObserverCallback = (entries) => {
    clearTimeout(timer);
    if (!entries[entries.length - 1]?.isIntersecting) hide();
    else if (!held) timer = setTimeout(show, PIN_DELAY);
  };
  const stop = () => {
    watch?.disconnect();
    watch = undefined;
    hide();
  };
  return {
    update(wide) {
      if (!wide) return stop();
      if (!watch) {
        rail(chat);
        watch = new IntersectionObserver(cross, { root: chat, rootMargin: "-100% 0px 0px 0px" });
        watch.observe(table);
      }
      place();
    },
    stop,
  };
}
