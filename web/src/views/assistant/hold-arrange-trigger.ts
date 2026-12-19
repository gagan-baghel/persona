// Press and hold a conversation row to move it (the owner, 2026-12-02; Arrange chats' mode and its menu entry went with
// it). This first-screen part only notices a press on a list's rows (`data-arrange-row` on each, the handler on the
// list); the hold, the drag, the drop and their look load with ./hold-arrange, fetched when a pointer comes over the list.
// A mouse or a pen only: a finger's long press keeps opening the row's menu, whose Move up / Move down do the same.
import type { Session } from "../../lib/types";

type HoldArrange = typeof import("./hold-arrange");
let loaded: HoldArrange | undefined;
const load = () => import("./hold-arrange").then((m) => (loaded = m));

/** A pointer over the list: fetch the drag ahead of the press. */
export function preloadHoldArrange() {
  if (!loaded) void load().catch(() => {});
}

/** The list's pointerdown: arms the hold on the row pressed. `rows` gives the order the list is drawn from; `prepareGroup`
 *  binds a cross-group drop to this press, before the list or the login can change. */
export function holdArrangeDown(e: React.PointerEvent<HTMLElement>, rows: () => readonly Session[], prepareGroup?: (id: string) => ((group: string) => void) | undefined) {
  if (e.button !== 0 || (e.pointerType !== "mouse" && e.pointerType !== "pen") || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
  const row = (e.target as Element).closest<HTMLElement>("[data-arrange-row]");
  if (!row || !e.currentTarget.contains(row)) return;
  // the drag comes with the pointer over the list (preloadHoldArrange): a press before it is in stays a press
  if (loaded) loaded.armHold(e.currentTarget, row, e.nativeEvent, rows, prepareGroup?.(row.dataset.arrangeRow!));
  else preloadHoldArrange();
}
