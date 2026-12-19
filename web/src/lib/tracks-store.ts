// The tracks this page knows (lib/tracks.ts): the list, read once something shows it and again on every hello or return
// to the foreground, and the hooks that read it. App reads a space's title from it on every first screen, so it has its
// own file; the rest of tracks.ts (the track API's writes, SPACE.md, categories, extension trust and the pure helpers)
// loads with the space pages and the sidebar's Spaces section.
import { useSyncExternalStore } from "react";
import { api, ApiError } from "./api";
import { afterFirstMessages, isFirstScreenGateOpen } from "./first-screen-gate";
import { onHubEvent } from "./store";
import type { Track } from "./tracks";

/** Every track, built-in and archived ones included. An answer without a list is an assistant without tracks. */
export async function listTracks(): Promise<Track[]> {
  const r = await api<{ tracks?: Track[] }>("/assistant/tracks");
  if (!Array.isArray(r?.tracks)) throw new TracksUnsupported();
  return r.tracks;
}

/** The list was answered without tracks: an assistant from before them. */
export class TracksUnsupported extends Error {
  constructor() {
    super("tracks unsupported");
  }
}

// ---- the tracks this page knows ----

type TracksState = { tracks: Track[] | null; supported: boolean | null };
let state: TracksState = { tracks: null, supported: null };
const listeners = new Set<() => void>();
let loading: Promise<void> | null = null;
let helloOff: (() => void) | null = null;
let visOff: (() => void) | null = null;

function set(next: TracksState) {
  state = next;
  listeners.forEach((l) => l());
}

/** Reads the tracks again. A failed read keeps what was known; an assistant without tracks hides the section. */
export function loadTracks(): Promise<void> {
  loading ??= listTracks()
    .then((tracks) => set({ tracks, supported: true }))
    .catch((e) => {
      if (e instanceof TracksUnsupported || (e instanceof ApiError && (e.status === 404 || e.status === 405))) set({ tracks: null, supported: false });
    })
    .finally(() => {
      loading = null;
    });
  return loading;
}

/** A track the page just created or changed, shown at once (the hub's answer), before the next read. */
export function noteTrack(track: Track) {
  const list = state.tracks ?? [];
  const at = list.findIndex((x) => x.slug === track.slug);
  set({ tracks: at < 0 ? [...list, track] : list.map((x, i) => (i === at ? track : x)), supported: true });
}

function watchTracks() {
  if (!listeners.size) return;
  if (state.supported === null) void loadTracks();
  // read again on every hello or return to foreground: one that failed while the hub was away, or tracks another device changed
  helloOff ??= onHubEvent("hello", () => void loadTracks());
  if (!visOff && typeof document !== "undefined") {
    const onVis = () => { if (document.visibilityState === "visible") void loadTracks(); };
    document.addEventListener("visibilitychange", onVis);
    visOff = () => document.removeEventListener("visibilitychange", onVis);
  }
}

function subscribe(l: () => void) {
  listeners.add(l);
  if (listeners.size === 1) {
    if (isFirstScreenGateOpen()) watchTracks();
    else void afterFirstMessages().then(watchTracks);
  }
  return () => {
    listeners.delete(l);
    if (!listeners.size) {
      helloOff?.();
      helloOff = null;
      visOff?.();
      visOff = null;
    }
  };
}

/** The tracks (null until read, or on an assistant without them) and whether the assistant has them. */
export function useTracks(): TracksState {
  return useSyncExternalStore(subscribe, () => state, () => state);
}

/** One track by its slug, once the tracks are read. */
export function useTrack(slug: string): Track | undefined {
  const { tracks } = useTracks();
  return slug ? tracks?.find((x) => x.slug === slug) : undefined;
}

const unsubscribed = () => () => {};

/** A track's title for the page's title; reads (and subscribes to) the tracks only for a slug. */
export function useTrackTitle(slug: string): string {
  const read = () => (slug ? state.tracks?.find((x) => x.slug === slug)?.title ?? "" : "");
  return useSyncExternalStore(slug ? subscribe : unsubscribed, read, read);
}

/** Forgets what was read (tests). */
export function resetTracksForTest() {
  helloOff?.();
  helloOff = null;
  visOff?.();
  visOff = null;
  loading = null;
  listeners.clear();
  state = { tracks: null, supported: null };
}
