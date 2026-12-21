import { BASE } from "./base";
import { dirName } from "./files";

const views = ["work", "monitoring", "terminal", "files", "html", "storage", "diagnostics", "procs", "services", "toolchain", "network", "management", "config"] as const;
export type MachineSubview = typeof views[number];
export interface MachineLocation {
  subview?: MachineSubview;
  path?: string;
  file?: string;
  range?: string;
  mode?: "reclaim";
}

/** Shared by web history and persona://open. Only carry query keys owned by the selected view. */
export function machineLocation(parts: string[], search: string): MachineLocation | null {
  const segment = parts[2];
  if ((parts.length === 3 && segment === "cleanup") ||
      (parts.length === 4 && segment === "storage" && parts[3] === "cleanup")) {
    return { subview: "storage", mode: "reclaim" };
  }
  const subview = (segment === "fs" ? "files" : segment) as MachineSubview | undefined;
  if (parts.length > 3 || (subview && !views.includes(subview))) return null;
  const query = new URLSearchParams(search);
  const range = query.get("range");
  const path = query.get("path") || query.get("dir");
  const file = query.get("file");
  return {
    ...(subview && { subview }),
    ...((subview === "files" || subview === "html") && path && { path }),
    ...(subview === "files" && file && { file }),
    ...((!subview || subview === "monitoring") && range && { range }),
    ...(subview === "storage" && query.get("mode") === "reclaim" && { mode: "reclaim" }),
  };
}

export function machinePath(mid: string, { subview, range, mode, path, file }: MachineLocation): string {
  const fileQuery = (subview === "files" || subview === "html") && path
    ? `?path=${encodeURIComponent(path)}${subview === "files" && file ? `&file=${encodeURIComponent(file)}` : ""}`
    : subview === "files" && file
      ? `?file=${encodeURIComponent(file)}`
      : "";
  return `/machines/${encodeURIComponent(mid)}${subview ? "/" + subview : ""}${range ? "?range=" + encodeURIComponent(range) : mode ? "?mode=reclaim" : fileQuery}`;
}

export function isHtmlFilePath(path: string): boolean {
  return /\.html?$/i.test(path);
}

/** The browser destination for a machine's HTML report, including the hub's subpath. */
export function htmlFileViewPath(mid: string, path: string): string {
  return BASE + machinePath(mid, { subview: "html", path });
}

/** The browser destination for a machine's non-HTML companion file, keeping credentials out of preview HTML. */
export function machineFileViewPath(mid: string, path: string): string {
  const folder = dirName(path) || "/";
  return BASE + machinePath(mid, { subview: "files", path: folder, file: path });
}
