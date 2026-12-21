// A picture made ready for a message (#12973), as the iPhone makes it (MessagePhotos.payload): its long side scaled down
// to max_side, JPEG at 0.75; again at 0.6 and then at 1280 px when it is still over image_bytes. One already within
// max_side and image_bytes goes as it is, so a PNG screenshot stays sharp and a GIF keeps moving. Loaded only when a
// picture is added (it is not on the first screen). A new to-do's pictures (lib/todo-image.ts, #13797) go through the
// same steps of their own. A long picture given a message's room is cut into slices instead (lib/image-slices.ts, #35106).
import { imagePayload } from "./attachments";
import type { ImageLimits } from "./image-limits";
import { chooseSlices, shouldSlice, type PictureSlice, type SliceRect, type SliceRoom } from "./image-slices";

/** Types a message carries as they are. */
const AS_IS = new Set(["image/jpeg", "image/png", "image/webp", "image/gif"]);

/** One try at bringing a picture under image_bytes: its long side at most `side`, as a JPEG at `quality` on white, or
 *  as a PNG (`png`), its transparency kept. */
export type FitStep = { side: number; quality: number; png?: never } | { side: number; png: true; quality?: never };

/** A message's steps: max_side at 0.75, then at 0.6, then 1280 px at 0.6. */
const messageSteps = (l: Pick<ImageLimits, "max_side">): FitStep[] => [
  { side: l.max_side, quality: 0.75 },
  { side: l.max_side, quality: 0.6 },
  { side: Math.min(l.max_side, 1280), quality: 0.6 },
];

/** A picture made ready for the composer: one picture, or a long one's slices in reading order (`slices`, with `data`
 *  the first one's) of `sliceTotal` cut, or none of them (`overflow`: the message has no count or byte room left). */
export type MessagePicture =
  | { mime: string; data: string; slices?: PictureSlice[]; sliceTotal?: number }
  | { overflow: "count" | "bytes"; sliceTotal: number };

/** `file` as a message's picture, or null when the page cannot read it or bring it under image_bytes (it goes as a file).
 *  `steps` are the tries after the as-is one, a message's unless given. Given the message's `room`, a long picture
 *  (shouldSlice) is cut into slices that fit it; a GIF keeps the ordinary path, which keeps its animation as a file. */
export async function fitPicture(file: Blob, l: Pick<ImageLimits, "image_bytes" | "max_side">, steps?: readonly FitStep[]): Promise<{ mime: string; data: string } | null>;
export async function fitPicture(file: Blob, l: Pick<ImageLimits, "image_bytes" | "max_side">, steps: readonly FitStep[] | undefined, room: SliceRoom): Promise<MessagePicture | null>;
export async function fitPicture(file: Blob, l: Pick<ImageLimits, "image_bytes" | "max_side">, steps: readonly FitStep[] = messageSteps(l), room?: SliceRoom): Promise<MessagePicture | null> {
  let bitmap: ImageBitmap;
  try {
    bitmap = await createImageBitmap(file, { imageOrientation: "from-image" });
  } catch {
    return null;
  }
  try {
    if (room && file.type !== "image/gif" && shouldSlice(bitmap.width, bitmap.height, l.max_side)) return await slicePicture(bitmap, l, room);
    if (Math.max(bitmap.width, bitmap.height) <= l.max_side && file.size <= l.image_bytes && AS_IS.has(file.type)) return await imagePayload(file);
    // Drawing a GIF on canvas would discard its animation. Send the original as a file instead.
    if (file.type === "image/gif") return null;
    for (const step of steps) {
      const blob = await draw(bitmap, step);
      if (blob && blob.size <= l.image_bytes) return await imagePayload(blob);
    }
    return null;
  } finally {
    bitmap.close();
  }
}

/** A long `bitmap` as the slices that fit `room` (lib/image-slices.ts); one slice alone goes as a plain picture. */
async function slicePicture(bitmap: ImageBitmap, l: Pick<ImageLimits, "image_bytes" | "max_side">, room: SliceRoom): Promise<MessagePicture | null> {
  const choice = await chooseSlices(bitmap.width, bitmap.height, l, room, async (rect, quality) => {
    const blob = await drawSlice(bitmap, rect, quality);
    return blob && { ...(await imagePayload(blob)), bytes: blob.size };
  });
  if (!choice) return null;
  if (choice.kind === "none") return { overflow: choice.why, sliceTotal: choice.total };
  const slices = choice.slices.map(({ mime, data }) => ({ mime, data }));
  const [first] = slices;
  return choice.total === 1 ? first : { ...first, slices, sliceTotal: choice.total };
}

/** One slice of `bitmap`: its source rectangle drawn at the slice's size, a JPEG on white at `quality`. */
async function drawSlice(bitmap: ImageBitmap, rect: SliceRect, quality: number): Promise<Blob | null> {
  const canvas = document.createElement("canvas");
  canvas.width = rect.width;
  canvas.height = rect.height;
  const g = canvas.getContext("2d");
  if (!g) return null;
  g.fillStyle = "white";
  g.fillRect(0, 0, canvas.width, canvas.height);
  g.imageSmoothingQuality = "high";
  g.drawImage(bitmap, rect.sx, rect.sy, rect.sw, rect.sh, 0, 0, rect.width, rect.height);
  return new Promise((ok) => canvas.toBlob(ok, "image/jpeg", quality));
}

/** `bitmap` with its long side at most `side`: a JPEG on white (a transparent PNG is not black in a JPEG), or a PNG. */
async function draw(bitmap: ImageBitmap, step: FitStep): Promise<Blob | null> {
  const scale = Math.min(1, step.side / Math.max(bitmap.width, bitmap.height));
  const canvas = document.createElement("canvas");
  canvas.width = Math.max(1, Math.round(bitmap.width * scale));
  canvas.height = Math.max(1, Math.round(bitmap.height * scale));
  const g = canvas.getContext("2d");
  if (!g) return null;
  if (!step.png) {
    g.fillStyle = "white";
    g.fillRect(0, 0, canvas.width, canvas.height);
  }
  g.imageSmoothingQuality = "high";
  g.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
  return new Promise((ok) => (step.png ? canvas.toBlob(ok, "image/png") : canvas.toBlob(ok, "image/jpeg", step.quality)));
}
