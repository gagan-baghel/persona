// How the web names a session's space where it draws one (docs/integrations/terminal.md §19): the computer's home space,
// the user's own shells, is "My terminals", never the label its node gives it. The hub marks that space's sessions
// (`space_role: "home"`), so no client tells it by its label: a workspace herdr itself calls "~" is an ordinary one. Any
// other space goes by the name its host gives it. What identifies a space (pins, mutes, folds, the space page's address,
// a rename's starting text) keeps the host's name: those are not drawn.
import { t } from "../i18n";
import type { PanesResponse } from "./terminals";
import type { Session } from "./types";

/** The session runs in its computer's home space (My terminals). */
export const homeSession = (s: Pick<Session, "space_role">) => s.space_role === "home";

/** A session's space as drawn: My terminals for the home space, else the host's name (undefined when it has none). */
export function spaceLabel(s: Pick<Session, "space_name" | "space_role">): string | undefined {
  return homeSession(s) ? t("lib-terminals.my_terminals") : s.space_name;
}

/** A group of one space's sessions as drawn (the sidebar's spaces, keyed by the host's name): My terminals for the home
 *  space. */
export function spaceGroupLabel(sp: { name: string; sessions: readonly Pick<Session, "space_role">[] }): string {
  return sp.sessions.some(homeSession) ? t("lib-terminals.my_terminals") : sp.name;
}

// ── which space is each computer's home space ────────────
// The hub's catalog (the paged Agents list's By space, lib/session-groups.ts) names a space by its first session's
// `space_name` and carries no role, so its group of the home space would read "Persona ~/". The page learns which space
// that is from what the hub marks wherever it reads it: a session row with `space_role: "home"` (the paged list's rows
// and each open section's) and a terminal listing's `role: "home"` workspace. A computer has one home space, by its id.
// What the last read says wins: a row of the space without the role, or a listing with no home workspace, forgets it.
// Kept for this page only; a group whose sessions and listing were not read yet keeps the hub's name until they are.
const homes = new Map<string, string>(); // machine id → its home space's id
const homeListeners = new Set<() => void>();
let homesVersion = 0;

function setHome(mid: string, id: string | undefined): boolean {
  if (homes.get(mid) === id) return false;
  if (id) homes.set(mid, id);
  else homes.delete(mid);
  return true;
}

function homesChanged(): void {
  homesVersion++;
  for (const l of homeListeners) l();
}

/** Session rows read from the hub: the home space of each row's computer, as its rows say. */
export function noteHomeRows(rows: readonly Pick<Session, "machine_id" | "space_id" | "workspace_id" | "space_role">[]): void {
  let changed = false;
  for (const s of rows) {
    const id = s.space_id || s.workspace_id;
    if (!s.machine_id || !id) continue;
    if (homeSession(s)) changed = setHome(s.machine_id, id) || changed;
    else if (homes.get(s.machine_id) === id) changed = setHome(s.machine_id, undefined) || changed;
  }
  if (changed) homesChanged();
}

/** A computer's terminal listing: its home space, or none (an older node, or none made yet). One that lists no hosts
 *  (a failed or broken read) says nothing. */
export function noteHomeListing(mid: string, resp: PanesResponse | undefined): void {
  if (!Array.isArray(resp?.hosts)) return;
  let id: string | undefined;
  for (const h of resp.hosts) id ??= (h.workspaces ?? []).find((w) => w.role === "home")?.id;
  if (setHome(mid, id)) homesChanged();
}

/** Whether the page has read that this space is its computer's home space. */
export const knownHomeSpace = (mid: string, id: string): boolean => Boolean(id) && homes.get(mid) === id;

/** For useSyncExternalStore: what reads `knownHomeSpace` draws again when the page learns of a home space. */
export function subscribeHomeSpaces(l: () => void): () => void {
  homeListeners.add(l);
  return () => {
    homeListeners.delete(l);
  };
}
export const homeSpacesVersion = () => homesVersion;

/** Tests: forget every home space. */
export function resetHomeSpaces(): void {
  if (!homes.size) return;
  homes.clear();
  homesChanged();
}
