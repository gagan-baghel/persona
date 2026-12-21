// First-screen manager title and offline-status hooks split out of ManagerParts.tsx so OfflineState and MoveToManager
// stay in lazy chunks.
import { useCallback, useRef, useSyncExternalStore } from "react";
import { t } from "../i18n";
import { currentRoster, multiManager, subscribeRoster, type Manager, type ManagerList } from "../lib/managers";
import { onManagerChoice, shownManager, type ShownIdentity } from "../lib/manager-choice";
import { ago } from "../lib/format";
import { sameValue } from "../lib/stable-lines";
import { useAssistantIdentity } from "../lib/assistant-identity";
import { usePersona } from "./assistant/Persona";

const noopSubscribe = () => () => {};

function resolveNow(now?: number | (() => number)): number | undefined {
  return now === undefined ? undefined : typeof now === "function" ? now() : now;
}

function readRosterValue(rosterDep: ManagerList | null | (() => ManagerList | null) | undefined): ManagerList | null {
  return rosterDep !== undefined ? (typeof rosterDep === "function" ? rosterDep() : rosterDep) : currentRoster();
}

function offlineEntryFrom(roster: ManagerList | null, id: string | undefined): Manager | null {
  if (!id || !multiManager(roster)) return null;
  const manager = roster.managers.find((m) => m.id === id);
  return manager && !manager.online && !manager.installing ? manager : null;
}

export interface AssistantTitleDeps {
  /** Controlled assistant identity or reader (bypasses `useAssistantIdentity` when supplied). */
  identity?: Pick<ShownIdentity, "name"> | null | (() => Pick<ShownIdentity, "name"> | null);
  /** Subscribe to external identity updates when `identity` is a reader. */
  subscribeIdentity?: (listener: () => void) => () => void;
  /** Controlled fallback persona name or reader (bypasses `usePersona` when supplied). */
  personaName?: string | (() => string);
  /** Subscribe to external persona name updates when `personaName` is a reader. */
  subscribePersona?: (listener: () => void) => () => void;
}

export interface ManagerOfflineDeps {
  /** Controlled roster snapshot or reader (bypasses `subscribeRoster` / `currentRoster` when supplied). */
  roster?: ManagerList | null | (() => ManagerList | null);
  /** Subscribe to external roster updates (bypasses `subscribeRoster` when supplied). */
  subscribeRoster?: (listener: () => void) => () => void;
  /** Fixed timestamp or clock reader (ms) for relative last-synced formatting. */
  now?: number | (() => number);
}

export interface ShownOfflineDeps extends ManagerOfflineDeps {
  /** Controlled shown manager id or reader (bypasses `onManagerChoice` / `shownManager` when supplied). */
  shownManager?: string | (() => string);
  /** Subscribe to external shown-manager updates (bypasses `onManagerChoice` when supplied). */
  subscribeShownManager?: (listener: () => void) => () => void;
}

function useControlledIdentityName(deps: AssistantTitleDeps): string {
  const identityDep = deps.identity;
  const subscribe = deps.subscribeIdentity ?? noopSubscribe;
  const getSnapshot = useCallback(
    () => (typeof identityDep === "function" ? identityDep()?.name ?? "" : identityDep?.name ?? ""),
    [identityDep],
  );
  return useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
}

function useControlledPersonaName(deps: AssistantTitleDeps): string {
  const personaDep = deps.personaName;
  const subscribe = deps.subscribePersona ?? noopSubscribe;
  const getSnapshot = useCallback(
    () => (typeof personaDep === "function" ? personaDep() : personaDep ?? ""),
    [personaDep],
  );
  return useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
}

/** The header names the same current assistant as the sidebar, including a single assistant and reloads.
 *  An older hub without a roster keeps the chosen look's name. */
export function useAssistantTitle(deps?: AssistantTitleDeps): string {
  const identityName = deps?.identity !== undefined ? useControlledIdentityName(deps) : (useAssistantIdentity()?.name ?? "");
  const personaName = deps?.personaName !== undefined ? useControlledPersonaName(deps) : usePersona().name;
  return identityName || personaName;
}

/** What a composer says for a conversation of manager id while it is offline (several managers only): "<name> · last
 *  synced …"; undefined when it is online, unknown, or the hub has one manager. Such a conversation can't be sent to,
 *  wherever it was opened from (the inbox, a notification, the Agents list). */
export function useManagerOffline(id: string | undefined, deps?: ManagerOfflineDeps): string | undefined {
  const controlled = deps?.roster !== undefined || deps?.subscribeRoster !== undefined;
  const subscribe = controlled ? (deps?.subscribeRoster ?? noopSubscribe) : subscribeRoster;
  const rosterDep = deps?.roster;
  const nowDep = deps?.now;
  const line = useCallback(() => {
    const m = offlineEntryFrom(readRosterValue(rosterDep), id);
    if (!m) return undefined;
    const when = ago(m.last_seen, resolveNow(nowDep));
    return when ? t("settings-managers.offline_composer", { name: m.name, time: when }) : t("settings-managers.offline_composer_never", { name: m.name });
  }, [id, rosterDep, nowDep]);
  return useSyncExternalStore(subscribe, line, line);
}

/** The current assistant while it is offline (several assistants only), and what the pages say of it. */
export interface ShownOffline {
  manager: Manager;
  /** Whether it is the roster's default (its avatar's color). */
  isDefault: boolean;
  /** The assistant page's composer: "<name> · last synced …". */
  composer: string;
  /** The assistant page's starter: it can read the history and not send. */
  body: string;
  /** A list's page (OfflineState): "<name> is offline", and when it last synced and that the page updates once it's back. */
  title: string;
  note: string;
}

/** The shown manager when it is offline (only with more than one): the assistant page then can't send, and the lists
 *  the hub merges say it is offline (OfflineState). */
export function useShownOffline(deps?: ShownOfflineDeps): ShownOffline | null {
  const controlledShown = deps?.shownManager !== undefined || deps?.subscribeShownManager !== undefined;
  const subShown = controlledShown ? (deps?.subscribeShownManager ?? noopSubscribe) : onManagerChoice;
  const shownDep = deps?.shownManager;
  const getShown = useCallback(
    () => (shownDep !== undefined ? (typeof shownDep === "function" ? shownDep() : shownDep) : shownManager()),
    [shownDep],
  );
  const shown = useSyncExternalStore(subShown, getShown, getShown);

  const controlledRoster = deps?.roster !== undefined || deps?.subscribeRoster !== undefined;
  const subRoster = controlledRoster ? (deps?.subscribeRoster ?? noopSubscribe) : subscribeRoster;
  const rosterDep = deps?.roster;
  const cache = useRef<{ manager: Manager; isDefault: boolean } | null>(null);
  const getEntry = useCallback(() => {
    const roster = readRosterValue(rosterDep);
    const m = offlineEntryFrom(roster, shown);
    if (!m) {
      cache.current = null;
      return null;
    }
    const next = { manager: m, isDefault: m.id === roster?.default };
    if (cache.current && sameValue(cache.current, next)) return cache.current;
    cache.current = next;
    return next;
  }, [rosterDep, shown]);
  const entry = useSyncExternalStore(subRoster, getEntry, getEntry);
  if (!entry) return null;
  const m = entry.manager;
  const when = ago(m.last_seen, resolveNow(deps?.now));
  return {
    manager: m,
    isDefault: entry.isDefault,
    composer: when ? t("settings-managers.offline_composer", { name: m.name, time: when }) : t("settings-managers.offline_composer_never", { name: m.name }),
    body: t("settings-managers.offline_body", { name: m.name }),
    title: t("settings-managers.offline_page_title", { name: m.name }),
    note: when ? t("settings-managers.offline_page_body", { time: when }) : t("settings-managers.offline_page_body_never"),
  };
}
