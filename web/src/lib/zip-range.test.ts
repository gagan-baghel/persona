import JSZip from "jszip";
import { describe, expect, it } from "vitest";
import { findDirectory, IWORK_PREVIEWS, readDirectory, readZipEntry } from "./zip-range";

async function pages(files: Record<string, Uint8Array | string>, compression: "STORE" | "DEFLATE" = "STORE") {
  const z = new JSZip();
  for (const [name, data] of Object.entries(files)) z.file(name, data, { compression });
  return z.generateAsync({ type: "uint8array" });
}

function reader(bytes: Uint8Array) {
  const calls: [number, number][] = [];
  return {
    calls,
    read: async (s: number, e: number) => {
      calls.push([s, e]);
      return bytes.slice(s, e);
    },
  };
}

describe("readZipEntry", () => {
  it("reads the best preview with a few ranges, not the whole file", async () => {
    const big = new Uint8Array(400_000).map((_, i) => (i * 7) & 255); // the document's own data, not read
    const jpg = new Uint8Array([0xff, 0xd8, 0xff, 1, 2, 3]);
    const bytes = await pages({ "Index/Document.iwa": big, "preview.jpg": jpg, "preview-micro.jpg": new Uint8Array([9]) });
    const r = reader(bytes);
    const got = await readZipEntry(r.read, bytes.length, IWORK_PREVIEWS);
    expect(got?.name).toBe("preview.jpg");
    expect([...got!.data]).toEqual([...jpg]);
    expect(r.calls.length).toBeLessThanOrEqual(3);
    expect(r.calls.reduce((n, [s, e]) => n + e - s, 0)).toBeLessThan(bytes.length / 3);
  });

  it("prefers the PDF of every page, inflates deflated entries, matches names without case", async () => {
    const pdf = new TextEncoder().encode("%PDF-1.4 " + "x".repeat(5000));
    const bytes = await pages({ "QuickLook/preview.PDF": pdf, "preview.jpg": "jpg" }, "DEFLATE");
    const got = await readZipEntry(reader(bytes).read, bytes.length, IWORK_PREVIEWS);
    expect(got?.name).toBe("QuickLook/preview.PDF");
    expect(new TextDecoder().decode(got!.data)).toBe(new TextDecoder().decode(pdf));
  });

  it("bounds actual inflated bytes even when the directory understates their size", async () => {
    const bytes = await pages({ "preview.jpg": "x".repeat(1 << 20) }, "DEFLATE");
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    const end = bytes.length - 22;
    const central = view.getUint32(end + 16, true);
    view.setUint32(central + 24, 1, true); // uncompressed size, forged in the directory
    const limit = 16 << 10;
    expect(bytes.length).toBeLessThan(limit);
    expect(await readZipEntry(reader(bytes).read, bytes.length, IWORK_PREVIEWS, limit)).toBeNull();
  });

  it("accepts a deflated preview exactly at the limit", async () => {
    const limit = 16 << 10;
    const bytes = await pages({ "preview.jpg": "x".repeat(limit) }, "DEFLATE");
    const result = await readZipEntry(reader(bytes).read, bytes.length, IWORK_PREVIEWS, limit);
    expect(result?.data.length).toBe(limit);
  });

  it("rejects an oversized directory before requesting it", async () => {
    const tail = new Uint8Array(22);
    const view = new DataView(tail.buffer);
    view.setUint32(0, 0x06054b50, true);
    view.setUint32(12, (64 << 20) + 1, true);
    view.setUint32(16, 1, true);
    const calls: [number, number][] = [];
    const read = async (start: number, end: number) => {
      calls.push([start, end]);
      return tail;
    };
    expect(await readZipEntry(read, 100 << 20, IWORK_PREVIEWS)).toBeNull();
    expect(calls).toHaveLength(1);
  });

  it("says null for no preview or no zip", async () => {
    const bytes = await pages({ "Index/Document.iwa": "x" });
    expect(await readZipEntry(reader(bytes).read, bytes.length, IWORK_PREVIEWS)).toBeNull();
    const junk = new TextEncoder().encode("not a zip at all");
    expect(await readZipEntry(reader(junk).read, junk.length, IWORK_PREVIEWS)).toBeNull();
  });

  it("ignores PK\\x05\\x06 inside archive comments, rejects encrypted or truncated records, and returns null on corrupt deflate", async () => {
    const jpg = new Uint8Array([0xff, 0xd8, 0xff, 0xe0]);
    const base = await pages({ "preview.jpg": jpg });
    // Append a 24-byte archive comment containing a fake EOCD signature PK\x05\x06 near the end.
    const comment = new Uint8Array(24);
    new DataView(comment.buffer).setUint32(0, 0x06054b50, true);
    const withComment = new Uint8Array(base.length + comment.length);
    withComment.set(base, 0);
    new DataView(withComment.buffer).setUint16(base.length - 2, comment.length, true);
    withComment.set(comment, base.length);
    const got = await readZipEntry(reader(withComment).read, withComment.length, IWORK_PREVIEWS);
    expect(got?.name).toBe("preview.jpg");
    expect([...got!.data]).toEqual([...jpg]);

    // ZIP64 count sentinel 0xffff is rejected.
    const zip64Count = new Uint8Array(22);
    const zView = new DataView(zip64Count.buffer);
    zView.setUint32(0, 0x06054b50, true);
    zView.setUint16(10, 0xffff, true);
    expect(findDirectory(zip64Count)).toBeNull();

    // Truncated central-directory record stops without emitting a partial entry.
    const truncDir = new Uint8Array(50);
    const dView = new DataView(truncDir.buffer);
    dView.setUint32(0, 0x02014b50, true);
    dView.setUint16(28, 20, true); // nameLen = 20, but only 4 bytes follow header
    expect(readDirectory(truncDir, 1)).toEqual([]);

    // Encrypted stored entry (general-purpose bit 0) returns null rather than ciphertext.
    const encrypted = base.slice();
    const encEnd = encrypted.length - 22;
    const encCentral = new DataView(encrypted.buffer).getUint32(encEnd + 16, true);
    new DataView(encrypted.buffer).setUint16(encCentral + 8, 1, true);
    expect(await readZipEntry(reader(encrypted).read, encrypted.length, IWORK_PREVIEWS)).toBeNull();

    // Corrupt deflate stream resolves to null instead of rejecting.
    const deflated = await pages({ "preview.jpg": "x".repeat(512) }, "DEFLATE");
    const corrupt = deflated.slice();
    const localStart = 30 + corrupt[26] + (corrupt[27] << 8) + corrupt[28] + (corrupt[29] << 8);
    corrupt.fill(0xff, localStart, localStart + 12);
    await expect(readZipEntry(reader(corrupt).read, corrupt.length, IWORK_PREVIEWS)).resolves.toBeNull();
  });

  it("falls back to a smaller preview when an earlier candidate exceeds maxSize or uses an unsupported method", async () => {
    const jpg = new Uint8Array([0xff, 0xd8, 0xff, 0xdb, 1, 2]);
    const limit = 16 << 10;
    const oversizedPdf = await pages({ "QuickLook/Preview.pdf": "x".repeat(limit * 3), "QuickLook/Thumbnail.jpg": jpg });
    const got = await readZipEntry(reader(oversizedPdf).read, oversizedPdf.length, IWORK_PREVIEWS, limit);
    expect(got?.name).toBe("QuickLook/Thumbnail.jpg");
    expect([...got!.data]).toEqual([...jpg]);

    const unsupportedMethod = await pages({ "preview.jpg": "bad", "preview-web.jpg": jpg });
    const end = unsupportedMethod.length - 22;
    const central = new DataView(unsupportedMethod.buffer).getUint32(end + 16, true);
    new DataView(unsupportedMethod.buffer).setUint16(central + 10, 9, true); // Deflate64 on preview.jpg
    const fallback = await readZipEntry(reader(unsupportedMethod).read, unsupportedMethod.length, IWORK_PREVIEWS);
    expect(fallback?.name).toBe("preview-web.jpg");
    expect([...fallback!.data]).toEqual([...jpg]);
  });

  it("reads an entry whose local header extra field exceeds 1024 bytes", async () => {
    const nameBytes = new TextEncoder().encode("preview.jpg");
    const extraLen = 2048;
    const jpg = new Uint8Array([0xff, 0xd8, 0xff, 0xe0, 4, 5, 6, 7]);
    const localLen = 30 + nameBytes.length + extraLen + jpg.length;
    const centralLen = 46 + nameBytes.length;
    const zip = new Uint8Array(localLen + centralLen + 22);
    const view = new DataView(zip.buffer);
    view.setUint32(0, 0x04034b50, true);
    view.setUint16(8, 0, true);
    view.setUint32(18, jpg.length, true);
    view.setUint32(22, jpg.length, true);
    view.setUint16(26, nameBytes.length, true);
    view.setUint16(28, extraLen, true);
    zip.set(nameBytes, 30);
    zip.set(jpg, 30 + nameBytes.length + extraLen);
    view.setUint32(localLen, 0x02014b50, true);
    view.setUint16(localLen + 10, 0, true);
    view.setUint32(localLen + 20, jpg.length, true);
    view.setUint32(localLen + 24, jpg.length, true);
    view.setUint16(localLen + 28, nameBytes.length, true);
    view.setUint32(localLen + 42, 0, true);
    zip.set(nameBytes, localLen + 46);
    const eocd = localLen + centralLen;
    view.setUint32(eocd, 0x06054b50, true);
    view.setUint16(eocd + 10, 1, true);
    view.setUint32(eocd + 12, centralLen, true);
    view.setUint32(eocd + 16, localLen, true);

    const got = await readZipEntry(reader(zip).read, zip.length, IWORK_PREVIEWS);
    expect(got?.name).toBe("preview.jpg");
    expect([...got!.data]).toEqual([...jpg]);
  });

  it("skips candidates with out-of-bounds offsets or mismatched stored sizes without issuing invalid ranges", async () => {
    const jpg = new Uint8Array([0xff, 0xd8, 0xff, 0xdb, 9, 8, 7]);
    const strictRead = (bytes: Uint8Array) => {
      const calls: [number, number][] = [];
      return {
        calls,
        read: async (s: number, e: number) => {
          if (!Number.isSafeInteger(s) || !Number.isSafeInteger(e) || s < 0 || e < s || e > bytes.length) {
            throw new Error(`Invalid file range: [${s}, ${e})`);
          }
          calls.push([s, e]);
          return bytes.slice(s, e);
        },
      };
    };

    // Corrupt local-header offset past EOF on preview.jpg must fall back to preview-web.jpg.
    const badOffset = await pages({ "preview.jpg": "bad", "preview-web.jpg": jpg });
    const badOffsetView = new DataView(badOffset.buffer, badOffset.byteOffset, badOffset.byteLength);
    const badOffsetCentral = badOffsetView.getUint32(badOffset.length - 22 + 16, true);
    badOffsetView.setUint32(badOffsetCentral + 42, badOffset.length + 100, true);
    const gotFromBadOffset = await readZipEntry(strictRead(badOffset).read, badOffset.length, IWORK_PREVIEWS);
    expect(gotFromBadOffset?.name).toBe("preview-web.jpg");
    expect([...gotFromBadOffset!.data]).toEqual([...jpg]);

    // Stored entry with compSize !== size must be rejected in favor of preview-web.jpg.
    const badStoredSize = await pages({ "preview.jpg": "bad", "preview-web.jpg": jpg }, "STORE");
    const badStoredView = new DataView(badStoredSize.buffer, badStoredSize.byteOffset, badStoredSize.byteLength);
    const badStoredCentral = badStoredView.getUint32(badStoredSize.length - 22 + 16, true);
    badStoredView.setUint32(badStoredCentral + 24, 999, true);
    const gotFromBadStored = await readZipEntry(strictRead(badStoredSize).read, badStoredSize.length, IWORK_PREVIEWS);
    expect(gotFromBadStored?.name).toBe("preview-web.jpg");
    expect([...gotFromBadStored!.data]).toEqual([...jpg]);

    // Invalid or too-small fileSize returns null immediately without calling read.
    const empty = strictRead(new Uint8Array(0));
    for (const size of [-1, 0, 21, Number.NaN]) {
      expect(await readZipEntry(empty.read, size, IWORK_PREVIEWS)).toBeNull();
    }
    expect(empty.calls).toEqual([]);
  });

  it("reads the central directory from where.offset when the tail read is shorter than expected", async () => {
    const jpg = new Uint8Array([0xff, 0xd8, 0xff, 0xe0, 1, 2, 3]);
    const bytes = await pages({ "preview.jpg": jpg });
    const eocdOnly = bytes.slice(bytes.length - 22);
    const calls: [number, number][] = [];
    const read = async (s: number, e: number) => {
      calls.push([s, e]);
      // First call (tail) simulates a short response containing only the 22-byte EOCD.
      if (calls.length === 1) return eocdOnly;
      return bytes.slice(s, e);
    };
    const got = await readZipEntry(read, bytes.length, IWORK_PREVIEWS);
    expect(got?.name).toBe("preview.jpg");
    expect([...got!.data]).toEqual([...jpg]);
  });
});
