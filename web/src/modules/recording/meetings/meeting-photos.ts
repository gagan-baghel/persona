// Photos of a meeting recorded in this browser (docs/web/web.md "Meetings", Photos; the phone's are
// docs/assistant/meeting-minutes.md "Phase 3: photos"): a frame of the shared tab or screen ("Screenshot"), or an image
// added or pasted. Each is made a JPEG of at most 1600 pixels on its long side and 1 MiB, as the phone's, and goes up
// with `POST /api/v1/recordings/{id}/photos` at the recording's second; the page shows it at once from this computer's
// copy, says when it could not go up, and sends it again on a click. Only on a hub that lists `meeting_photos`.
import { api } from "../../../lib/api";

/** One photo of the meeting being recorded, as this page shows it. */
export interface LivePhoto {
  id: string;
  /** The recording's second it was taken at. */
  at: number;
  /** This computer's copy, for the thumbnail. */
  url: string;
  state: "sending" | "sent" | "failed";
}

export interface PhotoDeps {
  /** The image as a JPEG within the limits; throws where it can't be one. */
  encode: (image: ImageBitmap | Blob) => Promise<Blob>;
  post: (recording: string, body: Record<string, unknown>) => Promise<unknown>;
  uuid: () => string;
  objectURL: (b: Blob) => string;
  revoke: (url: string) => void;
}

/** The long side and the size a meeting photo keeps, as the phone's. */
const SIDE = 1600;
const BYTES = 1 << 20;

/** The image as a JPEG of at most SIDE pixels on its long side and BYTES, lowering the quality until it fits. Takes
 *  the bitmap it is handed (a screenshot's frame) and lets it go once drawn. */
export async function photoJpeg(image: ImageBitmap | Blob): Promise<Blob> {
  const bitmap = image instanceof Blob ? await createImageBitmap(image) : image;
  const canvas = document.createElement("canvas");
  try {
    const k = Math.min(1, SIDE / Math.max(bitmap.width, bitmap.height, 1));
    canvas.width = Math.max(1, Math.round(bitmap.width * k));
    canvas.height = Math.max(1, Math.round(bitmap.height * k));
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("no_canvas");
    // a transparent PNG would turn black as a JPEG (as lib/lark-attachments.ts)
    ctx.fillStyle = "#fff";
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
  } finally {
    bitmap.close();
  }
  for (const quality of [0.85, 0.7, 0.55, 0.4]) {
    const blob = await new Promise<Blob | null>((r) => canvas.toBlob(r, "image/jpeg", quality));
    if (blob && blob.size <= BYTES) return blob;
  }
  throw new Error("too_large");
}

const browserDeps: PhotoDeps = {
  encode: photoJpeg,
  post: (recording, body) => api(`/recordings/${recording}/photos`, { method: "POST", json: body }),
  uuid: () => crypto.randomUUID(),
  objectURL: (b) => URL.createObjectURL(b),
  revoke: (url) => URL.revokeObjectURL(url),
};

let deps: PhotoDeps = browserDeps;
let recordingId = "";
let photos: LivePhoto[] = [];
/** How many images could not be made photos lately (not an image this browser reads, or too big): said until dismissed. */
let unusable = 0;
/** Each photo's JPEG, kept to send again. */
const jpegs = new Map<string, Blob>();
const listeners = new Set<() => void>();
const notify = () => listeners.forEach((l) => l());

/** Tests: other ways to encode and send. */
export function setPhotoDeps(d: Partial<PhotoDeps> | null): void {
  deps = d ? { ...browserDeps, ...d } : browserDeps;
}

export function livePhotos(): LivePhoto[] {
  return photos;
}

/** The recording the photos belong to ("" before the first). */
export function photosRecording(): string {
  return recordingId;
}

/** Images that could not be made photos since the last dismissal. */
export function unusableImages(): number {
  return unusable;
}

export function dismissUnusable(): void {
  unusable = 0;
  notify();
}

export function subscribePhotos(l: () => void): () => void {
  listeners.add(l);
  return () => void listeners.delete(l);
}

/** The photos belong to `recording`: another one starts the list again. */
function own(recording: string) {
  if (recording === recordingId) return;
  for (const p of photos) deps.revoke(p.url);
  photos = [];
  jpegs.clear();
  unusable = 0;
  recordingId = recording;
  notify();
}

function setState(id: string, state: LivePhoto["state"]) {
  photos = photos.map((p) => (p.id === id ? { ...p, state } : p));
  notify();
}

async function send(recording: string, photo: LivePhoto) {
  const jpeg = jpegs.get(photo.id);
  if (!jpeg) return;
  setState(photo.id, "sending");
  try {
    const data = await base64(jpeg);
    await deps.post(recording, { id: photo.id, at: photo.at, mime: "image/jpeg", data });
    if (recording === recordingId) {
      jpegs.delete(photo.id);
      setState(photo.id, "sent");
    }
  } catch {
    if (recording === recordingId) setState(photo.id, "failed");
  }
}

/** Adds `image` to meeting `recording` at its second `at`: shown at once, sent. Settles once it went up or failed;
 *  false when the image could not be made a photo (not an image this browser reads, or too big even at low quality),
 *  which the strip says. */
export async function addPhoto(recording: string, at: number, image: ImageBitmap | Blob): Promise<boolean> {
  own(recording);
  let jpeg: Blob;
  try {
    jpeg = await deps.encode(image);
  } catch {
    if (recording === recordingId) {
      unusable += 1;
      notify();
    }
    return false;
  }
  if (recording !== recordingId) {
    // another meeting began while this one was made: it still goes to its own meeting, shown in neither strip
    try {
      const data = await base64(jpeg);
      void deps.post(recording, { id: deps.uuid(), at: Math.round(at * 10) / 10, mime: "image/jpeg", data }).catch(() => {});
    } catch {
      // unreadable blob on a superseded recording: settle cleanly without surfacing to the new recording
    }
    return true;
  }
  const photo: LivePhoto = { id: deps.uuid(), at: Math.round(at * 10) / 10, url: deps.objectURL(jpeg), state: "sending" };
  jpegs.set(photo.id, jpeg);
  photos = [...photos, photo];
  notify();
  await send(recording, photo);
  return true;
}

/** Sends a photo that failed again, under its own id (the hub keeps none twice). */
export function retryPhoto(id: string): Promise<void> {
  const photo = photos.find((p) => p.id === id && p.state === "failed");
  return photo ? send(recordingId, photo) : Promise.resolve();
}

async function base64(b: Blob): Promise<string> {
  const bytes = new Uint8Array(await b.arrayBuffer());
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
}
