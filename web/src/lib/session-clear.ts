// Clearing a terminal Agent's context in place (#22891): POST /api/v1/sessions/{mid}/{sid}/clear restarts an idle
// Claude Code, Codex, or Antigravity Agent in its own terminal pane with a fresh context.
import { t } from "../i18n";
import { toast } from "../ui/atoms";
import { api, errorText } from "./api";
import { stripBase } from "./base";
import { askConfirm } from "./node-ask";
import { getPanel, openPanel, type Panel } from "./panel";
import { navigate, parse, type Route } from "./router";
import { refresh } from "./store";

export interface SessionClearResult {
  ok?: boolean;
  session_id?: string;
  previous_session_id?: string;
}

export interface ClearTerminalSessionOptions {
  /** Ask the user to confirm before clearing (used by the session menu; Composer palette already confirms). */
  confirm?: boolean;
  /** The side panel where the clear started, if any. Null means an embedded chat with no open panel. */
  panel?: Panel | null;
  /** Called when the server keeps the same session ID in place (e.g. Antigravity pane row). */
  onInPlaceReset?: () => void;
}

const inFlight = new Set<string>();

/** Computes the replacement route after a terminal Agent clear, preserving tab, view, and split-work context. */
export function clearedSessionRoute(mid: string, oldSid: string, nextSid: string, current?: Route): Route {
  if (current?.name === "tab" && current.mid === mid && (!current.sid || current.sid === oldSid)) {
    const { at: _at, ...rest } = current;
    return { ...rest, sid: nextSid };
  }
  if (current?.name === "session" && current.mid === mid && current.sid === oldSid) {
    const { at: _at, ...rest } = current;
    return { ...rest, sid: nextSid };
  }
  if (current?.name === "messages" && current.path?.[0] === "coding" && current.path[1] === mid && current.path[2] === oldSid) {
    return { ...current, path: ["coding", mid, nextSid] };
  }
  return { name: "session", mid, sid: nextSid };
}

function currentRoute(): Route | undefined {
  if (typeof location === "undefined") return undefined;
  return parse(stripBase(location.pathname), location.search, location.hash);
}

/** Navigates to the replacement session ID returned by `POST /api/v1/sessions/{mid}/{sid}/clear`, preserving
 *  the current route, tab, or side-panel context. */
export function navigateClearedSession(
  mid: string,
  oldSid: string,
  nextSid: string,
  sourcePanel?: Panel | null,
): void {
  if (sourcePanel === undefined) {
    navigate(clearedSessionRoute(mid, oldSid, nextSid, currentRoute()), true);
    return;
  }
  // The user may have closed the panel or selected a different chat while the node was restarting.
  if (!sourcePanel || getPanel() !== sourcePanel) return;
  if (sourcePanel.kind === "task") {
    openPanel({ ...sourcePanel, agent: { mid, sid: nextSid, awaitingLink: true } }, { replace: true });
    return;
  }
  if (!("mid" in sourcePanel) || sourcePanel.mid !== mid) return;
  switch (sourcePanel.kind) {
    case "agent":
    case "subagent":
      if (sourcePanel.sid === oldSid) openPanel({ ...sourcePanel, sid: nextSid }, { replace: true });
      return;
    case "team":
      openPanel({ ...sourcePanel, worker: nextSid, at: undefined }, { replace: true });
      return;
    case "sides":
      openPanel({ ...sourcePanel, side: nextSid, at: undefined }, { replace: true });
      return;
  }
}

/** Clears an idle terminal Agent's context via the hub's `session_clear` endpoint.
 *  Returns true when the clear succeeded (or a duplicate request is already in flight), false if cancelled or failed. */
export async function clearTerminalSession(
  mid: string,
  sid: string,
  opts: ClearTerminalSessionOptions = {},
): Promise<boolean> {
  const key = `${mid}/${sid}`;
  if (inFlight.has(key)) return true;
  inFlight.add(key);
  try {
    if (opts.confirm) {
      const confirmed = await askConfirm(
        t("chat-chatview.clear_session_confirm_title"),
        t("chat-composer.cmd_clear_confirm"),
        t("assistant-assistantchat.clear"),
      );
      if (!confirmed) return false;
    }
    let res: SessionClearResult | undefined;
    try {
      res = await api<SessionClearResult>(
        `/sessions/${encodeURIComponent(mid)}/${encodeURIComponent(sid)}/clear`,
        { method: "POST", json: {} },
      );
    } catch (e) {
      toast(errorText(e), "error");
      return false;
    }
    try {
      await refresh();
    } catch {
      // The clear already succeeded; live WebSocket updates reconcile the session list.
    }
    const nextSid = typeof res?.session_id === "string" && res.session_id ? res.session_id : sid;
    if (nextSid !== sid) {
      navigateClearedSession(mid, sid, nextSid, opts.panel);
    } else {
      opts.onInPlaceReset?.();
    }
    return true;
  } finally {
    inFlight.delete(key);
  }
}
