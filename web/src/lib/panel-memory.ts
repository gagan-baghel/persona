// Side-panel view memory (Files tree open folders, dev server preview, file viewer spots).
// Session-panel lifecycle lives in panel-memory-session.ts so the startup bundle omits these lazy-only helpers.
import {
  keepSession,
  readPanelStore,
  samePanelValue,
  sessionKey,
  writePanelStore,
  type KeptFile,
  type KeptPreview,
  type Spot,
} from "./panel-memory-session";

export {
  belongsTo,
  bounded,
  chatKey,
  forgetPanels,
  keepPanel,
  KEPT,
  KEPT_DAYS,
  KEPT_FILES,
  keptPanel,
  notePlace,
  ownPanel,
  panelBack,
  sessionKey,
  STORE,
  useSessionPanels,
  type KeptFile,
  type KeptPreview,
  type KeptSession,
  type Place,
  type SessionPanel,
  type Spot,
} from "./panel-memory-session";

const fileKey = (mid: string, path: string) => `${mid}\u0000${path}`;

// ── the Files tree's open folders ─────────────────────────────────────────────────────────────────────────────────────

/** Where the open folders were kept before #25359, a key per session with no bound. */
export const oldOpenKey = (mid: string, sid: string) => `persona.files.expanded.${mid}.${sid}`;

function strings(v: unknown): string[] {
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string" && x !== "") : [];
}

/** The folders open in a session's Files tree (`sid` "": a computer's own files). Ones kept under the old key move into
 *  the store, and the old key goes only once the store holds them. */
export function keptOpen(mid: string, sid: string): string[] {
  const open = readPanelStore().s[sessionKey({ mid, sid })]?.open;
  if (open) return strings(open);
  let old: string[];
  try {
    old = strings(JSON.parse(localStorage.getItem(oldOpenKey(mid, sid)) ?? "[]"));
  } catch {
    return [];
  }
  if (old.length && keepOpen(mid, sid, old)) {
    try {
      localStorage.removeItem(oldOpenKey(mid, sid));
    } catch {
      // kept in both: the store's is read first
    }
  }
  return old;
}

/** Keeps the folders open in a session's Files tree; false when the browser refused. */
export function keepOpen(mid: string, sid: string, dirs: string[]): boolean {
  return keepSession(sessionKey({ mid, sid }), (e) => ({ ...e, open: dirs.length ? dirs : undefined }));
}

// ── the dev server preview ────────────────────────────────────────────────────────────────────────────────────────────

/** The server a session's preview showed last, its path and size. */
export function keptPreview(mid: string, sid: string): KeptPreview | null {
  const v = readPanelStore().s[sessionKey({ mid, sid })]?.preview;
  return v && typeof v.port === "number" ? { port: v.port, path: typeof v.path === "string" ? v.path : "/", ...(v.phone === true ? { phone: true } : {}) } : null;
}

export function keepPreview(mid: string, sid: string, change: Partial<KeptPreview> & { port: number }) {
  keepSession(sessionKey({ mid, sid }), (e) => {
    const path = change.path ?? (e.preview?.port === change.port ? e.preview.path : undefined) ?? "/";
    const phone = change.phone ?? e.preview?.phone;
    return { ...e, preview: { port: change.port, path, ...(phone ? { phone: true } : {}) } };
  });
}

// ── a file's view ─────────────────────────────────────────────────────────────────────────────────────────────────────

export function keptFile(mid: string, path: string): KeptFile | undefined {
  const v = readPanelStore().f[fileKey(mid, path)];
  return v && typeof v === "object" ? v : undefined;
}

/** Changes what is kept of a file's view (an entry left with nothing goes). */
export function keepFile(mid: string, path: string, change: (e: Omit<KeptFile, "at">) => Omit<KeptFile, "at">) {
  const m = readPanelStore();
  const key = fileKey(mid, path);
  const { at: _, ...was } = m.f[key] ?? { at: 0 };
  const next = change(was);
  if (samePanelValue(was, next)) return;
  const f = { ...m.f };
  if (next.source || next.spots?.rendered || next.spots?.source) f[key] = { ...next, at: Date.now() };
  else delete f[key];
  writePanelStore({ ...m, f });
}

/** Whether a file was last shown as its source. */
export function keptSource(mid: string, path: string): boolean {
  return keptFile(mid, path)?.source === true;
}

export function keepSource(mid: string, path: string, source: boolean) {
  keepFile(mid, path, (e) => ({ ...e, source: source || undefined }));
}

/** Where the file's `view` was scrolled. */
export function keptSpot(mid: string, path: string, view: "rendered" | "source"): Spot | undefined {
  const s = keptFile(mid, path)?.spots?.[view];
  return s && typeof s === "object" ? s : undefined;
}

/** Keeps where the file's `view` is scrolled (undefined: at the top). */
export function keepSpot(mid: string, path: string, view: "rendered" | "source", spot: Spot | undefined) {
  keepFile(mid, path, (e) => {
    const spots = { ...e.spots, [view]: spot };
    if (!spot) delete spots[view];
    return { ...e, spots: spots.rendered || spots.source ? spots : undefined };
  });
}
