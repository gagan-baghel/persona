import { findDirectory, inflatePreviewEntry, readDirectory, type ZipEntry } from "./zip-range";
import { DocumentPreviewLimit } from "./document-preview-limits";
import { prepareIwaPart } from "./workbook-iwa";

export interface DocumentParts {
  file(name: string): { async(type: "string" | "base64"): Promise<string> } | null;
}

const ARCHIVE_LIMITS = { entries: 4096, partBytes: 8 << 20, totalBytes: 32 << 20 };

function archiveEntries(data: ArrayBuffer, limits: typeof ARCHIVE_LIMITS) {
  const bytes = new Uint8Array(data);
  const directory = findDirectory(bytes.subarray(Math.max(0, bytes.length - 66 * 1024)));
  if (!directory || directory.count > limits.entries || directory.size > 2 << 20 || directory.offset + directory.size > bytes.length) throw new DocumentPreviewLimit();
  const entries = readDirectory(bytes.subarray(directory.offset, directory.offset + directory.size), directory.count);
  if (entries.length !== directory.count) throw new DocumentPreviewLimit();
  const names = new Set<string>();
  for (const entry of entries) {
    const name = entry.name;
    if (!name || name.startsWith("/") || name.includes("\\") || name.split("/").includes("..") || names.has(name)) throw new DocumentPreviewLimit();
    names.add(name);
  }
  return { entries, directoryStart: directory.offset };
}

export async function readDocumentZip(data: ArrayBuffer, signal: AbortSignal, limits = ARCHIVE_LIMITS) {
  const { entries, directoryStart } = archiveEntries(data, limits);
  const { default: JSZip } = await import("jszip");
  const result = new JSZip();
  const header = new DataView(data);
  let remaining = limits.totalBytes;
  const byName = new Map(entries.map(entry => [entry.name, entry]));
  const loaded = new Map<string, Promise<Uint8Array>>();
  async function unpack(entry: ZipEntry) {
    signal.throwIfAborted();
    const { offset, method } = entry;
    if (entry.size > limits.partBytes || entry.size > remaining) throw new DocumentPreviewLimit();
    if (entry.encrypted || (method !== 0 && method !== 8) || offset + 30 > directoryStart || header.getUint32(offset, true) !== 0x04034b50 ||
        (header.getUint16(offset + 6, true) & 1) || header.getUint16(offset + 8, true) !== method) throw new DocumentPreviewLimit();
    const start = offset + 30 + header.getUint16(offset + 26, true) + header.getUint16(offset + 28, true);
    if (start + entry.compSize > directoryStart) throw new DocumentPreviewLimit();
    remaining -= entry.size;
    const raw = new Uint8Array(data, start, entry.compSize);
    const payload = method === 0 ? raw : await inflatePreviewEntry(raw, entry.size, signal);
    if (!payload || payload.length !== entry.size) throw new DocumentPreviewLimit();
    return payload;
  }
  function read(entry: ZipEntry) {
    let value = loaded.get(entry.name);
    if (!value) {
      value = unpack(entry);
      loaded.set(entry.name, value);
    }
    return value;
  }
  function file(name: string) {
    const entry = byName.get(name);
    if (!entry || name.endsWith("/")) return null;
    return { async: async (type: "string" | "base64") => {
      const payload = await read(entry);
      result.file(name, payload, { createFolders: false });
      return result.file(name)!.async(type);
    } };
  }
  return { entries, read, file };
}

const WORD_XML_PARTS = new Set(["officeDocument", "styles", "settings", "numbering", "fontTable", "header", "footer", "theme", "footnotes", "endnotes", "core-properties", "extended-properties", "custom-properties", "comments", "commentsExtended"]);

function decodePercentPath(encoded: string): string {
  try {
    return decodeURIComponent(encoded);
  } catch {
    return encoded.replace(/(?:%[0-9a-fA-F]{2})+/g, (seq) => {
      try {
        return decodeURIComponent(seq);
      } catch {
        return seq;
      }
    });
  }
}

export async function prepareDocumentArchive(data: ArrayBuffer, signal: AbortSignal, onPartial?: () => void) {
  const archive = await readDocumentZip(data, signal);
  const { default: JSZip } = await import("jszip");
  const zip = new JSZip();
  const byName = new Map(archive.entries.map(entry => [entry.name, entry]));
  const required = new Set(["[Content_Types].xml", "_rels/.rels", "word/document.xml"]);
  const resources = new Set<string>();
  for (const name of required) {
    const entry = byName.get(name);
    if (!entry) continue;
    let bytes;
    try { bytes = await archive.read(entry); }
    catch (error) {
      if (!(error instanceof DocumentPreviewLimit) || !onPartial || name === "word/document.xml" || name === "_rels/.rels" || name === "[Content_Types].xml") throw error;
      onPartial();
      continue;
    }
    zip.file(name, bytes, { createFolders: false });
    if (!name.endsWith(".rels")) {
      const split = name.lastIndexOf("/") + 1;
      required.add(`${name.slice(0, split)}_rels/${name.slice(split)}.rels`);
      continue;
    }
    const folder = name.slice(0, name.lastIndexOf("_rels/"));
    const owner = folder + name.slice(name.lastIndexOf("_rels/") + 6, -5);
    const ownerEntry = byName.get(owner);
    const ownerXml = ownerEntry ? new TextDecoder().decode(await archive.read(ownerEntry)) : "";
    const ids = new Set<string>();
    for (const match of ownerXml.matchAll(/\s[\w.-]+:(?:embed|link|id|relid)\s*=\s*["']([^"']+)["']/g)) ids.add(match[1]);
    const rels = new DOMParser().parseFromString(new TextDecoder().decode(bytes), "application/xml");
    for (const rel of rels.getElementsByTagNameNS("*", "Relationship")) {
      const target = rel.getAttribute("Target");
      const mode = rel.getAttribute("TargetMode")?.trim().toLowerCase();
      if (!target || mode === "external") continue;
      let url: URL;
      try {
        url = new URL(target, `https://document.invalid/${folder}`);
      } catch {
        continue;
      }
      if (url.origin !== "https://document.invalid") continue;
      const encoded = url.pathname.slice(1);
      const path = byName.has(encoded) ? encoded : decodePercentPath(encoded);
      const type = rel.getAttribute("Type")?.split("/").pop();
      if (type === "image" || type === "font" || type === "aFChunk") {
        if (ids.has(rel.getAttribute("Id") ?? "")) resources.add(path);
      } else if (type && WORD_XML_PARTS.has(type)) required.add(path);
    }
  }
  for (const name of resources) {
    const entry = byName.get(name);
    if (!entry) continue;
    try { zip.file(name, await archive.read(entry), { createFolders: false }); }
    catch (error) { if (!(error instanceof DocumentPreviewLimit)) throw error; onPartial?.(); }
  }
  return zip.generateAsync({ type: "arraybuffer", compression: "STORE" });
}

export async function prepareWorkbookBytes(data: ArrayBuffer, ext: string, signal: AbortSignal, iwaLimits: Pick<typeof ARCHIVE_LIMITS, "partBytes" | "totalBytes"> = ARCHIVE_LIMITS) {
  const bytes = new Uint8Array(data);
  if (bytes[0] === 0x50 && bytes[1] === 0x4b) {
    let remaining = iwaLimits.totalBytes;
    let hasIwa = false;
    const archive = await readDocumentZip(data, signal, { ...ARCHIVE_LIMITS, partBytes: 64 << 20, totalBytes: 128 << 20 });
    const { default: JSZip } = await import("jszip");
    const zip = new JSZip();
    for (const entry of archive.entries) {
      const name = entry.name;
      if (name.endsWith("/") || /^(?:xl\/(?:media|embeddings)|Pictures|Data)\//i.test(name)) continue;
      let payload = await archive.read(entry);
      if (name.endsWith(".iwa")) {
        const part = prepareIwaPart(payload, Math.min(remaining, iwaLimits.partBytes));
        remaining -= part.size;
        hasIwa = true;
        payload = part.bytes;
      }
      zip.file(name, payload, { createFolders: false });
    }
    if (ext === "numbers" && !hasIwa) throw new DocumentPreviewLimit();
    return zip.generateAsync({ type: "arraybuffer", compression: "STORE" });
  }
  const compoundFile = [0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1].every((value, index) => bytes[index] === value);
  const biff = bytes[0] === 0x09 && [0x00, 0x02, 0x04, 0x08].includes(bytes[1]);
  if (ext === "xls" && (compoundFile || biff)) return data;
  throw new DocumentPreviewLimit();
}
