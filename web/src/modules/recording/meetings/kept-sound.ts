// A meeting's sound kept on this computer until the hub has it (docs/web/web.md "Meetings", Kept sound): one row per
// meeting (what its complete upload needs) and its sound in 1-second chunks, in this browser's IndexedDB. The recorder
// adds every second as it is recorded and drops what the hub's `ack` covers; what is left after a lost link, a closed
// tab or a crash goes up over `PUT …/audio` and is forgotten once the hub has it.
import type { MeetingSource } from "./recorder-audio";

/** What a meeting's complete upload needs when this browser finishes it later. */
export interface KeptMeeting {
  id: string;
  title: string;
  source: MeetingSource;
  /** When it started (ISO). */
  startedAt: string;
  /** Seconds recorded, paused time left out. */
  seconds: number;
  bookmarks: number[];
  language: string;
  /** The recorder ended it (End, or the tab closing); a meeting it never ended was cut off. */
  ended: boolean;
  /** When this row was last written (ms): a meeting still recording writes it every 30 seconds. */
  savedAt: number;
}

/** One second of sound (the last of a meeting may be shorter), from recording second `at`. */
export interface KeptChunk {
  at: number;
  pcm: Int16Array;
}

export interface KeptSound {
  save(m: KeptMeeting): Promise<void>;
  add(id: string, chunk: KeptChunk): Promise<void>;
  /** The chunks kept for `id` that start in [`from`, `to`) (all, without), in order. */
  read(id: string, from?: number, to?: number): Promise<KeptChunk[]>;
  /** Where the kept sound starts and ends (seconds) and how many chunks it is; null when none is kept. Read without
   *  loading the sound: a long outage can keep hours of it. */
  bounds(id: string): Promise<{ first: number; end: number; count: number } | null>;
  /** Forgets the chunks that end at or before `before` (seconds). */
  drop(id: string, before: number): Promise<void>;
  /** Forgets the chunks that start in [`from`, `to`). */
  remove(id: string, from: number, to: number): Promise<void>;
  /** Forgets the meeting and all its sound. */
  forget(id: string): Promise<void>;
  meetings(): Promise<KeptMeeting[]>;
}

const NAME = "persona-meetings";
const MEETINGS = "meetings";
const SOUND = "sound";

function pcmBuffer(pcm: Int16Array): ArrayBuffer {
  if (pcm.buffer instanceof ArrayBuffer && pcm.byteOffset === 0 && pcm.byteLength === pcm.buffer.byteLength) {
    return pcm.buffer;
  }
  const copy = new Int16Array(pcm.length);
  copy.set(pcm);
  return copy.buffer;
}

/** The browser's IndexedDB; every call fails where the browser keeps none (then the sound lives in memory only). */
export function browserKeptSound(): KeptSound {
  let connection: Promise<IDBDatabase> | undefined;
  const database = () => {
    if (connection) return connection;
    let opening: Promise<IDBDatabase>;
    opening = new Promise<IDBDatabase>((resolve, reject) => {
      let blocked = false;
      const request = indexedDB.open(NAME, 1);
      request.onupgradeneeded = () => {
        const db = request.result;
        if (!db.objectStoreNames.contains(MEETINGS)) db.createObjectStore(MEETINGS, { keyPath: "id" });
        if (!db.objectStoreNames.contains(SOUND)) db.createObjectStore(SOUND, { keyPath: ["id", "at"] });
      };
      request.onerror = () => reject(request.error);
      request.onblocked = () => {
        blocked = true;
        reject(new Error("blocked"));
      };
      request.onsuccess = () => {
        const db = request.result;
        if (blocked) {
          db.close();
          return;
        }
        const reset = () => {
          if (connection === opening) connection = undefined;
        };
        db.onversionchange = () => {
          db.close();
          reset();
        };
        db.onclose = reset;
        resolve(db);
      };
    }).catch((e: unknown) => {
      if (connection === opening) connection = undefined;
      throw e;
    });
    connection = opening;
    return opening;
  };
  const run = <T>(stores: string[], mode: IDBTransactionMode, work: (tx: IDBTransaction) => IDBRequest<T> | void): Promise<T | undefined> =>
    database().then(
      (db) =>
        new Promise<T | undefined>((resolve, reject) => {
          const tx = db.transaction(stores, mode);
          const req = work(tx);
          tx.oncomplete = () => resolve(req ? req.result : undefined);
          tx.onabort = () => reject(tx.error);
          tx.onerror = () => reject(tx.error);
        }),
    );
  const span = (id: string, before: number) => IDBKeyRange.bound([id, -Infinity], [id, before], false, false);
  const within = (id: string, from: number, to: number) => IDBKeyRange.bound([id, from], [id, to], false, true);
  const bounds = (id: string) =>
    database().then(
      (db) =>
        new Promise<{ first: number; end: number; count: number } | null>((resolve, reject) => {
          const tx = db.transaction([SOUND], "readonly");
          const store = tx.objectStore(SOUND);
          const count = store.count(span(id, Infinity));
          const first = store.openCursor(span(id, Infinity), "next");
          const last = store.openCursor(span(id, Infinity), "prev");
          tx.oncomplete = () => {
            const a = first.result?.value as { at: number } | undefined;
            const z = last.result?.value as { at: number; pcm: ArrayBuffer } | undefined;
            resolve(a && z ? { first: a.at, end: z.at + z.pcm.byteLength / 2 / RATE, count: count.result } : null);
          };
          tx.onabort = () => reject(tx.error);
          tx.onerror = () => reject(tx.error);
        }),
    );
  return {
    bounds,
    save: (m) => run([MEETINGS], "readwrite", (tx) => void tx.objectStore(MEETINGS).put(m)).then(() => {}),
    add: (id, c) => run([SOUND], "readwrite", (tx) => void tx.objectStore(SOUND).put({ id, at: c.at, pcm: pcmBuffer(c.pcm) })).then(() => {}),
    read: (id, from = -Infinity, to = Infinity) =>
      run<{ at: number; pcm: ArrayBuffer }[]>([SOUND], "readonly", (tx) => tx.objectStore(SOUND).getAll(within(id, from, to))).then((rows) =>
        (rows ?? []).map((r) => ({ at: r.at, pcm: new Int16Array(r.pcm) })),
      ),
    // a chunk at `at` ends a second later at most: the ones that end by `before` start at `before - 1` or earlier
    drop: (id, before) => (before < 1 ? Promise.resolve() : run([SOUND], "readwrite", (tx) => void tx.objectStore(SOUND).delete(span(id, before - 1))).then(() => {})),
    remove: (id, from, to) => run([SOUND], "readwrite", (tx) => void tx.objectStore(SOUND).delete(within(id, from, to))).then(() => {}),
    forget: (id) =>
      run([MEETINGS, SOUND], "readwrite", (tx) => {
        tx.objectStore(MEETINGS).delete(id);
        tx.objectStore(SOUND).delete(span(id, Infinity));
      }).then(() => {}),
    meetings: () => run<KeptMeeting[]>([MEETINGS], "readonly", (tx) => tx.objectStore(MEETINGS).getAll()).then((m) => m ?? []),
  };
}

/** The kept chunks as contiguous runs of sound, each from its first second; pieces of at most `most` samples. */
export function keptRuns(chunks: KeptChunk[], rate: number, most: number): { at: number; pcm: Int16Array }[] {
  const runs: { at: number; parts: Int16Array[]; samples: number }[] = [];
  for (const c of [...chunks].sort((a, b) => a.at - b.at)) {
    const last = runs.at(-1);
    if (last && Math.abs(last.at + last.samples / rate - c.at) < 0.5 / rate && last.samples + c.pcm.length <= most) {
      last.parts.push(c.pcm);
      last.samples += c.pcm.length;
    } else {
      runs.push({ at: c.at, parts: [c.pcm], samples: c.pcm.length });
    }
  }
  return runs.map((r) => {
    const pcm = new Int16Array(r.samples);
    let o = 0;
    for (const p of r.parts) {
      pcm.set(p, o);
      o += p.length;
    }
    return { at: r.at, pcm };
  });
}

// ── sending it ──────────────────────────────────────────

/** 16 kHz PCM16 mono, the meeting audio's format. */
export const RATE = 16_000;
/** At most 300 seconds read, held and sent at a time (one `PUT …/audio`, 9.6 MB, under the hub's 10 MiB): a long outage
 *  can keep hours of sound, never loaded whole. */
const WINDOW = 300;
const MOST = WINDOW * RATE;

export interface SendDeps {
  kept: KeptSound;
  uploadAudio: (id: string, at: number, pcm: Int16Array) => Promise<{ gaps?: [number, number][] }>;
  upload: (id: string, body: Record<string, unknown>) => Promise<unknown>;
  now: () => number;
}

/** The full-state upload of a meeting recorded in this browser (`PUT /api/v1/recordings/{id}`). */
export function uploadBody(m: KeptMeeting, revision: number, complete: boolean, now: number): Record<string, unknown> {
  return {
    revision, started_at: m.startedAt, duration: m.seconds, language: m.language, device: "computer", title: m.title, kind: "meeting",
    transcription: "hub", attendance: "off", segments: [], bookmarks: m.bookmarks.map((at) => ({ at, label: "" })),
    timeline: { roles: [{ at: 0, attendance: "off" }], speaking: [] },
    complete, ...(complete ? { ended_at: new Date(now).toISOString() } : {}),
  };
}

const EPS = 1e-9;

/** Sends the sound kept for `id` over `PUT …/audio` (only what lies in `only`, when given), a window at a time; the hub
 *  keeps none twice. With `removeSent` each window is forgotten once it went up, so a later try goes on from there.
 *  Settles with the seconds sent; throws the first refusal. */
export async function sendKept(d: SendDeps, id: string, only?: [number, number][], removeSent = false): Promise<number> {
  const kept = await d.kept.bounds(id);
  if (!kept) return 0;
  let sent = 0;
  for (const [from, to] of only ?? [[kept.first, kept.end]]) {
    const spanFrom = Math.max(from, kept.first);
    const spanTo = Math.min(to, kept.end);
    if (spanTo <= spanFrom) continue;
    const start = only ? Math.max(kept.first, from - 1) : Math.floor(spanFrom);
    for (let w = start; w < spanTo; w += WINDOW) {
      const chunks = await d.kept.read(id, w, w + WINDOW);
      for (const run of keptRuns(chunks, RATE, MOST)) {
        const a = Math.max(from, run.at);
        const b = Math.min(to, run.at + run.pcm.length / RATE);
        if (b <= a) continue;
        const pcm = run.pcm.subarray(Math.round((a - run.at) * RATE), Math.round((b - run.at) * RATE));
        if (!pcm.length) continue;
        await d.uploadAudio(id, a, pcm.slice());
        sent += pcm.length / RATE;
      }
      if (!removeSent) continue;
      if (!only) {
        await d.kept.remove(id, w, w + WINDOW);
        continue;
      }
      // only what went up whole is forgotten: with `only`, chunks whose full [at, end] lies inside [from, to]
      const sorted = [...chunks].sort((a, b) => a.at - b.at);
      const whollyInside = (c: KeptChunk) => c.pcm.length > 0 && c.at >= from - EPS && c.at + c.pcm.length / RATE <= to + EPS;
      for (let i = 0; i < sorted.length; ) {
        if (!whollyInside(sorted[i])) {
          i++;
          continue;
        }
        let j = i + 1;
        while (j < sorted.length && whollyInside(sorted[j])) j++;
        const first = sorted[i];
        const last = sorted[j - 1];
        const nextAt = j < sorted.length ? sorted[j].at : Infinity;
        const hi = Math.min(w + WINDOW, to, last.at + last.pcm.length / RATE, nextAt);
        if (hi > first.at) await d.kept.remove(id, first.at, hi);
        i = j;
      }
    }
  }
  return sent;
}

/** How finishing a kept meeting went: sent (the hub has it all and makes the minutes), too late (the hub finished it or
 *  it is gone: what it lacked stays out), or waiting (the hub could not be reached: tried again later). */
export type FinishOutcome = { kind: "sent" } | { kind: "too_late"; seconds: number } | { kind: "waiting" };

/** The hub's refusals that no later try changes: the final pass started, the transcript expired, the recording gone, or
 *  the hub ended the meeting and takes nothing past its end (#22551). */
export function finalRefusal(e: unknown): boolean {
  const err = e as { status?: number; code?: string } | null;
  return err?.status === 404 || err?.status === 410 || err?.code === "transcription_final" || err?.code === "transcript_expired" || err?.code === "not_hub" ||
    err?.code === "recording_stopped";
}

/** Finishes a meeting this browser did not: its kept sound, then the complete upload, then the copy forgotten. */
export async function finishKept(d: SendDeps, m: KeptMeeting): Promise<FinishOutcome> {
  let kept = 0;
  try {
    const span = await d.kept.bounds(m.id);
    kept = span?.count ?? 0; // chunks of a second
    const seconds = Math.max(m.seconds, span?.end ?? 0);
    // the windows are forgotten as they go up: the row keeps the sound's true end for a try after a failed upload
    if (seconds > m.seconds) await d.kept.save({ ...m, seconds });
    await sendKept(d, m.id, undefined, true);
    await d.upload(m.id, uploadBody({ ...m, seconds }, d.now(), true, d.now()));
  } catch (e) {
    if (!finalRefusal(e)) return { kind: "waiting" };
    await d.kept.forget(m.id).catch(() => {});
    return { kind: "too_late", seconds: kept };
  }
  await d.kept.forget(m.id).catch(() => {});
  return { kind: "sent" };
}
