import { lstat, readFile, realpath } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import type { Plugin } from "vite";

const source = fileURLToPath(new URL("../../browser-extension", import.meta.url));
const runtimePath = /^(?:[a-z][a-z0-9-]*\.(?:js|html|css)|manifest\.json|lib\/[a-z][a-z0-9-]*\.js|icons\/icon-[0-9]+\.png|_locales\/(?:en|ja|zh_CN)\/messages\.json)$/;

/** Reads only the extension's runtime files, never the rest of the checkout. */
export async function browserExtensionZip(root = source): Promise<Uint8Array> {
  const { default: JSZip } = await import("jszip");
  if (!(await lstat(root)).isDirectory()) throw new Error("Expected an unpacked browser extension directory");
  root = await realpath(root);
  const names: string[] = JSON.parse(await readFile(join(root, "runtime-files.json"), "utf8"));
  if (!Array.isArray(names) || !names.includes("manifest.json") || names.length > 64 ||
    new Set(names.map((name) => name.toLowerCase())).size !== names.length || names.some((name) => !runtimePath.test(name))) {
    throw new Error("Invalid browser extension runtime file list");
  }
  const zip = new JSZip();
  let total = 0;
  for (const name of [...names].sort()) {
    const path = join(root, name);
    const info = await lstat(path);
    if (!info.isFile() || await realpath(path) !== path || (total += info.size) > 4 * 1024 * 1024) {
      throw new Error(`Invalid browser extension runtime file: ${name}`);
    }
    zip.file(name, await readFile(path), {
      date: new Date("2000-01-01T00:00:00Z"), createFolders: false, unixPermissions: 0o644,
    });
  }
  return zip.generateAsync({ type: "uint8array", compression: "DEFLATE", compressionOptions: { level: 9 }, platform: "UNIX" });
}

export function browserExtensionAsset(): Plugin {
  return {
    name: "browser-extension-asset",
    apply: "build",
    async generateBundle() {
      this.emitFile({ type: "asset", fileName: "browser-extension.zip", source: await browserExtensionZip() });
    },
  };
}
