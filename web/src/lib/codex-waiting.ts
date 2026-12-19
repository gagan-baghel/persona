import { lookupActiveDescriptor } from "./driver-store";
import { activityOf } from "./format";
import { useStore } from "./store";
import type { Session } from "./types";

function hasFirstMessageDirectStart(s: Pick<Session, "agent" | "driver" | "launcher" | "machine_id" | "source_kind"> | undefined): boolean {
  if (!s) return false;
  const live = lookupActiveDescriptor(s);
  return live ? Boolean(live.behaviors?.first_message_direct_start) : s.agent === "codex";
}

function waitingFamily(s: Partial<Pick<Session, "agent" | "driver" | "launcher" | "machine_id" | "source_kind">>): string {
  const live = lookupActiveDescriptor(s);
  return (live?.family ?? live?.ext_id ?? s.agent ?? "").trim().toLowerCase();
}

/** A session opened with no first message (Codex or any driver with `behaviors.first_message_direct_start`). The flag alone
 *  is not enough: a prepared assistant conversation (a new segment after a compaction or a model switch) also waits for
 *  its first message, and it keeps the assistant's own placeholder and empty state, not Codex's words. */
export function waitsForFirstMessage(s: Pick<Session, "awaiting_first_message" | "agent" | "assistant" | "driver" | "launcher" | "machine_id" | "source_kind"> | undefined): boolean {
  return s?.awaiting_first_message === true && hasFirstMessageDirectStart(s) && !s.assistant;
}

/** The session a waiting row became: the row the same pane lists now, once its driver has a thread (its first message
 *  went in from here or from the terminal). The row's id is gone from the list then, so its page follows the pane. */
export function codexThreadOf(
  rows: readonly Session[],
  waiting: Pick<Session, "machine_id" | "session_id" | "pane_id"> & Partial<Pick<Session, "agent" | "driver" | "launcher" | "source_kind">>,
): Session | undefined {
  if (!waiting.pane_id) return undefined;
  const expectedFamily = waitingFamily(waiting) || "codex";
  return rows.find((x) => {
    if (x.machine_id !== waiting.machine_id || x.pane_id !== waiting.pane_id || x.session_id === waiting.session_id) return false;
    if (waitsForFirstMessage(x) || activityOf(x) === "offline") return false;
    return waitingFamily(x) === expectedFamily;
  });
}

/** The successor can appear only in the compact list on a paging hub. The new route will fetch its full details. */
export function useCodexThread(waiting: Session | undefined): string | undefined {
  return useStore((s) => waiting && (codexThreadOf(s.sessionSummaries, waiting) ?? codexThreadOf(s.sessions[waiting.machine_id] ?? [], waiting))?.session_id);
}
