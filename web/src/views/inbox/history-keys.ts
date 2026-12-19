// Walking the History list with the keyboard (#23907): ↑ / ↓ move between rows, Enter opens the record (the row is a
// button, so that is the browser's own doing) and Esc closes the details through the shared escape stack.
//
// Only the "which row is next" part lives here, as a plain function over the row buttons the list drew, so the list's
// own test can walk a list without a browser. Todos walks its rows in TodoListScroller.tsx with j / k and sync-on-move
// besides; whether both can share one helper is a question for a reuse pass with a third list in hand.

/** Every row the keyboard stops at: a record's row, and a merged scheduled-task row (its runs are rows once open). */
export const ROW_BUTTON = "[data-history-row-button]";

/** The row ↑ / ↓ moves to, or undefined when there is none: neither end wraps, and from outside the list the first
 *  row (↓) or the last (↑) takes it. */
export function nextRow<T>(rows: readonly T[], from: T | null | undefined, key: "ArrowDown" | "ArrowUp"): T | undefined {
  if (rows.length === 0) return undefined;
  const at = from ? rows.indexOf(from) : -1;
  if (at < 0) return key === "ArrowDown" ? rows[0] : rows[rows.length - 1];
  const to = key === "ArrowDown" ? at + 1 : at - 1;
  return to >= 0 && to < rows.length ? rows[to] : undefined;
}
