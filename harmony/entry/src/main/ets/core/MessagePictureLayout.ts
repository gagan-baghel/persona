/**
 * Pure layout engine for grouped message picture blocks (`f1eec2101f`, iOS `MessagePictures.swift`).
 * Computes tidy rectangular grids before thumbnails finish loading:
 * - 1 image: aspect-preserving up to 240vp max side (clamped [0.5, 2.0]) or 200vp square when unknown.
 * - 2..9 images: fuller rows first (2->[2], 3->[3], 4->[2,2], 5->[3,2], 6->[3,3], 7->[3,2,2], 8->[3,3,2], 9->[3,3,3])
 *   with 3vp seams and 3vp inner radius.
 * - >9 images: caps rendered tiles at 9 and marks 9th tile with `more = count - 9 + 1` (`+N`).
 */

export const MESSAGE_PICTURE_MOST_SHOWN = 9;
export const MESSAGE_PICTURE_BOX = 240;
export const MESSAGE_PICTURE_SQUARE = 200;
export const MESSAGE_PICTURE_HALF = 130;
export const MESSAGE_PICTURE_THIRD = 104;
export const MESSAGE_PICTURE_SEAM = 3;
export const MESSAGE_PICTURE_INNER_RADIUS = 3;

export interface PictureSize {
  readonly width: number;
  readonly height: number;
}

export interface PictureTileRect {
  readonly index: number;
  readonly row: number;
  readonly column: number;
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
}

export interface PictureBlockPlan {
  readonly size: PictureSize;
  readonly rows: readonly number[];
  readonly tiles: readonly PictureTileRect[];
  readonly more: number;
}

export function pictureGridRows(count: number): number[] {
  const safeCount = Number.isFinite(count) ? Math.trunc(count) : 0;
  const shown = Math.min(Math.max(0, safeCount), MESSAGE_PICTURE_MOST_SHOWN);
  if (shown <= 0) return [];
  if (shown === 1) return [1];
  const columns = shown === 2 || shown === 4 ? 2 : 3;
  const lines = Math.ceil(shown / columns);
  const base = Math.floor(shown / lines);
  const extra = shown % lines;
  const out: number[] = [];
  for (let i = 0; i < lines; i++) {
    out.push(base + (i < extra ? 1 : 0));
  }
  return out;
}

export function lonePictureSize(aspect: number | undefined): PictureSize {
  const box = MESSAGE_PICTURE_BOX;
  if (aspect === undefined || !Number.isFinite(aspect) || aspect <= 0) {
    return { width: MESSAGE_PICTURE_SQUARE, height: MESSAGE_PICTURE_SQUARE };
  }
  const clamped = Math.min(2, Math.max(0.5, aspect));
  if (clamped >= 1) {
    return { width: box, height: Math.round(box / clamped) };
  }
  return { width: Math.round(box * clamped), height: box };
}

export function computeMessagePictureBlock(
  count: number,
  aspect: number | undefined,
  columnWidth?: number
): PictureBlockPlan {
  const safeCount = Number.isFinite(count) ? Math.max(0, Math.trunc(count)) : 0;
  const rows = pictureGridRows(safeCount);
  if (rows.length === 0) {
    return { size: { width: 0, height: 0 }, rows: [], tiles: [], more: 0 };
  }
  const availableColumn = columnWidth !== undefined && Number.isFinite(columnWidth) && columnWidth > 0
    ? columnWidth
    : undefined;

  if (safeCount === 1) {
    const full = lonePictureSize(aspect);
    const width = Math.min(full.width, Math.max(1, availableColumn ?? full.width));
    const height = full.height * width / full.width;
    return {
      size: { width, height },
      rows: [1],
      tiles: [{ index: 0, row: 0, column: 0, x: 0, y: 0, width, height }],
      more: 0
    };
  }

  const columns = rows[0];
  const seam = MESSAGE_PICTURE_SEAM;
  const side = columns === 2 ? MESSAGE_PICTURE_HALF : MESSAGE_PICTURE_THIRD;
  const seams = (columns - 1) * seam;
  const full = columns * side + seams;
  const width = Math.max(seams + columns, Math.min(full, availableColumn ?? full));
  const rowHeight = side * width / full;

  const tiles: PictureTileRect[] = [];
  let y = 0;
  let tileIndex = 0;
  for (let r = 0; r < rows.length; r++) {
    const k = rows[r];
    const tileWidth = (width - (k - 1) * seam) / k;
    for (let c = 0; c < k; c++) {
      tiles.push({
        index: tileIndex++,
        row: r,
        column: c,
        x: c * (tileWidth + seam),
        y,
        width: tileWidth,
        height: rowHeight
      });
    }
    y += rowHeight + seam;
  }

  return {
    size: { width, height: Math.max(0, y - seam) },
    rows,
    tiles,
    more: safeCount > MESSAGE_PICTURE_MOST_SHOWN ? safeCount - MESSAGE_PICTURE_MOST_SHOWN + 1 : 0
  };
}
