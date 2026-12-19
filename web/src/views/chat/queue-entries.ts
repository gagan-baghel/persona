import { useLayoutEffect, useState, type RefObject } from "react";
import { matchesQueuedEntry } from "./queue-match";
import type { Session } from "../../lib/types";

export { matchesQueuedEntry };

export interface QueueEntry {
  id: string;
  raw: string;
  images?: { mime: string; data: string }[];
}

export interface QueueCandidate extends QueueEntry {
  /** Own queue at dispatch. Undefined while waiting behind another POST. */
  before?: string[];
}

function matches(raw: string, local: QueueCandidate): boolean {
  return matchesQueuedEntry(raw, local);
}

interface QueueEdit {
  before: QueueEntry[];
  kept: QueueEntry[];
}

export interface QueueSnapshot {
  source?: string[];
  unconfirmed?: number[];
  pending?: QueueCandidate[];
  own: number;
  rows: QueueEntry[];
  next: number;
  accepted: string[];
  edit?: QueueEdit;
}

function matchesRows(raw: string[], rows: QueueEntry[]): boolean {
  return raw.length === rows.length && raw.every((text, i) => text === rows[i].raw);
}

/** The hub publishes strings, so existing occurrences get first claim on the new snapshot. Only a new occurrence
 *  can accept a local send, and it accepts at most one. Keep the local key and photos until that row leaves. */
function reconcile(previous: QueueSnapshot, source: string[] | undefined, own: number, pending: QueueCandidate[]): QueueSnapshot {
  const rawRows = (source ?? []).slice(0, own);
  const owned = new Set(previous.rows.filter((r) => !r.id.startsWith("server:")).map((r) => r.id));
  const candidates = pending.filter((p) => p.before && !owned.has(p.id));
  const edit = previous.edit;
  // When our edit is reflected in the push, prefer the exact retained occurrences over the wire's identical strings.
  const unchanged = edit && matchesRows(rawRows, edit.before);
  const applied = edit && !unchanged && matchesRows(rawRows, edit.kept);
  // A dequeue consumes the oldest sendable occurrence, skipping inputs held for review.
  // Match counts independently of later appends so equal messages keep their own ids and photos.
  const removed = new Map<string, number>();
  for (const { raw } of previous.rows) removed.set(raw, (removed.get(raw) ?? 0) + 1);
  for (const raw of rawRows) removed.set(raw, (removed.get(raw) ?? 0) - 1);
  const available = applied ? edit.kept.slice() : previous.rows.filter(({ raw }, i) => {
    const count = removed.get(raw)!;
    if (count <= 0 || previous.unconfirmed?.includes(i)) return true;
    removed.set(raw, count - 1);
    return false;
  });
  const accepted: string[] = [];
  let next = previous.next;
  const rows = rawRows.map((raw, index) => {
    const old = available.findIndex((r) => r.raw === raw);
    const retained = old !== -1 ? available.splice(old, 1)[0] : undefined;
    if (retained && !retained.id.startsWith("server:")) return retained;
    // A push may precede the POST callback that supplies `before`. Revisit server rows, but never claim an
    // occurrence already present at dispatch (including an older message with exactly the same quote cards).
    const occurrence = rawRows.slice(0, index + 1).filter((text) => text === raw).length;
    const eligible = (p: QueueCandidate) => occurrence > p.before!.filter((text) => text === raw).length;
    const match = candidates.findIndex((p) => eligible(p) && p.raw === raw && (raw || p.images?.length));
    const i = match !== -1 ? match : candidates.findIndex((p) => eligible(p) && matches(raw, p));
    if (i === -1) return retained ?? { id: `server:${next++}`, raw };
    const [local] = candidates.splice(i, 1);
    accepted.push(local.id);
    return { id: local.id, raw, images: local.images };
  });
  return { source, own, rows, next, accepted, edit: unchanged ? edit : undefined };
}

function initial(pending: QueueCandidate[]): QueueSnapshot {
  const before = pending.find((p) => p.before)?.before;
  const rows = (before ?? []).map((raw, i) => ({ raw, id: `server:${i}` }));
  return { source: before, own: rows.length, rows, next: rows.length, accepted: [] };
}

export function useQueueEntries(session: Session, pending: QueueCandidate[], memory?: RefObject<QueueSnapshot | undefined>, onAccepted?: (ids: string[]) => void) {
  const [previous, setPrevious] = useState(() => memory?.current ?? initial(pending));
  const source = session.queued;
  const count = source?.length ?? 0;
  const own = count - Math.min(Math.max(session.queued_relayed ?? 0, 0), count);
  let snapshot = previous;
  if (source !== previous.source || session.queued_unconfirmed !== previous.unconfirmed || own !== previous.own || (pending !== previous.pending && (pending.length > 0 || (previous.pending?.length ?? 0) > 0))) {
    snapshot = { ...reconcile(previous, source, own, pending), pending, unconfirmed: session.queued_unconfirmed };
    setPrevious(snapshot);
  }
  const { rows, accepted } = snapshot;
  useLayoutEffect(() => {
    if (memory) memory.current = snapshot;
  }, [memory, snapshot]);
  useLayoutEffect(() => {
    if (accepted.length) onAccepted?.(accepted);
  }, [accepted, onAccepted]);

  // A local edit tells us exactly which occurrence survived, even if equal strings changed places.
  const planEdit = (keep: number[]) => {
    const edit = { before: rows, kept: keep.map((i) => rows[i]) };
    setPrevious((s) => ({ ...s, edit }));
    return (ok: boolean) => setPrevious((s) => {
      if (s.edit !== edit) return s;
      if (!ok) return { ...s, edit: undefined };
      if (matchesRows(s.rows.map((r) => r.raw), edit.kept)) return { ...s, rows: edit.kept, edit: undefined };
      return s; // the successful edit's push is still on the way
    });
  };
  return { rows, accepted, planEdit };
}
