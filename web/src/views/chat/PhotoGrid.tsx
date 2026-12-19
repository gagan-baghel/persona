// A message's pictures on your side of the chat, as one block that is always a tidy rectangle (the owner, 2026-12-02,
// plan A: thumbnails sized by their shape left rows of uneven heights, a hole under a short last row, and 25 pictures
// stood 1,248 px tall). One picture uses a box between 1:2 and 3:1, up to 320 px wide and 240 px tall, or a 200 px square
// while its shape is unknown. Two sit side by side, three in a row, four 2 × 2, five to nine in rows of three, the fuller rows
// first and each row as wide as the block (5 = 3 + 2); past nine, the ninth says "+N" and opens the viewer there, where
// all of them are. 3 px seams, the outer corners the bubble's; the block narrows with its column and keeps its shape.
// The message's own images (InlinePhotos.tsx MessagePictures) and its `<attached_images>` photos (AttachedPhotos) both use it.
import type { ReactNode } from "react";
import { t } from "../../i18n";
import { cx } from "../../ui/atoms";

export const GRID_GAP = 3;
/** How many pictures the block draws; past it the last one drawn says how many more there are. */
export const GRID_MAX = 9;

/** A block of `n` (2 or more) pictures at full size: the tiles in each row, the block's width and its rows' height. */
export function photoGrid(n: number): { rows: number[]; width: number; rowHeight: number } {
  const shown = Math.min(n, GRID_MAX);
  const cols = shown <= 2 ? shown : shown === 4 ? 2 : 3;
  const side = cols === 2 ? 130 : 104;
  const count = Math.ceil(shown / cols),
    base = Math.floor(shown / count),
    extra = shown % count;
  return { rows: Array.from({ length: count }, (_, i) => base + (i < extra ? 1 : 0)), width: cols * side + (cols - 1) * GRID_GAP, rowHeight: side };
}

/** One picture alone: its box at full size, from its shape (width / height) when known. */
export function lonePicture(ratio?: number): { width: number; height: number } {
  if (ratio === undefined || !Number.isFinite(ratio) || ratio <= 0) return { width: 200, height: 200 };
  const standard = 240;
  const r = Math.min(3, Math.max(0.5, ratio));
  if (r < 1) return { width: Math.round(standard * r), height: standard };
  const width = Math.round(Math.min(320, Math.max(standard, standard * r / 2)));
  return { width, height: Math.round(width / r) };
}

export type GridPicture = { key: string; label: string; title?: string; ratio?: number; draw: ReactNode; open: () => void };

const BLOCK = "ml-auto overflow-hidden rounded-card shadow-hairline";

export function PhotoGrid({ pictures }: { pictures: GridPicture[] }) {
  const n = pictures.length;
  if (!n) return null;
  const tile = (p: GridPicture, more = 0) => (
    <button
      key={p.key}
      type="button"
      onClick={p.open}
      title={p.title}
      aria-label={more ? t("chat-attachedphotos.more", { count: more }) : p.label}
      className="relative block min-w-0 flex-1 overflow-hidden bg-field outline-none transition-transform duration-150 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent active:scale-[0.98] motion-reduce:transition-none"
      style={n > 1 ? { borderRadius: GRID_GAP } : undefined}
    >
      {p.draw}
      {more > 0 && <span aria-hidden className="selection-inverted absolute inset-0 flex items-center justify-center bg-black/55 text-xl font-semibold text-white">+{more}</span>}
    </button>
  );
  if (n === 1) {
    const box = lonePicture(pictures[0].ratio);
    return (
      <div data-photo-grid={1} className={cx(BLOCK, "flex")} style={{ width: box.width, maxWidth: "100%", aspectRatio: `${box.width} / ${box.height}` }}>
        {tile(pictures[0])}
      </div>
    );
  }
  const { rows, width, rowHeight } = photoGrid(n);
  const starts = rows.map((_, r) => rows.slice(0, r).reduce((a, b) => a + b, 0));
  return (
    <div data-photo-grid={n} className={cx(BLOCK, "flex flex-col")} style={{ width, maxWidth: "100%", gap: GRID_GAP }}>
      {rows.map((k, r) => (
        // overflow: a row's height is its aspect ratio's, not its pictures' natural height (aspect-ratio's automatic minimum)
        <div key={r} className="flex overflow-hidden" style={{ gap: GRID_GAP, aspectRatio: `${width} / ${rowHeight}` }}>
          {pictures.slice(starts[r], starts[r] + k).map((p, j) => tile(p, n > GRID_MAX && starts[r] + j === GRID_MAX - 1 ? n - GRID_MAX + 1 : 0))}
        </div>
      ))}
    </div>
  );
}
