// Whether a queued row is a message this browser sent: the only part of the queue's bookkeeping (queue-entries.ts) the
// chat's first screen needs, for the pending bubbles (OutboxBubbles, queue-handoff).
import { parseQueued } from "../../lib/queue-parse";
import type { QueueEntry } from "./queue-entries";

function content(raw: string, images = 0) {
  const { text, photos, files, contexts } = parseQueued(raw, images);
  const norm = text.replace(/\s+/g, " ").trim();
  return {
    text: norm,
    words: JSON.stringify([norm, files.map(({ kind, path }) => [kind, path]), contexts]),
    photos: photos.length + images,
  };
}

function previewPrefix(text: string): string | undefined {
  const m = text.match(/^(.*?)(?:\.{3}|…)$/);
  const base = m?.[1]?.trim();
  return base && base.length >= 4 ? base : undefined;
}

export function matchesQueuedEntry(raw: string, local: Pick<QueueEntry, "raw" | "images">): boolean {
  const sent = content(local.raw, local.images?.length);
  const queued = content(raw);
  if (!sent.text && !queued.photos) return false;
  if (queued.photos && sent.photos !== queued.photos) return false;
  if (sent.words === queued.words) return true;
  // An agy TUI screen preview may truncate a longer queued prompt with "..." or "…".
  const prefix = previewPrefix(queued.text);
  return Boolean(prefix && sent.text.toLowerCase().startsWith(prefix.toLowerCase()));
}
