// What Put in terminal reads before a code block offers it (views/chat/PutInTerminal.tsx, docs/web/web.md "Put in
// terminal"): whether this device has full access, and which online computers keep My terminals. Read once for the page
// and shared by every code block of every chat (a chat with ten shell blocks asks once), never polled: a listing is read
// again only when a block mounts or is pressed and the one held is older than LISTING_MS.
import { api, ApiError, enc, errorText } from "../../lib/api";
import { hasFullDeviceAccess } from "../../lib/full-device-access";
import type { PanesResponse } from "../../lib/terminals";

/** How long a computer's listing stands for whether it keeps My terminals. */
export const LISTING_MS = 30_000;

interface Read {
  data?: PanesResponse;
  error?: string;
  at: number;
  out?: Promise<void>;
}

const reads = new Map<string, Read>();
/** Per credential and manager: the answer (a 403 is one too: the route is for full devices only), or the read out. */
const access = new Map<string, boolean | Promise<boolean>>();
const listeners = new Set<() => void>();
let version = 0;

function changed() {
  version++;
  listeners.forEach((l) => l());
}

export function subscribeReads(l: () => void): () => void {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
}
export const readsVersion = () => version;

/** A computer's listing as last read (undefined: not read, or its read failed before any answer). */
export const listingOf = (mid: string): PanesResponse | undefined => reads.get(mid)?.data;

/** Reads the listings of these computers that are older than `maxAge` (one read out per computer at a time). */
export function readListings(mids: readonly string[], maxAge = LISTING_MS, now = Date.now()): Promise<void> {
  return Promise.all(
    mids.map((mid) => {
      const r = reads.get(mid);
      if (r?.out) return r.out;
      if (r && now - r.at < maxAge) return undefined;
      const out = api<PanesResponse>(`/machines/${enc(mid)}/panes`, { lane: "background" }).then(
        (data) => void reads.set(mid, { data, at: Date.now() }),
        (e) => void reads.set(mid, { data: reads.get(mid)?.data, error: errorText(e), at: Date.now() }),
      ).finally(changed);
      reads.set(mid, { ...r, at: r?.at ?? 0, out });
      return out;
    }),
  ).then(() => {});
}

/** Whether this device has full access, as far as the page knows (undefined: not asked yet, or the read is out). */
export function knownFullDevice(owner: string, manager: string): boolean | undefined {
  const a = access.get(`${owner}\n${manager}`);
  return typeof a === "boolean" ? a : undefined;
}

/** Asks the hub once per credential and manager; a failure other than its refusal is asked again next time. */
export function checkFullDevice(owner: string, manager: string): Promise<boolean> {
  const key = `${owner}\n${manager}`;
  const a = access.get(key);
  if (a !== undefined) return Promise.resolve(a);
  const out = hasFullDeviceAccess(manager, new AbortController().signal).then(
    (full) => full,
    (e) => {
      if (e instanceof ApiError && (e.status === 401 || e.status === 403)) return false;
      access.delete(key);
      return undefined;
    },
  ).then((full) => {
    if (full !== undefined) access.set(key, full);
    changed();
    return full === true;
  });
  access.set(key, out);
  return out;
}

/** Tests: forget everything read. */
export function resetPutInTerminalReads(): void {
  reads.clear();
  access.clear();
  changed();
}
