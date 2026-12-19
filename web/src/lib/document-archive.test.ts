// @vitest-environment jsdom
import JSZip from "jszip";
import { describe, expect, it, vi } from "vitest";
import { prepareDocumentArchive, readDocumentZip } from "./document-archive";

function buildDocx(files: Record<string, string | Uint8Array>) {
  const zip = new JSZip();
  for (const [name, content] of Object.entries(files)) zip.file(name, content, { createFolders: false });
  return zip.generateAsync({ type: "arraybuffer", compression: "STORE" });
}

describe("document-archive OOXML relationships and budget validation", () => {
  it("skips malformed relationship Targets and case-insensitive External links without crashing preview", async () => {
    const bytes = await buildDocx({
      "[Content_Types].xml": "<Types/>",
      "_rels/.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
        <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
      </Relationships>`,
      "word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body><a:blip r:embed="rIdGood"/></w:body></w:document>`,
      "word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
        <Relationship Id="rIdBroken" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="http://[::1"/>
        <Relationship Id="rIdExtLower" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="http://[::1" TargetMode="external"/>
        <Relationship Id="rIdBadPct" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/missing%ZZ.png"/>
        <Relationship Id="rIdGood" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/ok.png"/>
      </Relationships>`,
      "word/media/ok.png": new Uint8Array([1, 2, 3, 4]),
    });

    const prepared = await prepareDocumentArchive(bytes, new AbortController().signal);
    const out = await JSZip.loadAsync(prepared);
    expect(out.file("word/document.xml")).not.toBeNull();
    expect(out.file("word/media/ok.png")).not.toBeNull();
  });

  it("resolves embedded media whose filename contains both a literal % and spaces", async () => {
    const payload = new Uint8Array([0x89, 0x50, 0x4e, 0x47]);
    const bytes = await buildDocx({
      "[Content_Types].xml": "<Types/>",
      "_rels/.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
        <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
      </Relationships>`,
      "word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body><a:blip r:embed="rIdPct"/></w:body></w:document>`,
      "word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
        <Relationship Id="rIdPct" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/100% chart.png"/>
      </Relationships>`,
      "word/media/100% chart.png": payload,
    });

    const prepared = await prepareDocumentArchive(bytes, new AbortController().signal);
    const out = await JSZip.loadAsync(prepared);
    expect(await out.file("word/media/100% chart.png")?.async("uint8array")).toEqual(payload);
  });

  it("does not deduct decompression budget when a part fails local-header validation", async () => {
    const zip = new JSZip();
    zip.file("bad.txt", "12345678", { createFolders: false });
    zip.file("good.txt", "abcdefgh", { createFolders: false });
    const bytes = await zip.generateAsync({ type: "arraybuffer", compression: "STORE" });
    // Set the local-header encrypted flag (bit 0 at offset + 6) on the first entry ("bad.txt").
    const view = new DataView(bytes);
    view.setUint16(6, view.getUint16(6, true) | 1, true);

    const archive = await readDocumentZip(bytes, new AbortController().signal, {
      entries: 10,
      partBytes: 8,
      totalBytes: 8,
    });
    const onRejected = vi.fn();
    await archive.file("bad.txt")!.async("string").catch(onRejected);
    expect(onRejected).toHaveBeenCalledTimes(1);

    // The rejected entry must not have consumed the 8-byte total budget needed for good.txt.
    await expect(archive.file("good.txt")!.async("string")).resolves.toBe("abcdefgh");
  });
});
