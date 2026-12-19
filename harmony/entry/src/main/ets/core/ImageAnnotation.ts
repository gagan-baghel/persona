export type AnnotationTool = 'box' | 'arrow' | 'pen' | 'eraser' | 'text' | 'crop';

export type AnnotationMarkKind = 'box' | 'arrow' | 'pen' | 'text' | 'ellipse' | 'line';

export type CropAspectRatio = 'free' | 'original' | 'square' | '4:3' | '3:4' | '16:9' | '9:16';

export type CropHandle =
  | 'topLeading'
  | 'top'
  | 'topTrailing'
  | 'leading'
  | 'trailing'
  | 'bottomLeading'
  | 'bottom'
  | 'bottomTrailing'
  | 'inside';

export interface AnnotationPoint {
  x: number;
  y: number;
}

export interface AnnotationSize {
  width: number;
  height: number;
}

export interface AnnotationRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface NormalizedRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface AnnotationMark {
  id: string;
  kind: AnnotationMarkKind;
  ink: number;
  width: number;
  points: AnnotationPoint[];
  widths?: number[];
  text?: string;
  fontSize?: number;
}

export interface ImageAnnotationState {
  turns: number;
  crop: NormalizedRect;
  shape: CropAspectRatio;
  marks: AnnotationMark[];
}

export interface ArrowHeadGeometry {
  tip: AnnotationPoint;
  left: AnnotationPoint;
  right: AnnotationPoint;
}

export interface EditorLayout {
  picture: AnnotationRect;
  scale: number;
  visible: AnnotationRect;
  crop: AnnotationRect;
}

/** Matches iOS Theme.ImageEdit.inks (red, yellow, green, blue, white, black). */
export const ANNOTATION_INKS: readonly string[] = [
  '#FF453A',
  '#FFD60A',
  '#30D158',
  '#0A84FF',
  '#FFFFFF',
  '#000000'
];

export const ANNOTATION_STROKE_WIDTHS: readonly number[] = [2, 3.5, 7];
export const ANNOTATION_TEXT_SIZES: readonly number[] = [18, 24, 34];
export const ANNOTATION_DEFAULT_WIDTH_INDEX: number = 1;
export const ANNOTATION_HISTORY_LIMIT: number = 60;

export const ANNOTATION_CROP_INSET: number = 28;
export const ANNOTATION_CROP_GRAB: number = 22;
export const ANNOTATION_CROP_MINIMUM: number = 64;
export const ANNOTATION_CROP_CORNER: number = 20;
export const ANNOTATION_CROP_CORNER_WIDTH: number = 3;
export const ANNOTATION_CROP_LINE: number = 1;
export const ANNOTATION_CROP_DIM: number = 0.6;
export const ANNOTATION_CROP_THIRDS_OPACITY: number = 0.45;
export const ANNOTATION_HALO_DARK: string = 'rgba(0, 0, 0, 0.78)';
export const ANNOTATION_HALO_LIGHT: string = 'rgba(255, 255, 255, 0.88)';
export const ANNOTATION_DIM_FILL: string = 'rgba(0, 0, 0, 0.60)';
export const ANNOTATION_THIRDS_STROKE: string = 'rgba(255, 255, 255, 0.45)';
export const ANNOTATION_WHITE: string = '#FFFFFF';
export const ANNOTATION_SWATCH_IDLE_BORDER: string = 'rgba(255, 255, 255, 0.40)';
export const ANNOTATION_ACTIVE_PILL_BG: string = 'rgba(255, 255, 255, 0.22)';
export const ANNOTATION_IDLE_PILL_BG: string = 'rgba(255, 255, 255, 0.10)';
export const ANNOTATION_EXPORT_BG: string = '#FFFFFF';

export const CROP_ASPECT_RATIOS: readonly CropAspectRatio[] = [
  'free',
  'original',
  'square',
  '4:3',
  '3:4',
  '16:9',
  '9:16'
];

const WHOLE_EPSILON: number = 1e-6;

function normalizeTurns(turns: number): number {
  const value = Math.trunc(turns);
  return ((value % 4) + 4) % 4;
}

function clamp01(value: number): number {
  if (!Number.isFinite(value)) return 0;
  return Math.min(1, Math.max(0, value));
}

function cloneRect(rect: NormalizedRect): NormalizedRect {
  return { x: rect.x, y: rect.y, width: rect.width, height: rect.height };
}

function cloneMark(mark: AnnotationMark): AnnotationMark {
  const points: AnnotationPoint[] = [];
  for (let i = 0; i < mark.points.length; i++) {
    points.push({ x: mark.points[i].x, y: mark.points[i].y });
  }
  const cloned: AnnotationMark = {
    id: mark.id,
    kind: mark.kind,
    ink: mark.ink,
    width: mark.width,
    points: points
  };
  if (mark.widths !== undefined) cloned.widths = mark.widths.slice();
  if (mark.text !== undefined) cloned.text = mark.text;
  if (mark.fontSize !== undefined) cloned.fontSize = mark.fontSize;
  return cloned;
}

function isWholeRect(crop: NormalizedRect): boolean {
  return (
    Math.abs(crop.x) <= WHOLE_EPSILON &&
    Math.abs(crop.y) <= WHOLE_EPSILON &&
    Math.abs(crop.width - 1) <= WHOLE_EPSILON &&
    Math.abs(crop.height - 1) <= WHOLE_EPSILON
  );
}

export function annotationInkHex(index: number): string {
  const clamped = Math.min(Math.max(Math.trunc(index), 0), ANNOTATION_INKS.length - 1);
  return ANNOTATION_INKS[clamped];
}

export function isDarkAnnotationInk(index: number): boolean {
  const clamped = Math.min(Math.max(Math.trunc(index), 0), ANNOTATION_INKS.length - 1);
  return clamped === ANNOTATION_INKS.length - 1;
}

export function createInitialAnnotationState(): ImageAnnotationState {
  return {
    turns: 0,
    crop: { x: 0, y: 0, width: 1, height: 1 },
    shape: 'free',
    marks: []
  };
}

export function cloneAnnotationState(state: ImageAnnotationState): ImageAnnotationState {
  const marks: AnnotationMark[] = [];
  for (let i = 0; i < state.marks.length; i++) {
    marks.push(cloneMark(state.marks[i]));
  }
  return {
    turns: normalizeTurns(state.turns),
    crop: cloneRect(state.crop),
    shape: state.shape,
    marks: marks
  };
}

export function isAnnotationEmpty(state: ImageAnnotationState): boolean {
  return normalizeTurns(state.turns) === 0 && isWholeRect(state.crop) && state.marks.length === 0;
}

export function isFrameUnchanged(state: ImageAnnotationState): boolean {
  return normalizeTurns(state.turns) === 0 && isWholeRect(state.crop) && state.shape === 'free';
}

export function turnedSize(size: AnnotationSize, turns: number): AnnotationSize {
  const normalized = normalizeTurns(turns);
  return normalized % 2 === 0
    ? { width: size.width, height: size.height }
    : { width: size.height, height: size.width };
}

export function turnPoint(p: AnnotationPoint, size: AnnotationSize, turns: number): AnnotationPoint {
  switch (normalizeTurns(turns)) {
    case 1:
      return { x: size.height - p.y, y: p.x };
    case 2:
      return { x: size.width - p.x, y: size.height - p.y };
    case 3:
      return { x: p.y, y: size.width - p.x };
    default:
      return { x: p.x, y: p.y };
  }
}

export function unturnPoint(p: AnnotationPoint, size: AnnotationSize, turns: number): AnnotationPoint {
  switch (normalizeTurns(turns)) {
    case 1:
      return { x: p.y, y: size.height - p.x };
    case 2:
      return { x: size.width - p.x, y: size.height - p.y };
    case 3:
      return { x: size.width - p.y, y: p.x };
    default:
      return { x: p.x, y: p.y };
  }
}

export function turnCropShape(shape: CropAspectRatio): CropAspectRatio {
  switch (shape) {
    case '4:3':
      return '3:4';
    case '3:4':
      return '4:3';
    case '16:9':
      return '9:16';
    case '9:16':
      return '16:9';
    default:
      return shape;
  }
}

export function turnLeftState(state: ImageAnnotationState): ImageAnnotationState {
  const next = cloneAnnotationState(state);
  const cropMaxX = next.crop.x + next.crop.width;
  next.turns = (normalizeTurns(next.turns) + 3) % 4;
  next.crop = {
    x: clamp01(next.crop.y),
    y: clamp01(1 - cropMaxX),
    width: clamp01(next.crop.height),
    height: clamp01(next.crop.width)
  };
  next.shape = turnCropShape(next.shape);
  return next;
}

export function resetFrameState(state: ImageAnnotationState): ImageAnnotationState {
  const next = cloneAnnotationState(state);
  next.turns = 0;
  next.crop = { x: 0, y: 0, width: 1, height: 1 };
  next.shape = 'free';
  return next;
}

export function cropAspectRatioValue(shape: CropAspectRatio, turned: AnnotationSize): number | undefined {
  switch (shape) {
    case 'free':
      return undefined;
    case 'original':
      return turned.height > 0 && turned.width > 0 ? turned.width / turned.height : undefined;
    case 'square':
      return 1;
    case '4:3':
      return 4 / 3;
    case '3:4':
      return 3 / 4;
    case '16:9':
      return 16 / 9;
    case '9:16':
      return 9 / 16;
  }
}

export function fitCropToRatio(crop: NormalizedRect, ratio: number, turned: AnnotationSize): NormalizedRect {
  if (turned.width <= 0 || turned.height <= 0 || ratio <= 0) return cloneRect(crop);
  const k = (ratio * turned.height) / turned.width;
  let w = 1;
  let h = 1 / k;
  if (h > 1) {
    h = 1;
    w = k;
  }
  const midX = crop.x + crop.width / 2;
  const midY = crop.y + crop.height / 2;
  const x = Math.min(Math.max(midX - w / 2, 0), 1 - w);
  const y = Math.min(Math.max(midY - h / 2, 0), 1 - h);
  return { x: x, y: y, width: w, height: h };
}

export function reshapeCropState(
  state: ImageAnnotationState,
  shape: CropAspectRatio,
  imageSize: AnnotationSize
): ImageAnnotationState {
  const next = cloneAnnotationState(state);
  next.shape = shape;
  const turned = turnedSize(imageSize, next.turns);
  const ratio = cropAspectRatioValue(shape, turned);
  if (ratio !== undefined && ratio > 0) {
    next.crop = fitCropToRatio(next.crop, ratio, turned);
  }
  return next;
}

function handleLeft(handle: CropHandle): boolean {
  return handle === 'topLeading' || handle === 'leading' || handle === 'bottomLeading';
}

function handleRight(handle: CropHandle): boolean {
  return handle === 'topTrailing' || handle === 'trailing' || handle === 'bottomTrailing';
}

function handleUpper(handle: CropHandle): boolean {
  return handle === 'topLeading' || handle === 'top' || handle === 'topTrailing';
}

function handleLower(handle: CropHandle): boolean {
  return handle === 'bottomLeading' || handle === 'bottom' || handle === 'bottomTrailing';
}

export function dragCropRect(
  start: NormalizedRect,
  handle: CropHandle,
  delta: AnnotationSize,
  minimum: AnnotationSize,
  ratio?: number
): NormalizedRect {
  const minW = Math.min(Math.max(minimum.width, 0), 1);
  const minH = Math.min(Math.max(minimum.height, 0), 1);
  if (handle === 'inside') {
    const x = Math.min(Math.max(start.x + delta.width, 0), 1 - start.width);
    const y = Math.min(Math.max(start.y + delta.height, 0), 1 - start.height);
    return { x: x, y: y, width: start.width, height: start.height };
  }

  const left = handleLeft(handle);
  const right = handleRight(handle);
  const upper = handleUpper(handle);
  const lower = handleLower(handle);
  const corner = (left || right) && (upper || lower);

  if (ratio === undefined || ratio <= 0) {
    let minX = start.x;
    let maxX = start.x + start.width;
    let minY = start.y;
    let maxY = start.y + start.height;
    if (left) minX = Math.min(Math.max(minX + delta.width, 0), maxX - minW);
    if (right) maxX = Math.max(Math.min(maxX + delta.width, 1), minX + minW);
    if (upper) minY = Math.min(Math.max(minY + delta.height, 0), maxY - minH);
    if (lower) maxY = Math.max(Math.min(maxY + delta.height, 1), minY + minH);
    return { x: minX, y: minY, width: maxX - minX, height: maxY - minY };
  }

  const k = ratio;
  const leastW = Math.min(Math.max(minW, minH * k), 1, k);
  if (corner) {
    const anchorX = left ? start.x + start.width : start.x;
    const anchorY = upper ? start.y + start.height : start.y;
    const askedW = left ? start.width - delta.width : start.width + delta.width;
    const askedH = upper ? start.height - delta.height : start.height + delta.height;
    const roomW = left ? anchorX : 1 - anchorX;
    const roomH = upper ? anchorY : 1 - anchorY;
    const w = Math.max(
      Math.min(Math.max(askedW, askedH * k), roomW, roomH * k),
      Math.min(leastW, roomW, roomH * k)
    );
    const h = w / k;
    return {
      x: left ? anchorX - w : anchorX,
      y: upper ? anchorY - h : anchorY,
      width: w,
      height: h
    };
  }
  if (left || right) {
    const anchorX = left ? start.x + start.width : start.x;
    const askedW = left ? start.width - delta.width : start.width + delta.width;
    const roomW = left ? anchorX : 1 - anchorX;
    const w = Math.max(Math.min(askedW, roomW, k), Math.min(leastW, roomW));
    const h = w / k;
    const y = Math.min(Math.max(start.y + start.height / 2 - h / 2, 0), 1 - h);
    return {
      x: left ? anchorX - w : anchorX,
      y: y,
      width: w,
      height: h
    };
  }
  const anchorY = upper ? start.y + start.height : start.y;
  const askedH = upper ? start.height - delta.height : start.height + delta.height;
  const roomH = upper ? anchorY : 1 - anchorY;
  const h = Math.max(Math.min(askedH, roomH, 1 / k), Math.min(leastW / k, roomH));
  const w = h * k;
  const x = Math.min(Math.max(start.x + start.width / 2 - w / 2, 0), 1 - w);
  return {
    x: x,
    y: upper ? anchorY - h : anchorY,
    width: w,
    height: h
  };
}

export function hitTestCropHandle(
  point: AnnotationPoint,
  frame: AnnotationRect,
  reach: number = ANNOTATION_CROP_GRAB
): CropHandle | undefined {
  const minX = frame.x;
  const maxX = frame.x + frame.width;
  const minY = frame.y;
  const maxY = frame.y + frame.height;
  if (
    point.x < minX - reach ||
    point.x > maxX + reach ||
    point.y < minY - reach ||
    point.y > maxY + reach
  ) {
    return undefined;
  }
  const left = Math.abs(point.x - minX) <= reach;
  const right = !left && Math.abs(point.x - maxX) <= reach;
  const top = Math.abs(point.y - minY) <= reach;
  const bottom = !top && Math.abs(point.y - maxY) <= reach;
  if (left && top) return 'topLeading';
  if (right && top) return 'topTrailing';
  if (left && bottom) return 'bottomLeading';
  if (right && bottom) return 'bottomTrailing';
  if (left) return 'leading';
  if (right) return 'trailing';
  if (top) return 'top';
  if (bottom) return 'bottom';
  if (point.x >= minX && point.x <= maxX && point.y >= minY && point.y <= maxY) {
    return 'inside';
  }
  return undefined;
}

export function computeArrowHead(
  from: AnnotationPoint,
  to: AnnotationPoint,
  strokeWidth: number
): ArrowHeadGeometry | undefined {
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const len = Math.hypot(dx, dy);
  if (!Number.isFinite(len) || len < 1e-3) return undefined;
  const theta = Math.atan2(dy, dx);
  const headLen = Math.max(10, Math.min(len * 0.45, Math.max(1, strokeWidth) * 4.2));
  const spread = Math.PI / 6;
  return {
    tip: { x: to.x, y: to.y },
    left: {
      x: to.x - headLen * Math.cos(theta - spread),
      y: to.y - headLen * Math.sin(theta - spread)
    },
    right: {
      x: to.x - headLen * Math.cos(theta + spread),
      y: to.y - headLen * Math.sin(theta + spread)
    }
  };
}

export function cropPixelRect(state: ImageAnnotationState, imageSize: AnnotationSize): AnnotationRect {
  const t = turnedSize(imageSize, state.turns);
  if (t.width <= 0 || t.height <= 0) {
    return { x: 0, y: 0, width: 0, height: 0 };
  }
  const rawX = state.crop.x * t.width;
  const rawY = state.crop.y * t.height;
  const rawMaxX = (state.crop.x + state.crop.width) * t.width;
  const rawMaxY = (state.crop.y + state.crop.height) * t.height;
  const x0 = Math.max(0, Math.min(t.width - 1, Math.floor(rawX)));
  const y0 = Math.max(0, Math.min(t.height - 1, Math.floor(rawY)));
  const x1 = Math.max(x0 + 1, Math.min(t.width, Math.ceil(rawMaxX)));
  const y1 = Math.max(y0 + 1, Math.min(t.height, Math.ceil(rawMaxY)));
  return { x: x0, y: y0, width: x1 - x0, height: y1 - y0 };
}

function fitSizeInBox(size: AnnotationSize, box: AnnotationRect): AnnotationRect {
  if (size.width <= 0 || size.height <= 0 || box.width <= 0 || box.height <= 0) {
    return { x: 0, y: 0, width: 0, height: 0 };
  }
  const s = Math.min(box.width / size.width, box.height / size.height);
  const w = size.width * s;
  const h = size.height * s;
  return {
    x: box.x + (box.width - w) / 2,
    y: box.y + (box.height - h) / 2,
    width: w,
    height: h
  };
}

export function computeEditorLayout(
  area: AnnotationSize,
  imageSize: AnnotationSize,
  state: ImageAnnotationState,
  tool: AnnotationTool,
  cropInset: number = ANNOTATION_CROP_INSET
): EditorLayout {
  const turned = turnedSize(imageSize, state.turns);
  if (turned.width <= 0 || turned.height <= 0 || area.width <= 0 || area.height <= 0) {
    const zero: AnnotationRect = { x: 0, y: 0, width: 0, height: 0 };
    return { picture: zero, scale: 1, visible: zero, crop: zero };
  }
  if (tool === 'crop') {
    const inset = Math.min(cropInset, Math.max(0, Math.min(area.width, area.height) / 4));
    const picture = fitSizeInBox(turned, {
      x: inset,
      y: inset,
      width: Math.max(1, area.width - 2 * inset),
      height: Math.max(1, area.height - 2 * inset)
    });
    const crop: AnnotationRect = {
      x: picture.x + state.crop.x * picture.width,
      y: picture.y + state.crop.y * picture.height,
      width: state.crop.width * picture.width,
      height: state.crop.height * picture.height
    };
    return {
      picture: picture,
      scale: picture.width / turned.width,
      visible: picture,
      crop: crop
    };
  }
  const kept = cropPixelRect(state, imageSize);
  const shown = fitSizeInBox(
    { width: kept.width, height: kept.height },
    { x: 0, y: 0, width: area.width, height: area.height }
  );
  const scale = shown.width / Math.max(kept.width, 1);
  const picture: AnnotationRect = {
    x: shown.x - kept.x * scale,
    y: shown.y - kept.y * scale,
    width: turned.width * scale,
    height: turned.height * scale
  };
  return {
    picture: picture,
    scale: scale,
    visible: shown,
    crop: shown
  };
}

export function screenToTurnedPixel(layout: EditorLayout, screenPoint: AnnotationPoint): AnnotationPoint {
  const clampedX = Math.min(Math.max(screenPoint.x, layout.visible.x), layout.visible.x + layout.visible.width);
  const clampedY = Math.min(Math.max(screenPoint.y, layout.visible.y), layout.visible.y + layout.visible.height);
  const scale = Math.max(layout.scale, 1e-6);
  return {
    x: (clampedX - layout.picture.x) / scale,
    y: (clampedY - layout.picture.y) / scale
  };
}

export function screenToImagePixel(
  layout: EditorLayout,
  screenPoint: AnnotationPoint,
  imageSize: AnnotationSize,
  turns: number
): AnnotationPoint {
  const turnedPt = screenToTurnedPixel(layout, screenPoint);
  return unturnPoint(turnedPt, imageSize, turns);
}

export function imagePixelToScreen(
  layout: EditorLayout,
  imagePoint: AnnotationPoint,
  imageSize: AnnotationSize,
  turns: number
): AnnotationPoint {
  const turnedPt = turnPoint(imagePoint, imageSize, turns);
  return {
    x: layout.picture.x + turnedPt.x * layout.scale,
    y: layout.picture.y + turnedPt.y * layout.scale
  };
}

export class AnnotationHistory {
  private past: ImageAnnotationState[] = [];
  private future: ImageAnnotationState[] = [];
  readonly maxSteps: number;

  constructor(maxSteps: number = ANNOTATION_HISTORY_LIMIT) {
    this.maxSteps = Math.max(1, Math.trunc(maxSteps));
  }

  get canUndo(): boolean {
    return this.past.length > 0;
  }

  get canRedo(): boolean {
    return this.future.length > 0;
  }

  get undoCount(): number {
    return this.past.length;
  }

  get redoCount(): number {
    return this.future.length;
  }

  record(before: ImageAnnotationState): void {
    this.past.push(cloneAnnotationState(before));
    while (this.past.length > this.maxSteps) {
      this.past.shift();
    }
    this.future = [];
  }

  undo(current: ImageAnnotationState): ImageAnnotationState | undefined {
    const prev = this.past.pop();
    if (!prev) return undefined;
    this.future.push(cloneAnnotationState(current));
    while (this.future.length > this.maxSteps) {
      this.future.shift();
    }
    return cloneAnnotationState(prev);
  }

  redo(current: ImageAnnotationState): ImageAnnotationState | undefined {
    const next = this.future.pop();
    if (!next) return undefined;
    this.past.push(cloneAnnotationState(current));
    while (this.past.length > this.maxSteps) {
      this.past.shift();
    }
    return cloneAnnotationState(next);
  }

  clear(): void {
    this.past = [];
    this.future = [];
  }
}

let cachedCrcTable: Uint32Array | undefined;

function crc32Table(): Uint32Array {
  if (cachedCrcTable) return cachedCrcTable;
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n >>> 0;
    for (let k = 0; k < 8; k++) {
      c = (c & 1) !== 0 ? (0xedb88320 ^ (c >>> 1)) >>> 0 : (c >>> 1) >>> 0;
    }
    table[n] = c;
  }
  cachedCrcTable = table;
  return table;
}

function crc32(bytes: Uint8Array): number {
  const table = crc32Table();
  let c = 0xffffffff;
  for (let i = 0; i < bytes.length; i++) {
    c = (table[(c ^ bytes[i]) & 0xff] ^ (c >>> 8)) >>> 0;
  }
  return (c ^ 0xffffffff) >>> 0;
}

function adler32(bytes: Uint8Array): number {
  let a = 1;
  let b = 0;
  const mod = 65521;
  for (let i = 0; i < bytes.length; i++) {
    a = (a + bytes[i]) % mod;
    b = (b + a) % mod;
  }
  return ((b << 16) | a) >>> 0;
}

function writeUint32BE(target: Uint8Array, offset: number, value: number): void {
  target[offset] = (value >>> 24) & 0xff;
  target[offset + 1] = (value >>> 16) & 0xff;
  target[offset + 2] = (value >>> 8) & 0xff;
  target[offset + 3] = value & 0xff;
}

function buildPngChunk(type: string, payload: Uint8Array): Uint8Array {
  const chunk = new Uint8Array(12 + payload.length);
  writeUint32BE(chunk, 0, payload.length);
  for (let i = 0; i < 4; i++) {
    chunk[4 + i] = type.charCodeAt(i) & 0xff;
  }
  chunk.set(payload, 8);
  const crcInput = chunk.subarray(4, 8 + payload.length);
  writeUint32BE(chunk, 8 + payload.length, crc32(crcInput));
  return chunk;
}

function deflateStoredZlib(raw: Uint8Array): Uint8Array {
  const maxBlock = 65535;
  const blockCount = Math.max(1, Math.ceil(raw.length / maxBlock));
  const totalLength = 2 + blockCount * 5 + raw.length + 4;
  const out = new Uint8Array(totalLength);
  // zlib header: CMF=0x78, FLG=0x01
  out[0] = 0x78;
  out[1] = 0x01;
  let cursor = 2;
  let offset = 0;
  while (offset < raw.length || blockCount === 1 && cursor === 2) {
    const len = Math.min(maxBlock, raw.length - offset);
    const isFinal = offset + len >= raw.length ? 1 : 0;
    const nlen = (~len) & 0xffff;
    out[cursor++] = isFinal;
    out[cursor++] = len & 0xff;
    out[cursor++] = (len >>> 8) & 0xff;
    out[cursor++] = nlen & 0xff;
    out[cursor++] = (nlen >>> 8) & 0xff;
    if (len > 0) {
      out.set(raw.subarray(offset, offset + len), cursor);
      cursor += len;
    }
    offset += len;
    if (offset >= raw.length) break;
  }
  writeUint32BE(out, cursor, adler32(raw));
  return out;
}

/** Synthesizes a valid 192x128 RGBA PNG sample card for Demo annotation. */
export function buildDemoAnnotationSamplePng(): Uint8Array {
  const width = 192;
  const height = 128;
  const stride = 1 + width * 4;
  const raw = new Uint8Array(stride * height);

  for (let y = 0; y < height; y++) {
    const rowOffset = y * stride;
    raw[rowOffset] = 0; // filter type 0
    for (let x = 0; x < width; x++) {
      const px = rowOffset + 1 + x * 4;
      // Clean slate gradient backdrop with subtle card mockup & grid lines
      let r = Math.round(24 + (x / width) * 18);
      let g = Math.round(30 + (y / height) * 22);
      let b = Math.round(48 + ((x + y) / (width + height)) * 32);

      // Subtle 16px grid
      if (x % 16 === 0 || y % 16 === 0) {
        r += 8;
        g += 8;
        b += 12;
      }

      // Inner UI card frame
      if (x >= 20 && x < 172 && y >= 18 && y < 110) {
        r = 246;
        g = 248;
        b = 252;
        if (x === 20 || x === 171 || y === 18 || y === 109) {
          r = 204;
          g = 212;
          b = 226;
        } else if (y >= 28 && y <= 40 && x >= 32 && x <= 116) {
          // Header bar accent
          r = 10;
          g = 132;
          b = 255;
        } else if (y >= 52 && y <= 60 && x >= 32 && x <= 154) {
          // Sample metric line 1
          r = 56;
          g = 68;
          b = 88;
        } else if (y >= 68 && y <= 76 && x >= 32 && x <= 136) {
          // Sample metric line 2
          r = 112;
          g = 124;
          b = 144;
        } else if (y >= 86 && y <= 98 && x >= 32 && x <= 84) {
          // Green status chip
          r = 48;
          g = 209;
          b = 88;
        } else if (y >= 86 && y <= 98 && x >= 94 && x <= 146) {
          // Amber status chip
          r = 255;
          g = 180;
          b = 36;
        }
      }

      raw[px] = Math.min(255, r);
      raw[px + 1] = Math.min(255, g);
      raw[px + 2] = Math.min(255, b);
      raw[px + 3] = 255;
    }
  }

  const signature = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
  const ihdrPayload = new Uint8Array(13);
  writeUint32BE(ihdrPayload, 0, width);
  writeUint32BE(ihdrPayload, 4, height);
  ihdrPayload[8] = 8; // bit depth
  ihdrPayload[9] = 6; // RGBA
  ihdrPayload[10] = 0;
  ihdrPayload[11] = 0;
  ihdrPayload[12] = 0;

  const ihdr = buildPngChunk('IHDR', ihdrPayload);
  const idat = buildPngChunk('IDAT', deflateStoredZlib(raw));
  const iend = buildPngChunk('IEND', new Uint8Array(0));

  const png = new Uint8Array(signature.length + ihdr.length + idat.length + iend.length);
  let pos = 0;
  png.set(signature, pos);
  pos += signature.length;
  png.set(ihdr, pos);
  pos += ihdr.length;
  png.set(idat, pos);
  pos += idat.length;
  png.set(iend, pos);
  return png;
}
