/** Browser clipboard surface required to write a PNG image. */
export interface ImageClipboardEnv {
  isSecureContext: boolean;
  clipboard?: {
    write?: (items: ClipboardItem[]) => Promise<void>;
  };
  ClipboardItem?: typeof ClipboardItem;
}

export type ImageClipboardAvailability = "available" | "insecure_context" | "unsupported";

export type CopyImageResult =
  | { ok: true; pageCount: number }
  | { ok: false; reason: "insecure_context" | "unsupported" | "failed"; error?: unknown };

/** Read the current global clipboard environment safely. */
export function defaultImageClipboardEnv(): ImageClipboardEnv {
  return {
    isSecureContext: typeof window !== "undefined" && Boolean(window.isSecureContext),
    clipboard: typeof navigator !== "undefined" ? navigator.clipboard : undefined,
    ClipboardItem: typeof ClipboardItem !== "undefined" ? ClipboardItem : undefined,
  };
}

/** Check whether the current origin and browser support writing PNG images to the clipboard. */
export function checkImageClipboardAvailability(
  env: ImageClipboardEnv = defaultImageClipboardEnv(),
): ImageClipboardAvailability {
  if (!env.isSecureContext) return "insecure_context";
  if (typeof env.clipboard?.write !== "function" || typeof env.ClipboardItem !== "function") {
    return "unsupported";
  }
  return "available";
}

function isTypeError(error: unknown): boolean {
  return (
    error instanceof TypeError ||
    (typeof error === "object" && error !== null && (error as { name?: unknown }).name === "TypeError")
  );
}

/**
 * Copy the first rendered PNG blob to the clipboard while preserving transient user activation.
 *
 * Both `captureBlobs()` and `navigator.clipboard.write([new ClipboardItem({ "image/png": firstBlobPromise })])`
 * are initiated synchronously inside the click callback before any `await`, avoiding `NotAllowedError`
 * in Safari or slow long-card exports when async rendering outlives user activation.
 *
 * If an older `ClipboardItem` or `clipboard.write` implementation rejects a `Promise<Blob>` value with
 * a `TypeError`, falls back to writing the resolved `Blob` once rendering completes.
 */
export function copyExportedImage(
  captureBlobs: () => Promise<Blob[]>,
  env: ImageClipboardEnv = defaultImageClipboardEnv(),
): Promise<CopyImageResult> {
  const availability = checkImageClipboardAvailability(env);
  if (availability !== "available") {
    return Promise.resolve({ ok: false, reason: availability });
  }

  const write = env.clipboard!.write!.bind(env.clipboard);
  const ClipboardItemCtor = env.ClipboardItem!;

  let blobsPromise: Promise<Blob[]>;
  try {
    blobsPromise = captureBlobs();
  } catch (error) {
    return Promise.resolve({ ok: false, reason: "failed", error });
  }

  const firstBlobPromise = blobsPromise.then((blobs) => {
    const first = blobs[0];
    if (!first) throw new Error("No image produced");
    return first;
  });
  // Suppress unhandled rejection warnings when clipboard.write rejects before consuming
  // firstBlobPromise, or when ClipboardItem rejects a Promise value synchronously.
  void blobsPromise.catch(() => {});
  void firstBlobPromise.catch(() => {});

  let item: ClipboardItem | null = null;
  let itemCtorFailed = false;
  try {
    item = new ClipboardItemCtor({ "image/png": firstBlobPromise });
  } catch (error) {
    if (!isTypeError(error)) {
      return Promise.resolve({ ok: false, reason: "failed", error });
    }
    itemCtorFailed = true;
  }

  let promiseWrite: Promise<void> | null = null;
  if (item !== null) {
    try {
      promiseWrite = write([item]);
    } catch (error) {
      if (!isTypeError(error)) {
        return Promise.resolve({ ok: false, reason: "failed", error });
      }
      itemCtorFailed = true;
    }
  }

  return finishCopy(blobsPromise, firstBlobPromise, promiseWrite, itemCtorFailed, write, ClipboardItemCtor);
}

async function finishCopy(
  blobsPromise: Promise<Blob[]>,
  firstBlobPromise: Promise<Blob>,
  promiseWrite: Promise<void> | null,
  fallbackToResolvedBlob: boolean,
  write: (items: ClipboardItem[]) => Promise<void>,
  ClipboardItemCtor: typeof ClipboardItem,
): Promise<CopyImageResult> {
  try {
    if (promiseWrite !== null) {
      try {
        const [, , blobs] = await Promise.all([promiseWrite, firstBlobPromise, blobsPromise]);
        return { ok: true, pageCount: blobs.length };
      } catch (error) {
        if (!isTypeError(error)) {
          return { ok: false, reason: "failed", error };
        }
        // Only fall back to resolved Blob when captureBlobs itself succeeded; if captureBlobs
        // rejected with a TypeError, awaiting firstBlobPromise below rethrows without retrying write.
        const [first, blobs] = await Promise.all([firstBlobPromise, blobsPromise]);
        await write([new ClipboardItemCtor({ "image/png": first })]);
        return { ok: true, pageCount: blobs.length };
      }
    }

    if (fallbackToResolvedBlob) {
      const [first, blobs] = await Promise.all([firstBlobPromise, blobsPromise]);
      await write([new ClipboardItemCtor({ "image/png": first })]);
      return { ok: true, pageCount: blobs.length };
    }

    return { ok: false, reason: "failed" };
  } catch (error) {
    return { ok: false, reason: "failed", error };
  }
}
