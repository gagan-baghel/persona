// What the sidebar's Agents block draws now, top to bottom (#28723), for Forward to (lib/forward-targets.ts), which lists
// the Agents in that order and under those headings, so a chat is where the sidebar has taught the user to look for it.
// The block's rows note themselves as they are drawn (`orderedReg` wraps the `reg` every row already calls), and each
// top-level group of the block puts a mark where it starts (views/SidebarOrderMark.tsx) with its heading and every Agent
// it holds. So the order is the one on the page, whatever the grouping, the sort, a filter or the order held still while
// the pointer is over the list; and a folded group's Agents, or a long group's not drawn now, keep their group: after its
// drawn rows, in the group's own order. A row belongs to the last mark above it; rows above every mark make a group with
// no heading.
//
// It is read when asked, from where the elements are on the page now. When the block goes (a phone's drawer closes), the
// order it had is kept, read once as its marks go while its elements are still in the page (the block's own mark at its
// top goes with it, whatever it draws below); never drawn since the page opened, there is none (null) and Forward to
// orders the Agents by itself. Rows coming and going as a long list scrolls read nothing. Elements only: no React.

/** A group as the sidebar draws it: its heading ("" for none) and its Agents' `<machine>/<session>`, top to bottom. */
export interface SidebarGroupOrder {
  title: string;
  keys: string[];
}

type Mark = { title: string; keys: readonly string[] };

const marks = new Map<Element, Mark>();
const rows = new Map<Element, string>();
let kept: SidebarGroupOrder[] | null = null;
let keeping = false;

const before = (a: Element, b: Element) => (a === b ? 0 : a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1);

/** The groups of what is noted now, in the page's order. */
function read(): SidebarGroupOrder[] {
  const items: { el: Element; mark?: Mark; key?: string }[] = [];
  for (const [el, mark] of marks) if (el.isConnected) items.push({ el, mark });
  for (const [el, key] of rows) if (el.isConnected) items.push({ el, key });
  items.sort((a, b) => before(a.el, b.el));
  const out: { title: string; drawn: string[]; all: readonly string[] }[] = [];
  for (const it of items) {
    if (it.mark) out.push({ title: it.mark.title, drawn: [], all: it.mark.keys });
    else {
      if (!out.length) out.push({ title: "", drawn: [], all: [] });
      out[out.length - 1].drawn.push(it.key!);
    }
  }
  const seen = new Set<string>();
  const once = (keys: readonly string[]) => keys.filter((k) => !seen.has(k) && Boolean(seen.add(k)));
  return out.map((g) => ({ title: g.title, keys: [...once(g.drawn), ...once(g.all)] })).filter((g) => g.keys.length > 0);
}

/** Before a mark goes: the order as it is with it still in the page, once in a turn of the event loop however many go
 *  together (a block unmounting takes all its marks). */
function keep() {
  if (keeping) return;
  keeping = true;
  const now = read();
  if (now.length) kept = now;
  queueMicrotask(() => {
    keeping = false;
  });
}

/** The Agents block's order now: what it draws, or what it drew last when it is gone; null when never drawn. */
export function sidebarAgentsOrder(): SidebarGroupOrder[] | null {
  const now = marks.size || rows.size ? read() : [];
  if (now.length) kept = now;
  return now.length ? now : kept;
}

/** A group's mark (views/SidebarOrderMark.tsx): noted, its heading or Agents changed, or gone. */
export function noteMark(el: Element, title: string, keys: readonly string[]) {
  marks.set(el, { title, keys });
}
export function dropMark(el: Element) {
  if (!marks.has(el)) return;
  keep();
  marks.delete(el);
}

/** The ref callbacks of a block's rows (RegFn): each also notes the Agent its row shows (`s:<machine>/<session>`). */
export function orderedReg<F extends (k: string) => (el: HTMLElement | null) => void>(reg: F): F {
  return ((k: string) => {
    const inner = reg(k);
    if (!k.startsWith("s:")) return inner;
    const key = k.slice(2);
    let mine: HTMLElement | null = null;
    return (el: HTMLElement | null) => {
      inner(el);
      if (mine && mine !== el) rows.delete(mine);
      mine = el;
      if (el) rows.set(el, key);
    };
  }) as F;
}

/** Tests: nothing noted, nothing kept. */
export function resetSidebarOrder() {
  marks.clear();
  rows.clear();
  kept = null;
  keeping = false;
}
