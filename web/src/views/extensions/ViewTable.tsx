import { useState } from "react";
import type { UIItem, UITone } from "../../lib/extension-ui";
import { tableRows, toneOf } from "../../lib/extension-ui-presentation";
import type { TableCellStyle } from "../../lib/extension-wire";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { Badge } from "./ViewBody6";

type Sort = { column: number; direction: "ascending" | "descending" };

const CELL_INK: Record<UITone, string> = { neutral: "text-ink", positive: "text-green", caution: "text-orange", danger: "text-red" };

function nextSort(current: Sort | null, column: number): Sort | null {
  if (current?.column !== column) return { column, direction: "ascending" };
  return current.direction === "ascending" ? { column, direction: "descending" } : null;
}

/** Keep source coordinates through sorting so styles and row identity follow the cells. */
function displayRows(cells: string[][], sort: Sort | null) {
  const rows = cells.map((row, index) => ({ cells: row, index }));
  if (!sort) return rows;

  const keys = cells.map((row) => row[sort.column].trim());
  // Choose one comparison for the whole column so mixed values still have a consistent order.
  const numeric = keys.every((key) => !key || Number.isFinite(Number(key)));
  const direction = sort.direction === "ascending" ? 1 : -1;
  return rows.sort((a, b) => {
    const left = keys[a.index];
    const right = keys[b.index];
    // An empty cell stays after populated cells in either direction.
    if (!left || !right) return Number(!left) - Number(!right);
    return direction * (numeric ? Number(left) - Number(right) : left.localeCompare(right));
  });
}

/** Keep the column widths when a table is wider than its card by scrolling it sideways. */
export function ViewTable({ item, compact, readOnly }: { item: UIItem; compact?: boolean; readOnly?: boolean }) {
  const [sort, setSort] = useState<Sort | null>(null);
  const columns = (item.columns ?? []).slice(0, 8);
  const sortable = item.sortable === true && !readOnly;
  const activeSort = sortable && sort && sort.column < columns.length ? sort : null;
  const rows = displayRows(tableRows({ ...item, columns }), activeSort);
  const styles = new Map<string, TableCellStyle>();
  if (Array.isArray(item.cell_styles)) {
    for (const style of item.cell_styles.slice(0, 200)) {
      if (style && Number.isInteger(style.row) && Number.isInteger(style.col)) styles.set(`${style.row}:${style.col}`, style);
    }
  }
  const align = (i: number) => (columns[i]?.align === "end" ? "text-right" : "text-left");

  return (
    <div className={cx("px-4", compact ? "py-2" : "py-2.5")}>
      <div className="overflow-x-auto">
        <table className="w-full border-collapse text-tree-row">
          {item.caption && <caption className="pb-1.5 text-left text-submeta text-ink-3">{item.caption}</caption>}
          <thead>
            <tr>
              {columns.map((column, i) => {
                const direction = activeSort?.column === i ? activeSort.direction : undefined;
                return (
                  <th key={i} scope="col" aria-sort={direction} className={cx("border-b border-line px-2 font-medium whitespace-nowrap text-ink-3 first:pl-0 last:pr-0", !sortable && "py-1.5", align(i))}>
                    {sortable ? (
                      <button
                        type="button"
                        onClick={() => setSort((current) => nextSort(current, i))}
                        className={cx("flex w-full min-w-11 cursor-pointer items-center gap-1 rounded-control py-1.5 hover:text-ink focus-visible:outline-2 focus-visible:outline-accent pointer-coarse:min-h-11", columns[i].align === "end" && "justify-end", direction && "text-ink")}
                      >
                        {column.title}
                        <Icon name={direction === "ascending" ? "arrowUp" : direction === "descending" ? "arrowDown" : "unfold"} className="size-3 shrink-0" />
                      </button>
                    ) : column.title}
                  </th>
                );
              })}
            </tr>
          </thead>
          <tbody>
            {rows.map(({ cells, index }) => (
              <tr key={index} className="border-b border-line last:border-b-0">
                {cells.map((cell, i) => {
                  const style = styles.get(`${index}:${i}`);
                  const badge = style?.badge;
                  return (
                    <td key={i} className={cx("px-2 py-1.5 whitespace-nowrap tabular-nums select-text first:pl-0 last:pr-0", CELL_INK[toneOf(style?.tone)], align(i))}>
                      {cell}
                      {typeof badge?.text === "string" && badge.text && (
                        <span className={cell ? "ml-1.5" : undefined}>
                          <Badge badge={{
                            text: badge.text,
                            tone: typeof badge.tone === "string" ? badge.tone : undefined,
                            color: typeof badge.color === "string" ? badge.color : undefined,
                          }} />
                        </span>
                      )}
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
