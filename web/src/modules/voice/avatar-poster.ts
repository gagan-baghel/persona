// The avatar's poster on the web call page (docs/assistant/voice.md 5.13 "Poster"): the portrait the avatar service
// renders now, shown in the square frame wherever the call has no video. `ready.avatar` and `avatar` frames name its
// version; this fetches the picture once per version through the hub (GET …/avatar/poster), decodes it before it is
// shown, reads the colour of its edge (the avatar's flat backdrop, which the frame takes behind the picture so a picture
// that is not square shows no bars), and keeps the last one per extension for the next call, so a call that starts
// again shows it at once. No version (an older extension, a service without the endpoint) is no poster, and the page is
// as it was; a call told there is no poster (any more) forgets the kept one too.

/** What a poster fetch brings: the picture and the version its ETag names (null when it names none). */
export interface AvatarPosterFetch {
  blob: Blob;
  version: string | null;
}

/** Where a poster is: none (no version, or not offered), loading (known, picture not decoded yet), ready, failed. */
export type AvatarPosterState = "none" | "loading" | "ready" | "failed";

export interface AvatarPosterSnapshot {
  avatarPosterState: AvatarPosterState;
  /** Object URL of the decoded poster while ready (also while a newer version loads). */
  avatarPoster: string | null;
  /** The poster's edge colour, `rgb(r, g, b)`, or null when it could not be read. */
  avatarPosterBackdrop: string | null;
}

export interface AvatarPosterDeps {
  /** Fetches the current poster; null when the hub has none (404) or the request failed. */
  fetchPoster?(): Promise<AvatarPosterFetch | null>;
  /** Names the extension (and its manager) whose last poster a later call may show at once. */
  cacheKey?: string;
  /** Turns a blob into a decoded, displayable URL and its edge colour (browser default; tests stub it). */
  decode?(blob: Blob): Promise<{ url: string; backdrop: string | null; release(): void }>;
  onChange(): void;
}

interface Loaded {
  version: string;
  url: string;
  backdrop: string | null;
  release(): void;
}

/** The last decoded poster of each extension on this page (by cacheKey). */
const lastPosters = new Map<string, Loaded>();

/** Forgets every kept poster (tests). */
export function resetAvatarPosterCache(): void {
  for (const p of lastPosters.values()) p.release();
  lastPosters.clear();
}

/** The colour around the portrait in `src`, as `rgb(r, g, b)`: the average of its top row and of its side columns down
 *  to three quarters of its height, drawn at 16×16. Not its foot: a portrait's lower edge is the body (shoulders,
 *  clothes), and the colour fills the picture's sides. Null where it cannot be read. */
export function edgeColor(src: CanvasImageSource): string | null {
  const n = 16;
  let ctx: CanvasRenderingContext2D | OffscreenCanvasRenderingContext2D | null = null;
  try {
    if (typeof OffscreenCanvas === "function") {
      ctx = new OffscreenCanvas(n, n).getContext("2d", { willReadFrequently: true });
    } else if (typeof document !== "undefined") {
      const c = document.createElement("canvas");
      c.width = c.height = n;
      ctx = c.getContext("2d", { willReadFrequently: true });
    }
    if (!ctx) return null;
    ctx.drawImage(src, 0, 0, n, n);
    const d = ctx.getImageData(0, 0, n, n).data;
    let r = 0, g = 0, b = 0, count = 0;
    for (let y = 0; y < n; y++) {
      for (let x = 0; x < n; x++) {
        if (y !== 0 && ((x !== 0 && x !== n - 1) || y >= (n * 3) / 4)) continue;
        const i = (y * n + x) * 4;
        if (d[i + 3]! < 200) continue; // a transparent edge says nothing about the backdrop
        r += d[i]!;
        g += d[i + 1]!;
        b += d[i + 2]!;
        count++;
      }
    }
    if (count < n) return null; // most of the edge is see-through
    return `rgb(${Math.round(r / count)}, ${Math.round(g / count)}, ${Math.round(b / count)})`;
  } catch {
    return null;
  }
}

/** The browser's decode: an object URL decoded by an <img> (so it paints at once) and its edge colour. */
async function browserDecode(blob: Blob): Promise<{ url: string; backdrop: string | null; release(): void }> {
  const url = URL.createObjectURL(blob);
  const release = () => URL.revokeObjectURL(url);
  try {
    const img = new Image();
    img.decoding = "async";
    img.src = url;
    await img.decode();
    return { url, backdrop: edgeColor(img), release };
  } catch (err) {
    release();
    throw err;
  }
}

export class AvatarPosterLoader {
  private wanted: string | null = null;
  private loaded: Loaded | null = null;
  private failed: string | null = null;
  /** Numbers the fetches: only the newest one's answer is taken; an older one's picture is let go at once. */
  private seq = 0;
  /** The version the newest fetch under way asks for (null: none under way). */
  private inflight: string | null = null;

  constructor(private readonly deps: AvatarPosterDeps) {
    const kept = deps.cacheKey !== undefined ? lastPosters.get(deps.cacheKey) : undefined;
    if (kept) this.loaded = kept;
  }

  getSnapshot(): AvatarPosterSnapshot {
    const shown = this.wanted !== null ? this.loaded : null;
    let state: AvatarPosterState = "none";
    if (this.wanted !== null) {
      if (shown) state = "ready";
      else if (this.failed === this.wanted) state = "failed";
      else state = "loading";
    }
    return { avatarPosterState: state, avatarPoster: shown?.url ?? null, avatarPosterBackdrop: shown?.backdrop ?? null };
  }

  /** The poster's edge colour while one is shown (null otherwise). */
  backdrop(): string | null {
    return this.wanted !== null ? (this.loaded?.backdrop ?? null) : null;
  }

  /** The call named poster `version` in `ready.avatar` or an `avatar` frame; null or none: the extension has no poster
   *  (any more), so the kept one is forgotten, here and for the next call, and a fetch under way is let go. */
  want(version: string | null | undefined): void {
    const v = version ?? null;
    if (!this.deps.fetchPoster) return;
    const before = this.wanted;
    this.wanted = v;
    if (v === null) {
      this.stopFetch();
      this.evict();
    } else if (this.loaded?.version !== v && this.failed !== v && this.inflight !== v) {
      void this.fetch(v);
    }
    if (before !== v) this.deps.onChange();
  }

  /** The call ended: nothing is wanted any more. The kept poster stays for the next call. */
  end(): void {
    this.stopFetch();
    if (this.wanted === null) return;
    this.wanted = null;
    this.deps.onChange();
  }

  /** The page could not show the poster at `url` (its <img> failed): the call's own fallback instead. */
  broken(url: string): void {
    if (!this.loaded || this.loaded.url !== url) return;
    const version = this.loaded.version;
    this.evict();
    if (this.wanted === version) this.failed = version;
    this.deps.onChange();
  }

  private stopFetch(): void {
    this.seq++;
    this.inflight = null;
  }

  private async fetch(version: string): Promise<void> {
    const seq = ++this.seq;
    this.inflight = version;
    let got: AvatarPosterFetch | null = null;
    try {
      got = (await this.deps.fetchPoster?.()) ?? null;
    } catch {
      got = null;
    }
    if (seq !== this.seq) return; // a newer fetch, or the call moved on: this answer is not wanted
    if (!got) {
      this.inflight = null;
      return this.fail(version);
    }
    let decoded: { url: string; backdrop: string | null; release(): void };
    try {
      decoded = await (this.deps.decode ?? browserDecode)(got.blob);
    } catch {
      if (seq !== this.seq) return;
      this.inflight = null;
      return this.fail(version);
    }
    if (seq !== this.seq) {
      decoded.release();
      return;
    }
    this.inflight = null;
    // The hub answers the poster it has now, which may be newer than the one the call was told of: that one is kept,
    // and the call's next avatar frame names it (no second fetch).
    this.keep({ version: got.version ?? version, ...decoded });
    this.deps.onChange();
  }

  private keep(next: Loaded): void {
    const prev = this.loaded;
    this.loaded = next;
    this.failed = null;
    const kept = this.deps.cacheKey !== undefined ? lastPosters.get(this.deps.cacheKey) : undefined;
    if (this.deps.cacheKey !== undefined) lastPosters.set(this.deps.cacheKey, next);
    letGo(kept, next);
    if (prev !== kept) letGo(prev, next);
  }

  /** Forgets the poster shown and the one kept for the next call, and lets their pictures go. */
  private evict(): void {
    const prev = this.loaded;
    this.loaded = null;
    let kept: Loaded | undefined;
    if (this.deps.cacheKey !== undefined) {
      kept = lastPosters.get(this.deps.cacheKey);
      lastPosters.delete(this.deps.cacheKey);
    }
    letGo(kept, null);
    if (prev !== kept) letGo(prev, null);
  }

  private fail(version: string): void {
    if (this.wanted !== version) return;
    this.failed = version;
    // The version the call names does not load (the hub has no poster, or not this one): the call's own fallback, and
    // a poster of another version, shown or kept, is not the avatar's portrait any more.
    if (this.loaded && this.loaded.version !== version) this.evict();
    this.deps.onChange();
  }
}

/** Lets a poster's picture go a moment later (the page may still show it for a frame), unless it is `still`. */
function letGo(p: Loaded | null | undefined, still: Loaded | null): void {
  if (p && p !== still) setTimeout(() => p.release(), RELEASE_AFTER_MS);
}

/** How long a replaced poster's object URL lives on: the page may still draw it for a frame. */
export const RELEASE_AFTER_MS = 1000;
