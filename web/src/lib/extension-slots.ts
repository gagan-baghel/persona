// One list of extension places per manager. The feed cache supplies the hub and sign-in partition.
// A known manager can draw its snapshot before hello, then refresh on reconnect or when its places change.
import { useCallback, useEffect, useMemo, useSyncExternalStore } from "react";
import { credentialOwner, subscribeCredentialOwner } from "./api";
import { extIdOf, hubHasExt, newRoutes } from "./extension-api";
import { applyBadge, inboxItemPlace, placeOf, placesOf, uiPlaces, type BadgeEvent, type SlotName, type UIPlace } from "./extension-ui-slots";
import { feedCacheScope, scopedKey } from "./feed-cache";
import { knownDefaultManager, messageManager, useKnownDefault } from "./manager-choice";
import { isResumed } from "./reconnect";
import { safeUiPage } from "./settings/safe-ui";
import { getState, onHubEvent, useStore } from "./store";

/** Whether the hub has UI slots: extension_ui_slots (#1844), or plugin_ui_slots before it. */
export const hasSlots = (features: string[]) => !safeUiPage && hubHasExt(features, "ui_slots");

interface SlotSnapshot {
  places: UIPlace[];
  loaded: boolean;
}

interface Bucket {
  key: string | null;
  snapshot: SlotSnapshot;
  askedAt?: number;
  pending?: { badges: BadgeEvent[] };
}

const EMPTY: SlotSnapshot = { places: [], loaded: false };
const UNSUPPORTED: SlotSnapshot = { ...EMPTY, loaded: true };
const buckets = new Map<string, Bucket>();
const listeners = new Set<() => void>();
const emit = () => listeners.forEach((listener) => listener());
let started = false;

function keptPlaces(key: string | null): UIPlace[] {
  if (!key) return EMPTY.places;
  try {
    const list: unknown = JSON.parse(localStorage.getItem(key) ?? "null");
    return Array.isArray(list)
      ? list.filter((u) => u && [u.extension, u.id, u.title, u.placement].every((v) => typeof v === "string")).map(placeOf)
      : EMPTY.places;
  } catch {
    return EMPTY.places;
  }
}

function bucketFor(manager: string): Bucket {
  let bucket = buckets.get(manager);
  if (!bucket) {
    const key = scopedKey(feedCacheScope(), `ext-places:${manager}`);
    bucket = { key, snapshot: { places: keptPlaces(key), loaded: false } };
    buckets.set(manager, bucket);
  }
  return bucket;
}

function publish(bucket: Bucket, snapshot: SlotSnapshot) {
  bucket.snapshot = snapshot;
  try {
    if (bucket.key) localStorage.setItem(bucket.key, JSON.stringify(snapshot.places));
  } catch {
    // The live list still works when storage is full or disabled.
  }
  emit();
}

function refreshBucket(manager: string, bucket: Bucket) {
  const { features } = getState();
  if (!hasSlots(features)) {
    if (features.length && bucket.snapshot !== UNSUPPORTED) {
      bucket.pending = undefined;
      bucket.askedAt = undefined;
      publish(bucket, UNSUPPORTED);
    }
    return;
  }
  const owner = credentialOwner();
  const pending = { badges: [] as BadgeEvent[] };
  bucket.pending = pending;
  bucket.askedAt = Date.now();
  uiPlaces("", undefined, undefined, manager).then(
    (list) => {
      if (bucket.pending !== pending || owner !== credentialOwner()) return;
      bucket.pending = undefined;
      // Pushes received during this read are newer than the list the request started from.
      publish(bucket, { places: pending.badges.reduce(applyBadge, list), loaded: true });
    },
    () => {
      if (bucket.pending === pending) bucket.pending = undefined;
      // Keep the last snapshot. A reconnect or refresh can ask again.
    },
  );
}

/** Refreshes every requested manager, including those whose first read is still in flight. */
export function refreshExtensionPlaces() {
  for (const [manager, bucket] of buckets) refreshBucket(manager, bucket);
}

function start() {
  if (safeUiPage || started || typeof window === "undefined") return;
  started = true;
  credentialOwner();
  subscribeCredentialOwner(() => {
    buckets.clear();
    emit();
  });
  let helloVersion = getState().version;
  onHubEvent("hello", (msg) => {
    const version = String(msg.server_version ?? "");
    const same = version === helloVersion;
    helloVersion = version;
    if (!isResumed(msg) || !same) refreshExtensionPlaces();
  });
  const badge = (msg: Record<string, unknown>) => {
    if (msg.invalidate) return;
    const bucket = buckets.get(messageManager(msg));
    if (!bucket) return;
    const ev = { ...(msg as unknown as BadgeEvent), extension: extIdOf(msg) };
    bucket.pending?.badges.push(ev);
    const places = applyBadge(bucket.snapshot.places, ev);
    if (places !== bucket.snapshot.places) publish(bucket, { ...bucket.snapshot, places });
  };
  onHubEvent("extension_ui", badge);
  // A hub with the new names sends both events. Older hubs send only plugin_ui.
  onHubEvent("plugin_ui", (msg) => { if (!newRoutes()) badge(msg); });
  onHubEvent("assistant_pages", (msg) => {
    const manager = messageManager(msg);
    const bucket = buckets.get(manager);
    if (bucket) refreshBucket(manager, bucket);
  });
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState !== "visible") return;
    for (const [manager, bucket] of buckets) {
      if (Date.now() - (bucket.askedAt ?? 0) > 60_000) refreshBucket(manager, bucket);
    }
  });
}

const subscribe = (listener: () => void) => {
  start();
  listeners.add(listener);
  return () => { listeners.delete(listener); };
};

function useSlotSnapshot(manager?: string): SlotSnapshot {
  const defaultId = useKnownDefault();
  const on = useStore((s) => safeUiPage ? false : s.features.length ? hasSlots(s.features) : null);
  const target = on === false ? undefined : manager ?? defaultId;
  const snapshot = useSyncExternalStore(subscribe, () => target ? bucketFor(target).snapshot : EMPTY, () => EMPTY);
  useEffect(() => {
    if (!on || !target) return;
    const bucket = bucketFor(target);
    if (bucket.askedAt === undefined) refreshBucket(target, bucket);
  }, [on, target, snapshot]);
  return on === false ? UNSUPPORTED : snapshot;
}

const subscribePassive = (listener: () => void) => {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
};

/** Side-effect-free read of already-loaded/cached extension places without starting network refreshes. */
export function useLoadedExtensionSlot(placement: SlotName, manager?: string): UIPlace[] {
  const defaultId = useKnownDefault();
  const on = useStore((s) => (safeUiPage ? false : s.features.length ? hasSlots(s.features) : null));
  const target = on === false ? undefined : manager ?? defaultId;
  const snapshot = useSyncExternalStore(
    subscribePassive,
    () => (target ? bucketFor(target).snapshot : EMPTY),
    () => EMPTY,
  );
  return useMemo(() => (on === false ? [] : placesOf(snapshot.places, placement)), [on, snapshot.places, placement]);
}

/** The places of one slot, in the hub's order, for the named manager or the resolved default. */
export function useExtensionSlot(placement: SlotName, manager?: string): UIPlace[] {
  const { places } = useSlotSnapshot(manager);
  return useMemo(() => placesOf(places, placement), [places, placement]);
}

/** One place by extension and id, for the named manager or the resolved default. */
export function useExtensionPlace(extension: string, id: string, manager?: string): UIPlace | undefined {
  return useExtensionPlaceLookup(manager)(extension, id);
}

/** Full discovery, including subpages that have no sidebar entry. */
export function useExtensionPlaceLookup(manager?: string) {
  const { places } = useSlotSnapshot(manager);
  return useCallback((extension: string, id: string) => places.find((u) => u.extension === extension && u.id === id), [places]);
}

/** Whether the hub has answered for this manager, or announced that it has no UI slots. */
export function useExtensionPlacesLoaded(manager?: string): boolean {
  return useSlotSnapshot(manager).loaded;
}

/** The extension page that draws this connector's inbox items, from the item's manager's places. */
export function useInboxItemPlace(source?: string, manager?: string): UIPlace | undefined {
  const items = useExtensionSlot("inbox_item", manager);
  return useMemo(() => inboxItemPlace(items, source), [items, source]);
}

/** One place as already discovered (no request, no subscription): what a press reads at once, inside the user's gesture
 *  (an action's upload, lib/extension-upload.ts). */
export function knownPlace(extension: string, id: string, manager?: string): UIPlace | undefined {
  const target = manager || knownDefaultManager();
  return target ? buckets.get(target)?.snapshot.places.find((u) => u.extension === extension && u.id === id) : undefined;
}
