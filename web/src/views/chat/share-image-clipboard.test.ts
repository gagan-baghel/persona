// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest";
import {
  checkImageClipboardAvailability,
  copyExportedImage,
  type ImageClipboardEnv,
} from "./share-image-clipboard";

class PromiseAwareClipboardItem {
  readonly items: Record<string, Blob | Promise<Blob>>;
  constructor(data: Record<string, Blob | Promise<Blob>>) {
    this.items = data;
  }
}

class BlobOnlyClipboardItem {
  readonly items: Record<string, Blob>;
  constructor(data: Record<string, Blob | Promise<Blob>>) {
    for (const value of Object.values(data)) {
      if (!(value instanceof Blob)) {
        throw new TypeError("ClipboardItem value must be a Blob");
      }
    }
    this.items = data as Record<string, Blob>;
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("share-image-clipboard helper (#31767)", () => {
  it("reports insecure_context before unsupported when window.isSecureContext is false", () => {
    expect(checkImageClipboardAvailability({ isSecureContext: false })).toBe("insecure_context");
    expect(
      checkImageClipboardAvailability({
        isSecureContext: true,
        clipboard: {},
        ClipboardItem: PromiseAwareClipboardItem as unknown as typeof ClipboardItem,
      }),
    ).toBe("unsupported");
    expect(
      checkImageClipboardAvailability({
        isSecureContext: true,
        clipboard: { write: vi.fn() },
        ClipboardItem: undefined,
      }),
    ).toBe("unsupported");
    expect(
      checkImageClipboardAvailability({
        isSecureContext: true,
        clipboard: { write: vi.fn() },
        ClipboardItem: PromiseAwareClipboardItem as unknown as typeof ClipboardItem,
      }),
    ).toBe("available");
  });

  it("skips captureBlobs and returns insecure_context or unsupported immediately", async () => {
    const capture = vi.fn(async () => [new Blob(["png"], { type: "image/png" })]);

    const insecure = await copyExportedImage(capture, { isSecureContext: false });
    expect(insecure).toEqual({ ok: false, reason: "insecure_context" });

    const unsupported = await copyExportedImage(capture, {
      isSecureContext: true,
      clipboard: {},
      ClipboardItem: undefined,
    });
    expect(unsupported).toEqual({ ok: false, reason: "unsupported" });
    expect(capture).not.toHaveBeenCalled();
  });

  it("invokes clipboard.write synchronously with a Promise<Blob> ClipboardItem before rendering settles", async () => {
    const pending = deferred<Blob[]>();
    const received: PromiseAwareClipboardItem[] = [];
    const write = vi.fn(async (items: ClipboardItem[]) => {
      const first = items[0] as unknown as PromiseAwareClipboardItem;
      received.push(first);
      const payload = first.items["image/png"];
      if (payload instanceof Promise) {
        await payload;
      }
    });
    const env: ImageClipboardEnv = {
      isSecureContext: true,
      clipboard: { write },
      ClipboardItem: PromiseAwareClipboardItem as unknown as typeof ClipboardItem,
    };

    const copyPromise = copyExportedImage(() => pending.promise, env);

    // Synchronous assertion before any await: user gesture is preserved.
    expect(write).toHaveBeenCalledTimes(1);
    expect(received).toHaveLength(1);
    expect(received[0]!.items["image/png"]).toBeInstanceOf(Promise);

    const png1 = new Blob(["page-1"], { type: "image/png" });
    const png2 = new Blob(["page-2"], { type: "image/png" });
    pending.resolve([png1, png2]);

    const result = await copyPromise;
    expect(result).toEqual({ ok: true, pageCount: 2 });
    await expect(received[0]!.items["image/png"]).resolves.toBe(png1);
  });

  it("falls back to a resolved Blob when ClipboardItem rejects Promise values synchronously", async () => {
    const png = new Blob(["legacy-ctor"], { type: "image/png" });
    const received: BlobOnlyClipboardItem[] = [];
    const write = vi.fn(async (items: ClipboardItem[]) => {
      received.push(items[0] as unknown as BlobOnlyClipboardItem);
    });
    const env: ImageClipboardEnv = {
      isSecureContext: true,
      clipboard: { write },
      ClipboardItem: BlobOnlyClipboardItem as unknown as typeof ClipboardItem,
    };

    const result = await copyExportedImage(async () => [png], env);
    expect(result).toEqual({ ok: true, pageCount: 1 });
    expect(write).toHaveBeenCalledTimes(1);
    expect(received[0]!.items["image/png"]).toBe(png);
  });

  it("falls back to a resolved Blob when clipboard.write rejects a Promise<Blob> item with TypeError", async () => {
    const png = new Blob(["legacy-write"], { type: "image/png" });
    const payloads: Array<Blob | Promise<Blob>> = [];
    const write = vi.fn(async (items: ClipboardItem[]) => {
      const item = items[0] as unknown as PromiseAwareClipboardItem;
      payloads.push(item.items["image/png"]!);
      if (!(item.items["image/png"] instanceof Blob)) {
        throw new TypeError("Only resolved Blob payloads are supported");
      }
    });
    const env: ImageClipboardEnv = {
      isSecureContext: true,
      clipboard: { write },
      ClipboardItem: PromiseAwareClipboardItem as unknown as typeof ClipboardItem,
    };

    const result = await copyExportedImage(async () => [png], env);
    expect(result).toEqual({ ok: true, pageCount: 1 });
    expect(write).toHaveBeenCalledTimes(2);
    expect(payloads[0]).toBeInstanceOf(Promise);
    expect(payloads[1]).toBe(png);
  });

  it("does not retry clipboard.write when captureBlobs itself rejects with a TypeError or yields empty blobs", async () => {
    const write = vi.fn(async (items: ClipboardItem[]) => {
      const item = items[0] as unknown as PromiseAwareClipboardItem;
      await item.items["image/png"];
    });
    const env: ImageClipboardEnv = {
      isSecureContext: true,
      clipboard: { write },
      ClipboardItem: PromiseAwareClipboardItem as unknown as typeof ClipboardItem,
    };

    const typeErrResult = await copyExportedImage(async () => {
      throw new TypeError("canvas failure");
    }, env);
    expect(typeErrResult.ok).toBe(false);
    expect(typeErrResult.ok ? null : typeErrResult.reason).toBe("failed");
    expect(write).toHaveBeenCalledTimes(1);

    const emptyResult = await copyExportedImage(async () => [], env);
    expect(emptyResult.ok).toBe(false);
    expect(emptyResult.ok ? null : emptyResult.reason).toBe("failed");
    expect(write).toHaveBeenCalledTimes(2);
  });

  it("does not retry on NotAllowedError and suppresses unhandled rejection if capture later fails", async () => {
    const pending = deferred<Blob[]>();
    const notAllowed = new DOMException("Write permission denied", "NotAllowedError");
    const write = vi.fn(async () => {
      throw notAllowed;
    });
    const env: ImageClipboardEnv = {
      isSecureContext: true,
      clipboard: { write },
      ClipboardItem: PromiseAwareClipboardItem as unknown as typeof ClipboardItem,
    };

    const result = await copyExportedImage(() => pending.promise, env);
    expect(result).toEqual({ ok: false, reason: "failed", error: notAllowed });
    expect(write).toHaveBeenCalledTimes(1);

    // Rejecting captureBlobs after clipboard.write already failed must not cause an unhandled rejection.
    pending.reject(new Error("late capture error"));
    await Promise.resolve();
  });
});
