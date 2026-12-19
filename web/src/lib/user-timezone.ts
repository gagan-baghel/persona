// The web client reports the browser's IANA time zone to the assistant profile, as the phone does on startup.
// The hub/manager bucket token history (GET /usage/days, /usage/hours) and date-prefixed conversation titles in the
// profile's zone (server/internal/assistant/zone.go), so without this a web-only owner on a machine set to UTC sees
// the Resources curve's "Now" point and the yearly heatmap's today on the hub's UTC day while their browser is on the
// next local day (UX review G16 date prefix, G22 Resources page). The server keeps a manually picked zone
// (timezone_picked) and ignores an empty value; this is a device sync, idempotent per page session.
import { api, getToken, isTemporaryViewSession, onCredentialChange } from "./api";

// The gate usage reads await: always the newest attempt's settled promise. It is replaced whenever a new
// credential/zone needs a write — including a credential switch while the previous owner's PUT is still in
// flight (round 3 finding 1): the new owner gets its own PUT and readers wait for THAT attempt.
let currentSync: Promise<void> | null = null;
let attemptSeq = 0;
let latestAttemptId = 0;
let latestCred: string | null = null;
let latestZone: string | null = null;
let latestSettled: Promise<void> | null = null;
let latestState: "none" | "in-flight" | "ok" | "failed" = "none";
let started = false;

/** The browser's IANA zone (e.g. "Asia/Shanghai"), falling back to UTC when Intl is unavailable. */
export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

/** The current credential key (token) that owns a profile write; null when signed out or in a
 *  temporary/read-only session (those must not write). */
function currentCredential(): string | null {
  try {
    const token = getToken();
    if (!token || isTemporaryViewSession()) return null;
    return token;
  } catch {
    try {
      return getToken() || null;
    } catch {
      return null;
    }
  }
}

/** Start one zone PUT for the given credential/zone and publish its never-rejecting settled promise as
 *  the current gate. Concurrent attempts for different credentials are allowed: each PUT carries the
 *  token active when the request is built, so ownership is correct. Settlement only updates the shared
 *  "latest" state when this attempt is still the newest one. */
function startAttempt(cred: string, zone: string): Promise<void> {
  const id = ++attemptSeq;
  latestAttemptId = id;
  latestCred = cred;
  latestZone = zone;
  latestState = "in-flight";
  const put = api<unknown>("/assistant", { method: "PUT", json: { timezone: zone } });
  const settled = put.then(
    () => {
      if (latestAttemptId === id) latestState = "ok";
    },
    () => {
      if (latestAttemptId === id) latestState = "failed";
    },
  ).then(
    () => undefined,
    () => undefined,
  );
  latestSettled = settled;
  currentSync = settled;
  return settled;
}

/**
 * Ordering gate for usage history reads: resolves once the sync for the CURRENT credential has settled.
 * Starts the sync on demand when the shell's post-render starter has not run yet — a lazy
 * Resources/Token Calendar chunk can issue its first usage read before `app-after-render` loads — and
 * detects a credential change that happened before the credential listener was registered by comparing
 * the current token with the one the tracked attempt was started for.
 */
export function ensureBrowserTimezoneSynced(): Promise<void> {
  return syncBrowserTimezone();
}

/** Readiness gate kept for existing callers/tests; delegates to the credential-aware ensure. */
export function timezoneSyncReady(): Promise<void> {
  return ensureBrowserTimezoneSynced();
}

/** Report this browser's zone for the current credential. Failures are swallowed: the page works with
 *  the hub zone. Joins the latest attempt only when it targets the same credential+zone and is still
 *  in flight or succeeded; a changed credential (owner switch, even mid-PUT), a changed zone, or a
 *  failed attempt starts a fresh one. With no credential it settles the gate so usage reads take their
 *  own auth path. */
export function syncBrowserTimezone(): Promise<void> {
  const zone = browserTimeZone();
  const cred = currentCredential();
  if (!zone || !cred) {
    currentSync = Promise.resolve();
    return currentSync;
  }
  if (
    latestSettled &&
    latestCred === cred &&
    latestZone === zone &&
    (latestState === "in-flight" || latestState === "ok")
  ) {
    return latestSettled;
  }
  return startAttempt(cred, zone);
}

/** Start the one-time device sync from the post-render shell, and re-sync when the credential/owner changes
 *  (e.g. a fresh login after the shell first mounted, sign-out/sign-in, or an owner switch while a PUT is
 *  in flight). Safe to call once; an on-demand sync already started by a usage read is joined when it
 *  matches the current credential. */
export function startBrowserTimezoneSync(): void {
  if (started) return;
  started = true;
  void syncBrowserTimezone();
  onCredentialChange?.(() => {
    void syncBrowserTimezone();
  });
}
