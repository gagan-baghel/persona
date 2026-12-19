import { currentLanguage, i18nRest } from "../../i18n";
import { BASE } from "../../lib/base";
import { whenFirstMessages } from "../../lib/first-screen-gate";
import { appSocketReady, getState, onAppSocket } from "../../lib/store";
import { autoPopupPreference, HUB_CHANGELOG_FEATURE, loadChangelog, type Changelog } from "./hub-changelog";

interface Seen {
  head: string;
  since?: string;
}

const seenKey = `persona.whats-new.seen:${BASE}`;
let memoryOnly: Seen | undefined;

function seen(): Seen | undefined {
  if (memoryOnly) return memoryOnly;
  try {
    const raw = localStorage.getItem(seenKey);
    if (!raw) return;
    const entry = JSON.parse(raw) as Partial<Seen> | null;
    if (typeof entry?.head === "string" && entry.head) {
      return { head: entry.head, since: typeof entry.since === "string" ? entry.since : undefined };
    }
  } catch {
    // Storage might be blocked or contain an invalid entry.
  }
}

function acknowledge(result: Changelog, previous: Seen | undefined) {
  if (!result.head_sha || previous?.head === result.head_sha || seen()?.head !== previous?.head) return;
  const next = { head: result.head_sha, since: result.has_user_facing_changes ? previous?.head : undefined };
  try {
    localStorage.setItem(seenKey, JSON.stringify(next));
  } catch {
    // A browser that blocks storage can still remember the dismissal for this tab.
    memoryOnly = next;
  }
}

export interface ChangelogOpening {
  since?: string;
  lang: string;
  initial?: Changelog;
  onDismiss: (data?: Changelog) => void;
}

async function open(previous: Seen | undefined, lang: string, initial?: Changelog, current = () => true) {
  const [{ showWhatsNew }] = await Promise.all([import("./WhatsNewOverlay"), i18nRest()]);
  if (!current()) return;
  showWhatsNew({
    since: initial ? previous?.head : previous?.since,
    lang,
    initial,
    onDismiss: (data) => { if (data) acknowledge(data, previous); },
  });
}

export function openLatestWhatsNew() {
  return open(seen(), currentLanguage());
}

/** A new browser records its first head quietly. Only a later head with visible changes can open the dialog. */
export async function checkForWhatsNew(signal: AbortSignal) {
  if (signal.aborted) return;
  const previous = seen();
  const lang = currentLanguage();
  const current = () => !signal.aborted && seen()?.head === previous?.head;
  try {
    const data = await loadChangelog(previous?.head, lang, signal, true);
    if (!current() || !data.head_sha || data.head_sha === previous?.head) return;
    const automatic = () => data.auto_popup_enabled === true && autoPopupPreference().enabled !== false;
    if (previous && automatic() && data.has_user_facing_changes === true) {
      await open(previous, lang, data, () => current() && automatic());
    } else {
      acknowledge(data, previous);
    }
  } catch {
    // An offline or older Hub must never interrupt startup. Keep the last known head so the next hello can retry.
  }
}

/** Starts after the shell renders and only after an authenticated hello that advertises the route. */
export function startWhatsNew() {
  let pending: AbortController | undefined;
  const check = (connected: boolean) => {
    pending?.abort();
    const { features, readOnlySession } = getState();
    if (!connected || readOnlySession || !features.includes(HUB_CHANGELOG_FEATURE)) return;
    const controller = new AbortController();
    pending = controller;
    whenFirstMessages(() => { void checkForWhatsNew(controller.signal); });
  };
  onAppSocket(check);
  check(appSocketReady());
}
