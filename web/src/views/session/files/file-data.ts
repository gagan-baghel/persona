// What the file viewer's views share: a binary file's bytes and the code coloring's classes. Kept out of FileView,
// which imports the notebook and Office views, so they never import it back.
import { fileDownloadURL } from "../../../lib/api";
import { fetchWithAuth } from "../../../lib/url-sign";
import { type FileContent } from "../../../lib/files";
import { base64Bytes } from "../../../lib/file-panels";
import type { TokenKind } from "../../../lib/files-syntax";
import { t } from "../../../i18n";
import { DocumentPreviewLimit } from "../../../lib/document-preview-limits";
import { boundedBlobReader } from "../../../lib/bounded-blob";

export async function previewResponseBytes(response: Response, signal: AbortSignal, maxBytes: number): Promise<ArrayBuffer> {
  const length = response.headers.get("Content-Length");
  if (length !== null && Number(length) > maxBytes) {
    await response.body?.cancel();
    throw new DocumentPreviewLimit();
  }
  const mime = response.headers.get("Content-Type")?.split(";")[0].trim() ?? "";
  try {
    const blob = await boundedBlobReader({ maxBytes, mimeTypes: [mime] })(response, signal);
    return await blob.arrayBuffer();
  } catch (error) {
    if (error instanceof Error && error.message === "Binary response exceeds blob limit") throw new DocumentPreviewLimit();
    throw error;
  }
}

/** A binary file's whole bytes: from file/download when the hub streams it, else the base64 an older hub sent. */
export async function fileBytes(mid: string, f: FileContent, cwd: string | undefined, signal: AbortSignal, maxBytes: number): Promise<ArrayBuffer> {
  signal.throwIfAborted();
  if (f.size > maxBytes) throw new DocumentPreviewLimit();
  if (!f.stream && typeof f.data === "string") {
    if (f.truncated) throw new Error(t("session-files-fileview.hub_too_old_preview"));
    const padding = f.data.endsWith("==") ? 2 : f.data.endsWith("=") ? 1 : 0;
    if (Math.floor(f.data.length * 3 / 4) - padding > maxBytes) throw new DocumentPreviewLimit();
    return base64Bytes(f.data).buffer;
  }
  const res = await fetchWithAuth(f.download_url ?? fileDownloadURL(mid, f.path, cwd), { signal });
  if (!res.ok) {
    const error = await previewResponseBytes(res, signal, 16 << 10).then(data => JSON.parse(new TextDecoder().decode(data))?.error).catch(() => undefined);
    signal.throwIfAborted();
    throw new Error(typeof error === "string" ? error : `HTTP ${res.status}`);
  }
  return previewResponseBytes(res, signal, maxBytes);
}

export const TOKEN_CLASS: Record<TokenKind, string> = {
  comment: "text-ink-3",
  string: "text-green",
  number: "text-accent-ink",
  const: "text-accent-ink",
  key: "text-red",
  add: "text-green",
  del: "text-red",
  meta: "text-ink-3",
};
