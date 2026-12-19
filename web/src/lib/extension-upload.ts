// Files from the user for an extension's page (docs/extensions/extensions.md "Files from the user", #29546): a button
// whose action has `upload` asks for files. The page's ui contribution declares which (UIPlace.upload); the files are
// checked against it here first, so a refusal says why at once, then each is uploaded in chunks and the action is sent
// with the uploads' ids. The hub checks everything again: this only saves a wasted upload.
import { t } from "../i18n";
import { api, enc } from "./api";
import { stampedHeaders } from "./manager-choice";

/** What a page takes (UIPlace.upload, the manifest's contributes.ui[].upload). */
export interface UploadSpec {
  accept: string[];
  max_bytes: number;
  max_files?: number;
}

/** How far the files have gone up: bytes sent of all of them, and the file on its way. */
export interface UploadProgress {
  name: string;
  sent: number;
  total: number;
}

const extOf = (name: string) => {
  const i = name.lastIndexOf(".");
  return i > 0 ? name.slice(i).toLowerCase() : "";
};

/** A size as the user reads it, in the largest whole unit (200 MB). */
export function sizeText(n: number): string {
  if (n >= 1 << 30 && n % (1 << 30) === 0) return `${n / (1 << 30)} GB`;
  if (n >= 1 << 20) return `${Math.ceil(n / (1 << 20))} MB`;
  if (n >= 1 << 10) return `${Math.ceil(n / (1 << 10))} KB`;
  return `${n} B`;
}

/** Why these files cannot go to this page, in the user's words; null when they can. */
export function uploadProblem(spec: UploadSpec, files: readonly { name: string; size: number }[]): string | null {
  const most = Math.max(spec.max_files ?? 1, 1);
  if (files.length > most) return t("settings-extensionview.upload_too_many", { count: most });
  for (const f of files) {
    if (!spec.accept.includes(extOf(f.name))) return t("settings-extensionview.upload_wrong_type", { name: f.name, types: spec.accept.join(", ") });
    if (f.size > spec.max_bytes) return t("settings-extensionview.upload_too_large", { name: f.name, size: sizeText(spec.max_bytes) });
  }
  return null;
}

/** Opens the system's file picker for spec, at once: call it inside the user's press. Resolves to the files picked,
 *  none when the picker was closed. */
export function pickFiles(spec: UploadSpec): Promise<File[]> {
  return new Promise((done) => {
    const input = document.createElement("input");
    input.type = "file";
    input.accept = spec.accept.join(",");
    input.multiple = (spec.max_files ?? 1) > 1;
    input.style.display = "none";
    const finish = (files: File[]) => {
      input.remove();
      done(files);
    };
    input.addEventListener("change", () => finish([...(input.files ?? [])]), { once: true });
    input.addEventListener("cancel", () => finish([]), { once: true });
    document.body.append(input);
    input.click();
  });
}

/** Uploads files for page `ui` of `extension`, one after the other, each in the chunks the hub asks for; resolves to the
 *  uploads' ids, in order. A failure drops what was uploaded of them and throws. */
export async function uploadFiles(
  extension: string,
  ui: string,
  files: readonly File[],
  { manager, onProgress, signal }: { manager?: string; onProgress?: (p: UploadProgress) => void; signal?: AbortSignal } = {},
): Promise<string[]> {
  // a hub that takes uploads has the new paths (/extensions), whatever an older hub's features said
  const root = `/extensions/${enc(extension)}/-`;
  const headers = stampedHeaders(manager);
  const total = files.reduce((n, f) => n + f.size, 0);
  const ids: string[] = [];
  let sent = 0;
  try {
    for (const file of files) {
      onProgress?.({ name: file.name, sent, total });
      const up = await api<{ id: string; chunk_bytes: number }>(`${root}/ui/${enc(ui)}/uploads`, {
        method: "POST", json: { name: file.name, size: file.size }, headers, signal,
      });
      ids.push(up.id);
      const chunk = Math.max(up.chunk_bytes || 0, 1 << 16);
      for (let at = 0; at < file.size; at += chunk) {
        const part = file.slice(at, Math.min(at + chunk, file.size));
        await api(`${root}/uploads/${enc(up.id)}?offset=${at}`, {
          method: "PUT", body: part, headers: { ...headers, "Content-Type": "application/octet-stream" }, signal,
        });
        sent += part.size;
        onProgress?.({ name: file.name, sent, total });
      }
    }
    return ids;
  } catch (e) {
    for (const id of ids) void api(`${root}/uploads/${enc(id)}`, { method: "DELETE", headers }).catch(() => {});
    throw e;
  }
}
