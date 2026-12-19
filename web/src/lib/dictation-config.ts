import { useSyncExternalStore } from "react";
import { api, credentialOwner, subscribeCredentialOwner } from "./api";
import { chosenManager, defaultKnown, defaultManager, onDefaultManager } from "./manager-choice";

export type DictationMode = "auto" | "hub" | "device";
export type DictationConfig = { mode: DictationMode; extension: string; ready: boolean; supported: boolean };
type AssistantDictation = { manager?: string; dictation_transcription_mode?: unknown; dictation_transcription_extension?: unknown; dictation_transcription_ready?: unknown };
const initial: DictationConfig = { mode: "auto", extension: "", ready: false, supported: false };
let current = initial;
let defaultId: string | undefined;
// Empty means a live answer for the default before its id was known; undefined means no answer yet.
let configManager: string | undefined;
let defaultGeneration = 0;
let settingsGeneration = 0;
let storeRead: Promise<void> | undefined;
let defaultFallback: "waiting-for-store" | "available" | undefined;
let pending: Promise<void> | undefined;
let watching = false;
const listeners = new Set<() => void>();
export function getDictationConfig(): DictationConfig { return current; }
export function hubDictationAvailable(): boolean {
  return typeof window !== "undefined" && current.supported && current.mode !== "device" && current.ready && window.isSecureContext === true && typeof navigator.mediaDevices?.getUserMedia === "function";
}
export function useDictationConfig(): DictationConfig { return useSyncExternalStore(subscribe, getDictationConfig, () => initial); }
function subscribe(callback: () => void) { listeners.add(callback); return () => { listeners.delete(callback); }; }
function publish(info?: AssistantDictation) {
  configManager = info ? info.manager || defaultId || "" : undefined;
  const mode = info?.dictation_transcription_mode;
  const next: DictationConfig = info && (mode === "auto" || mode === "hub" || mode === "device")
    ? { mode, extension: typeof info.dictation_transcription_extension === "string" ? info.dictation_transcription_extension : "", ready: info.dictation_transcription_ready === true, supported: true }
    : initial;
  if (next.mode === current.mode && next.extension === current.extension && next.ready === current.ready && next.supported === current.supported) return;
  current = next;
  listeners.forEach(callback => callback());
}

function clearCredential() {
  storeRead = pending = undefined;
  defaultFallback = undefined;
  publish();
}

function syncDefault() {
  const next = defaultKnown() ? defaultManager() : undefined;
  if (next === defaultId) return;
  const moved = defaultId !== undefined;
  defaultId = next;
  if (moved) {
    defaultGeneration++;
    pending = undefined;
    // The store still owns its in-flight read and may receive the new default's answer.
    publish();
  } else if (configManager && configManager !== next) publish();
}

function syncScope() {
  if (!watching && typeof window !== "undefined" && typeof window.addEventListener === "function") {
    watching = true;
    subscribeCredentialOwner(clearCredential);
    onDefaultManager(syncDefault);
  }
  const owner = credentialOwner();
  // The store can start reading the new default from a page change before the roster's default listeners run.
  syncDefault();
  return owner;
}

export function applyAssistantDictationConfig(info: AssistantDictation): void {
  syncScope();
  if (!matchesDefault(info)) return;
  settingsGeneration++; // A confirmed settings change takes precedence over reads already on their way.
  publish(info);
}

function matchesDefault(info: AssistantDictation): boolean {
  return !defaultId || !info.manager || info.manager === defaultId;
}

function acceptRead(owner: string, source: "store" | "warmup") {
  const readDefault = defaultGeneration;
  const readSettings = settingsGeneration;
  return (info: AssistantDictation) => {
    if (owner !== syncScope() || readSettings !== settingsGeneration || !matchesDefault(info)) return;
    if (readDefault === defaultGeneration || (source === "store" && info.manager === defaultManager())) publish(info);
  };
}

/** The store calls accept only for a live, ordered answer that still belongs to the default page. */
export function trackDefaultAssistantRead<T>(read: (accept: (info: AssistantDictation) => void) => Promise<T>): Promise<T> {
  const answer = read(acceptRead(syncScope(), "store"));
  const done = answer.then(() => {}, () => {}).finally(() => {
    if (storeRead !== done) return;
    storeRead = undefined;
    const waiting = defaultFallback === "waiting-for-store";
    defaultFallback = configManager === undefined ? "available" : undefined;
    if (waiting && defaultFallback === "available") void warmDictationConfig();
  });
  storeRead = done;
  return answer;
}

export async function warmDictationConfig(): Promise<void> {
  const owner = syncScope();
  if (configManager !== undefined) return;
  if (storeRead) {
    await storeRead;
    // A page switch can retire the read while the composer is waiting for it.
    if (owner === credentialOwner()) await warmDictationConfig();
    return;
  }
  if (pending) return pending;
  if (!chosenManager() && defaultFallback !== "available") {
    // The default page's store read may start after the composer warms up.
    defaultFallback = "waiting-for-store";
    return;
  }
  defaultFallback = undefined;
  const accept = acceptRead(owner, "warmup");
  // This promise already coalesces warm-ups, and a new default must get its own no-header request.
  const done = api<AssistantDictation>("/assistant", { skipManagerSelection: true, dedupe: false })
    .then(info => { if (configManager === undefined) accept(info); })
    .catch(() => {})
    .finally(() => { if (pending === done) pending = undefined; });
  pending = done;
  return done;
}
