import { createHash } from "node:crypto";
import { lstatSync, readdirSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { WEB_BUNDLE_FILES_MOST, WEB_BUNDLE_FILE_BYTES_MOST, WEB_BUNDLE_PAGE_BYTES_MOST, type WebBundle } from "./wire.ts";

export function buildWebBundle(directory: string, page: Omit<WebBundle, "files">): WebBundle {
  const root = resolve(directory);
  if (!lstatSync(root).isDirectory()) throw new Error("Expected a Web bundle output directory");
  const files: WebBundle["files"] = [];
  let total = 0;
  function visit(prefix: string) {
    const names = new Set<string>();
    for (const name of readdirSync(join(root, prefix))) {
      const path = prefix + name;
      if (!/^[A-Za-z0-9_.~-]*[A-Za-z0-9_~-]$/.test(name) || names.has(name.toLowerCase())) {
        throw new Error(`Invalid or aliased Web bundle path: ${path}`);
      }
      names.add(name.toLowerCase());
      const source = join(root, path);
      const stat = lstatSync(source);
      if (stat.isDirectory()) {
        visit(path + "/");
        continue;
      }
      if (!stat.isFile() || stat.nlink !== 1) throw new Error(`Expected an unlinked regular file: ${path}`);
      if (path === page.entry ? !/\.html?$/i.test(path) : !/\.(?:m?js|css|png|jpe?g|webp|gif|avif|svg|woff2?|json)$/i.test(path)) {
        throw new Error(`Unsupported Web bundle file: ${path}`);
      }
      if (files.length >= WEB_BUNDLE_FILES_MOST) throw new Error("Too many Web bundle files");
      total += stat.size;
      if (stat.size > WEB_BUNDLE_FILE_BYTES_MOST || total > WEB_BUNDLE_PAGE_BYTES_MOST) {
        throw new Error(`Web bundle exceeds its byte limit at ${path}`);
      }
      const bytes = readFileSync(source);
      if (bytes.length !== stat.size) throw new Error(`Web bundle file changed during build: ${path}`);
      files.push({ path, bytes: bytes.length, sha256: createHash("sha256").update(bytes).digest("hex") });
    }
  }
  visit("");
  if (!files.some(file => file.path === page.entry)) throw new Error(`Missing Web bundle entry: ${page.entry}`);
  files.sort((left, right) => left.path < right.path ? -1 : left.path > right.path ? 1 : 0);
  return { ...page, files };
}
