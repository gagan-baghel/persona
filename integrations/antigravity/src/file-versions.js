import { readFileSync, readdirSync, statSync } from "node:fs";

// Small files a session list reads (agy's settings and cache indexes, Persona's markers, the conversation folders) are
// read again only after they change: a value is kept while the file keeps its device, inode, size and times, once those
// times are a second old (a rewrite within the clock's granularity can keep them all). A missing file is kept missing.
export function createFileVersions(now = Date.now) {
  const files = new Map();
  function get(id, path, read, load) {
    let key, settled;
    try {
      const s = statSync(path, { bigint: true });
      key = `${s.dev}:${s.ino}:${s.size}:${s.mtimeNs}:${s.ctimeNs}`;
      settled = Number((s.mtimeNs > s.ctimeNs ? s.mtimeNs : s.ctimeNs) / 1000000n) <= now() - 1000;
    } catch (error) {
      if (error?.code === "ENOENT" || error?.code === "ENOTDIR") key = "", settled = true;
    }
    const hit = files.get(id);
    if (key !== undefined && hit?.key === key) return files.delete(id), files.set(id, hit), hit.value;
    let data;
    if (key !== "") try { data = read(path); } catch { settled = false; }
    const value = load(data);
    files.delete(id);
    if (settled) files.size >= 4096 && files.delete(files.keys().next().value), files.set(id, { key, value });
    return value;
  }
  return {
    text: (path, load) => get("f" + path, path, (p) => readFileSync(p, "utf8"), load),
    list: (path, load) => get("d" + path, path, readdirSync, load),
    clear: () => files.clear(),
  };
}
