// Turn checkpoints for "Rewind to here" (Labs: workspace_checkpoint_rewind). Loaded only when that Labs switch is on
// and a chat is open, so a default install makes no request and adds no bytes to the first screen.
import { api, sessionPath } from "./api";
import { promptsOf, type CheckpointTurn } from "./rewind";
import type { Item } from "./types";

export async function loadCheckpoints(mid: string, sid: string, signal?: AbortSignal): Promise<CheckpointTurn[]> {
  const res = await api<{ checkpoints: CheckpointTurn[] }>(`${sessionPath(mid, sid)}/checkpoints`, { signal });
  return res.checkpoints ?? [];
}

/**
 * The checkpoint that restores the state before a prompt. The node captures a turn when it ends, so the state before
 * the Nth prompt (0-based N ≥ 1) is turn N. The first prompt has no earlier turn.
 */
export function checkpointForPrompt(items: readonly Item[], messageId: string, points: readonly CheckpointTurn[]): CheckpointTurn | null {
  const idx = promptsOf(items as Item[]).findIndex((p) => p.id === messageId);
  if (idx < 1) return null;
  return points.find((p) => p.turn === idx) ?? null;
}

// What the lazy rewind controller knows and the lazy reply menus read: the session's items and its checkpoints, per
// chat, and the turn a chosen menu row picked for the next runRewindTo. Both live in this lazy chunk, so none of it
// reaches the first screen.
const sessions = new Map<string, { items: readonly Item[]; points: readonly CheckpointTurn[] }>();
let pending: { key: string; turn: number } | null = null;

export function registerCheckpointSession(key: string, items: readonly Item[], points: readonly CheckpointTurn[]): void {
  sessions.set(key, { items, points });
}

export function clearCheckpointSession(key: string): void {
  sessions.delete(key);
  if (pending?.key === key) pending = null;
}

/** The checkpoint that restores the state before a message in this chat, for the message menu. */
export function checkpointInSession(key: string, messageId: string): { turn: number; changed: number } | null {
  const at = sessions.get(key);
  if (!at) return null;
  const cp = checkpointForPrompt(at.items, messageId, at.points);
  return cp ? { turn: cp.turn, changed: cp.changed } : null;
}

/** The turn a menu row chose, read once by the rewind it starts (the menu and the rewind share this lazy chunk). */
export function chooseCheckpointTurn(key: string, turn: number): void {
  pending = { key, turn };
}

export function takeCheckpointTurn(key: string): number | undefined {
  if (pending?.key !== key) return undefined;
  const turn = pending.turn;
  pending = null;
  return turn;
}

export function clearCheckpointTurn(key: string): void {
  if (pending?.key === key) pending = null;
}
